package gitrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// pathCache nhớ kết quả exec.LookPath theo (tên, PATH, PATHEXT). Mỗi
// exec.Command("git") gọi exec.LookPath, trên Windows sinh (số thư mục PATH x số
// đuôi PATHEXT) lần stat; go test ghi từng lần vào testlog rồi băm lại ở lần
// chạy sau, nên dò một lần là đủ (xem docs/workflows.md).
var pathCache struct {
	mu      sync.Mutex
	entries map[string]pathEntry
	lookups int
}

type pathEntry struct {
	path, pathext string
	exe           string
	err           error
}

// LookPathCached như exec.LookPath nhưng nhớ kết quả theo (PATH, PATHEXT) và dò
// lại khi một trong hai đổi.
func LookPathCached(name string) (string, error) {
	p, pe := os.Getenv("PATH"), os.Getenv("PATHEXT")
	c := &pathCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[name]; ok && e.path == p && e.pathext == pe {
		return e.exe, e.err
	}
	exe, err := exec.LookPath(name)
	c.lookups++
	// Chỉ nhớ khi dò được và đường dẫn tuyệt đối (đường dẫn tương đối phụ thuộc cwd).
	if err == nil && filepath.IsAbs(exe) {
		if c.entries == nil {
			c.entries = map[string]pathEntry{}
		}
		c.entries[name] = pathEntry{path: p, pathext: pe, exe: exe}
	}
	return exe, err
}

// lookGit trả về đường dẫn git, dò lại khi PATH hoặc PATHEXT đổi.
func lookGit() (string, error) { return LookPathCached("git") }

// Command tương đương exec.Command("git", args...) nhưng dùng đường dẫn đã dò.
func Command(args ...string) *exec.Cmd {
	return CommandContext(context.Background(), args...)
}

// cancelGrace là thời gian git được để tự dọn khoá sau tín hiệu huỷ mềm (Unix) trước khi bị giết hẳn.
const cancelGrace = 5 * time.Second

// CommandContext tương đương exec.CommandContext(ctx, "git", args...), với hai khác biệt để git bị huỷ không bỏ lại
// index.lock trên cây làm việc của người dùng:
//   - luôn chạy với --no-optional-locks: git status không khoá index để ghi lại thông tin stat, nên giết
//     nó khi hết hạn không để lại khoá và nó không tranh khoá với git khác (agent, IDE, phiếu chạy song song);
//   - ctx bị huỷ thì trên Unix gửi SIGTERM trước (git dọn tệp khoá trong bộ xử lý tín hiệu), quá cancelGrace mới giết.
//     Windows không có tín hiệu mềm cho tiến trình con: git bị TerminateProcess, nên lệnh ghi cần hạn dài (WriteTimeout).
func CommandContext(ctx context.Context, args ...string) *exec.Cmd {
	args = append([]string{"--no-optional-locks"}, args...)
	exe, err := lookGit()
	if err != nil {
		// Để exec báo lỗi y như trước (Cmd.Err do LookPath đặt).
		exe = "git"
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	if runtime.GOOS != "windows" {
		cmd.Cancel = func() error {
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				return cmd.Process.Kill()
			}
			return nil
		}
		cmd.WaitDelay = cancelGrace
	}
	return cmd
}

// lookupCount trả số lần dò thật (dùng cho kiểm thử).
func lookupCount() int {
	pathCache.mu.Lock()
	defer pathCache.mu.Unlock()
	return pathCache.lookups
}
