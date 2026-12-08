package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bint/internal/dynrec"
	"bint/internal/gitrepo"
	"bint/internal/iso"
	"bint/internal/state"
	"bint/internal/task"
	"bint/internal/workflow"
)

// DoctorFixOptions chọn việc sửa của một kết quả doctor (TUI: thẻ Doctor, phím f). Không có cờ CLI: đây không phải lệnh.
type DoctorFixOptions struct {
	Kind   DoctorFixKind
	Path   string
	TaskID string
	// AllowDirty chỉ dùng với FixDynamicRecord: ghi bản ghi cả khi cây làm việc khác HEAD (bint test record --allow-dirty).
	AllowDirty bool
}

// DoctorFixResult liệt kê các việc đã làm.
type DoctorFixResult struct {
	Kind    DoctorFixKind
	Actions []string
}

// Validate kiểm loại sửa mà FixDoctor tự chạy; config_template và sync đi qua luồng xem trước riêng.
func (o DoctorFixOptions) Validate() error {
	switch o.Kind {
	case FixWorktree:
		if strings.TrimSpace(o.Path) == "" {
			return fmt.Errorf("sửa worktree mồ côi: thiếu đường dẫn")
		}
	case FixSpool, FixDynamicRecord:
	default:
		return fmt.Errorf("loại sửa %q không chạy qua dịch vụ này (dùng luồng xem trước tương ứng)", o.Kind)
	}
	return nil
}

// DescribeDoctorFix trả các việc FixDoctor sẽ làm, để hộp xác nhận nêu rõ đường dẫn và nhánh bị xoá.
func DescribeDoctorFix(ctx context.Context, dir string, o DoctorFixOptions) ([]string, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if o.Kind == FixSpool {
		return []string{"nạp các tệp spool vào cơ sở dữ liệu (events ingest)"}, nil
	}
	if o.Kind == FixDynamicRecord {
		return []string{"ghi lại bản ghi dynamic của bgraph cho hệ sinh thái cũ hoặc thiếu (bint test record --if-stale): chạy test từng đơn vị nên có thể lâu; cây đang sửa thì hệ Go ghi ở worktree tạm tại HEAD, hệ khác cần cây làm việc sạch"}, nil
	}
	ws, err := OpenWorkspace(ctx, dir, true)
	if err != nil {
		return nil, err
	}
	env := &workflow.Env{Root: ws.Repo.Toplevel, Tasks: task.NewStore(ws.Paths.Runtime)}
	orph, err := findFixableOrphan(ctx, env, ws.Paths, o)
	if err != nil {
		return nil, err
	}
	steps := env.CleanupCommands(*orph)
	if _, err := os.Lstat(filepath.Join(orph.Path, ".git")); err != nil {
		if _, err := os.Lstat(orph.Path); err == nil {
			steps = append(steps, "xoá thư mục "+orph.Path+" (không còn là worktree git: phần sót lại sau lần gỡ trước)")
		}
	} else {
		steps = append(steps, "xoá phần còn sót trong "+orph.Path+" nếu git không xoá hết (tệp bị bỏ qua như node_modules)")
	}
	return steps, nil
}

// FixDoctor thực hiện một việc sửa. Với worktree mồ côi, trạng thái được tính lại lúc chạy (không tin báo cáo cũ).
func FixDoctor(ctx context.Context, dir string, o DoctorFixOptions) (DoctorFixResult, error) {
	res := DoctorFixResult{Kind: o.Kind}
	if err := o.Validate(); err != nil {
		return res, err
	}
	if o.Kind == FixSpool {
		r, err := OpenRuns(ctx, dir, true)
		if err != nil {
			return res, err
		}
		defer r.Close()
		ir, err := IngestEvents(ctx, r, EventsIngestOptions{})
		if err != nil {
			return res, err
		}
		res.Actions = append(res.Actions, fmt.Sprintf("đã nạp spool (%d sự kiện mới)", ir.Events))
		return res, nil
	}
	if o.Kind == FixDynamicRecord {
		rr, err := TestRecord(ctx, dir, TestRecordOptions{IfStale: true, AllowDirty: o.AllowDirty})
		if errors.Is(err, dynrec.ErrDirty) {
			return res, fmt.Errorf("không ghi được bản ghi dynamic: %w; commit hoặc stash rồi sửa lại (hệ Go không cần: tự ghi ở worktree tạm), hoặc tích ô ghi cả khi cây đang sửa (TUI) / chạy `bint test record --allow-dirty`", err)
		}
		if err != nil {
			return res, err
		}
		res.Actions = append(res.Actions, strings.TrimSpace(strings.ReplaceAll(FormatRecordSummary(rr), "\n", "; ")))
		return res, nil
	}
	ws, err := OpenWorkspace(ctx, dir, true)
	if err != nil {
		return res, err
	}
	env := &workflow.Env{Root: ws.Repo.Toplevel, Tasks: task.NewStore(ws.Paths.Runtime)}
	orph, err := findFixableOrphan(ctx, env, ws.Paths, o)
	if err != nil {
		return res, err
	}
	acts, err := removeOrphanWorktree(ctx, env, *orph)
	res.Actions = append(res.Actions, acts...)
	return res, err
}

