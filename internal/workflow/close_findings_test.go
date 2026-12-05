package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
)

// Phiếu sửa lập từ phát hiện (`task new --from-findings`) done ở finalize thì phát hiện gốc được đánh dấu fixed kèm phiếu và commit, nhưng
// chỉ khi chắc chắn: phiếu do người lập, có commit thật chứa đường dẫn của phát hiện, không có lát đã bỏ (ops_findings.go).

// reviewJSON dựng một vòng review gồm các phát hiện suggestion/low, mỗi cái trỏ vào một đường dẫn ("" = không nêu đường dẫn).
func reviewJSON(paths ...string) []byte {
	var fs []string
	for i, p := range paths {
		f := `{"kind":"suggestion","severity":"low","title":"phát hiện ` + string(rune('A'+i)) + `","evidence":"e"`
		if p != "" {
			f += `,"path":"` + p + `","lines":"1"`
		}
		fs = append(fs, f+"}")
	}
	return []byte(`{"summary":"lỗi","findings":[` + strings.Join(fs, ",") + `]}`)
}

// cfFixture là harness có hai tệp để phát hiện trỏ tới (app.txt do b-feat sửa, other.txt thì không) và done.txt sẵn có cho lệnh kiểm chứng.
func cfFixture(t *testing.T, commit string) *harness {
	h := commitHarness(t)
	h.cfg.Workflow.Commit = commit
	h.write("done.txt", "ok\n")
	h.write("other.txt", "o\n")
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "thêm tệp")
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		switch step {
		case StepFeat:
			return writeAt(e.Root, "app.txt", "v2\n")
		case StepReview:
			_, _, err := e.SubmitReview(id, []byte(`{"summary":"ổn","findings":[]}`))
			return err
		}
		return nil
	}
	return h
}

// cfSource lập phiếu nguồn có các phát hiện trỏ vào paths; trả ID phát hiện.
func cfSource(t *testing.T, h *harness, r *Runner, paths ...string) (*task.Task, []string) {
	t.Helper()
	src := h.newDo(r, NewTaskOptions{Request: "tác vụ nguồn"})
	if _, _, err := r.SubmitReview(src.State.ID, reviewJSON(paths...)); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range paths {
		ids = append(ids, src.State.ID+"."+string(rune('1'+i)))
	}
	return src, ids
}

func findingOutcome(t *testing.T, h *harness, id string) task.OutcomeRecord {
	t.Helper()
	tid, _ := task.SplitFindingID(id)
	out, err := loadTask(t, h, tid).LoadOutcomes()
	if err != nil {
		t.Fatal(err)
	}
	return out.Effective(id)
}

func wantOutcome(t *testing.T, h *harness, id, want string) {
	t.Helper()
	if o := findingOutcome(t, h, id); o.Outcome != want {
		t.Fatalf("phát hiện %s: %+v, muốn %s", id, o, want)
	}
}

func notesOf(res *Result) string { return strings.Join(res.Notes, "\n") }

