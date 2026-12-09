package task

import (
	"strings"
	"testing"
	"time"
)

// Vòng review sau vòng sửa ghi checks cho phát hiện vòng trước: ID chuẩn hoá theo review.json, phát hiện chưa sửa được mang sang vòng
// mới (Carries, cùng mức nên vẫn chặn), thiếu kết luận cho phát hiện bắt buộc là lỗi đầu vào.
func TestResolveChecksCarriesNotFixed(t *testing.T) {
	s := newStore(t)
	tk, _ := s.Create(Ticket{Goal: "g"}, State{}, time.Now())
	r1 := Submission{Summary: "s", Findings: []Finding{
		{Kind: "bug", Severity: "high", Title: "a", Evidence: "e1", Repro: "app.txt:1"},
		{Kind: "bug", Severity: "high", Title: "b", Evidence: "e2", Repro: "app.txt:1"},
		{Kind: "risk", Severity: "medium", Title: "c", Evidence: "e3"},
	}}
	if _, err := tk.AddRound(r1, "agent", "", "t"); err != nil {
		t.Fatal(err)
	}
	id := tk.State.ID
	rev, _ := tk.LoadReview()
	required := rev.Last().Blocking()

	sub, errs := ParseSubmission([]byte(`{"summary":"x","findings":[],"checks":[{"finding":"`+strings.ToLower(id)+`.1","fixed":true,"evidence":"app.txt:3"}]}`), t.TempDir())
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if errs := rev.ResolveChecks(&sub, required); len(errs) != 1 || !strings.Contains(errs[0], id+".2") {
		t.Fatalf("thiếu kết luận cho .2 phải báo lỗi: %v", errs)
	}

	sub, errs = ParseSubmission([]byte("summary: x\nfindings: []\nchecks:\n  - finding: "+id+".1\n    fixed: true\n    evidence: app.txt:3\n  - finding: "+id+".2\n    fixed: false\n    evidence: vẫn sai ở app.txt:1\n"), t.TempDir())
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if errs := rev.ResolveChecks(&sub, required); len(errs) > 0 {
		t.Fatal(errs)
	}
	sub.Recheck = true
	r2, err := tk.AddRound(sub, "agent", "", "t")
	if err != nil {
		t.Fatal(err)
	}
	if !r2.Recheck || len(r2.Findings) != 1 || r2.Findings[0].Carries != id+".2" || !r2.Findings[0].Blocking() || len(r2.Blocking()) != 1 {
		t.Fatalf("vòng 2 phải mang .2 sang thành phát hiện chặn: %+v", r2)
	}

	rev, _ = tk.LoadReview()
	st := FindingStatuses(rev, Outcomes{}, 1, 0)
	want := map[string]string{id + ".1": StatusVerifiedFixed, id + ".2": StatusNotFixed, id + ".3": StatusOpen, r2.Findings[0].ID: StatusOpen}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("%s: %q, muốn %q (%v)", k, st[k], v, st)
		}
	}
	if md := RenderReview(rev); !strings.Contains(md, "review xác nhận") || !strings.Contains(md, "Mang sang từ: "+id+".2") {
		t.Fatalf("review.md thiếu vòng xác nhận:\n%s", md)
	}
}

func TestParseSubmissionChecksValidation(t *testing.T) {
	_, errs := ParseSubmission([]byte(`{"summary":"x","findings":[],"checks":[{"finding":"","evidence":""},{"finding":"A.1","fixed":true,"evidence":"x"},{"finding":"a.1","fixed":false,"evidence":"y"}]}`), t.TempDir())
	all := strings.Join(errs, "\n")
	for _, want := range []string{"checks[0].finding", "checks[0].fixed", "checks[0].evidence", "checks[2].finding: a.1 đã có kết luận"} {
		if !strings.Contains(all, want) {
			t.Errorf("thiếu lỗi %q:\n%s", want, all)
		}
	}
}

// Trạng thái: phát hiện nghiêm trọng đã qua vòng sửa mà chưa review lại là fixed-unverified; phát hiện không chặn (không được gửi
// cho vòng sửa) vẫn open; kết cục người đặt thắng mọi suy luận.
func TestFindingStatusesFixedUnverified(t *testing.T) {
	rev := &Review{Rounds: []ReviewRound{{Round: 1, Findings: []Finding{
		{ID: "T.1", Kind: "bug", Severity: "high"},
		{ID: "T.2", Kind: "bug", Severity: "medium"},
		{ID: "T.3", Kind: "bug", Severity: "critical"},
		{ID: "T.4", Kind: "bug", Severity: "high"},
	}}}}
	out := Outcomes{Records: []OutcomeRecord{{Finding: "T.3", Outcome: OutcomeRejected}, {Finding: "T.4", Outcome: OutcomeFixed, Commit: "c"}}}
	if st := FindingStatuses(rev, out, 0, 0); st["T.1"] != StatusOpen {
		t.Fatalf("chưa có vòng sửa: %v", st)
	}
	st := FindingStatuses(rev, out, 1, 0)
	want := map[string]string{"T.1": StatusFixedUnverified, "T.2": StatusOpen, "T.3": StatusWontfix, "T.4": StatusFixed}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("%s: %q, muốn %q", k, st[k], v)
		}
	}
}

// Lượt b-feat chạy theo --answer đã nhận phát hiện của vòng ≤ AnswerFixedRound: phát hiện medium trở lên (kể cả không chặn) thành
// fixed-unverified; phát hiện thấp, vòng sau và kết cục người đặt không bị đổi.
func TestFindingStatusesAnswerFixedRound(t *testing.T) {
	rev := &Review{Rounds: []ReviewRound{
		{Round: 1, Findings: []Finding{
			{ID: "T.1", Kind: "bug", Severity: "medium"},
			{ID: "T.2", Kind: "suggestion", Severity: "high"},
			{ID: "T.3", Kind: "bug", Severity: "low"},
			{ID: "T.4", Kind: "bug", Severity: "medium"},
		}},
		{Round: 2, Findings: []Finding{{ID: "T.5", Kind: "bug", Severity: "medium"}}},
	}}
	out := Outcomes{Records: []OutcomeRecord{{Finding: "T.4", Outcome: OutcomeRejected, Reason: "không sửa"}}}
	if st := FindingStatuses(rev, out, 0, 0); st["T.1"] != StatusOpen || st["T.2"] != StatusOpen {
		t.Fatalf("chưa có lượt --answer: %v", st)
	}
	st := FindingStatuses(rev, out, 0, 1)
	want := map[string]string{"T.1": StatusFixedUnverified, "T.2": StatusFixedUnverified, "T.3": StatusOpen, "T.4": StatusWontfix, "T.5": StatusOpen}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("%s: %q, muốn %q (%v)", k, st[k], v, st)
		}
	}
	if st := FindingStatuses(rev, out, 0, 2); st["T.5"] != StatusFixedUnverified {
		t.Errorf("vòng 2 ≤ 2: %v", st)
	}
}
