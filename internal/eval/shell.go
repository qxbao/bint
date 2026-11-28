package eval

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CmdResult là kết quả chạy một lệnh.
type CmdResult struct {
	ExitCode int
	Duration time.Duration
	TimedOut bool
	// Idle: tiến trình bị dừng vì không ghi gì ra stdout/stderr trong khoảng idle (runProcessIdle); khi đó TimedOut cũng true.
	Idle bool
	Tail string // phần cuối đầu ra (stdout+stderr)
	Err  error  // lỗi khởi chạy (không phải mã thoát khác 0)
}

// OK cho biết lệnh chạy xong với mã thoát 0.
func (r CmdResult) OK() bool { return r.Err == nil && !r.TimedOut && r.ExitCode == 0 }

const tailBytes = 4096

// shellCommand trả về chương trình và đối số để chạy một dòng lệnh shell.
// Trên Windows ưu tiên sh (Git for Windows) để lệnh viết kiểu POSIX chạy giống
// nhau trên mọi máy; không có thì dùng cmd.
func shellCommand(command string) (string, []string) {
	if runtime.GOOS == "windows" {
		if sh, err := exec.LookPath("sh"); err == nil {
			return sh, []string{"-c", command}
		}
		return "cmd", []string{"/C", command}
	}
	return "/bin/sh", []string{"-c", command}
}

// runCommand như shellCommand cho lệnh kiểm chứng/kiểm hẹp: trên Windows, lệnh đơn giản (directArgv) gọi thẳng tệp .exe tìm theo PATH của env, không
// qua sh. sh của Git for Windows (runtime MSYS2) có thể không khởi động được trong sandbox (Codex: "CreateFileMapping … Win32 error 5"), trong khi
// `go test ./...` chẳng cần shell. Lệnh có ký tự đặc biệt của shell, lệnh dựng sẵn của shell, hay chương trình không phải .exe (.cmd/.bat, kịch bản)
// vẫn chạy qua shell như cũ. Linux/macOS không đổi.
func runCommand(command string, env []string) (string, []string) {
	if runtime.GOOS == "windows" {
		if argv, ok := directArgv(command); ok {
			if exe := lookExeIn(argv[0], env); exe != "" {
				return exe, argv[1:]
			}
		}
	}
	return shellCommand(command)
}

// shellBuiltins là lệnh dựng sẵn/từ khoá của sh: chạy thẳng tệp cùng tên (nếu có) sẽ khác nghĩa.
var shellBuiltins = map[string]bool{
	"cd": true, "exit": true, "export": true, "set": true, "unset": true, "exec": true, "eval": true, "source": true, ".": true,
	"alias": true, "type": true, "command": true, "read": true, "shift": true, "trap": true, "wait": true, "ulimit": true, "umask": true,
	"return": true, "local": true, "if": true, "for": true, "while": true, "until": true, "case": true, "function": true, "time": true,
}

// directArgv tách command thành argv khi nó chỉ là một lệnh đơn giản: các từ cách nhau bằng khoảng trắng, không có ký tự mà sh diễn giải
// (dấu nháy, biến, glob, chuyển hướng, ống, nhiều lệnh, chú thích, dấu \), từ đầu không phải gán biến hay lệnh dựng sẵn và không chứa đường dẫn.
// Khi đó sh -c chỉ tách từ rồi chạy chương trình, nên chạy thẳng argv cho cùng kết quả.
func directArgv(command string) ([]string, bool) {
	if strings.ContainsAny(command, "|&;<>()$`\\\"'*?[]{}~#%!^\n\r") {
		return nil, false
	}
	argv := strings.Fields(command)
	if len(argv) == 0 {
		return nil, false
	}
	first := argv[0]
	if strings.ContainsAny(first, "=/:") || shellBuiltins[first] {
		return nil, false
	}
	return argv, true
}

