package workflow

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
)

// Cổng cỡ kế hoạch của luồng B′: Bint đo việc (TSK) và tệp nêu trong plan.md/tasks.md; ngưỡng dựa trên workflow.small_plan_max_files
// (> 3× ngưỡng tệp hoặc > 2× ngưỡng việc là lớn). Trước đây nhánh B′ không đo gì nên mọi kế hoạch B′ là "nhỏ".

// bpSizeDocs dựng bộ tài liệu B′ gọn: 2 AC, nTSK dòng TSK (xen kẽ AC-1/AC-2) và plan.md nêu từng tệp trong files bằng backtick.
func bpSizeDocs(nTSK int, files []string) map[string]string {
	docs := leanDocs("app.txt ghi v2", "done.txt tồn tại")
	var plan, tsk strings.Builder
	plan.WriteString("# Kế hoạch\nHướng làm: sửa các tệp sau.\n")
	for _, f := range files {
		plan.WriteString("- `" + f + "`\n")
	}
	for i := 1; i <= nTSK; i++ {
		ac := i%2 + 1
		fmt.Fprintf(&tsk, "- [ ] TSK-%d [AC-%d]: làm việc %d — xong khi: `go test ./internal/x` đạt\n", i, ac, i)
	}
	docs["plan"], docs["tasks"] = plan.String(), tsk.String()
	return docs
}

// bpSizeFiles trả n đường dẫn tệp khác nhau (kèm app.txt, done.txt của b-feat giả để scope khớp).
func bpSizeFiles(n int) []string {
	out := []string{"app.txt", "done.txt"}
	for i := len(out); i < n; i++ {
		out = append(out, fmt.Sprintf("internal/pkg%d/f%d.go", i, i))
	}
	return out[:max(n, 2)]
}

// bpSizeHarness: B′, b-req ghi bộ tài liệu của bpSizeDocs(nTSK, bpSizeFiles(nFiles)); phạm vi phiếu gồm mọi tệp đó.
func bpSizeHarness(t *testing.T, nTSK, nFiles int) *harness {
	t.Helper()
	h := newHarness(t)
	h.cfg.Workflow.Variant = config.VariantBPrime
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step != StepReq {
			return h.happy(ctx, step, e, id)
		}
		files := bpSizeFiles(nFiles)
		if _, _, err := e.SetTicket(id, TicketEdit{ClearCriteria: true, Criteria: []string{"app.txt ghi v2", "done.txt tồn tại"}, Allow: files}); err != nil {
			return err
		}
		for n, body := range bpSizeDocs(nTSK, files) {
			if _, _, err := e.WriteArtifact(id, n, body); err != nil {
				return err
			}
		}
		return nil
	}
	return h
}

// Kế hoạch B′ lớn (10 việc, > 15 tệp): tác vụ dừng large_plan trước b-feat; resume chạy b-feat (không chạy lại b-req). Cả `bint run` lẫn driver session.
func TestBPrimeLargePlanStopsBeforeFeat(t *testing.T) {
	ctx := context.Background()
	const nTSK, nFiles = 10, 18

	t.Run("process", func(t *testing.T) {
		h := bpSizeHarness(t, nTSK, nFiles)
		r := h.runner()
		res, err := r.Run(ctx, RunOptions{Workflow: StepDo, Request: vagueGoalReq})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != task.StatusBlocked || res.ReasonCode != task.CodeLargePlan || slicesHas(h.calls, StepFeat) {
			t.Fatalf("phải blocked large_plan trước b-feat: %s code=%s calls=%v (%s)", res.Status, res.ReasonCode, h.calls, res.Reason)
		}
		checkLargeReason(t, "B′ lớn", res.Reason, []string{"18 tệp", "vượt ngưỡng 15", "workflow.small_plan_max_files = 5", "depends_on"})
		if tk := loadTask(t, h, res.TaskID); !task.IsBPrime(tk) {
			t.Fatal("tác vụ phải chạy luồng B′")
		}
		res2, err := r.Run(ctx, RunOptions{Workflow: StepDo, TaskRef: res.TaskID, Resume: true})
		if err != nil {
			t.Fatal(err)
		}
		if !slicesHas(h.calls, StepFeat) || count(h.calls, StepReq) != 1 || res2.Status != task.StatusDone {
			t.Fatalf("resume phải chạy b-feat, không chạy lại b-req: %s calls=%v (%s)", res2.Status, h.calls, res2.Reason)
		}
	})

	t.Run("session", func(t *testing.T) {
		h := bpSizeHarness(t, nTSK, nFiles)
		r := h.runner()
		tk := h.newSession(r, NewTaskOptions{Request: vagueGoalReq})
		if !task.IsBPrime(tk) {
			t.Fatal("tác vụ phải chạy luồng B′")
		}
		steps, last := h.drive(r, tk.State.ID, false)
		if last.Action != ActionBlocked || strings.Join(steps, ",") != StepReq {
			t.Fatalf("phải blocked sau b-req: steps=%v last=%+v", steps, last)
		}
		checkLargeReason(t, "B′ lớn (session)", last.Reason, []string{"18 tệp", "depends_on"})
		steps2, last2 := h.drive(r, tk.State.ID, true)
		if !slicesHas(steps2, StepFeat) || last2.Action != ActionDone || count(h.calls, StepReq) != 1 {
			t.Fatalf("resume phải chạy b-feat rồi done: %v %+v calls=%v", steps2, last2, h.calls)
		}
	})

	t.Run("nhiều việc ít tệp", func(t *testing.T) {
		h := bpSizeHarness(t, 11, 3)
		res, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, Request: vagueGoalReq})
		if err != nil {
			t.Fatal(err)
		}
		if res.ReasonCode != task.CodeLargePlan || slicesHas(h.calls, StepFeat) {
			t.Fatalf("11 việc (> 2×5) phải dừng large_plan: %s code=%s calls=%v", res.Status, res.ReasonCode, h.calls)
		}
		checkLargeReason(t, "B′ nhiều việc", res.Reason, []string{"11 việc", "vượt ngưỡng 10"})
		if strings.Contains(res.Reason, "tệp nêu trong") {
			t.Errorf("3 tệp không được báo vượt ngưỡng tệp: %s", res.Reason)
		}
	})
}