// removeOrphanWorktree gỡ worktree mồ côi orph (đã qua orphanFixBlocker) cùng nhánh bint/<id>; trả các việc đã làm.
func removeOrphanWorktree(ctx context.Context, env *workflow.Env, orph workflow.OrphanWorktree) ([]string, error) {
	var acts []string
	if err := gitrepo.WorktreeRemove(ctx, env.Root, orph.Path); err != nil {
		return acts, fmt.Errorf("gỡ worktree %s: %w", orph.Path, err)
	}
	// git có thể để sót thư mục: xoá dở giữa chừng (vd. "Filename too long" trong node_modules), thư mục rỗng còn
	// handle, hoặc phần sót từ lần gỡ trước. orphanFixBlocker đã chặn tác vụ chưa kết thúc, tệp chưa commit và commit
	// chưa gộp, và người đã xác nhận danh sách việc (DescribeDoctorFix nêu bước này) nên xoá nốt phần còn lại.
	if _, err := os.Lstat(orph.Path); err == nil {
		if err := iso.RemoveTree(orph.Path); err != nil {
			return acts, fmt.Errorf("worktree %s đã được git bỏ nhưng không xoá được phần thư mục còn lại: %w", orph.Path, err)
		}
	}
	acts = append(acts, "đã gỡ worktree "+orph.Path)
	if orph.TaskID != "" {
		br := workflow.BranchFor(orph.TaskID)
		if err := gitrepo.DeleteBranch(ctx, env.Root, br); err != nil {
			return acts, fmt.Errorf("xoá nhánh %s: %w", br, err)
		}
		acts = append(acts, "đã xoá nhánh "+br)
	}
	return acts, nil
}

// orphanFixBlocker trả lý do không được tự xoá worktree g (nil nếu xoá an toàn): tác vụ chưa kết thúc (kể cả Origin
// rỗng), thay đổi chưa đưa về, tệp chưa commit, hoặc nhánh bint/<id> có commit chưa thuộc HEAD của cây gốc.
func orphanFixBlocker(ctx context.Context, env *workflow.Env, g workflow.OrphanWorktree) error {
	if g.Unlanded || g.AwaitingMerge {
		return fmt.Errorf("worktree %s còn thay đổi của tác vụ chưa đưa về (đang chờ lấy ra hoặc ghép tay): không xoá", g.Path)
	}
	if g.TaskID != "" {
		if t, err := env.Tasks.Load(g.TaskID); err == nil && !task.Terminal(t.State.Status) {
			return fmt.Errorf("worktree %s thuộc tác vụ %s chưa kết thúc (%s): không xoá", g.Path, g.TaskID, t.State.Status)
		}
	}
	// Thư mục không có mục .git không phải worktree của git: không có gì để git kiểm (và worktree remove sẽ từ chối).
	if _, err := os.Lstat(filepath.Join(g.Path, ".git")); err == nil {
		out, err := gitrepo.Run(ctx, g.Path, "status", "--porcelain")
		if err != nil {
			return fmt.Errorf("không kiểm được tệp chưa commit của worktree %s: %w", g.Path, err)
		}
		if strings.TrimSpace(out) != "" {
			return fmt.Errorf("worktree %s còn tệp chưa commit: không xoá", g.Path)
		}
	}
	if g.TaskID != "" {
		br := workflow.BranchFor(g.TaskID)
		if _, err := gitrepo.Run(ctx, env.Root, "rev-parse", "--verify", "-q", "refs/heads/"+br); err == nil {
			out, err := gitrepo.Run(ctx, env.Root, "rev-list", "-n", "1", "HEAD.."+br)
			if err != nil {
				return fmt.Errorf("không kiểm được commit chưa gộp của nhánh %s: %w", br, err)
			}
			if strings.TrimSpace(out) != "" {
				return fmt.Errorf("nhánh %s có commit chưa thuộc HEAD của cây gốc: không xoá", br)
			}
		}
	}
	return nil
}

// findFixableOrphan tìm lại worktree mồ côi khớp o lúc này; từ chối khi không còn mồ côi, nằm ngoài thư mục worktrees của
// Bint, hoặc là Unlanded/AwaitingMerge (thay đổi của tác vụ chỉ còn ở đó).
func findFixableOrphan(ctx context.Context, env *workflow.Env, paths state.Paths, o DoctorFixOptions) (*workflow.OrphanWorktree, error) {
	want := state.NormalizePath(o.Path)
	dir := state.WorktreesDirFor(env.Tasks.Dir)
	rel, err := filepath.Rel(state.NormalizePath(dir), want)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("%s nằm ngoài thư mục worktree của Bint (%s): không xoá", o.Path, dir)
	}
	orphans, err := env.OrphanWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	for i := range orphans {
		g := orphans[i]
		if state.NormalizePath(g.Path) != want || g.TaskID != o.TaskID {
			continue
		}
		if err := orphanFixBlocker(ctx, env, g); err != nil {
			return nil, err
		}
		return &g, nil
	}
	return nil, fmt.Errorf("%s không còn là worktree mồ côi (tác vụ có thể đang dùng, hoặc đã được dọn): không xoá", o.Path)
}
