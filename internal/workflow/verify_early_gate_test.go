package workflow

import (
	"context"
	"slices"
	"strings"
	"testing"

	"bint/internal/task"
)

// Cổng xác nhận lệnh kiểm chứng chặn SỚM (preflightVerifyConfirm): phiếu do agent đề xuất verify.command mà người chưa xác nhận thì dừng
// trước bước b-feat đầu tiên (không tốn b-feat/review rồi mới bị finalize chặn), sau b-req nếu có.

// agentTaskWithVerify lập phiếu b-do như agent: lệnh kiểm chứng đề xuất không tự được xác nhận.
func (h *harness) agentTaskWithVerify(plan bool, opts NewTaskOptions) *task.Task {
	h.t.Helper()
	r := h.runner()
	r.Human = false
	if opts.Request == "" {
		opts.Request = "Thêm tính năng phiên bản v2 cho app.txt"
	}
	opts.Workflow = StepDo
	opts.Plan = ptr(plan)
	opts.Edit.VerifyCommand = ptr("test -f done.txt && true")
	tk, _, err := r.NewTask(context.Background(), opts)
	if err != nil {
		h.t.Fatal(err)
	}
	if r.VerifyConfirmed(tk) {
		h.t.Fatal("lệnh do agent đề xuất không được coi là đã xác nhận")
	}
	return tk
}

func TestEarlyVerifyGateBlocksAfterReqBeforeFeat(t *testing.T) {
	h := newHarness(t)
	tk := h.agentTaskWithVerify(true, NewTaskOptions{})
	id := tk.State.ID
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusBlocked {
		t.Fatalf("muốn blocked: %+v", res)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
	for _, want := range []string{"test -f done.txt && true", "bint task approve " + id, "bint run resume", "chặn sớm"} {
		if !strings.Contains(res.Reason, want) {
			t.Errorf("lý do thiếu %q: %s", want, res.Reason)
		}
	}
	if !slices.Equal(h.calls, []string{StepReq}) {
		t.Fatalf("b-req chạy xong trước cổng, b-feat/review không được gọi: %v", h.calls)
	}
	if h.load(id).State.EverInProgress() {
		t.Fatal("tác vụ chưa được vào in_progress")
	}

	// Resume mà chưa duyệt: chặn lại, vẫn không gọi agent nào.
	res = h.resumeDo(id)
	if res.Status != task.StatusBlocked {
		t.Fatalf("resume chưa duyệt phải chặn lại: %+v", res)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
	if !slices.Equal(h.calls, []string{StepReq}) {
		t.Fatalf("resume chưa duyệt không được gọi agent: %v", h.calls)
	}

	// Người duyệt rồi resume: b-feat chạy (không chạy lại b-req), tới done.
	if _, _, err := h.runner().Approve(id); err != nil {
		t.Fatal(err)
	}
	res = h.resumeDo(id)
	if res.Status != task.StatusDone {
		t.Fatalf("sau approve phải chạy b-feat tới done: %+v", res)
	}
	if h.countCalls(StepReq) != 1 || h.countCalls(StepFeat) != 1 {
		t.Fatalf("b-req 1 lần, b-feat 1 lần, có %v", h.calls)
	}
}

// Phiếu không có planning contract (b-do --no-plan): cổng vẫn bắn, trước mọi lượt agent.
func TestEarlyVerifyGateWithoutPlanning(t *testing.T) {
	h := newHarness(t)
	tk := h.agentTaskWithVerify(false, NewTaskOptions{})
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusBlocked || len(h.calls) != 0 {
		t.Fatalf("muốn blocked trước mọi lượt agent: %+v calls=%v", res, h.calls)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
}

// b-feat chạy riêng (không qua b-do) cũng qua cổng.
func TestEarlyVerifyGateBFeatDirect(t *testing.T) {
	h := newHarness(t)
	tk := h.agentTaskWithVerify(false, NewTaskOptions{})
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepFeat, TaskRef: tk.State.ID})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusBlocked || len(h.calls) != 0 {
		t.Fatalf("muốn blocked trước b-feat: %+v calls=%v", res, h.calls)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
}

// Cờ security.require_approval_for_commands tắt: Bint chạy được lệnh chưa xác nhận nhưng cổng hoàn thành vẫn đòi người xác nhận, nên
// vẫn chặn sớm trước b-feat (không để tốn b-feat/review rồi mới dừng ở finalize).
func TestEarlyVerifyGateEvenWhenApprovalNotRequired(t *testing.T) {
	h := newHarness(t)
	h.cfg.Security.RequireApprovalForCommands = false
	tk := h.agentTaskWithVerify(false, NewTaskOptions{})
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusBlocked || h.countCalls(StepFeat) != 0 {
		t.Fatalf("cờ tắt vẫn phải chặn trước b-feat: %+v calls=%v", res, h.calls)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
}

// Lệnh đã được người xác nhận (người lập phiếu, hoặc trùng eval.test_command): không chặn sớm.
func TestEarlyVerifyGateSkippedWhenConfirmed(t *testing.T) {
	h := newHarness(t)
	tk := h.newDo(h.runner(), NewTaskOptions{}) // người lập: verify.command = eval.test_command đã xác nhận
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusDone || h.countCalls(StepFeat) != 1 {
		t.Fatalf("lệnh đã xác nhận phải chạy thẳng: %+v %v", res, h.calls)
	}
}

// Driver session (bint run next): dừng sau b-req, trước b-feat; resume sau approve chạy b-feat.
func TestEarlyVerifyGateSession(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	r.Human = false
	tk := h.newSession(r, NewTaskOptions{Edit: TicketEdit{VerifyCommand: ptr("test -f done.txt && true")}})
	id := tk.State.ID
	steps, last := h.drive(h.runner(), id, false)
	if !slices.Equal(steps, []string{StepReq}) || last.Action != ActionBlocked {
		t.Fatalf("muốn dừng sau b-req: bước %v, dừng %+v", steps, last)
	}
	wantReasonCode(t, last.ReasonCode, task.CodeVerifyCommandUnconf)
	if !strings.Contains(last.Reason, "bint run next "+id+" --resume") {
		t.Errorf("lý do phải nêu lệnh tiếp tục của driver session: %s", last.Reason)
	}
	if _, _, err := h.runner().Approve(id); err != nil {
		t.Fatal(err)
	}
	steps, last = h.drive(h.runner(), id, true)
	// Bước agent đầu tiên sau b-req là b-goal (thước đo độc lập) rồi b-feat: cổng nằm trước b-goal nên cả hai đều chưa chạy lúc bị chặn.
	if !slices.Contains(steps, StepFeat) || slices.Contains(steps, StepReq) || last.Action != ActionDone {
		t.Fatalf("sau approve phải chạy b-feat (không chạy lại b-req) tới done: bước %v, dừng %+v", steps, last)
	}
}