// Kế hoạch B′ nhỏ (2 việc, 3 tệp) chạy b-feat ngay; ghi chú nêu số đo và ngưỡng, không nhắc nhóm bề mặt hay kết luận của b-req.
func TestBPrimeSmallPlanRunsFeatWithMeasuredNote(t *testing.T) {
	h := bpSizeHarness(t, 2, 3)
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq})
	if err != nil {
		t.Fatal(err)
	}
	if !slicesHas(h.calls, StepFeat) || res.Status != task.StatusDone {
		t.Fatalf("kế hoạch nhỏ phải chạy b-feat ngay: %s calls=%v (%s)", res.Status, h.calls, res.Reason)
	}
	notes := strings.Join(res.Notes, "\n")
	for _, want := range []string{"cỡ kế hoạch: nhỏ", "luồng B′: 2 việc, 3 tệp", "> 10 việc", "> 15 tệp", "small_plan_max_files = 5"} {
		if !strings.Contains(notes, want) {
			t.Errorf("ghi chú thiếu %q: %s", want, notes)
		}
	}
	for _, bad := range []string{"nhóm bề mặt", "kết luận của b-req"} {
		if strings.Contains(notes, bad) {
			t.Errorf("ghi chú B′ không được nhắc %q: %s", bad, notes)
		}
	}
}

// planSizeReasons của B′ trực tiếp: ngưỡng biên, small_plan_max_files <= 0 không đo, đường dẫn bảo vệ vẫn là lý do.
func TestBPrimePlanSizeReasons(t *testing.T) {
	ctx := context.Background()
	reasons := func(t *testing.T, h *harness, docs map[string]string) []string {
		t.Helper()
		r := h.runner()
		tk, _, err := r.Env.NewTask(ctx, NewTaskOptions{Request: vagueGoalReq})
		if err != nil {
			t.Fatal(err)
		}
		if !task.IsBPrime(tk) {
			t.Fatal("tác vụ phải chạy luồng B′")
		}
		for n, body := range docs {
			if _, _, err := r.Env.WriteArtifact(tk.State.ID, n, body); err != nil {
				t.Fatal(err)
			}
		}
		return r.planSizeReasons(loadTask(t, h, tk.State.ID))
	}
	newH := func(t *testing.T) *harness {
		h := newHarness(t)
		h.cfg.Workflow.Variant = config.VariantBPrime
		h.cfg.Limits.ProtectedPaths = []string{"migrations/**"}
		return h
	}

	t.Run("đúng ngưỡng vẫn nhỏ", func(t *testing.T) {
		if why := reasons(t, newH(t), bpSizeDocs(10, bpSizeFiles(15))); len(why) != 0 {
			t.Errorf("10 việc, 15 tệp (= ngưỡng) phải nhỏ: %v", why)
		}
	})
	t.Run("vượt một tệp là lớn", func(t *testing.T) {
		why := reasons(t, newH(t), bpSizeDocs(10, bpSizeFiles(16)))
		if len(why) == 0 || !strings.Contains(why[0], "16 tệp") {
			t.Errorf("16 tệp phải là lớn: %v", why)
		}
	})
	t.Run("ngưỡng nhỏ hơn", func(t *testing.T) {
		h := newH(t)
		h.cfg.Workflow.SmallPlanMaxFiles = 1 // ngưỡng B′: 3 tệp, 2 việc
		why := reasons(t, h, bpSizeDocs(3, bpSizeFiles(4)))
		if len(why) < 2 || !strings.Contains(strings.Join(why, ";"), "3 việc") || !strings.Contains(strings.Join(why, ";"), "4 tệp") {
			t.Errorf("3 việc và 4 tệp vượt ngưỡng 2/3: %v", why)
		}
	})
	t.Run("ngưỡng 0 không đo", func(t *testing.T) {
		h := newH(t)
		h.cfg.Workflow.SmallPlanMaxFiles = 0
		if why := reasons(t, h, bpSizeDocs(30, bpSizeFiles(60))); len(why) != 0 {
			t.Errorf("small_plan_max_files = 0 giữ hành vi cũ của B′ (không đo): %v", why)
		}
	})
	t.Run("đường dẫn bảo vệ vẫn là lý do", func(t *testing.T) {
		h := newH(t)
		docs := bpSizeDocs(2, bpSizeFiles(3))
		r := h.runner()
		tk, _, err := r.Env.NewTask(ctx, NewTaskOptions{Request: vagueGoalReq})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.Env.SetTicket(tk.State.ID, TicketEdit{Allow: []string{"migrations/002.sql"}}); err != nil {
			t.Fatal(err)
		}
		for n, body := range docs {
			if _, _, err := r.Env.WriteArtifact(tk.State.ID, n, body); err != nil {
				t.Fatal(err)
			}
		}
		why := r.planSizeReasons(loadTask(t, h, tk.State.ID))
		if len(why) != 1 || !strings.Contains(why[0], "bảo vệ") || !strings.Contains(why[0], "migrations/**") {
			t.Errorf("phải có đúng lý do đường dẫn bảo vệ: %v", why)
		}
	})
}

func slicesHas(xs []string, s string) bool { return count(xs, s) > 0 }
