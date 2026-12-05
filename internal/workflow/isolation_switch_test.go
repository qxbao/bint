package workflow

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/gitrepo"
	"bint/internal/knowledge"
	"bint/internal/task"
)

// switchPlanned dựng phiếu b-req đã xong (planned); ở chế độ worktree thì b-req đã dựng worktree.
func switchPlanned(t *testing.T, r *Runner) string {
	t.Helper()
	return planOnlyPlanned(t, r)
}

func TestSwitchIsolationSharedToWorktreeThenRunUsesWorktree(t *testing.T) {
	h := newHarness(t) // cấu hình shared
	h.behave = featWrites(h, nil)
	r := h.runner()
	ctx := context.Background()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	if tk.State.Isolation() != task.IsolationShared {
		t.Fatalf("phiếu phải shared: %s", tk.State.Isolation())
	}
	sw, err := r.SwitchIsolation(ctx, id, task.IsolationWorktree)
	if err != nil || sw.From != task.IsolationShared || sw.To != task.IsolationWorktree {
		t.Fatalf("switch: %+v %v", sw, err)
	}
	got := loadTask(t, h, id)
	c := got.State.Classification
	if c.Isolation != task.IsolationWorktree || c.IsolationReason != task.IsolationReasonUser || len(c.IsolationTasks) != 0 {
		t.Fatalf("classification: %+v", c)
	}
	if got.State.Origin != "" {
		t.Fatalf("worktree dựng lười: chưa có Origin, có %q", got.State.Origin)
	}
	// Chạy tiếp dựng worktree và chạy mọi bước trong đó.
	wt := r.WorktreePath(id)
	res, err := r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone || res.Isolation != task.IsolationWorktree {
		t.Fatalf("run: %+v %v", res, err)
	}
	if len(h.dirs) == 0 {
		t.Fatal("không có bước nào chạy")
	}
	for i, d := range h.dirs {
		if !samePath(d, wt) {
			t.Errorf("bước %s chạy ở %s, mong worktree %s", h.calls[i], d, wt)
		}
	}
}

func TestSwitchIsolationWorktreeToSharedRemovesCleanWorktree(t *testing.T) {
	h := newHarness(t).wtHarness()
	r := h.runner()
	ctx := context.Background()
	id := switchPlanned(t, r) // b-req ở chế độ worktree: worktree đã dựng
	h.behave = featWrites(h, nil)
	pre := loadTask(t, h, id)
	if pre.State.Isolation() != task.IsolationWorktree || pre.State.Origin == "" {
		t.Fatalf("giả định: planned trong worktree: %+v", pre.State)
	}
	wt := pre.State.Worktree
	if _, err := os.Stat(wt); err != nil {
		t.Fatal(err)
	}

	sw, err := r.SwitchIsolation(ctx, id, task.IsolationShared)
	if err != nil || sw.From != task.IsolationWorktree || sw.To != task.IsolationShared {
		t.Fatalf("switch: %+v %v", sw, err)
	}
	got := loadTask(t, h, id)
	if got.State.Isolation() != task.IsolationShared || got.State.Origin != "" || !samePath(got.State.Worktree, h.root) ||
		got.State.Branch == BranchFor(id) || got.State.Base != gitrepo.HeadCommit(ctx, h.root) {
		t.Fatalf("state sau đổi: %+v", got.State)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree phải bị gỡ: %v", err)
	}
	if out := h.git("branch", "--list", BranchFor(id)); strings.TrimSpace(out) != "" {
		t.Fatalf("nhánh phải bị xoá: %q", out)
	}
	if out := h.git("for-each-ref", "refs/bint/tasks/"+id); strings.TrimSpace(out) != "" {
		t.Fatalf("ref phải bị xoá: %q", out)
	}
	if !strings.Contains(strings.Join(sw.Notes, "\n"), "đã gỡ worktree") {
		t.Fatalf("thiếu ghi chú gỡ: %v", sw.Notes)
	}

	// Chạy tiếp (b-feat) dùng cây gốc, không dựng lại worktree.
	res, err := r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id, Resume: false})
	if err != nil || res.Isolation != task.IsolationShared {
		t.Fatalf("run: %+v %v", res, err)
	}
	for i, d := range h.dirs[len(h.dirs)-1:] {
		if !samePath(d, h.root) {
			t.Errorf("bước cuối %s chạy ở %s, mong %s", h.calls[len(h.calls)-1+i], d, h.root)
		}
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree không được dựng lại: %v", err)
	}
}

