package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
)

// lines8 dựng tệp 8 dòng "1".."8", thay dòng i (1-based) bằng giá trị trong sub.
func lines8(sub map[int]string) string {
	var sb strings.Builder
	for i := 1; i <= 8; i++ {
		v, ok := sub[i]
		if !ok {
			v = string(rune('0' + i))
		}
		sb.WriteString(v + "\n")
	}
	return sb.String()
}

// landMergeHarness: app.txt (và các tệp thêm) có ở commit mốc; b-feat ghi bản của tác vụ vào worktree, còn "tác vụ
// song song" commit bản khác vào cây gốc trong lúc đó (worktree tách từ HEAD cũ).
func landMergeHarness(t *testing.T, base, wtFiles, rootFiles map[string]string) *harness {
	h := newHarness(t).wtHarness()
	for f, body := range base {
		h.write(f, body)
		h.git("add", f)
	}
	h.git("commit", "-q", "-m", "mốc")
	h.behave = featWrites(h, func(e *Env) error {
		for f, body := range wtFiles {
			if err := writeAt(e.Root, f, body); err != nil {
				return err
			}
		}
		for f, body := range rootFiles {
			if err := writeAt(h.root, f, body); err != nil {
				return err
			}
			h.git("add", f)
		}
		h.git("commit", "-q", "-m", "tác vụ song song")
		return nil
	})
	return h
}

// .3: git apply thường không áp được (cây gốc đã sửa dòng gần đó) nhưng gộp 3-way với Base sạch: tự đưa về, không
// cần --3way, không dấu xung đột, chỉ mục không đổi.
func TestLandAutoThreeWayWhenMergeClean(t *testing.T) {
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil)},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"})},
		map[string]string{"app.txt": lines8(map[int]string{5: "R5"})})
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("phải done (gộp 3-way sạch): %+v %v", res, err)
	}
	if got, want := h.readFile(h.root, "app.txt"), lines8(map[int]string{3: "T3", 5: "R5"}); got != want {
		t.Fatalf("app.txt ở cây gốc:\n%s\nmuốn:\n%s", got, want)
	}
	if h.readFile(h.root, "done.txt") != "ok\n" {
		t.Fatal("tệp sạch phải được áp")
	}
	if out := h.git("diff", "--cached", "--name-only"); strings.TrimSpace(out) != "" {
		t.Fatalf("chỉ mục bị đổi: %q", out)
	}
	l := loadTask(t, h, id).State.Landed
	if l == nil || l.ThreeWay || len(l.Conflicts) > 0 {
		t.Fatalf("Landed: %+v", l)
	}
	if notes := strings.Join(res.Notes, "\n"); !strings.Contains(notes, "3-way") || !strings.Contains(notes, "app.txt") {
		t.Fatalf("ghi chú phải nêu tệp gộp 3-way: %v", res.Notes)
	}
}

// .3: thay đổi của tác vụ đã có sẵn ở cây gốc (kèm thay đổi khác): bản vá không áp được nhưng kết quả gộp chính là
// tệp ở cây gốc: đưa về, không đổi tệp.
func TestLandHunksAlreadyPresentInRoot(t *testing.T) {
	rootApp := lines8(map[int]string{3: "T3", 6: "R6"})
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil)},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"})},
		map[string]string{"app.txt": rootApp})
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v %v", res, err)
	}
	if got := h.readFile(h.root, "app.txt"); got != rootApp {
		t.Fatalf("app.txt phải giữ nguyên:\n%s", got)
	}
	if notes := strings.Join(res.Notes, "\n"); !strings.Contains(notes, "đã có sẵn") {
		t.Fatalf("ghi chú phải nêu thay đổi đã có sẵn: %v", res.Notes)
	}
}

