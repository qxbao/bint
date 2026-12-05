package workflow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bint/internal/gitrepo"
	"bint/internal/task"
)

// Sao lưu trước khi huỷ --discard.
//
// `bint task cancel <id> --discard` gỡ worktree riêng của tác vụ cùng nhánh bint/<id>: mọi thay đổi chưa đưa về cây gốc (kể cả chưa
// commit và tệp mới chưa theo dõi) mất không lấy lại được. Trước khi gỡ, ảnh chụp toàn bộ cây worktree (WorktreeSnapshot) được gói
// thành một commit (cha là đầu nhánh của tác vụ) và ghim ở refs/bint/discarded/<id>-<thời điểm>. Ref nằm ngoài refs/heads và
// refs/bint/tasks nên không lẫn vào danh sách nhánh và không bị deleteTaskRefs dọn; liệt kê bằng
// `git for-each-ref refs/bint/discarded`, xoá bằng `git update-ref -d <ref>`. Tác vụ shared (không worktree riêng) không gỡ gì khi huỷ.

// DiscardRefPrefix là tiền tố ref sao lưu của huỷ --discard.
const DiscardRefPrefix = "refs/bint/discarded/"

// discardRef là ref sao lưu của tác vụ id tại thời điểm at (UTC, không có ký tự cấm trong tên ref).
func discardRef(id string, at time.Time) string {
	return DiscardRefPrefix + id + "-" + at.UTC().Format("20060102T150405Z")
}

// DiscardBackup là kết quả sao lưu: Ref rỗng khi không có thay đổi nào để sao lưu.
type DiscardBackup struct {
	Ref    string
	Commit string
	Files  []string
}

// Guide là các dòng hướng dẫn khôi phục/liệt kê/dọn bản sao lưu để in cho người dùng.
func (b DiscardBackup) Guide(id string) []string {
	if b.Ref == "" {
		return nil
	}
	return []string{
		fmt.Sprintf("Đã sao lưu thay đổi của tác vụ %s (%d tệp) vào %s (commit %s).", id, len(b.Files), b.Ref, shortSHA(b.Commit)),
		fmt.Sprintf("  Khôi phục thành nhánh: git checkout -b <tên-nhánh> %s", b.Ref),
		"  Liệt kê bản sao lưu:   git for-each-ref refs/bint/discarded",
		fmt.Sprintf("  Xoá khi không cần:     git update-ref -d %s", b.Ref),
	}
}

// needsDiscardBackup: tác vụ còn mã trong worktree riêng mà huỷ sẽ gỡ: có worktree riêng, chưa kết thúc, và (chưa đưa về hoặc còn tệp
// không trộn được mà bản của tác vụ chỉ còn ở worktree).
func needsDiscardBackup(t *task.Task) bool {
	s := &t.State
	if s.Origin == "" || task.Terminal(s.Status) {
		return false
	}
	return s.Landed == nil || len(s.Landed.Unmerged) > 0
}

// backupBeforeDiscard ghim cây worktree của tác vụ t vào refs/bint/discarded/. Không có worktree (đã mất) hoặc không có thay đổi nào
// so với điểm xuất phát thì trả DiscardBackup rỗng, không lỗi. Chụp hay ghim lỗi trả lỗi: người gọi phải dừng huỷ.
func (e *Env) backupBeforeDiscard(ctx context.Context, t *task.Task) (DiscardBackup, error) {
	if !needsDiscardBackup(t) {
		return DiscardBackup{}, nil
	}
	wt, err := e.RootFor(t)
	if err != nil {
		return DiscardBackup{}, nil // không còn worktree: không còn gì để mất
	}
	// RootFor lùi về cây gốc khi worktree đã gỡ sau khi đưa về (Landed.Unmerged còn): đó là cây của người dùng, không phải thứ sẽ bị vứt.
	if samePath(wt, t.State.Origin) || samePath(wt, e.Root) {
		return DiscardBackup{}, nil
	}
	snap, err := WorktreeSnapshot(ctx, wt)
	if err != nil {
		return DiscardBackup{}, fmt.Errorf("chụp cây worktree %s: %w", wt, err)
	}
	// Điểm xuất phát: cây lúc b-feat đầu (BaseTree, gồm cả thay đổi chưa commit của người dùng lúc dựng worktree), không có thì cây của
	// commit gốc. Không xác định được thì sao lưu (thà thừa còn hơn mất).
	start := t.State.BaseTree
	if start == "" && t.State.Base != "" {
		if out, rerr := gitrepo.Run(ctx, wt, "rev-parse", "--verify", "-q", t.State.Base+"^{tree}"); rerr == nil {
			start = strings.TrimSpace(out)
		}
	}
	var files []string
	if start != "" {
		if files, err = DiffPaths(ctx, wt, start, snap); err == nil && len(files) == 0 {
			return DiscardBackup{}, nil
		}
	}
	if len(files) == 0 { // không so được với điểm xuất phát: liệt kê theo HEAD để người đọc biết có gì
		files, _ = DiffPaths(ctx, wt, "HEAD", snap)
	}
	ref := discardRef(t.State.ID, e.now())
	msg := "bint: sao lưu thay đổi của tác vụ " + t.State.ID + " trước khi huỷ bỏ thay đổi"
	commit, err := commitTree(ctx, wt, snap, msg)
	if err != nil {
		return DiscardBackup{}, err
	}
	if _, err := gitrepo.Run(ctx, wt, "update-ref", ref, commit); err != nil {
		return DiscardBackup{}, fmt.Errorf("ghim %s: %w", ref, err)
	}
	return DiscardBackup{Ref: ref, Commit: commit, Files: files}, nil
}
