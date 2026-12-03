package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const newBinary = "bản mới"

func binName() string {
	if runtime.GOOS == "windows" {
		return "bint.exe"
	}
	return "bint"
}

func tarGz(t *testing.T, name, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte(body))
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func zipOf(t *testing.T, name, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(body))
	zw.Close()
	return b.Bytes()
}

// fakeRelease dựng release giả 1.2.0 và cô lập mọi thứ updateRelease chạm tới (tệp đang chạy, PATH, GOBIN, HOME):
// kiểm thử không được gỡ bint thật của máy. Trả về đường dẫn "bint đang chạy".
func fakeRelease(t *testing.T, version string, corrupt bool) string {
	t.Helper()
	name := fmt.Sprintf("bint_1.2.0_%s_%s", runtime.GOOS, runtime.GOARCH)
	asset, data := name+".tar.gz", []byte(nil)
	if runtime.GOOS == "windows" {
		asset, data = name+".zip", zipOf(t, name+"/bint.exe", newBinary)
	} else {
		data = tarGz(t, name+"/bint", newBinary)
	}
	sum := sha256.Sum256(data)
	if corrupt {
		sum[0] ^= 1
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != releaseUserAgent {
			t.Errorf("User-Agent = %q", r.UserAgent())
		}
		switch r.URL.Path {
		case "/latest":
			io.WriteString(w, `{"tag_name":"v1.2.0"}`)
		case "/dl/v1.2.0/" + asset:
			w.Write(data)
		case "/dl/v1.2.0/SHA256SUMS":
			fmt.Fprintf(w, "%x  %s\n", sum, asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	empty := t.TempDir()
	for k, v := range map[string]string{
		releaseLatestEnv: srv.URL + "/latest", releaseBaseEnv: srv.URL + "/dl", releaseVersionEnv: "", releaseNoVerifyEnv: "",
		SourceEnv: "", "PATH": empty, "GOBIN": "", "GOPATH": empty, "HOME": empty, "USERPROFILE": empty,
	} {
		t.Setenv(k, v)
	}
	exe := filepath.Join(t.TempDir(), binName())
	if err := os.WriteFile(exe, []byte("bản cũ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	oldExe, oldVer := executablePath, currentVersion
	executablePath = func() (string, error) { return exe, nil }
	currentVersion = func() string { return version }
	t.Cleanup(func() { executablePath, currentVersion = oldExe, oldVer })
	return exe
}

func content(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpdateReleaseInstalls(t *testing.T) {
	exe := fakeRelease(t, "v1.0.0", false)
	res, err := UpdateSelf(context.Background(), UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Release || res.UpToDate || res.OldRev != "1.0.0" || res.NewRev != "1.2.0" || res.Target != exe {
		t.Fatalf("%+v", res)
	}
	if got := content(t, exe); got != newBinary {
		t.Fatalf("%q", got)
	}
	if runtime.GOOS == "windows" && content(t, res.OldBackup) != "bản cũ" {
		t.Fatalf("thiếu bản sao lưu: %+v", res)
	}
}

func TestUpdateReleaseChecksumMismatch(t *testing.T) {
	exe := fakeRelease(t, "v1.0.0", true)
	_, err := UpdateSelf(context.Background(), UpdateOptions{})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 không khớp") {
		t.Fatalf("%v", err)
	}
	if got := content(t, exe); got != "bản cũ" {
		t.Fatalf("tệp bị đổi: %q", got)
	}

	var out bytes.Buffer
	t.Setenv(releaseNoVerifyEnv, "1")
	if _, err := UpdateSelf(context.Background(), UpdateOptions{Out: &out}); err != nil || !strings.Contains(out.String(), "bỏ qua kiểm SHA-256") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestUpdateReleaseSameVersion(t *testing.T) {
	for _, cur := range []string{"v1.2.0", "v1.3.0"} { // đúng bản mới nhất, hoặc mới hơn (không tự hạ cấp)
		exe := fakeRelease(t, cur, false)
		res, err := UpdateSelf(context.Background(), UpdateOptions{})
		if err != nil || !res.UpToDate || content(t, exe) != "bản cũ" {
			t.Fatalf("%s: %v %+v", cur, err, res)
		}
		res, err = UpdateSelf(context.Background(), UpdateOptions{Force: true})
		if err != nil || res.UpToDate || content(t, exe) != newBinary {
			t.Fatalf("%s --force: %v %+v", cur, err, res)
		}
	}
}

func TestUpdateModeSelection(t *testing.T) {
	t.Setenv(SourceEnv, "")
	old := currentVersion
	t.Cleanup(func() { currentVersion = old })
	for _, c := range []struct {
		version string
		o       UpdateOptions
		want    bool
	}{
		{"v1.0.0", UpdateOptions{}, true},
		{"v1.1.0-rc.1", UpdateOptions{}, true},
		{"1.0.0-dev", UpdateOptions{}, false},
		{"", UpdateOptions{}, false},
		{"1.0.0-dev", UpdateOptions{Release: true}, true},
		{"1.0.0-dev", UpdateOptions{Version: "1.0.0"}, true},
		{"v1.0.0", UpdateOptions{Pull: true}, false},
		{"v1.0.0", UpdateOptions{Source: "x"}, false},
	} {
		currentVersion = func() string { return c.version }
		if got := c.o.useRelease(); got != c.want {
			t.Errorf("%q %+v: %v", c.version, c.o, got)
		}
	}
	var ue UsageError
	if err := (UpdateOptions{Release: true, Pull: true}).Validate(); !errors.As(err, &ue) {
		t.Fatalf("%v", err)
	}
}

func TestExtractBinaryBothFormats(t *testing.T) {
	for ext, data := range map[string][]byte{".tar.gz": tarGz(t, "d/bint", "x"), ".zip": zipOf(t, "d/bint", "x")} {
		if b, err := extractBinary(data, ext, "d/bint"); err != nil || string(b) != "x" {
			t.Fatalf("%s: %q %v", ext, b, err)
		}
		if _, err := extractBinary(data, ext, "d/khac"); err == nil {
			t.Fatalf("%s: thiếu mục phải lỗi", ext)
		}
	}
}

// buildFakeBint build một module "bint" tí hon để có build info thật.
func buildFakeBint(t *testing.T, out string, args ...string) {
	t.Helper()
	src := t.TempDir()
	for p, body := range map[string]string{"go.mod": "module bint\n\ngo 1.22\n", "cmd/bint/main.go": "package main\n\nfunc main() {}\n"} {
		full := filepath.Join(src, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", append(append([]string{"build", "-buildvcs=false"}, args...), "-o", out, "./cmd/bint")...)
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

func TestUpdateReleaseShadowBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("cần build")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("không có go")
	}
	// Build trước khi fakeRelease đổi PATH/HOME.
	fixtures := t.TempDir()
	source, trimmed := filepath.Join(fixtures, "source"), filepath.Join(fixtures, "trimmed")
	buildFakeBint(t, source)
	buildFakeBint(t, trimmed, "-trimpath")

	for _, keep := range []bool{false, true} {
		exe := fakeRelease(t, "1.0.0-dev", false)
		place := func(data string) string {
			p := filepath.Join(t.TempDir(), binName())
			if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
				t.Fatal(err)
			}
			return p
		}
		src := content(t, source)
		inGobin, inPath, script := place(src), place(content(t, trimmed)), place("#!/bin/sh\n")
		after := place(src) // đứng sau bản release trong PATH: không che khuất
		t.Setenv("GOBIN", filepath.Dir(inGobin))
		t.Setenv("PATH", strings.Join([]string{filepath.Dir(inPath), filepath.Dir(script), filepath.Dir(exe), filepath.Dir(after)},
			string(os.PathListSeparator)))

		res, err := UpdateSelf(context.Background(), UpdateOptions{Release: true, KeepSourceBuild: keep})
		if err != nil {
			t.Fatal(err)
		}
		_, statErr := os.Stat(inGobin)
		if keep {
			if statErr != nil || len(res.Removed) != 0 || len(res.Warnings) != 0 {
				t.Fatalf("--keep-source-build: %v %+v", statErr, res)
			}
			continue
		}
		if !errors.Is(statErr, os.ErrNotExist) || len(res.Removed) != 1 {
			t.Fatalf("bản build từ mã nguồn chưa bị gỡ: %v %+v", statErr, res)
		}
		if len(res.Warnings) != 2 {
			t.Fatalf("cảnh báo: %v", res.Warnings)
		}
		for _, p := range []string{inPath, script, after, exe} {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("%s không được gỡ: %v", p, err)
			}
		}
	}
}
