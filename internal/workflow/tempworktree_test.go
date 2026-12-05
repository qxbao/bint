package workflow

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"bint/internal/gitrepo"
	"bint/internal/testutil"
)

// tempWorktreeAdmin trả thư mục quản trị .git/worktrees/<tên> của worktree wt (git đặt tên theo basename).
func tempWorktreeAdmin(t *testing.T, root, wt string) string {
	t.Helper()
	common := testutil.Git(t, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return filepath.Join(gitrepo.Clean(common), "worktrees", filepath.Base(wt))
}

// registeredUnder trả các worktree của root đăng ký dưới dir.
func registeredUnder(t *testing.T, root, dir string) []string {
	t.Helper()
	list, err := gitrepo.WorktreeList(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, w := range list {
		if isUnder(dir, w.Path) {
			out = append(out, w.Path)
		}
	}
	return out
}

// lockInitializing giả lập lần git worktree add bị giết giữa chừng: đăng ký còn khoá "initializing".
func lockInitializing(t *testing.T, root, wt string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tempWorktreeAdmin(t, root, wt), "locked"), []byte("initializing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Lần add bị giết giữa chừng (hết hạn) để lại đăng ký khoá "initializing": addTempWorktree phải gỡ đăng ký đó, không chỉ
// xoá thư mục (git worktree prune không dọn mục bị khoá nên chúng dồn mãi).
func TestAddTempWorktreeFailureLeavesNoRegistration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dropGit bool // add dừng trước khi ghi tệp .git của worktree
	}{{"còn tệp .git", false}, {"thiếu tệp .git", true}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			var tried string
			orig := worktreeAddDetached
			t.Cleanup(func() { worktreeAddDetached = orig })
			worktreeAddDetached = func(ctx context.Context, dir, path, commit string) error {
				tried = path
				if err := orig(ctx, dir, path, commit); err != nil {
					t.Fatal(err)
				}
				lockInitializing(t, dir, path)
				if tc.dropGit {
					os.Remove(filepath.Join(path, ".git"))
				}
				return context.DeadlineExceeded
			}
			wt, cleanup, err := addTempWorktree(context.Background(), h.root, h.tasks.Dir, "bg", "HEAD")
			if err == nil || wt != "" || cleanup != nil {
				t.Fatalf("add lỗi phải trả lỗi: wt=%q err=%v", wt, err)
			}
			if got := registeredUnder(t, h.root, verifyTempBase(h.tasks.Dir)); len(got) != 0 {
				t.Errorf("còn đăng ký worktree tạm sau add lỗi: %v", got)
			}
			if _, err := os.Stat(tempWorktreeAdmin(t, h.root, tried)); !os.IsNotExist(err) {
				t.Errorf("còn mục quản trị của worktree tạm: %v", err)
			}
			if _, err := os.Stat(tried); !os.IsNotExist(err) {
				t.Errorf("còn thư mục worktree tạm %s: %v", tried, err)
			}
		})
	}
}

// Đăng ký chết (thư mục đã mất, khoá "initializing") dưới thư mục tạm của Bint được dọn ở lần dựng worktree tạm kế tiếp;
// worktree tạm còn thư mục (run đang sống, kể cả đang add) và worktree ngoài thư mục tạm của Bint thì giữ nguyên.
func TestAddTempWorktreePrunesDeadRegistrations(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	base := verifyTempBase(h.tasks.Dir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	mk := func(parent, prefix string) string {
		t.Helper()
		wt, err := os.MkdirTemp(parent, prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := gitrepo.WorktreeAddDetached(ctx, h.root, wt, "HEAD"); err != nil {
			t.Fatal(err)
		}
		lockInitializing(t, h.root, wt)
		t.Cleanup(func() { discardTempWorktree(h.root, wt) })
		return wt
	}
	dead := mk(base, "bp")
	removeAllForce(dead)
	live := mk(base, "bg")
	outside := mk(t.TempDir(), "bp")
	removeAllForce(outside)

	wt, cleanup, err := addTempWorktree(ctx, h.root, h.tasks.Dir, "rb", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	has := func(p string) bool {
		list, err := gitrepo.WorktreeList(ctx, h.root)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if pathsEqual(w.Path, p) {
				return true
			}
		}
		return false
	}
	if has(dead) {
		t.Errorf("đăng ký chết %s dưới %s chưa được dọn", dead, base)
	}
	if !has(live) {
		t.Errorf("worktree tạm còn thư mục %s (run đang sống) bị gỡ", live)
	}
	if !has(outside) {
		t.Errorf("worktree ngoài thư mục tạm của Bint %s bị gỡ", outside)
	}
	if !has(wt) {
		t.Fatalf("worktree tạm mới %s chưa đăng ký", wt)
	}
	cleanup()
	if has(wt) {
		t.Errorf("hàm dọn chưa gỡ đăng ký %s", wt)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("hàm dọn chưa xoá thư mục %s: %v", wt, err)
	}
}

func pathsEqual(a, b string) bool {
	return isUnder(a, filepath.Join(b, "x")) && isUnder(b, filepath.Join(a, "x"))
}

// SweepTempWorktrees gỡ worktree tạm còn thư mục mang tiền tố của lượt ghi bản ghi (mồ côi của tiến trình đã chết) nhưng giữ worktree tạm
// của người dùng khác (tiền tố khác) và worktree ngoài thư mục tạm của Bint.
func TestSweepTempWorktreesRemovesOnlyPrefix(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	orphan, _, err := addTempWorktree(ctx, h.root, h.tasks.Dir, "dr", "HEAD") // không gọi hàm gỡ: tiến trình chết
	if err != nil {
		t.Fatal(err)
	}
	other, cleanupOther, err := addTempWorktree(ctx, h.root, h.tasks.Dir, "bg", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupOther()
	outside, err := os.MkdirTemp(t.TempDir(), "dr")
	if err != nil {
		t.Fatal(err)
	}
	if err := gitrepo.WorktreeAddDetached(ctx, h.root, outside, "HEAD"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discardTempWorktree(h.root, outside) })

	SweepTempWorktrees(ctx, h.root, h.tasks.Dir, "dr")

	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("thư mục mồ côi %s còn đó (err=%v)", orphan, err)
	}
	var left []string
	for _, p := range registeredUnder(t, h.root, verifyTempBase(h.tasks.Dir)) {
		left = append(left, filepath.Base(p))
	}
	if len(left) != 1 || left[0] != filepath.Base(other) {
		t.Errorf("còn đăng ký %v, muốn chỉ %s", left, filepath.Base(other))
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("worktree ngoài thư mục tạm bị gỡ: %v", err)
	}
}
