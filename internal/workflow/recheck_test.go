package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/task"
)

// Mục 5 (phase 3 cestlavie): sau vòng sửa duy nhất của đường nhanh/B′, phát hiện nghiêm trọng của review vòng 1 phải được một lượt
// review xác nhận hẹp kiểm lại (checks: đã sửa / chưa sửa, cộng hồi quy mới), và mỗi phát hiện có trạng thái riêng trong JSON.

const highJSON = `{"kind":"bug","severity":"high","title":"sai %d","path":"app.txt","lines":"1","evidence":"v2 sai","repro":"app.txt:1"}`
const mediumJSON = `{"kind":"risk","severity":"medium","title":"chưa gọn %d","path":"app.txt","lines":"1","evidence":"đặt tên"}`

// recheckReview: review vòng 1 ghi nHigh phát hiện high và nMedium medium; vòng 2 (xác nhận) ghi checks theo fixed (ID vòng 1 → đã
// sửa?) và các phát hiện mới extra. prompts giữ đề bài của từng vòng review.
func (h *harness) recheckReview(nHigh, nMedium int, fixed func(n int) bool, extra []string, prompts *[]string) func(context.Context, string, *Env, string) error {
	rounds := 0
	return func(ctx context.Context, step string, e *Env, id string) error {
		if step != StepReview {
			return h.happy(ctx, step, e, id)
		}
		rounds++
		*prompts = append(*prompts, h.prompts[StepReview])
		if rounds == 1 {
			var fs []string
			for i := 1; i <= nHigh; i++ {
				fs = append(fs, fmt.Sprintf(highJSON, i))
			}
			for i := 1; i <= nMedium; i++ {
				fs = append(fs, fmt.Sprintf(mediumJSON, i))
			}
			_, _, err := e.SubmitReview(id, []byte(`{"summary":"x","findings":[`+strings.Join(fs, ",")+`]}`))
			return err
		}
		tk, err := e.Tasks.Load(id)
		if err != nil {
			return err
		}
		var cs []string
		if rounds == 2 {
			for i := 1; i <= nHigh; i++ {
				cs = append(cs, fmt.Sprintf(`{"finding":"%s.%d","fixed":%t,"evidence":"app.txt:1"}`, tk.State.ID, i, fixed(i)))
			}
		}
		var fs []string
		if rounds == 2 {
			fs = extra
		}
		_, _, err = e.SubmitReview(id, []byte(`{"summary":"kiểm lại","findings":[`+strings.Join(fs, ",")+`],"checks":[`+strings.Join(cs, ",")+`]}`))
		return err
	}
}

func findingStatus(t *testing.T, h *harness, id string) map[string]string {
	t.Helper()
	views, err := ViewFindings(loadTask(t, h, id))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, v := range views {
		out[v.Finding.ID] = v.Status
	}
	return out
}