// lookExeIn tìm name.exe (hoặc name nếu đã có đuôi .exe) trong các thư mục PATH của env (env nil: môi trường tiến trình), như sh tìm lệnh theo
// PATH của tiến trình con. Không thấy thì trả rỗng.
func lookExeIn(name string, env []string) string {
	path, found := "", false
	if env == nil {
		path, found = os.LookupEnv("PATH")
	} else {
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "PATH") {
				path, found = v, true
			}
		}
	}
	if !found {
		return ""
	}
	file := name
	if !strings.EqualFold(filepath.Ext(name), ".exe") {
		file += ".exe"
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, file)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// shellStartMarkers là dấu hiệu runtime MSYS2/Cygwin (sh của Git for Windows) chết trước khi chạy lệnh, thường trong sandbox chặn bộ nhớ chia sẻ.
var shellStartMarkers = []string{"CreateFileMapping", "*** fatal error", "Win32 error 5"}

// ShellStartFailed cho biết lần chạy r hỏng vì không khởi động được shell (sh của Git for Windows chết với "CreateFileMapping … Win32 error 5"
// hay "*** fatal error" của MSYS2, hoặc Windows từ chối tạo tiến trình) chứ không phải vì lệnh đỏ. Khi đó kết quả không nói gì về mã.
func ShellStartFailed(r CmdResult) bool {
	if r.OK() || r.TimedOut {
		return false
	}
	text := r.Tail
	if r.Err != nil {
		text += "\n" + r.Err.Error()
	}
	for _, m := range shellStartMarkers {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

// RunShell chạy command trong dir với giới hạn thời gian. Toàn bộ đầu ra được ghi
// vào logPath (nếu khác rỗng). Hết giờ thì giết cả cây tiến trình.
func RunShell(ctx context.Context, dir, command string, timeout time.Duration, logPath string, env []string) CmdResult {
	prog, args := runCommand(command, env)
	return runProcess(ctx, dir, prog, args, timeout, logPath, env, nil, nil)
}

// RunShellWatch như RunShell; watch nhận thêm một bản sao đầu ra (stdout+stderr) trong lúc lệnh chạy (đọc tín hiệu sớm như gói test đầu tiên đỏ).
func RunShellWatch(ctx context.Context, dir, command string, timeout time.Duration, logPath string, env []string, watch io.Writer) CmdResult {
	prog, args := runCommand(command, env)
	return runProcessIdle(ctx, dir, prog, args, timeout, 0, logPath, env, nil, nil, watch)
}

// runProcess chạy prog. Nếu stdout khác nil, stdout của tiến trình được giữ riêng
// vào đó (vẫn được ghi vào log).
func runProcess(ctx context.Context, dir, prog string, args []string, timeout time.Duration, logPath string, env []string, stdin io.Reader, stdout *bytes.Buffer) CmdResult {
	return runProcessIdle(ctx, dir, prog, args, timeout, 0, logPath, env, stdin, stdout)
}

// idleWriter ghi lại thời điểm có đầu ra gần nhất (UnixNano).
type idleWriter struct{ last atomic.Int64 }

func (w *idleWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.last.Store(time.Now().UnixNano())
	}
	return len(p), nil
}

// runProcessIdle như runProcess; idle > 0 thì dừng tiến trình khi nó không ghi gì ra stdout/stderr trong khoảng idle (harness treo: lịch sử repo có
// lượt review bình thường ≤ 11 phút mà hai lượt treo tới trần 176 phút). Kết quả khi đó có TimedOut và Idle.
func runProcessIdle(ctx context.Context, dir, prog string, args []string, timeout, idle time.Duration, logPath string, env []string, stdin io.Reader, stdout *bytes.Buffer, extra ...io.Writer) CmdResult {
	start := time.Now()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var iw *idleWriter
	var idleHit atomic.Bool
	if idle > 0 {
		iw = &idleWriter{}
		iw.last.Store(start.UnixNano())
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		done := make(chan struct{})
		defer close(done)
		go func() {
			tk := time.NewTicker(max(min(idle/4, time.Minute), 10*time.Millisecond))
			defer tk.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-tk.C:
					if time.Since(time.Unix(0, iw.last.Load())) > idle {
						idleHit.Store(true)
						cancel()
						return
					}
				}
			}
		}()
	}
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdin = stdin
	prepareProcess(cmd)
	cmd.WaitDelay = 5 * time.Second

	tail := &tailBuffer{max: tailBytes}
	writers := []io.Writer{tail}
	if iw != nil {
		writers = append(writers, iw)
	}
	for _, w := range extra {
		if w != nil {
			writers = append(writers, w)
		}
	}
	if logPath != "" {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err == nil {
			if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
				defer f.Close()
				fmt.Fprintf(f, "$ %s %s\n", filepath.Base(prog), strings.Join(quoteArgs(args), " "))
				writers = append(writers, f)
			}
		}
	}
	combined := io.MultiWriter(writers...)
	if stdout != nil {
		cmd.Stdout = io.MultiWriter(stdout, combined)
	} else {
		cmd.Stdout = combined
	}
	cmd.Stderr = combined

	err := cmd.Run()
	res := CmdResult{Duration: time.Since(start), Tail: tail.String()}
	if idleHit.Load() {
		res.TimedOut, res.Idle, res.ExitCode = true, true, -1
		return res
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = -1
		return res
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.ExitCode = ee.ExitCode()
		if ctx.Err() != nil {
			res.Err = ctx.Err()
		}
	default:
		res.ExitCode = -1
		res.Err = err
		if ctx.Err() != nil {
			// Huỷ giữa chừng có thể báo lỗi không phải ExitError (Windows: "TerminateProcess: Access is denied").
			res.Err = ctx.Err()
		}
	}
	return res
}

func quoteArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if len(a) > 200 {
			a = a[:200] + "…"
		}
		if strings.ContainsAny(a, " \t\n\"'") {
			a = fmt.Sprintf("%q", a)
		}
		out[i] = a
	}
	return out
}

type tailBuffer struct {
	mu  sync.Mutex // stdout and stderr can be copied by separate goroutines
	max int
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf
	if len(b) > t.max {
		b = b[len(b)-t.max:]
	}
	return string(b)
}

// cleanEnv trả về môi trường của tiến trình hiện tại, bỏ các biến khiến tiến
// trình con nhận nhầm repository hoặc nhận là đang chạy lồng trong phiên khác.
func cleanEnv(extra ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT",
			"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "BINT_EVAL_CONTEXT",
			// Định danh lượt chạy/tác vụ của phiên chủ: lượt eval không thuộc tác vụ đó.
			"BINT_RUN_ID", "BINT_TASK_ID", "BINT_APPROVED_PATHS", "BINT_DENY_READ", "CLAUDE_CODE_SESSION_ID":
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

// verifyStripped là biến định danh theo lượt/tác vụ và biến trỏ repository mà lệnh kiểm chứng không được thấy: tiến
// trình con (go test dựng repo tạm, gọi lại bint...) sẽ nhận nhầm là đang chạy trong lượt/tác vụ của phiên chủ, hoặc
// đọc nhầm kho git của worktree. Biến đánh dấu agent (BINT_AGENT, CLAUDECODE, AI_AGENT, CODEX_SANDBOX, GEMINI_CLI)
// được GIỮ để thao tác chỉ dành cho người vẫn bị từ chối trong kiểm thử.
var verifyStripped = map[string]bool{
	"BINT_RUN_ID": true, "BINT_TASK_ID": true, "BINT_APPROVED_PATHS": true, "BINT_DENY_READ": true, "BINT_RUNNER_PID": true,
	"CLAUDE_CODE_SESSION_ID": true, "CLAUDE_CODE_SSE_PORT": true,
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
}

// VerifyEnv trả môi trường của tiến trình hiện tại cho lệnh kiểm chứng (Env.VerifyWith): bỏ biến định danh theo lượt,
// giữ biến đánh dấu agent.
func VerifyEnv(extra ...string) []string { return VerifyEnvFrom(os.Environ(), extra...) }

// VerifyEnvFrom như VerifyEnv nhưng lọc từ môi trường environ cho trước (kiểm thử tầng workflow không phải đặt biến
// GIT_* thật vào tiến trình kiểm thử, vì chúng làm hỏng chính git của harness).
func VerifyEnvFrom(environ []string, extra ...string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if verifyStripped[strings.ToUpper(k)] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}