func TestSwitchIsolationRefusals(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, r *Runner, id, mode, want string) {
		t.Helper()
		_, err := r.SwitchIsolation(ctx, id, mode)
		if err == nil || !errors.Is(err, ErrIsolationSwitch) || !strings.Contains(err.Error(), want) {
			t.Fatalf("mong lỗi chứa %q, có %v", want, err)
		}
	}

	t.Run("worktree còn thay đổi", func(t *testing.T) {
		h := newHarness(t).wtHarness()
		r := h.runner()
		id := switchPlanned(t, r)
		wt := loadTask(t, h, id).State.Worktree
		if err := writeAt(wt, "dirty.txt", "x\n"); err != nil {
			t.Fatal(err)
		}
		refused(t, r, id, task.IsolationShared, "dirty.txt")
		if got := loadTask(t, h, id); got.State.Isolation() != task.IsolationWorktree || got.State.Origin == "" {
			t.Fatalf("phiếu không được đổi: %+v", got.State)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("worktree phải còn: %v", err)
		}
	})

	t.Run("đã có Touched", func(t *testing.T) {
		h := newHarness(t)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		if _, err := h.tasks.Update(tk.State.ID, r.now(), func(t *task.Task) error {
			t.State.Touched = []string{"app.txt"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		refused(t, r, tk.State.ID, task.IsolationWorktree, "đã bắt đầu sửa mã")
	})

	t.Run("đã done (đã sửa mã)", func(t *testing.T) {
		h := newHarness(t)
		h.behave = featWrites(h, nil)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		res, err := r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: tk.State.ID})
		if err != nil || res.Status != task.StatusDone {
			t.Fatalf("run: %+v %v", res, err)
		}
		refused(t, r, tk.State.ID, task.IsolationWorktree, "đã done")
	})

	t.Run("trạng thái khác created/planned", func(t *testing.T) {
		h := newHarness(t)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		if _, err := h.tasks.Update(tk.State.ID, r.now(), func(t *task.Task) error {
			t.State.Status = task.StatusInProgress
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		refused(t, r, tk.State.ID, task.IsolationWorktree, "chỉ đổi được khi created, planned")
	})

	t.Run("Runner đang sống", func(t *testing.T) {
		h := newHarness(t)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		if _, err := h.tasks.Update(tk.State.ID, r.now(), func(t *task.Task) error {
			t.State.Runner = &task.Runner{PID: os.Getpid(), RunID: "run1"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		refused(t, r, tk.State.ID, task.IsolationWorktree, "đang được tiến trình bint run")
	})

	t.Run("giá trị sai", func(t *testing.T) {
		h := newHarness(t)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		if _, err := r.SwitchIsolation(ctx, tk.State.ID, "xyz"); err == nil {
			t.Fatal("chế độ sai phải lỗi")
		}
	})

	t.Run("cùng chế độ không đổi gì", func(t *testing.T) {
		h := newHarness(t)
		r := h.runner()
		tk := h.newDo(r, NewTaskOptions{})
		sw, err := r.SwitchIsolation(ctx, tk.State.ID, task.IsolationShared)
		if err != nil || sw.From != sw.To || len(sw.Notes) == 0 {
			t.Fatalf("%+v %v", sw, err)
		}
	})
}

func TestSwitchIsolationNotesOtherSharedTasks(t *testing.T) {
	h := newHarness(t).wtHarness()
	r := h.runner()
	ctx := context.Background()
	h.cfg.Workflow.Isolation = config.IsolationShared
	other := h.newDo(h.runner(), NewTaskOptions{})
	h.cfg.Workflow.Isolation = config.IsolationWorktree
	tk := h.newDo(h.runner(), NewTaskOptions{})
	sw, err := r.SwitchIsolation(ctx, tk.State.ID, task.IsolationShared)
	if err != nil || !strings.Contains(strings.Join(sw.Notes, "\n"), other.State.ID) {
		t.Fatalf("mong ghi chú nêu %s: %+v %v", other.State.ID, sw, err)
	}
}

func TestScopeOverlapNotes(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	ctx := context.Background()
	mk := func(goal string, allow ...string) *task.Task {
		tk, _, err := r.NewTask(ctx, NewTaskOptions{Request: "Thêm tính năng " + goal, Workflow: StepFeat,
			Plan: ptr(false), Edit: TicketEdit{Allow: allow}})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	a := mk("một", "internal/cli/**")
	b := mk("hai", "internal/cli/task.go", "docs/x.md")
	c := mk("ba", "internal/app/*.go")
	notes := r.ScopeOverlapNotes(b)
	if len(notes) != 1 || !strings.Contains(notes[0], a.State.ID) || !strings.Contains(notes[0], "internal/cli/task.go ~ internal/cli/**") ||
		!strings.Contains(notes[0], "Phạm vi chồng với tác vụ") || !strings.Contains(notes[0], "chạy song song có thể xung đột khi land hoặc chờ khoá") {
		t.Fatalf("notes b: %q", notes)
	}
	if notes := r.ScopeOverlapNotes(c); len(notes) != 0 {
		t.Fatalf("c không chồng ai: %q", notes)
	}
	// task new trả cảnh báo trong Assessment.Notes.
	_, as, err := r.NewTask(ctx, NewTaskOptions{Request: "Thêm tính năng bốn", Workflow: StepFeat, Plan: ptr(false),
		Edit: TicketEdit{Allow: []string{"internal/cli/run.go"}}})
	if err != nil || !strings.Contains(strings.Join(as.Notes, "\n"), "Phạm vi chồng với tác vụ") {
		t.Fatalf("task new phải cảnh báo: %+v %v", as, err)
	}
	// task set --allow cũng cảnh báo.
	_, as, err = r.SetTicket(c.State.ID, TicketEdit{Allow: []string{"internal/cli/other.go"}})
	if err != nil || !strings.Contains(strings.Join(as.Notes, "\n"), a.State.ID) {
		t.Fatalf("task set phải cảnh báo: %+v %v", as, err)
	}
	// Phiếu kia done/cancelled: không cảnh báo.
	if _, _, err := r.SetStatus(ctx, a.State.ID, task.StatusCancelled, TransitionOptions{Reason: "xong"}); err != nil {
		t.Fatal(err)
	}
	if notes := r.ScopeOverlapNotes(loadTask(t, h, b.State.ID)); len(notes) != 0 {
		t.Fatalf("phiếu đã huỷ không tính: %q", notes)
	}
}

func TestSwitchIsolationPausedTasks(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	r := h.runner()
	setPaused := func(id string, everInProgress bool) {
		t.Helper()
		if _, err := h.tasks.Update(id, r.now(), func(t *task.Task) error {
			t.State.Status = task.StatusBlocked
			if everInProgress {
				t.State.History = append(t.State.History, task.Transition{From: task.StatusPlanned, To: task.StatusInProgress, By: "test"})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// blocked vì lý do trước b-feat (vd. setup_command chưa duyệt): đổi được.
	a := h.newDo(r, NewTaskOptions{})
	setPaused(a.State.ID, false)
	if sw, err := r.SwitchIsolation(ctx, a.State.ID, task.IsolationWorktree); err != nil || sw.To != task.IsolationWorktree {
		t.Fatalf("blocked chưa sửa mã phải đổi được: %+v %v", sw, err)
	}
	if got := loadTask(t, h, a.State.ID); got.State.Status != task.StatusBlocked || got.State.Isolation() != task.IsolationWorktree {
		t.Fatalf("trạng thái blocked phải giữ nguyên: %s", got.State.Status)
	}
	// blocked sau khi đã in_progress: từ chối.
	b := h.newDo(r, NewTaskOptions{})
	setPaused(b.State.ID, true)
	if _, err := r.SwitchIsolation(ctx, b.State.ID, task.IsolationWorktree); !errors.Is(err, ErrIsolationSwitch) || !strings.Contains(err.Error(), "đã bắt đầu sửa mã") {
		t.Fatalf("blocked đã sửa mã phải bị từ chối: %v", err)
	}
	for _, st := range []string{task.StatusFailed, task.StatusInterrupted} {
		c := h.newDo(r, NewTaskOptions{})
		if _, err := h.tasks.Update(c.State.ID, r.now(), func(t *task.Task) error { t.State.Status = st; return nil }); err != nil {
			t.Fatal(err)
		}
		if _, err := r.SwitchIsolation(ctx, c.State.ID, task.IsolationWorktree); err != nil {
			t.Fatalf("%s chưa sửa mã phải đổi được: %v", st, err)
		}
	}
}

// Phiếu planned sau b-req ở worktree có mục tri thức candidate mới: không bị chặn oan, mục đó được báo là bỏ theo worktree;
// thay đổi khác thì vẫn chặn.
func TestSwitchIsolationToSharedExemptsCandidateItems(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t).wtHarness()
	r := h.runner()
	id := switchPlanned(t, r)
	tk := loadTask(t, h, id)
	if tk.State.Origin == "" {
		t.Skip("b-req không tạo worktree trong cấu hình này")
	}
	if err := knowledge.NewStore(tk.State.Worktree).Save(newItem(knowledge.StatusCandidate)); err != nil {
		t.Fatal(err)
	}
	if err := writeAt(tk.State.Worktree, "stray.txt", "x\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SwitchIsolation(ctx, id, task.IsolationShared); err == nil || !strings.Contains(err.Error(), "stray.txt") ||
		strings.Contains(err.Error(), knowledge.ItemsRel) {
		t.Fatalf("chỉ tệp lạ bị nêu, không nêu mục candidate: %v", err)
	}
	if err := os.Remove(tk.State.Worktree + "/stray.txt"); err != nil {
		t.Fatal(err)
	}
	sw, err := r.SwitchIsolation(ctx, id, task.IsolationShared)
	if err != nil {
		t.Fatalf("chỉ còn candidate mới: phải đổi được: %v", err)
	}
	if !strings.Contains(strings.Join(sw.Notes, "\n"), knowledge.ItemsRel) {
		t.Fatalf("phải báo mục candidate bị bỏ theo worktree: %v", sw.Notes)
	}
	if _, err := os.Stat(tk.State.Worktree); !os.IsNotExist(err) {
		t.Fatalf("worktree phải bị gỡ: %v", err)
	}
}

// Trong bước workflow (RunID) từ chối ngay, trước khi đụng phiếu.
func TestSwitchIsolationRefusedInsideWorkflowStep(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	r.Env.RunID = "RUN1"
	if err := r.CheckIsolationSwitch(context.Background(), tk.State.ID, task.IsolationWorktree); !errors.Is(err, ErrIsolationSwitch) || !strings.Contains(err.Error(), "BINT_RUN_ID") {
		t.Fatalf("Check: %v", err)
	}
	if _, err := r.SwitchIsolation(context.Background(), tk.State.ID, task.IsolationWorktree); !errors.Is(err, ErrIsolationSwitch) {
		t.Fatalf("Switch: %v", err)
	}
	if got := loadTask(t, h, tk.State.ID); got.State.Isolation() != task.IsolationShared {
		t.Fatalf("phiếu không được đổi: %s", got.State.Isolation())
	}
}

// Lý do ghi "user" khi người gõ, "agent" khi agent gõ; phiếu shared do agent đổi sang vẫn qua cổng sharedWriteConflicts
// (người gõ --shared thì được miễn như --shared lúc lập phiếu).
func TestSwitchIsolationReasonAndSharedGate(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t) // cấu hình shared
	r := h.runner()
	other := h.newDo(r, NewTaskOptions{}) // shared, chưa kết thúc
	h.cfg.Workflow.Isolation = config.IsolationWorktree
	r = h.runner()
	mk := func() string { return h.newDo(r, NewTaskOptions{}).State.ID }

	byHuman, byAgent := mk(), mk()
	if _, err := r.SwitchIsolation(ctx, byHuman, task.IsolationShared); err != nil {
		t.Fatal(err)
	}
	ra := h.runner()
	ra.Env.Human = false
	if _, err := ra.SwitchIsolation(ctx, byAgent, task.IsolationShared); err != nil {
		t.Fatal(err)
	}
	hu, ag := loadTask(t, h, byHuman), loadTask(t, h, byAgent)
	if hu.State.Classification.IsolationReason != task.IsolationReasonUser || ag.State.Classification.IsolationReason != task.IsolationReasonAgent {
		t.Fatalf("lý do: người=%q agent=%q", hu.State.Classification.IsolationReason, ag.State.Classification.IsolationReason)
	}
	if got := r.sharedWriteConflicts(hu); len(got) != 0 {
		t.Fatalf("người chọn shared có chủ đích: không qua cổng, có %v", got)
	}
	got := r.sharedWriteConflicts(ag)
	if !slices.Contains(got, other.State.ID) {
		t.Fatalf("agent đổi sang shared vẫn phải qua cổng, nêu %s: %v", other.State.ID, got)
	}
}

func TestScopeOverlapNotesNoiseReduction(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	ctx := context.Background()
	mk := func(goal, parent string, allow ...string) *task.Task {
		tk, _, err := r.NewTask(ctx, NewTaskOptions{Request: "Thêm tính năng " + goal, Workflow: StepFeat, Plan: ptr(false), Parent: parent,
			Edit: TicketEdit{Allow: allow}})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	parent := mk("kế hoạch", "", "internal/cli/**")
	c1 := mk("con một", parent.State.ID)
	c2 := mk("con hai", parent.State.ID)
	if len(c1.Ticket.Scope.Allow) == 0 {
		t.Fatal("con phải thừa kế phạm vi của cha")
	}
	if notes := r.ScopeOverlapNotes(loadTask(t, h, c1.State.ID)); len(notes) != 0 {
		t.Fatalf("anh em cùng cha và cha: không cảnh báo: %q (c2=%s)", notes, c2.State.ID)
	}
	// phiếu failed không tính.
	f := mk("đã lỗi", "", "internal/cli/run.go")
	if _, err := h.tasks.Update(f.State.ID, r.now(), func(t *task.Task) error { t.State.Status = task.StatusFailed; return nil }); err != nil {
		t.Fatal(err)
	}
	solo := mk("riêng", "", "internal/cli/run.go")
	notes := r.ScopeOverlapNotes(solo)
	if len(notes) == 0 || strings.Contains(strings.Join(notes, "\n"), f.State.ID) {
		t.Fatalf("failed không được nêu: %q", notes)
	}
	// Quá 5 dòng: gộp phần dư.
	for i := 0; i < 6; i++ {
		mk("trùng", "", "internal/cli/run.go")
	}
	notes = r.ScopeOverlapNotes(solo)
	if len(notes) != scopeOverlapLines+1 || !strings.HasPrefix(notes[len(notes)-1], "và ") || !strings.Contains(notes[len(notes)-1], "tác vụ khác") {
		t.Fatalf("giới hạn dòng: %d dòng\n%s", len(notes), strings.Join(notes, "\n"))
	}
}

// run next cảnh báo chồng phạm vi ở bước đầu tiên của phiếu (còn created).
func TestSessionNextWarnsScopeOverlapOnFirstStep(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	ctx := context.Background()
	if _, _, err := r.NewTask(ctx, NewTaskOptions{Request: "Thêm tính năng một", Workflow: StepFeat, Plan: ptr(false),
		Edit: TicketEdit{Allow: []string{"app.txt"}}}); err != nil {
		t.Fatal(err)
	}
	tk := h.newSession(r, NewTaskOptions{Plan: ptr(false), Edit: TicketEdit{Allow: []string{"app.txt"}}})
	a, err := r.Next(ctx, NextOptions{TaskRef: tk.State.ID})
	if err != nil || a.Action != ActionAgent {
		t.Fatal(a, err)
	}
	if !strings.Contains(strings.Join(a.Notes, "\n"), "Phạm vi chồng với tác vụ") {
		t.Fatalf("bước đầu phải cảnh báo chồng phạm vi: %v", a.Notes)
	}
}