func TestFastPathRecheckAfterFixRoundVerifiesFindings(t *testing.T) {
	h := newHarness(t)
	var prompts []string
	h.behave = h.recheckReview(2, 1, func(int) bool { return true }, nil, &prompts)
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: fastReq, Fast: true})
	if err != nil || res.Status != task.StatusDone || strings.Join(h.calls, ",") != "b-feat,b-review,b-feat,b-review" {
		t.Fatalf("phải b-feat → b-review → b-feat (sửa) → b-review xác nhận → done: %+v %v calls=%v", res, err, h.calls)
	}
	id := res.TaskID
	if len(prompts) != 2 {
		t.Fatalf("hai vòng review: %d", len(prompts))
	}
	p := prompts[1]
	for _, want := range []string{"Review xác nhận", id + ".1", id + ".2", "checks", "hồi quy"} {
		if !strings.Contains(p, want) {
			t.Errorf("đề bài review xác nhận thiếu %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, id+".3") {
		t.Errorf("review xác nhận chỉ kiểm phát hiện nghiêm trọng, không nêu medium .3:\n%s", p)
	}
	rev, _ := loadTask(t, h, id).LoadReview()
	if last := rev.Last(); last == nil || last.Round != 2 || !last.Recheck {
		t.Fatalf("vòng 2 phải là vòng xác nhận: %+v", last)
	}
	st := findingStatus(t, h, id)
	if st[id+".1"] != task.StatusVerifiedFixed || st[id+".2"] != task.StatusVerifiedFixed || st[id+".3"] != task.StatusOpen {
		t.Fatalf("trạng thái: %v", st)
	}
	// Medium không được vòng sửa nào nhắm tới: kết quả cuối liệt kê rõ.
	if len(res.UnaddressedFindings) != 1 || res.UnaddressedFindings[0].ID != id+".3" || res.UnaddressedFindings[0].Status != task.StatusOpen {
		t.Fatalf("unaddressed_findings: %+v", res.UnaddressedFindings)
	}
	notes := strings.Join(res.Notes, "\n")
	for _, want := range []string{"review xác nhận", id + ".3"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes thiếu %q:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "chưa được review lại") {
		t.Errorf("đã review xác nhận thì không còn ghi chú 'chưa được review lại':\n%s", notes)
	}
}

// Review xác nhận thấy một phát hiện chưa sửa: không có vòng sửa tự động nào nữa (đường nhanh một vòng sửa), dừng với ba lựa chọn; phát
// hiện chưa sửa được mang sang vòng 2 nên open_findings và đề bài --fix-round thấy nó.
func TestFastPathRecheckNotFixedBlocksWithChoices(t *testing.T) {
	h := newHarness(t)
	var prompts []string
	h.behave = h.recheckReview(2, 0, func(n int) bool { return n == 1 }, nil, &prompts)
	r := h.runner()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: fastReq, Fast: true})
	if err != nil || res.Status != task.StatusBlocked || strings.Join(h.calls, ",") != "b-feat,b-review,b-feat,b-review" {
		t.Fatalf("phải dừng sau review xác nhận: %+v %v calls=%v", res, err, h.calls)
	}
	id := res.TaskID
	for _, want := range []string{"review xác nhận", id + ".2", "--accept", "--fix-round"} {
		if !strings.Contains(res.Reason, want) {
			t.Errorf("lý do thiếu %q: %s", want, res.Reason)
		}
	}
	if len(res.Choices) != 3 || !loadTask(t, h, id).State.ReviewExhausted {
		t.Fatalf("phải có ba lựa chọn: %v", res.Choices)
	}
	st := findingStatus(t, h, id)
	if st[id+".1"] != task.StatusVerifiedFixed || st[id+".2"] != task.StatusNotFixed || st[id+".3"] != task.StatusOpen {
		t.Fatalf("trạng thái: %v", st)
	}
	if len(res.OpenFindings) != 1 || res.OpenFindings[0].ID != id+".3" || res.OpenFindings[0].Status != task.StatusOpen {
		t.Fatalf("open_findings phải là phát hiện mang sang: %+v", res.OpenFindings)
	}
	n := len(h.calls)
	res2, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, FixRound: true})
	if err != nil || strings.Join(h.calls[n:], ",") != "b-feat,b-review" || res2.Status != task.StatusDone {
		t.Fatalf("--fix-round: b-feat rồi b-review thường: %+v %v %v", res2, err, h.calls[n:])
	}
	if p := h.prompts[StepFeat]; !strings.Contains(p, id+".3") {
		t.Errorf("đề bài vòng sửa phải nêu phát hiện mang sang %s.3:\n%s", id, p)
	}
}

