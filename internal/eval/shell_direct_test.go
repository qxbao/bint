package eval

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestDirectArgv(t *testing.T) {
	cases := []struct {
		cmd  string
		argv []string
	}{
		{"go test ./...", []string{"go", "test", "./..."}},
		{"  go   test -count=1 ./internal/eval  ", []string{"go", "test", "-count=1", "./internal/eval"}},
		{"go test -run 'TestA' ./...", nil},
		{"go test ./... | tee x", nil},
		{"go vet ./... && go test ./...", nil},
		{"go test $PKGS", nil},
		{"GOFLAGS=-race go test ./...", nil},
		{"cd sub; go test", nil},
		{"cd sub", nil},
		{"./run.sh", nil},
		{`C:\tools\go.exe test`, nil},
		{"go test ./... > out.txt", nil},
		{"go test ./*", nil},
		{"go test # chú thích", nil},
		{"go test\n go vet", nil},
		{"", nil},
	}
	for _, c := range cases {
		argv, ok := directArgv(c.cmd)
		if ok != (c.argv != nil) || !slices.Equal(argv, c.argv) {
			t.Errorf("directArgv(%q) = %q, %v; muốn %q", c.cmd, argv, ok, c.argv)
		}
	}
}

func TestLookExeInUsesEnvPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script.cmd"), []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir}
	if got := lookExeIn("tool", env); got != exe {
		t.Errorf("lookExeIn(tool) = %q, muốn %q", got, exe)
	}
	if got := lookExeIn("script", env); got != "" {
		t.Errorf("chỉ gọi thẳng tệp .exe; .cmd phải qua shell, nhận %q", got)
	}
	if got := lookExeIn("tool", []string{"PATH=" + t.TempDir()}); got != "" {
		t.Errorf("phải tìm theo PATH của env tiến trình con, không theo tiến trình hiện tại: %q", got)
	}
	if got := lookExeIn("tool", []string{"HOME=x"}); got != "" {
		t.Errorf("env không có PATH thì không tìm được: %q", got)
	}
}

// Trên Windows lệnh kiểm chứng đơn giản chạy thẳng .exe, không cần sh (sh của Git for Windows chết trong sandbox Codex); lệnh cần shell vẫn qua sh.
func TestRunCommandWindowsDirect(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("chỉ Windows gọi thẳng .exe")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir}
	prog, args := runCommand("tool test ./...", env)
	if prog != exe || !slices.Equal(args, []string{"test", "./..."}) {
		t.Errorf("runCommand = %q %q; muốn gọi thẳng %q", prog, args, exe)
	}
	prog, args = runCommand("tool test ./... | tee x", env)
	if want, wantArgs := shellCommand("tool test ./... | tee x"); prog != want || !slices.Equal(args, wantArgs) {
		t.Errorf("lệnh có ống phải qua shell: %q %q", prog, args)
	}
	// Chạy thật: chính binary kiểm thử (một .exe) trả mã 0 khi không có test nào khớp.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := RunShell(context.Background(), dir, filepath.Base(self)+" -test.run=KhongCoTestNao", time.Minute, "", append(os.Environ(), "PATH="+filepath.Dir(self)))
	if !r.OK() {
		t.Fatalf("chạy thẳng .exe phải qua: %+v", r)
	}
}

func TestShellStartFailed(t *testing.T) {
	msys := "      0 [main] sh (1234) C:\\Program Files\\Git\\usr\\bin\\sh.exe: *** fatal error - CreateFileMapping Global\\cygwin1S5-abc, Win32 error 5.  Terminating.\n"
	cases := []struct {
		name string
		r    CmdResult
		want bool
	}{
		{"msys chết", CmdResult{ExitCode: 256, Tail: msys}, true},
		{"không tạo được tiến trình", CmdResult{ExitCode: -1, Err: errors.New("fork: CreateFileMapping failed, Win32 error 5")}, true},
		{"test đỏ", CmdResult{ExitCode: 1, Tail: "--- FAIL: TestA\nFAIL\n"}, false},
		{"xanh dù có chữ", CmdResult{ExitCode: 0, Tail: msys}, false},
		{"hết giờ", CmdResult{ExitCode: -1, TimedOut: true, Tail: msys}, false},
	}
	for _, c := range cases {
		if got := ShellStartFailed(c.r); got != c.want {
			t.Errorf("%s: ShellStartFailed = %v, muốn %v", c.name, got, c.want)
		}
	}
}
