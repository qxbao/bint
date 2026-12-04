package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSubcommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"status"}, "status"},
		{[]string{"-C", "dir", "--literal-pathspecs", "add", "--", "x"}, "add"},
		{[]string{"-c", "core.longpaths=true", "worktree", "remove"}, "worktree"},
		{[]string{"--no-optional-locks", "-c", "a=b", "-C", "d", "commit", "-m", "x"}, "commit"},
		{[]string{"--version"}, ""},
	} {
		if got := subcommand(tc.args); got != tc.want {
			t.Errorf("subcommand(%q) = %q, muốn %q", tc.args, got, tc.want)
		}
	}
}

// Lệnh git có thể giữ khoá không dùng hạn ngắn của lệnh đọc: bị giết giữa chừng trên Windows, git bỏ lại index.lock
// hay khoá ref. Hạn của người gọi (nếu có) vẫn được giữ.
func TestDefaultTimeoutByKind(t *testing.T) {
	repo := newRepo(t)
	old := ReadTimeout
	ReadTimeout = time.Nanosecond
	t.Cleanup(func() { ReadTimeout = old })
	if _, err := Run(context.Background(), repo, "rev-parse", "HEAD"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lệnh đọc phải dùng ReadTimeout: err = %v", err)
	}
	if _, err := Run(context.Background(), repo, "diff", "HEAD"); err != nil {
		t.Fatalf("git diff (ghi lại index khi so với cây làm việc) không được dùng ReadTimeout: %v", err)
	}
	if _, err := Run(context.Background(), repo, "update-ref", "refs/heads/x", "HEAD"); err != nil {
		t.Fatalf("lệnh ghi không được dùng ReadTimeout: %v", err)
	}
	if _, err := Run(context.Background(), repo, "-c", "core.longpaths=true", "worktree", "add", "-q", "--detach",
		filepath.Join(t.TempDir(), "wt"), "HEAD"); err != nil {
		t.Fatalf("worktree add không được dùng ReadTimeout: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	if _, err := Run(ctx, repo, "update-ref", "refs/heads/y", "HEAD"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hạn của người gọi bị bỏ qua: err = %v", err)
	}
}

// git status của Bint không khoá và ghi lại index: bị giết khi hết hạn thì không bỏ lại index.lock, và
// không tranh khoá với git khác trên cây làm việc của người dùng.
func TestReadCommandsDoNotRewriteIndex(t *testing.T) {
	repo := newRepo(t)
	index := filepath.Join(repo, ".git", "index")
	snapshot := func() []byte {
		t.Helper()
		// Đổi mtime (nội dung giữ nguyên): git status thường làm mới thông tin stat rồi ghi lại index.
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(repo, "a.txt"), old, old); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := snapshot()
	for _, args := range [][]string{{"status", "--porcelain"}, {"status", "--porcelain=v1", "-z", "--", "a.txt"}} {
		if _, err := Run(context.Background(), repo, args...); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.ReadFile(index); !bytes.Equal(before, after) {
			t.Errorf("git %v qua gitrepo đã ghi lại index (khoá index.lock)", args)
		}
	}
	// Tiền đề: git status thường (có optional lock) ghi lại index trong cùng tình huống.
	cmd := Command("-C", repo, "status", "--porcelain")
	cmd.Args = append(cmd.Args[:1], cmd.Args[2:]...) // bỏ --no-optional-locks
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if after, _ := os.ReadFile(index); bytes.Equal(before, after) {
		t.Fatal("tiền đề hỏng: git status thường không ghi lại index, test không kiểm được gì")
	}
}

// Trên Unix, git bị huỷ giữa chừng (ctx) nhận SIGTERM và tự dọn index.lock trước khi thoát.
func TestCancelledWriteRemovesIndexLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows không có tín hiệu mềm cho tiến trình con: lệnh ghi dựa vào WriteTimeout dài")
	}
	repo := newRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(repo, ".git", "index.lock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// commit -a giữ index.lock trong lúc chờ trình soạn thảo (ở đây ngủ 30 s).
	cmd := CommandContext(ctx, "-C", repo, "-c", "core.editor=sleep 30; true", "commit", "-a")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(lock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			cmd.Wait()
			t.Fatal("tiền đề hỏng: git commit chưa tạo index.lock")
		}
	}
	cancel()
	cmd.Wait()
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("git bị huỷ bỏ lại %s (err=%v)", lock, err)
	}
}