// Vòng xác nhận thiếu checks cho phát hiện nghiêm trọng đã sửa: bint task review từ chối (agent ghi lại được), không ghi vòng.
func TestFastPathRecheckRequiresChecks(t *testing.T) {
	h := newHarness(t)
	var prompts []string
	inner := h.recheckReview(1, 0, func(int) bool { return true }, nil, &prompts)
	var rejected error
	reviews := 0
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepReview {
			reviews++
			if reviews == 2 {
				_, _, rejected = e.SubmitReview(id, []byte(`{"summary":"ổn","findings":[]}`))
			}
		}
		return inner(ctx, step, e, id)
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: fastReq, Fast: true})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("%+v %v", res, err)
	}
	if rejected == nil || !strings.Contains(rejected.Error(), "checks") || !strings.Contains(rejected.Error(), res.TaskID+".1") {
		t.Fatalf("vòng xác nhận thiếu checks phải bị từ chối, nêu ID thiếu: %v", rejected)
	}
	if rev, _ := loadTask(t, h, res.TaskID).LoadReview(); len(rev.Rounds) != 2 {
		t.Fatalf("lần gửi bị từ chối không được ghi vòng: %d vòng", len(rev.Rounds))
	}
}

// Trường hợp 3f: kiểm chứng đỏ sau vòng sửa duy nhất → dừng; open_findings không được trình bày phát hiện đã qua vòng sửa như chưa sửa.
func TestFastPathVerifyRedOpenFindingsAreFixedUnverified(t *testing.T) {
	h := fastRedAfterFix(t)
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: fastReq, Fast: true})
	if err != nil || res.Status != task.StatusBlocked {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.OpenFindings) != 1 || res.OpenFindings[0].Status != task.StatusFixedUnverified {
		t.Fatalf("open_findings phải ghi fixed-unverified: %+v", res.OpenFindings)
	}
}

// fastRedAfterFix: đường nhanh, review vòng 1 một phát hiện high, vòng sửa làm đỏ kiểm chứng (xoá done.txt).
func fastRedAfterFix(t *testing.T) *harness {
	h := newHarness(t)
	feats := 0
	rc := h.reviewCounts(1, 0)
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			feats++
			if feats == 2 {
				h.write("app.txt", "v3\n")
				return os.Remove(filepath.Join(h.root, "done.txt"))
			}
		}
		return rc(ctx, step, e, id)
	}
	return h
}

// Mục 6: hết vòng sửa (đây: kiểm chứng đỏ sau vòng sửa duy nhất) là quyết định của người. Agent sửa tay, chạy `bint task verify` (xanh)
// rồi `bint run resume` không cờ thì vẫn phải bị từ chối: chỉ --accept / --fix-round (chỉ người) đi tiếp được.
func TestResumeAfterExhaustedRequiresDecisionEvenWhenVerifyGreen(t *testing.T) {
	h := fastRedAfterFix(t)
	r := h.runner()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: fastReq, Fast: true})
	if err != nil || res.Status != task.StatusBlocked || !loadTask(t, h, res.TaskID).State.ReviewExhausted {
		t.Fatalf("%+v %v", res, err)
	}
	id := res.TaskID
	h.write("done.txt", "ok\n")
	if _, vr, err := r.Verify(context.Background(), id); err != nil || !vr.Verification.Passed {
		t.Fatalf("kiểm chứng tay phải xanh: %+v %v", vr, err)
	}
	n := len(h.calls)
	for _, plain := range []func() error{
		func() error {
			_, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id, Resume: true})
			return err
		},
		func() error {
			_, err := r.Next(context.Background(), NextOptions{TaskRef: id, Resume: true})
			return err
		},
	} {
		err := plain()
		if err == nil || !strings.Contains(err.Error(), "--accept") || !strings.Contains(err.Error(), "--fix-round") {
			t.Fatalf("resume không cờ sau khi hết vòng sửa phải bị từ chối và nêu --accept/--fix-round: %v", err)
		}
	}
	if st := loadTask(t, h, id).State; st.Status != task.StatusBlocked || !st.ReviewExhausted || len(h.calls) != n {
		t.Fatalf("tác vụ phải giữ nguyên blocked chờ người: %s exhausted=%v calls=%v", st.Status, st.ReviewExhausted, h.calls[n:])
	}
	res2, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id, Resume: true, Accept: true})
	if err != nil || res2.Status != task.StatusDone {
		t.Fatalf("--accept của người phải hoàn tất: %+v %v", res2, err)
	}
}
