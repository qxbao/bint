package uishot

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Trình duyệt giả: chính tệp kiểm thử chạy lại với fakeModeEnv (chạy được trên mọi hệ điều hành, không cần dựng thêm gì).
const (
	fakeModeEnv = "BINT_FAKE_BROWSER"
	fakeLogEnv  = "BINT_FAKE_BROWSER_LOG" // mỗi lần chạy ghi một dòng: tham số dòng lệnh
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeModeEnv); mode != "" {
		fakeBrowser(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeBrowser(mode string) {
	log := os.Getenv(fakeLogEnv)
	prev, _ := os.ReadFile(log)
	args := strings.Join(os.Args[1:], " ")
	_ = os.WriteFile(log, append(prev, (args+"\n")...), 0o644)
	var profile string
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			profile = v
		}
	}
	switch {
	case mode == "exit", mode == "flaky" && len(prev) == 0:
		fmt.Fprintln(os.Stderr, strings.Repeat("x", 2*stderrTailMax))
		fmt.Fprintln(os.Stderr, "FATAL: giả sập")
		os.Exit(3)
	case mode == "sandbox" && !strings.Contains(args, "--no-sandbox"):
		fmt.Fprintln(os.Stderr, "FATAL: No usable sandbox!")
		os.Exit(3)
	case mode == "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(4)
	}
	port := l.Addr().(*net.TCPAddr).Port
	mux := http.NewServeMux()
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `[{"type":"page","webSocketDebuggerUrl":"ws://127.0.0.1:%d/ws"}]`, port)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) })
	_ = os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte(fmt.Sprintf("%d\n", port)), 0o644)
	time.AfterFunc(time.Minute, func() { os.Exit(0) })
	_ = http.Serve(l, mux)
}

// fakeRun mở trình duyệt giả; trả lỗi của launch và tham số của từng lần chạy.
func fakeRun(t *testing.T, mode string) ([]string, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "runs")
	t.Setenv(fakeModeEnv, mode)
	t.Setenv(fakeLogEnv, log)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, err := launch(ctx, exe)
	if err == nil {
		b.close()
	}
	data, _ := os.ReadFile(log)
	return strings.Split(strings.TrimSpace(string(data)), "\n"), err
}

func profileArg(args string) string {
	_, v, _ := strings.Cut(args, "--user-data-dir=")
	v, _, _ = strings.Cut(v, " about:blank")
	return v
}

func TestLaunchRetriesWithFreshProfile(t *testing.T) {
	runs, err := fakeRun(t, "flaky")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || profileArg(runs[0]) == profileArg(runs[1]) {
		t.Fatalf("muốn 2 lần chạy với 2 profile khác nhau: %q", runs)
	}
}

func TestLaunchEarlyExitReportsStderr(t *testing.T) {
	start := time.Now()
	runs, err := fakeRun(t, "exit")
	if err == nil {
		t.Fatal("phải báo lỗi")
	}
	if d := time.Since(start); d >= portTimeout {
		t.Fatalf("thoát sớm phải báo ngay, đã chờ %s", d)
	}
	msg := err.Error()
	if len(runs) != launchAttempts || !strings.Contains(msg, "thoát trước khi mở cổng DevTools") || !strings.Contains(msg, "FATAL: giả sập") {
		t.Fatalf("%d lần chạy, lỗi: %s", len(runs), msg)
	}
	if len(msg) > stderrTailMax+1024 {
		t.Fatalf("stderr phải bị cắt, lỗi dài %d byte", len(msg))
	}
}

func TestLaunchPortTimeout(t *testing.T) {
	old := portTimeout
	portTimeout = 500 * time.Millisecond
	t.Cleanup(func() { portTimeout = old })
	_, err := fakeRun(t, "hang")
	if err == nil || !strings.Contains(err.Error(), "không mở cổng DevTools sau 500ms (đã thử 2 lần)") {
		t.Fatalf("lỗi: %v", err)
	}
}

func TestLaunchNoSandboxOnlyAfterSandboxFailure(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("sandbox chỉ áp cho Linux, người dùng thường")
	}
	runs, err := fakeRun(t, "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || strings.Contains(runs[0], "--no-sandbox") || !strings.Contains(runs[1], "--no-sandbox") {
		t.Fatalf("%q", runs)
	}
}
