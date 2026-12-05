package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"bint/internal/gitrepo"
	"bint/internal/task"
)

// ErrIsolationSwitch: không đổi được chế độ cô lập của phiếu (đã bắt đầu sửa mã, đang có lượt chạy, worktree còn thay đổi...).
var ErrIsolationSwitch = errors.New("không đổi được chế độ cô lập")

// IsolationSwitch là kết quả SwitchIsolation.
type IsolationSwitch struct {
	Task *task.Task
	// From, To là chế độ trước và sau; From == To khi phiếu đã ở chế độ đó (không đổi gì).
	From, To string
	// Notes: ghi chú cho người (worktree đã gỡ, cây đang có tác vụ shared khác, mục tri thức candidate bị bỏ theo worktree).
	Notes []string
}

// isolationSwitchBlock kiểm phần trạng thái phiếu (thuần, gọi cả trước lẫn trong callback Update giữ khoá phiếu): phiếu chưa sửa
// mã và không có lượt chạy nào đang giữ nó. Cho created/planned và phiếu đang dừng (blocked/failed/interrupted: ca thực tế là
// blocked vì setup_command chưa duyệt) miễn là chưa từng in_progress. Đã in_progress dù quay về planned (EverInProgress) hay có
// Touched/PendingPaths/BaseTree coi là đã sửa mã.
func isolationSwitchBlock(t *task.Task, mode string) error {
	st := &t.State
	why := func(format string, a ...any) error {
		return fmt.Errorf("%w sang %s: tác vụ %s %s", ErrIsolationSwitch, mode, st.ID, fmt.Sprintf(format, a...))
	}
	switch {
	case task.Terminal(st.Status):
		return why("đã %s", st.Status)
	case st.Status != task.StatusCreated && st.Status != task.StatusPlanned && !task.Paused(st.Status):
		return why("đang %s: chỉ đổi được khi created, planned hoặc đang dừng (blocked/failed/interrupted) mà chưa bắt đầu sửa mã", st.Status)
	case st.Classification == nil:
		return why("là phiếu cũ không ghi phân loại (chế độ cô lập mặc định shared)")
	case st.Landed != nil:
		return why("đã đưa về cây gốc")
	case st.Runner != nil && task.RunnerAlive(st.Runner):
		return why("đang được tiến trình bint run (pid %d) điều phối: chờ nó dừng hoặc `bint run abort`", st.Runner.PID)
	case st.PendingActive(leaseNow()):
		return why("đang có bước chạy bằng subagent dở (bint run complete)")
	case st.EverInProgress() || len(st.Touched) > 0 || len(st.PendingPaths) > 0 || st.BaseTree != "":
		return why("đã bắt đầu sửa mã (b-feat đã chạy hoặc có tệp đã đổi)")
	}
	return nil
}

// CheckIsolationSwitch kiểm xem SwitchIsolation(ref, mode) có được không mà không đổi gì (để lệnh ghép nhiều thay đổi kiểm
// trước khi ghi).
func (e *Env) CheckIsolationSwitch(ctx context.Context, ref, mode string) error {
	_, err := e.planIsolationSwitch(ctx, ref, mode)
	return err
}

