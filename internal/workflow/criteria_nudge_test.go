package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/eval"
	"bint/internal/task"
)

// b-feat (harness nối tiếp được) xong việc mà quên ghi tiêu chí: Bint nối tiếp đúng phiên đó một lần bằng lời nhắc ngắn; agent ghi
// tiêu chí ở lượt nhắc nên tác vụ đi tiếp tới done mà không cần người resume.
func TestCriteriaNudgeResumesFeatSessionOnce(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	h.claudeLike(nil)
	h.cfg.Eval.TestCommand = nil // không có lệnh kiểm chứng: tiêu chí là bằng chứng duy nhất
	feats := 0
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			feats++
			if feats == 1 {
				h.write("app.txt", "v2\n")
				h.write("done.txt", "ok\n")
				return nil // quên `bint task criteria`
			}
			_, err := e.CheckCriterion(id, 1, true, "app.txt ghi v2 (đã đọc lại tệp)")
			return err
		}
		return h.happy(ctx, step, e, id)
	}
	r := h.runner()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Đổi app.txt", Plan: ptr(false),
		Edit: TicketEdit{Criteria: []string{"app.txt ghi v2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusDone {
		t.Fatalf("lượt nhắc ghi tiêu chí phải cho tác vụ hoàn tất: %+v", res)
	}
	var featReqs []eval.AgentRequest
	for i, c := range h.calls {
		if c == StepFeat {
			featReqs = append(featReqs, h.reqs[i])
		}
	}
	if len(featReqs) != 2 {
		t.Fatalf("b-feat chạy %d lần, muốn 2 (lượt chính + một lượt nhắc): %v", len(featReqs), h.calls)
	}
	first, nudge := featReqs[0], featReqs[1]
	if first.SessionID == "" || nudge.ResumeSessionID != first.SessionID {
		t.Fatalf("lượt nhắc phải nối tiếp phiên %q: %+v", first.SessionID, nudge)
	}
	for _, want := range []string{"chưa ghi kết quả", "1. app.txt ghi v2", "bint task criteria " + res.TaskID, "không sửa tệp nào"} {
		if !strings.Contains(nudge.Prompt, want) {
			t.Fatalf("lời nhắc thiếu %q:\n%s", want, nudge.Prompt)
		}
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "chưa ghi tiêu chí 1") {
		t.Fatalf("notes phải ghi lượt nhắc: %v", res.Notes)
	}
}

// Nhắc một lần: agent vẫn không ghi thì không nhắc nữa; finalize chặn chờ người như trước.
func TestCriteriaNudgeOnlyOnceThenFinalizeBlocks(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	h.claudeLike(nil)
	h.cfg.Eval.TestCommand = nil
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			h.write("app.txt", "v2\n")
			h.write("done.txt", "ok\n")
			return nil
		}
		return h.happy(ctx, step, e, id)
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Đổi app.txt", Plan: ptr(false),
		Edit: TicketEdit{Criteria: []string{"app.txt ghi v2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusBlocked {
		t.Fatalf("vẫn thiếu tiêu chí thì finalize chặn: %+v", res)
	}
	if n := countCalls(h, StepFeat); n != 2 {
		t.Fatalf("b-feat chạy %d lần, muốn 2: %v", n, h.calls)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "vẫn còn 1 tiêu chí chưa ghi") {
		t.Fatalf("notes: %v", res.Notes)
	}
}

// Không nhắc khi tiêu chí không chặn (phiếu có lệnh kiểm chứng) hay harness không nối tiếp được.
func TestCriteriaNudgeSkipped(t *testing.T) {
	t.Run("harness không nối tiếp được", func(t *testing.T) {
		h := newHarness(t)
		h.cfg.Eval.TestCommand = nil
		h.behave = func(ctx context.Context, step string, e *Env, id string) error { return h.happy(ctx, step, e, id) }
		if _, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Đổi app.txt", Plan: ptr(false),
			Edit: TicketEdit{Criteria: []string{"app.txt ghi v2"}}}); err != nil {
			t.Fatal(err)
		}
		if n := countCalls(h, StepFeat); n != 1 {
			t.Fatalf("agent %q không nối tiếp được: b-feat chạy %d lần", "fake", n)
		}
	})
	t.Run("có lệnh kiểm chứng", func(t *testing.T) {
		procSetup(t)
		h := newHarness(t)
		h.claudeLike(nil)
		verify := "true"
		h.cfg.Eval.TestCommand = &verify // lệnh đã được người xác nhận: không thì Bint chặn sớm trước b-feat (preflightVerifyConfirm)
		h.behave = func(ctx context.Context, step string, e *Env, id string) error { return h.happy(ctx, step, e, id) }
		if _, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Đổi app.txt", Plan: ptr(false),
			Edit: TicketEdit{Criteria: []string{"app.txt ghi v2"}, VerifyCommand: ptr(verify)}}); err != nil {
			t.Fatal(err)
		}
		if n := countCalls(h, StepFeat); n != 1 {
			t.Fatalf("có lệnh kiểm chứng thì tiêu chí không chặn: b-feat chạy %d lần", n)
		}
	})
}
