package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/task"
)

// Mục 13 (phase 3 cestlavie): tác vụ dừng ở cổng finalize (thiếu bằng chứng) không nhận --answer, còn resume thường chỉ kiểm lại cổng nên người
// điều phối không đưa được chỉ dẫn cho b-feat nếu không có --fix-round. --answer trên tác vụ dừng sau khi b-feat đã chạy là chỉ dẫn: b-feat chạy
// lại kèm nguyên văn lời đó, rồi kiểm chứng, review, finalize như thường.
func TestResumeAnswerAtFinalizeRerunsFeat(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	id := h.finishFeat()
	setCriteriaRaw(t, h.runner(), id, "app.txt ghi v2")
	if _, err := h.runner().CheckCriterion(id, 1, false, "chưa có bằng chứng"); err != nil {
		t.Fatal(err)
	}
	res := h.resumeDo(id)
	if res.Status != task.StatusBlocked || !strings.Contains(res.Reason, "tiêu chí 1 chưa đạt") {
		t.Fatalf("phải dừng ở finalize vì tiêu chí: %+v", res)
	}
	h.calls = nil
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			h.write("app.txt", "v2\n")
			_, err := e.CheckCriterion(id, 1, true, "app.txt ghi v2 (đọc tệp)")
			return err
		}
		return h.happy(ctx, step, e, id)
	}
	const note = "ghi lại tiêu chí 1 kèm bằng chứng từ app.txt"
	res, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, Answer: note})
	if err != nil {
		t.Fatalf("--answer ở cổng finalize phải được nhận: %v", err)
	}
	if len(h.calls) == 0 || h.calls[0] != StepFeat {
		t.Fatalf("--answer phải chạy lại b-feat trước: %v", h.calls)
	}
	if p := h.prompts[StepFeat]; !strings.Contains(p, note) {
		t.Fatalf("đề bài b-feat phải mang nguyên văn chỉ dẫn:\n%s", p)
	}
	if res.Status != task.StatusDone {
		t.Fatalf("sau b-feat chạy lại, tác vụ đi tiếp tới done: %+v calls=%v", res, h.calls)
	}
}

// --answer không mở đường vượt cổng chỉ-dành-cho-người: hết vòng sửa vẫn đòi --fix-round/--accept, lát đang giữ đòi --slice; tác vụ chưa chạy
// b-feat (created/planned) hay đang chạy thì không nhận.
func TestCheckResumeFlagsAnswer(t *testing.T) {
	blocked := func(edit func(s *task.State)) *task.Task {
		tk := &task.Task{}
		tk.State.ID, tk.State.Status, tk.State.ResumeFrom = "T1", task.StatusBlocked, task.StatusInReview
		if edit != nil {
			edit(&tk.State)
		}
		return tk
	}
	cases := []struct {
		name     string
		t        *task.Task
		accept   bool
		fixRound bool
		errHas   string // "" = nhận
	}{
		{"finalize thiếu bằng chứng", blocked(nil), false, false, ""},
		{"dừng giữa b-feat", blocked(func(s *task.State) { s.ResumeFrom = task.StatusInProgress }), false, false, ""},
		{"interrupted", blocked(func(s *task.State) { s.Status = task.StatusInterrupted }), false, false, ""},
		{"chờ trả lời", blocked(func(s *task.State) { s.AwaitingAnswer, s.ResumeFrom = true, task.StatusInProgress }), false, false, ""},
		{"hết vòng sửa", blocked(func(s *task.State) { s.ReviewExhausted = true }), false, false, "--fix-round"},
		{"hết vòng sửa kèm --fix-round", blocked(func(s *task.State) { s.ReviewExhausted = true }), false, true, ""},
		{"kèm --accept", blocked(func(s *task.State) { s.ReviewExhausted = true }), true, false, "--accept"},
		{"hết vòng sửa sau kiểm chứng đầy đủ", blocked(func(s *task.State) {
			for range 2 {
				s.Verifications = append(s.Verifications, task.Verification{Reason: partialReasonPrefix + " x", Scope: "full"})
			}
		}), false, false, "hết vòng sửa"},
		{"lát đang giữ", blocked(func(s *task.State) {
			s.Slices = []task.Slice{{N: 1, Status: task.SliceActive, Held: true}}
		}), false, false, "--slice"},
		{"chỉ còn đưa về", blocked(func(s *task.State) { s.AwaitingLand = true }), false, false, "đưa về cây gốc"},
		{"chưa chạy b-feat", blocked(func(s *task.State) { s.ResumeFrom = task.StatusPlanned }), false, false, "--answer chỉ dùng khi"},
		{"không dừng", blocked(func(s *task.State) { s.Status = task.StatusInProgress }), false, false, "--answer chỉ dùng khi"},
	}
	for _, c := range cases {
		err := checkResumeFlags(c.t, "chỉ dẫn", c.accept, c.fixRound, 1)
		switch {
		case c.errHas == "" && err != nil:
			t.Errorf("%s: phải nhận --answer: %v", c.name, err)
		case c.errHas != "" && (err == nil || !strings.Contains(err.Error(), c.errHas)):
			t.Errorf("%s: phải từ chối (%q): %v", c.name, c.errHas, err)
		}
	}
}