func TestFinalizeMarksSourceFindingsFixed(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	src, ids := cfSource(t, h, r, "app.txt", "app.txt", "app.txt", "")
	f1, f2, f3, f4 := ids[0], ids[1], ids[2], ids[3]
	ctx := context.Background()
	if _, err := r.SetFindingOutcome(ctx, []string{f3}, task.OutcomeDeferred, "", "để sau"); err != nil {
		t.Fatal(err)
	}
	fix := h.newDo(r, NewTaskOptions{FromFindings: []string{f1, f2, f3, f4}})
	if !fix.State.FromFindingsByHuman {
		t.Fatal("phiếu do người lập phải có FromFindingsByHuman")
	}
	// Người bác bỏ phát hiện 2 sau khi lập phiếu: Bint không đụng kết cục đã đóng.
	if _, err := r.SetFindingOutcome(ctx, []string{f2}, task.OutcomeRejected, "", "không phải lỗi"); err != nil {
		t.Fatal(err)
	}
	res := h.runDone(r, fix.State.ID)
	if res.Commit == nil || res.Commit.SHA == "" {
		t.Fatalf("phiếu phải tự commit: notes=%v", res.Notes)
	}
	// f1 (open), f3 (deferred) và f4 (không nêu đường dẫn) được đóng, kèm commit và phiếu.
	for _, id := range []string{f1, f3, f4} {
		o := findingOutcome(t, h, id)
		if o.Outcome != task.OutcomeFixed || o.Commit != res.Commit.SHA || !strings.Contains(o.Reason, fix.State.ID) {
			t.Fatalf("phát hiện %s: %+v (commit phiếu %s)", id, o, res.Commit.SHA)
		}
	}
	if o := findingOutcome(t, h, f2); o.Outcome != task.OutcomeRejected || o.Reason != "không phải lỗi" {
		t.Fatalf("phát hiện đã rejected bị đụng: %+v", o)
	}
	if n := notesOf(res); !strings.Contains(n, "Đã đánh dấu 3 phát hiện là đã sửa: "+f1+", "+f3+", "+f4) || strings.Contains(n, "Giữ ") {
		t.Fatalf("ghi chú: %v", res.Notes)
	}

	// Idempotent, và đây là việc của Bint nên không cần là người: chạy lại (cả từ Env của agent) không ghi thêm.
	before, _ := loadTask(t, h, src.State.ID).LoadOutcomes()
	agent := *r.Env
	agent.Human = false
	c := agent.closeSourceFindings(ctx, loadTask(t, h, fix.State.ID), res.Commit.SHA)
	if len(c.marked) != 0 || len(c.kept) != 0 || len(c.warns) != 0 {
		t.Fatalf("lần hai phải không làm gì: %+v", c)
	}
	after, _ := loadTask(t, h, src.State.ID).LoadOutcomes()
	if len(after.Records) != len(before.Records) {
		t.Fatalf("bản ghi tăng: %d → %d", len(before.Records), len(after.Records))
	}
}