// planIsolationSwitch kiểm điều kiện (không ghi gì) và trả phiếu hiện tại. Kiểm RunID trước hết để lệnh ghép nhiều thay đổi
// (task set --shared --goal ...) từ chối trước khi sửa phiếu.
func (e *Env) planIsolationSwitch(ctx context.Context, ref, mode string) (*task.Task, error) {
	if e.RunID != "" {
		return nil, fmt.Errorf("%w: không đổi chế độ cô lập trong một bước workflow (BINT_RUN_ID=%s)", ErrIsolationSwitch, e.RunID)
	}
	if mode != task.IsolationShared && mode != task.IsolationWorktree {
		return nil, fmt.Errorf("chế độ cô lập %q không hợp lệ (shared | worktree)", mode)
	}
	t, err := e.Tasks.Load(ref)
	if err != nil {
		return nil, err
	}
	t = e.Reconcile(t)
	if t.State.Isolation() == mode && t.State.Classification != nil && !task.Terminal(t.State.Status) {
		return t, nil
	}
	if err := isolationSwitchBlock(t, mode); err != nil {
		return nil, err
	}
	if mode == task.IsolationShared && t.State.Origin != "" {
		if _, err := e.checkWorktreeUnchanged(ctx, t); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// checkWorktreeUnchanged: worktree của phiếu chưa có gì để mất. Miễn mục tri thức candidate mới và sổ phiếu như planGateFor (b-req
// ghi chúng vào worktree) nên phiếu planned sau b-req không bị chặn oan; trả các đường dẫn miễn trừ đó để báo là sẽ bị bỏ theo
// worktree. Thay đổi khác, hoặc không đọc được worktree, thì lỗi. Worktree đã mất thì coi là sạch.
func (e *Env) checkWorktreeUnchanged(ctx context.Context, t *task.Task) (exempt []string, err error) {
	st := &t.State
	fail := func(format string, a ...any) error {
		return fmt.Errorf("%w sang shared: %s", ErrIsolationSwitch, fmt.Sprintf(format, a...))
	}
	root, err := e.RootFor(t)
	if errors.Is(err, ErrWorktreeGone) {
		return nil, nil
	}
	if err != nil {
		return nil, fail("không đọc được worktree %s: %v", st.Worktree, err)
	}
	snap, err := WorktreeSnapshot(ctx, root)
	if err != nil {
		return nil, fail("không đọc được worktree %s: %v", st.Worktree, err)
	}
	stray, err := nonCandidateChanges(ctx, root, st.Base, snap)
	if err != nil {
		return nil, fail("không đọc được worktree %s: %v", st.Worktree, err)
	}
	if len(stray) > 0 {
		return nil, fail("worktree %s còn thay đổi chưa đưa về (%s); đưa về bằng `bint task land` hoặc huỷ phiếu", st.Worktree, strings.Join(stray, ", "))
	}
	all, err := DiffPaths(ctx, root, st.Base, snap)
	if err != nil {
		return nil, fail("không đọc được worktree %s: %v", st.Worktree, err)
	}
	return all, nil
}

// SwitchIsolation đổi chế độ cô lập (shared <-> worktree) của phiếu chưa sửa mã (xem isolationSwitchBlock): chưa có tệp Touched,
// không có tiến trình điều phối sống. Lý do ghi "user" (người gõ) hoặc "agent" (agent gõ: cổng sharedWriteConflicts vẫn áp cho
// phiếu shared do agent đổi sang, không bị coi là lựa chọn có chủ đích của người).
//
//   - shared → worktree: chỉ đổi chế độ; worktree được dựng ở lượt chạy kế (ensureWorktree).
//   - worktree → shared: nếu worktree đã dựng (lượt b-req đã chạy) thì chỉ đổi khi worktree chưa có thay đổi nào ngoài mục tri
//     thức candidate/sổ phiếu. Việc kiểm lại, gỡ worktree (cleanupWorktree) và ghi chế độ mới đều nằm trong một lần Update giữ
//     khoá phiếu: lượt `bint run` vừa nhận quyền (cũng cần khoá phiếu) không bị xoá mất ref, sửa tay chen vào giữa lần kiểm và lần
//     gỡ bị phát hiện, và gỡ lỗi thì không đổi chế độ (thử lại lệnh được, cleanup idempotent). Worktree còn thay đổi thì từ chối
//     (giới hạn: không tự đưa về hay sao lưu; dùng land hoặc cancel --discard).
func (e *Env) SwitchIsolation(ctx context.Context, ref, mode string) (*IsolationSwitch, error) {
	t0, err := e.planIsolationSwitch(ctx, ref, mode)
	if err != nil {
		return nil, err
	}
	res := &IsolationSwitch{From: t0.State.Isolation(), To: mode}
	if res.From == mode {
		res.Task = t0
		res.Notes = []string{"phiếu đã ở chế độ " + mode + ": không đổi"}
		return res, nil
	}
	reason := task.IsolationReasonUser
	if !e.Human {
		reason = task.IsolationReasonAgent
	}
	var cleanupNotes []string
	t, err := e.Tasks.Update(t0.State.ID, e.now(), func(t *task.Task) error {
		if err := isolationSwitchBlock(t, mode); err != nil { // kiểm lại dưới khoá phiếu
			return err
		}
		c := t.State.Classification
		if mode == task.IsolationShared && t.State.Origin != "" {
			origin, wt := t.State.Origin, t.State.Worktree
			exempt, err := e.checkWorktreeUnchanged(ctx, t)
			if err != nil {
				return err
			}
			if notes := e.cleanupWorktree(context.WithoutCancel(ctx), t.State.ID, origin, wt); len(notes) > 0 {
				return fmt.Errorf("%w sang shared: gỡ worktree lỗi, chưa đổi chế độ (chạy lại lệnh sau khi xử lý): %s", ErrIsolationSwitch, strings.Join(notes, "; "))
			}
			t.State.Worktree, t.State.Branch, t.State.Base, t.State.Origin = origin, gitrepo.Branch(ctx, origin), gitrepo.HeadCommit(ctx, origin), ""
			t.State.SetupApproval = nil // lệnh setup của worktree đã gỡ; chuyển lại worktree sẽ xin duyệt lại nếu cần
			cleanupNotes = append(cleanupNotes, "đã gỡ worktree "+wt+" và nhánh "+BranchFor(t.State.ID)+" (chưa có thay đổi nào)")
			if len(exempt) > 0 {
				cleanupNotes = append(cleanupNotes, "bỏ theo worktree các mục chưa đưa về cây gốc (tri thức candidate/sổ phiếu): "+strings.Join(exempt, ", "))
			}
		}
		c.Isolation, c.IsolationReason, c.IsolationTasks = mode, reason, nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Task, res.Notes = t, cleanupNotes
	if mode == task.IsolationShared {
		if ids := e.sharedTasksOn(t.State.Worktree, t.State.ID); len(ids) > 0 {
			res.Notes = append(res.Notes, "cây đang có tác vụ shared khác chưa kết thúc ("+strings.Join(ids, ", ")+"): chạy song song trên cùng cây dễ ghi chồng nhau")
		}
	}
	return res, nil
}
