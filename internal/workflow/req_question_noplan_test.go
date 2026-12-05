package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/task"
)

// planQuestionOnly dựng agent giả: b-req chỉ ghi requirement.md (kèm docs hiện tại) khi *reqOnly, không viết plan.md/tasks.md — planner dừng hỏi
// trước khi lập kế hoạch (đợt callbot A1, phiếu G4). Hết reqOnly thì ghi đủ ba tài liệu.
func planQuestionOnly(h *harness, docs *string, reqOnly *bool) {
	h.behave = func(c context.Context, step string, e *Env, id string) error {
		if step != StepReq {
			return h.happy(c, step, e, id)
		}
		if _, _, err := e.SetTicket(id, TicketEdit{ClearCriteria: true, Criteria: []string{"app.txt ghi v2"}}); err != nil {
			return err
		}
		for n, body := range validDocs("app.txt ghi v2", *docs) {
			if *reqOnly && n != "requirement" {
				continue
			}
			if _, _, err := e.WriteArtifact(id, n, body); err != nil {
				return err
			}
		}
		return nil
	}
}

// Driver session: planner hỏi mà chưa viết kế hoạch, không có handle để nối tiếp → resume sau câu trả lời mở lại bước plan với đề bài đầy đủ
// kèm câu trả lời (không vào thẳng b-feat rồi chặn lại vì thiếu plan.md).
func TestSessionRequirementQuestionWithoutPlanRerunsPlanner(t *testing.T) {
	h := newHarness(t)
	docs, reqOnly := openQ, true
	planQuestionOnly(h, &docs, &reqOnly)
	r := h.runner()
	id := h.newSession(r, NewTaskOptions{}).State.ID
	ctx := context.Background()
	a, _ := r.Next(ctx, NextOptions{TaskRef: id})
	if a.Step != StepReq {
		t.Fatalf("%+v", a)
	}
	h.subagent(a)
	c, err := r.Complete(ctx, CompleteOptions{TaskRef: id, RunID: a.RunID, AgentID: ""})
	if err != nil || c.Action != ActionBlocked || len(c.Questions) != 1 || !strings.Contains(c.Reason, "câu hỏi mở") {
		t.Fatalf("phải dừng vì câu hỏi mở: %+v %v", c, err)
	}
	wantReasonCode(t, c.ReasonCode, task.CodeOpenQuestions)
	writeReq(t, r, id, answeredQ)
	b, err := r.Next(ctx, NextOptions{TaskRef: id, Resume: true})
	if err != nil || b.Action != ActionAgent || b.Step != StepReq || b.ContinueAgentID != "" ||
		!strings.Contains(b.Prompt, strings.TrimSpace(answeredQ)) || !strings.Contains(b.Prompt, "<bint-task") {
		t.Fatalf("phải mở lại b-req với đề bài đầy đủ kèm câu trả lời: %+v %v", b, err)
	}
}

// b-req hỏi Q-1 mà chưa viết plan.md/tasks.md: phiếu dừng vì câu hỏi (không phải "artifact chưa đạt hợp đồng"), resume sau khi trả lời chạy lại
// planner (nối tiếp phiên cũ, hoặc đề bài đầy đủ kèm câu trả lời khi không nối tiếp được) để viết kế hoạch rồi đi tiếp b-feat — không kẹt blocked.
func TestProcessRequirementQuestionWithoutPlanResumes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fresh bool
	}{{"nối tiếp", false}, {"--fresh", true}} {
		t.Run(tc.name, func(t *testing.T) {
			procSetup(t)
			h := newHarness(t)
			h.claudeLike(nil)
			docs, reqOnly := openQ, true
			planQuestionOnly(h, &docs, &reqOnly)
			r := h.runner()
			res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Thêm tính năng phiên bản v2 cho app.txt"})
			if err != nil {
				t.Fatal(err)
			}
			id := res.TaskID
			if res.Status != task.StatusBlocked || len(res.Questions) != 1 || len(res.PlanningIssues) != 0 || !strings.Contains(res.Reason, "câu hỏi mở") {
				t.Fatalf("phải dừng vì câu hỏi mở, không vì artifact thiếu: %s %v %v %q", res.Status, res.Questions, res.PlanningIssues, res.Reason)
			}
			wantReasonCode(t, res.ReasonCode, task.CodeOpenQuestions)
			ls := loadTask(t, h, id).State.LastStep
			if ls == nil || ls.StopClass != StopAwaitingHuman || ls.Step != StepReq {
				t.Fatalf("LastStep phải là awaiting_human của b-req: %+v", ls)
			}
			planner := ls.SessionID

			// Chưa trả lời: vẫn dừng vì câu hỏi, không gọi planner hay b-feat.
			if r1 := resumeDo(t, h, id, nil); r1.Status != task.StatusBlocked || len(r1.Questions) != 1 || countCalls(h, StepReq) != 1 || countCalls(h, StepFeat) != 0 {
				t.Fatalf("chưa trả lời: %s %v %v", r1.Status, r1.Questions, h.calls)
			}

			writeReq(t, r, id, answeredQ)
			docs, reqOnly = answeredQ, false
			var mod func(*RunOptions)
			if tc.fresh {
				mod = func(o *RunOptions) { o.Fresh = true }
			}
			out := resumeDo(t, h, id, mod)
			if out.Status != task.StatusDone || countCalls(h, StepReq) != 2 || countCalls(h, StepFeat) != 1 {
				t.Fatalf("trả lời rồi resume phải chạy lại planner rồi b-feat: %s %v %q %v", out.Status, h.calls, out.Reason, out.Notes)
			}
			q := lastReq(h, StepReq)
			if !strings.Contains(q.Prompt, strings.TrimSpace(answeredQ)) {
				t.Fatalf("planner phải nhận câu trả lời: %q", q.Prompt)
			}
			if tc.fresh {
				if q.ResumeSessionID != "" || !strings.Contains(q.Prompt, "<bint-task") || !hasNote(out.Notes, "plan.md/tasks.md") {
					t.Fatalf("--fresh: đề bài đầy đủ kèm câu trả lời: %+v %v", q, out.Notes)
				}
			} else if q.ResumeSessionID != planner {
				t.Fatalf("phải nối tiếp planner %s: %+v", planner, q)
			}
		})
	}
}