// Huỷ phiếu sửa bằng đường thật (SetStatus cancelled) thì phát hiện gốc vẫn open.
func TestCancelledFixTaskLeavesSourceFindingsOpen(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	src, ids := cfSource(t, h, r, "app.txt", "app.txt")
	fix := h.newDo(r, NewTaskOptions{FromFindings: ids})
	if _, _, err := r.SetStatus(context.Background(), fix.State.ID, task.StatusCancelled, TransitionOptions{Reason: "bỏ"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		wantOutcome(t, h, id, task.OutcomeOpen)
	}
	if out, _ := loadTask(t, h, src.State.ID).LoadOutcomes(); len(out.Records) != 0 {
		t.Fatalf("không được ghi gì: %+v", out.Records)
	}
}

// Phiếu do agent lập: phát hiện giữ mở, ghi chú gợi ý lệnh của người.
func TestAgentCreatedFixTaskKeepsFindingsOpen(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	_, ids := cfSource(t, h, r, "app.txt")
	agent := h.runner()
	agent.Env.Human = false
	fix := h.newDo(agent, NewTaskOptions{FromFindings: ids})
	if fix.State.FromFindingsByHuman {
		t.Fatal("phiếu do agent lập không được mang FromFindingsByHuman")
	}
	res := h.runDone(r, fix.State.ID)
	wantOutcome(t, h, ids[0], task.OutcomeOpen)
	n := notesOf(res)
	if !strings.Contains(n, "Giữ 1 phát hiện còn mở (phiếu do agent lập") || !strings.Contains(n, "bint findings set fixed "+ids[0]+" --commit "+res.Commit.SHA) {
		t.Fatalf("ghi chú: %v", res.Notes)
	}
}

// Commit không chứa đường dẫn của phát hiện thì phát hiện đó giữ mở (kèm lệnh); phát hiện có đường dẫn trong commit vẫn đóng.
func TestFinalizeKeepsFindingWhenCommitMissesItsPath(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	_, ids := cfSource(t, h, r, "app.txt", "other.txt")
	fix := h.newDo(r, NewTaskOptions{FromFindings: ids})
	res := h.runDone(r, fix.State.ID)
	wantOutcome(t, h, ids[0], task.OutcomeFixed)
	wantOutcome(t, h, ids[1], task.OutcomeOpen)
	if n := notesOf(res); !strings.Contains(n, "không đụng đường dẫn của phát hiện): "+ids[1]) || !strings.Contains(n, "bint findings set fixed "+ids[1]+" --commit "+res.Commit.SHA) {
		t.Fatalf("ghi chú: %v", res.Notes)
	}
}

// Không có commit (workflow.commit: off): không đóng gì (fixed cần commit), mọi phát hiện nằm trong ghi chú kèm lệnh của người.
func TestFinalizeKeepsFindingsWithoutCommit(t *testing.T) {
	h := cfFixture(t, config.CommitOff)
	r := h.runner()
	_, ids := cfSource(t, h, r, "app.txt", "app.txt")
	fix := h.newDo(r, NewTaskOptions{FromFindings: ids})
	res := h.runDone(r, fix.State.ID)
	if res.Commit != nil {
		t.Fatalf("không được commit: %+v", res.Commit)
	}
	for _, id := range ids {
		wantOutcome(t, h, id, task.OutcomeOpen)
	}
	if n := notesOf(res); !strings.Contains(n, "Giữ 2 phát hiện còn mở (phiếu chưa có commit") || !strings.Contains(n, "--commit <sha>") {
		t.Fatalf("ghi chú: %v", res.Notes)
	}
}

// Phát hiện của nhiều phiếu nguồn: mỗi sổ kết cục được ghi đúng phần của nó.
func TestFinalizeMarksFindingsOfSeveralSources(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	_, ids1 := cfSource(t, h, r, "app.txt")
	_, ids2 := cfSource(t, h, r, "app.txt", "app.txt")
	all := append(append([]string{}, ids1...), ids2...)
	fix := h.newDo(r, NewTaskOptions{FromFindings: all})
	res := h.runDone(r, fix.State.ID)
	for _, id := range all {
		if o := findingOutcome(t, h, id); o.Outcome != task.OutcomeFixed || o.Commit != res.Commit.SHA {
			t.Fatalf("phát hiện %s: %+v", id, o)
		}
	}
	if !strings.Contains(notesOf(res), "Đã đánh dấu 3 phát hiện là đã sửa") {
		t.Fatalf("ghi chú: %v", res.Notes)
	}
}

// Phiếu có lát đã bỏ thì không tự đóng dù có commit hợp lệ.
func TestFinalizeKeepsFindingsWhenSliceDiscarded(t *testing.T) {
	h := cfFixture(t, config.CommitAuto)
	r := h.runner()
	_, ids := cfSource(t, h, r, "app.txt")
	fix := h.newDo(r, NewTaskOptions{FromFindings: ids})
	res := h.runDone(r, fix.State.ID)
	// Phát hiện đã đóng ở lượt chạy trên: lập phát hiện mới, trỏ phiếu done vào nó và gắn lát đã bỏ.
	_, ids2 := cfSource(t, h, r, "app.txt")
	dt, err := h.tasks.Update(fix.State.ID, r.now(), func(tk *task.Task) error {
		tk.State.FromFindings = ids2
		tk.State.Slices = []task.Slice{{N: 1, Status: task.SliceDiscarded}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := r.closeSourceFindings(context.Background(), dt, res.Commit.SHA)
	if len(c.marked) != 0 || len(c.kept) != 1 || !strings.Contains(c.kept[0].reason, "lát đã bỏ") {
		t.Fatalf("kết quả: %+v", c)
	}
	wantOutcome(t, h, ids2[0], task.OutcomeOpen)
}