// .3: xung đột thật (cùng sửa một dòng) vẫn chặn; tệp khác gộp sạch được cũng KHÔNG bị ghi (cây gốc không bị đụng);
// lời nhắc nêu cách gỡ làm được và chỉ liệt kê tệp xung đột thật.
func TestLandRealConflictLeavesRootUntouched(t *testing.T) {
	rootApp, rootB := lines8(map[int]string{3: "R3"}), lines8(map[int]string{5: "R5"})
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil), "b.txt": lines8(nil)},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"}), "b.txt": lines8(map[int]string{3: "T3"})},
		map[string]string{"app.txt": rootApp, "b.txt": rootB})
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusBlocked {
		t.Fatalf("phải blocked: %+v %v", res, err)
	}
	var ce *LandConflictError
	_, err = h.runner().Env.Land(context.Background(), id, LandOptions{})
	if !errors.As(err, &ce) || !slices.Equal(ce.Files, []string{"app.txt"}) {
		t.Fatalf("phải LandConflictError chỉ nêu app.txt: %v", err)
	}
	if h.readFile(h.root, "app.txt") != rootApp || h.readFile(h.root, "b.txt") != rootB {
		t.Fatal("cây gốc bị đụng")
	}
	if _, statErr := os.Stat(filepath.Join(h.root, "done.txt")); statErr == nil {
		t.Fatal("done.txt không được áp khi còn xung đột")
	}
	msg := err.Error()
	for _, want := range []string{r.WorktreePath(id), "--3way", "bint task land " + id} {
		if !strings.Contains(msg, want) {
			t.Errorf("lời nhắc thiếu %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "cho khớp") {
		t.Errorf("lời nhắc cũ không làm được: %s", msg)
	}
}

// .9: tệp sinh (workflow.worktree.regenerate) xung đột thật: giữ bản cây gốc, đưa phần còn lại về rồi chạy lệnh sinh
// ở cây gốc (security.require_approval_for_commands: false).
func TestLandRegeneratesGeneratedConflict(t *testing.T) {
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil), "gen/out.txt": "gen-v1\n"},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"}), "gen/out.txt": "gen-task\n"},
		map[string]string{"app.txt": lines8(map[int]string{6: "R6"}), "gen/out.txt": "gen-root\n"})
	h.cfg.Workflow.Worktree.Regenerate = []config.WorktreeRegenerate{{Paths: []string{"gen/**"}, Command: "cat app.txt > gen/out.txt"}}
	h.cfg.Security.RequireApprovalForCommands = false
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v %v", res, err)
	}
	merged := lines8(map[int]string{3: "T3", 6: "R6"})
	if h.readFile(h.root, "app.txt") != merged {
		t.Fatalf("app.txt: %q", h.readFile(h.root, "app.txt"))
	}
	if got := h.readFile(h.root, "gen/out.txt"); got != merged {
		t.Fatalf("gen/out.txt phải được sinh lại từ app.txt đã gộp: %q", got)
	}
	notes := strings.Join(res.Notes, "\n")
	if !strings.Contains(notes, "gen/out.txt") || !strings.Contains(notes, "cat app.txt > gen/out.txt") {
		t.Fatalf("ghi chú phải nêu tệp sinh và lệnh: %v", res.Notes)
	}
}

// .9: lệnh sinh lỗi: vẫn đưa về (bản cây gốc của tệp sinh), báo rõ lệnh lỗi để chạy lại tay.
func TestLandRegenerateFailureReported(t *testing.T) {
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil), "gen/out.txt": "gen-v1\n"},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"}), "gen/out.txt": "gen-task\n"},
		map[string]string{"app.txt": lines8(map[int]string{6: "R6"}), "gen/out.txt": "gen-root\n"})
	h.cfg.Workflow.Worktree.Regenerate = []config.WorktreeRegenerate{{Paths: []string{"gen/out.txt"}, Command: "exit 3"}}
	h.cfg.Security.RequireApprovalForCommands = false
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v %v", res, err)
	}
	if got := h.readFile(h.root, "gen/out.txt"); got != "gen-root\n" {
		t.Fatalf("gen/out.txt phải giữ bản cây gốc: %q", got)
	}
	notes := strings.Join(res.Notes, "\n")
	if !strings.Contains(notes, "exit 3") || !strings.Contains(notes, "lỗi") || !strings.Contains(notes, "mã 3") {
		t.Fatalf("ghi chú phải báo lệnh sinh lỗi: %v", res.Notes)
	}
	if l := loadTask(t, h, id).State.Landed; l == nil || !strings.Contains(l.Note, "exit 3") {
		t.Fatalf("Landed.Note phải ghi lệnh sinh lỗi: %+v", l)
	}
}

// .9: security.require_approval_for_commands bật (mặc định): không tự chạy lệnh lấy từ cấu hình (kể cả khi người
// chạy), vẫn đưa về với bản cây gốc của tệp sinh và nhắc đúng lệnh cần chạy.
func TestLandRegenerateNotRunWhenApprovalRequired(t *testing.T) {
	h := landMergeHarness(t, map[string]string{"app.txt": lines8(nil), "gen/out.txt": "gen-v1\n"},
		map[string]string{"app.txt": lines8(map[int]string{3: "T3"}), "gen/out.txt": "gen-task\n"},
		map[string]string{"app.txt": lines8(map[int]string{6: "R6"}), "gen/out.txt": "gen-root\n"})
	h.cfg.Workflow.Worktree.Regenerate = []config.WorktreeRegenerate{{Paths: []string{"gen/**"}, Command: "cat app.txt > gen/out.txt"}}
	r := h.runner()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("phải done: %+v %v", res, err)
	}
	if got := h.readFile(h.root, "gen/out.txt"); got != "gen-root\n" {
		t.Fatalf("không được chạy lệnh sinh: %q", got)
	}
	if notes := strings.Join(res.Notes, "\n"); !strings.Contains(notes, "cat app.txt > gen/out.txt") {
		t.Fatalf("phải nhắc lệnh sinh cần chạy: %v", res.Notes)
	}
}
