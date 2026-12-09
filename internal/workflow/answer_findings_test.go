package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/task"
)

// stopAtFinalizeWithMedium dựng tác vụ dừng ở finalize (lệnh kiểm chứng chưa xác nhận) sau một vòng review có đúng một phát hiện bug/medium
// (không chặn): phát hiện còn open, vòng sửa tự động không nhắm nó. Trả ID tác vụ và lệnh kiểm chứng (để người xác nhận sau).
func stopAtFinalizeWithMedium(t *testing.T, h *harness) (id, cmd string) {
	t.Helper()
	cmd = "test -f done.txt"
	h.cfg.Eval.TestCommand = nil // lệnh kiểm chứng chưa được người xác nhận
	reviews := 0
	h.behave = func(ctx context.Context, step string, e *Env, tid string) error {
		if step != StepReview {
			return h.happy(ctx, step, e, tid)
		}
		reviews++
		body := `{"summary":"ổn","findings":[]}`
		if reviews == 1 {
			body = `{"summary":"còn một lỗi nhỏ","findings":[{"kind":"bug","severity":"medium","title":"thiếu kiểm tra rỗng","path":"app.txt","lines":"1","evidence":"app.txt không xử lý chuỗi rỗng"}]}`
		}
		_, _, err := e.SubmitReview(tid, []byte(body))
		return err
	}
	res := h.runFeat("Thêm tính năng phiên bản v2 cho app.txt", "")
	if res.Status != task.StatusInReview {
		t.Fatalf("b-feat: %+v", res)
	}
	id = res.TaskID
	if _, err := h.tasks.Update(id, h.runner().now(), func(x *task.Task) error { x.Ticket.Verify.Command = cmd; return nil }); err != nil {
		t.Fatal(err)
	}
	res = h.resumeDo(id)
	if res.Status != task.StatusBlocked {
		t.Fatalf("phải dừng ở finalize: %+v", res)
	}
	wantReasonCode(t, res.ReasonCode, task.CodeVerifyCommandUnconf)
	if !h.hasOpenMedium(id) {
		t.Fatalf("tiền điều kiện: phát hiện medium phải còn open: %+v", h.load(id).State)
	}
	return id, cmd
}

func (h *harness) hasOpenMedium(id string) bool {
	vs, err := ViewFindings(h.load(id))
	if err != nil {
		h.t.Fatal(err)
	}
	for _, v := range vs {
		if v.Finding.Severity == "medium" && v.Status == task.StatusOpen {
			return true
		}
	}
	return false
}

const unaddressedMsg = "chưa được vòng sửa nào xử lý"

// Không có --answer: phát hiện không chặn vẫn open tới hoàn tất, ghi chú nêu đúng điều đó (hành vi nền của ghi chú).
func TestUnaddressedNoteWithoutAnswer(t *testing.T) {
	h := newHarness(t)
	id, cmd := stopAtFinalizeWithMedium(t, h)
	h.cfg.Eval.TestCommand = &cmd // người xác nhận lệnh
	res := h.resumeDo(id)
	if res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v", res)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), unaddressedMsg) || len(res.UnaddressedFindings) != 1 {
		t.Fatalf("ghi chú phải nêu phát hiện chưa được xử lý: %v / %+v", res.Notes, res.UnaddressedFindings)
	}
}

// Dừng ở finalize với phát hiện medium open; `--fix-round` bị từ chối (gợi ý --answer); `--answer` chạy lại b-feat kèm phát hiện, b-feat
// kết thúc bình thường thì phát hiện thành fixed-unverified và ghi chú hoàn tất không còn nói "chưa được vòng sửa nào xử lý".
func TestAnswerSendsNonBlockingFindingsAndMarksThemFixed(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	id, cmd := stopAtFinalizeWithMedium(t, h)
	findingID := id + ".1"

	// --fix-round: từ chối, thông báo gợi ý --answer.
	_, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, FixRound: true})
	if err == nil || !strings.Contains(err.Error(), "--answer") || !strings.Contains(err.Error(), findingID) {
		t.Fatalf("--fix-round phải bị từ chối kèm gợi ý --answer nêu phát hiện %s: %v", findingID, err)
	}
	if h.countCalls(StepFeat) != 1 {
		t.Fatalf("bị từ chối thì không chạy agent: %v", h.calls)
	}

	// --answer: b-feat chạy lại, đề bài nêu phát hiện không chặn.
	res, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, Answer: "sửa phát hiện " + findingID})
	if err != nil {
		t.Fatalf("--answer phải được nhận: %v", err)
	}
	if h.countCalls(StepFeat) != 2 {
		t.Fatalf("--answer phải chạy lại b-feat: %v", h.calls)
	}
	p := h.prompts[StepFeat]
	for _, want := range []string{"sửa phát hiện " + findingID, "[" + findingID + "]", "thiếu kiểm tra rỗng", "app.txt không xử lý chuỗi rỗng"} {
		if !strings.Contains(p, want) {
			t.Errorf("đề bài b-feat thiếu %q:\n%s", want, p)
		}
	}
	if res.Status != task.StatusBlocked {
		t.Fatalf("lệnh vẫn chưa xác nhận: phải dừng lại ở finalize: %+v", res)
	}
	st := h.load(id).State
	if st.AnswerFixedRound != 1 || st.AnswerSentRound != 0 {
		t.Fatalf("AnswerFixedRound=%d AnswerSentRound=%d, muốn 1 và 0", st.AnswerFixedRound, st.AnswerSentRound)
	}
	vs, err := ViewFindings(h.load(id))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if v.Finding.ID == findingID && v.Status != task.StatusFixedUnverified {
			t.Errorf("phát hiện %s: %q, muốn fixed-unverified", v.Finding.ID, v.Status)
		}
	}

	// Người xác nhận lệnh rồi resume: done, ghi chú không còn kêu phát hiện chưa được xử lý.
	h.cfg.Eval.TestCommand = &cmd
	res = h.resumeDo(id)
	if res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v", res)
	}
	if n := strings.Join(res.Notes, "\n"); strings.Contains(n, unaddressedMsg) {
		t.Errorf("ghi chú không được nói phát hiện chưa được xử lý:\n%s", n)
	}
	if len(res.UnaddressedFindings) != 0 {
		t.Errorf("UnaddressedFindings: %+v", res.UnaddressedFindings)
	}
}
