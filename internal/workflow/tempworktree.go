package workflow

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"bint/internal/gitrepo"
)

// worktreeAddDetached là lệnh git worktree add của worktree tạm; kiểm thử thay để giả lập lần add bị giết giữa chừng.
var worktreeAddDetached = gitrepo.WorktreeAddDetached

// addTempWorktree dựng worktree tạm tách rời ở commit, trong thư mục mới prefix* dưới verifyTempBase, cho kiểm nền,
// thăm dò B′ và phân loại đỏ ở mốc. Trả hàm dọn (gỡ đăng ký git rồi xoá thư mục; chạy được cả khi ctx đã bị huỷ).
// Add lỗi (kể cả hết hạn hay bị huỷ giữa chừng) thì gỡ luôn đăng ký mà lần add dở để lại trước khi trả lỗi.
func addTempWorktree(ctx context.Context, root, tasksDir, prefix, commit string) (string, func(), error) {
	base := verifyTempBase(tasksDir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", nil, err
	}
	pruneDeadTempWorktrees(ctx, root, base)
	wt, err := os.MkdirTemp(base, prefix)
	if err != nil {
		return "", nil, err
	}
	if err := worktreeAddDetached(ctx, root, wt, commit); err != nil {
		discardTempWorktree(root, wt)
		return "", nil, err
	}
	return wt, func() { discardTempWorktree(root, wt) }, nil
}

// discardTempWorktree gỡ worktree tạm wt khỏi repo root rồi xoá thư mục. Git từ chối khi thư mục còn mà thiếu tệp .git
// (add dừng sớm) hay chưa từng đăng ký: xoá thư mục rồi gỡ lại (thư mục mất thì git chỉ gỡ mục quản trị).
func discardTempWorktree(root, wt string) {
	ctx := context.Background()
	if gitrepo.WorktreeForget(ctx, root, wt) != nil {
		removeAllForce(wt)
		gitrepo.WorktreeForget(ctx, root, wt)
	}
	removeAllForce(wt)
}

// pruneDeadTempWorktrees gỡ đăng ký worktree tạm của Bint (đường dẫn dưới base) mà thư mục đã mất: dấu vết của lần
// add bị giết giữa chừng (khoá "initializing" chặn `git worktree prune`) hay của tiến trình chết trước khi dọn. Worktree
// tạm đang dùng luôn còn thư mục (MkdirTemp tạo trước add, xoá sau khi gỡ) nên không đụng tới run đang sống.
func pruneDeadTempWorktrees(ctx context.Context, root, base string) {
	list, err := gitrepo.WorktreeList(ctx, root)
	if err != nil {
		return
	}
	for _, w := range list {
		if !isUnder(base, w.Path) {
			continue
		}
		if _, err := os.Lstat(w.Path); errors.Is(err, fs.ErrNotExist) {
			gitrepo.WorktreeForget(ctx, root, w.Path)
		}
	}
}

// AddTempWorktree là addTempWorktree cho gói ngoài (làm mới bản ghi dynamic ở worktree tạm, dynrec.Options.Worktree): dựng worktree tạm tách rời
// ở commit của repo root, tasksDir là thư mục tác vụ (<state>/runtime/tasks) để chọn thư mục cha. Trả thư mục và hàm gỡ.
func AddTempWorktree(ctx context.Context, root, tasksDir, prefix, commit string) (string, func(), error) {
	return addTempWorktree(ctx, root, tasksDir, prefix, commit)
}

// SweepTempWorktrees gỡ mọi worktree tạm của repo root có tiền tố prefix (đăng ký lẫn thư mục) dưới thư mục tạm của Bint: dấu vết của tiến
// trình đã chết (bị giết giữa lượt) mà không chạy được hàm gỡ. Chỉ xét mục git của root còn đăng ký: thư mục tạm trên Windows dùng chung giữa
// các repo nên không quét thư mục theo tên. Chỉ gọi với tiền tố do đúng một người dùng độc quyền và người gọi đang giữ khoá loại trừ
// của nó (dynrec.Record giữ dynamic-refresh.lock với tiền tố "dr"), vì khi đó mọi mục tiền tố đó đều mồ côi.
func SweepTempWorktrees(ctx context.Context, root, tasksDir, prefix string) {
	base := verifyTempBase(tasksDir)
	if list, err := gitrepo.WorktreeList(ctx, root); err == nil {
		for _, w := range list {
			if isUnder(base, w.Path) && strings.HasPrefix(filepath.Base(w.Path), prefix) {
				discardTempWorktree(root, w.Path)
			}
		}
	}
}
