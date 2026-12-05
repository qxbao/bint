package workflow

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/task"
)

// Huỷ --discard sao lưu thay đổi của worktree vào refs/bint/discarded/ trước khi gỡ (discard_backup.go).

func discardRefs(h *harness) []string {
	return strings.Fields(h.git("for-each-ref", "--format=%(refname)", "refs/bint/discarded"))
}

// Thay đổi chưa commit và tệp mới chưa theo dõi đều nằm trong commit sao lưu; khôi phục được nội dung; in lệnh khôi phục.
func TestDiscardBackupKeepsUncommittedWork(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.git("config", "core.autocrlf", "false")
	h.behave = featWrites(h, func(e *Env) error { return writeAt(e.Root, "ghi-chu/nháp.txt", "chưa theo dõi\n") })
	r := h.runner()
	var out bytes.Buffer
	r.Env.Out = &out
	ctx := context.Background()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
		t.Fatalf("b-feat: %+v %v", res, err)
	}
	wt := r.WorktreePath(id)
	tip := strings.TrimSpace(h.git("rev-parse", BranchFor(id)))
	out.Reset()
	if _, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true, Reason: "bỏ"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree còn sau discard: %v", err)
	}
	refs := discardRefs(h)
	if len(refs) != 1 || !strings.HasPrefix(refs[0], "refs/bint/discarded/"+id+"-") {
		t.Fatalf("ref sao lưu: %v", refs)
	}
	ref := refs[0]
	if parent := strings.TrimSpace(h.git("rev-parse", ref+"^")); parent != tip {
		t.Fatalf("cha của commit sao lưu = %s, muốn đầu nhánh phiếu %s", parent, tip)
	}
	for path, want := range map[string]string{"app.txt": "v2\n", "done.txt": "ok\n", "ghi-chu/nháp.txt": "chưa theo dõi\n"} {
		if got := h.git("show", ref+":"+path); got != strings.TrimSpace(want) {
			t.Errorf("%s ở %s = %q, muốn %q", path, ref, got, want)
		}
	}
	// Khôi phục thật bằng lệnh đã in: nhánh mới trỏ vào ref, cây gốc không bị đụng cho tới lúc đó.
	if h.readFile(h.root, "app.txt") != "v1\n" {
		t.Fatal("cây gốc bị đụng khi huỷ")
	}
	h.git("branch", "khoi-phuc", ref)
	if got := h.git("show", "khoi-phuc:app.txt"); got != "v2" {
		t.Fatalf("nhánh khôi phục: %q", got)
	}
	msg := out.String()
	for _, want := range []string{ref, "git checkout -b <tên-nhánh> " + ref, "git for-each-ref refs/bint/discarded", "git update-ref -d " + ref} {
		if !strings.Contains(msg, want) {
			t.Errorf("đầu ra thiếu %q:\n%s", want, msg)
		}
	}
	if st := loadTask(t, h, id).State; st.Status != task.StatusCancelled || !strings.Contains(st.Reason, ref) {
		t.Fatalf("phiếu: %s %q (lý do phải nêu ref)", st.Status, st.Reason)
	}
	// Ref sao lưu không bị dọn cùng ref của tác vụ.
	if got := strings.TrimSpace(h.git("for-each-ref", "refs/bint/tasks")); got != "" {
		t.Fatalf("ref tác vụ còn: %q", got)
	}
}

// Không có thay đổi nào so với điểm xuất phát thì không tạo ref, không in gì.
func TestDiscardBackupSkippedWhenNoChanges(t *testing.T) {
	h := newHarness(t).wtHarness()
	r := h.runner()
	var out bytes.Buffer
	r.Env.Out = &out
	ctx := context.Background()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	h.behave = func(ctx context.Context, step string, e *Env, id string) error { return h.writePlan(e, id, nil) }
	if res, err := r.Run(ctx, RunOptions{Workflow: StepReq, TaskRef: id}); err != nil || res.Status != task.StatusPlanned {
		t.Fatalf("b-req: %+v %v", res, err)
	}
	wt := r.WorktreePath(id)
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree phải có: %v", err)
	}
	out.Reset()
	if _, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true}); err != nil {
		t.Fatal(err)
	}
	if refs := discardRefs(h); len(refs) != 0 {
		t.Fatalf("không có thay đổi mà vẫn tạo ref: %v", refs)
	}
	if out.Len() != 0 {
		t.Fatalf("không được in gì: %q", out.String())
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree còn: %v", err)
	}
}

// Sao lưu lỗi thì không huỷ: worktree, nhánh và trạng thái nguyên vẹn.
func TestDiscardStopsWhenBackupFails(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r.Env.Now = func() time.Time { return at }
	ctx := context.Background()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
		t.Fatalf("b-feat: %+v %v", res, err)
	}
	// Ref trùng thư mục với tên ref sao lưu: update-ref không ghi được.
	blocker := discardRef(id, at)
	h.git("update-ref", blocker+"/x", strings.TrimSpace(h.git("rev-parse", "HEAD")))
	wt := r.WorktreePath(id)
	_, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true})
	if err == nil || !strings.Contains(err.Error(), "sao lưu") {
		t.Fatalf("muốn lỗi sao lưu, có: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(wt, "app.txt")); serr != nil {
		t.Fatalf("worktree bị gỡ dù sao lưu lỗi: %v", serr)
	}
	if got := h.status(id); got != task.StatusInReview {
		t.Fatalf("trạng thái %s, muốn in_review", got)
	}
	if out := h.git("branch", "--list", "bint/*"); strings.TrimSpace(out) == "" {
		t.Fatal("nhánh bị xoá")
	}
}

// Lối thoát khi sao lưu lỗi (nêu trong thông báo lỗi): gỡ worktree bằng git rồi huỷ lại thì qua, không tạo ref.
func TestDiscardEscapeHatchWhenBackupFails(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r.Env.Now = func() time.Time { return at }
	ctx := context.Background()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
		t.Fatalf("b-feat: %+v %v", res, err)
	}
	h.git("update-ref", discardRef(id, at)+"/x", strings.TrimSpace(h.git("rev-parse", "HEAD")))
	wt := r.WorktreePath(id)
	_, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true})
	if err == nil || !strings.Contains(err.Error(), "git worktree remove -f "+wt) {
		t.Fatalf("lỗi phải nêu lối thoát: %v", err)
	}
	h.git("worktree", "remove", "--force", wt)
	if _, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true}); err != nil {
		t.Fatalf("huỷ lại sau khi gỡ worktree: %v", err)
	}
	if got := h.status(id); got != task.StatusCancelled {
		t.Fatalf("trạng thái %s", got)
	}
}

// Worktree đã mất (người xoá tay) thì discard qua, không sao lưu gì; tác vụ đưa về còn tệp không trộn được mà worktree mất thì RootFor lùi
// về cây gốc: không được chụp cây của người dùng làm bản sao lưu.
func TestDiscardBackupSkippedWhenWorktreeGone(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	ctx := context.Background()
	mk := func() (string, string) {
		id := h.newDo(r, NewTaskOptions{}).State.ID
		if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
			t.Fatalf("b-feat: %+v %v", res, err)
		}
		wt := r.WorktreePath(id)
		h.git("worktree", "remove", "--force", wt)
		return id, wt
	}
	id, _ := mk()
	if _, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true}); err != nil {
		t.Fatalf("worktree mất: %v", err)
	}
	if refs := discardRefs(h); len(refs) != 0 {
		t.Fatalf("worktree mất mà vẫn có ref: %v", refs)
	}

	// Đã đưa về, còn tệp không trộn được, worktree mất: RootFor trả cây gốc. Cây gốc có thay đổi riêng của người dùng.
	id2, _ := mk()
	if _, err := h.tasks.Update(id2, time.Now(), func(tk *task.Task) error {
		tk.State.Landed = &task.Landing{At: task.Now(time.Now()), By: "test", Unmerged: []string{"app.txt"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.write("viec-cua-nguoi-dung.txt", "đang làm dở\n")
	if _, _, err := r.SetStatus(ctx, id2, task.StatusCancelled, TransitionOptions{Discard: true}); err != nil {
		t.Fatal(err)
	}
	if refs := discardRefs(h); len(refs) != 0 {
		t.Fatalf("không được chụp cây gốc làm bản sao lưu: %v", refs)
	}
}

// Tác vụ đang được lượt chạy khác điều phối: từ chối đúng lỗi đó, không tạo ref, worktree còn nguyên.
func TestDiscardOwnedByOtherCreatesNoBackup(t *testing.T) {
	h := newHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	ctx := context.Background()
	id := h.newDo(r, NewTaskOptions{}).State.ID
	if res, err := r.Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: id}); err != nil || res.Status != task.StatusInReview {
		t.Fatalf("b-feat: %+v %v", res, err)
	}
	if _, err := h.tasks.Update(id, time.Now(), func(tk *task.Task) error {
		tk.State.Runner = &task.Runner{PID: 1, Host: "x", RunID: "RUN1", Started: task.Now(time.Now())} // pid 1 luôn sống
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, _, err := r.SetStatus(ctx, id, task.StatusCancelled, TransitionOptions{Discard: true})
	if err == nil || !strings.Contains(err.Error(), "điều phối (lượt RUN1)") {
		t.Fatalf("muốn lỗi điều phối: %v", err)
	}
	if refs := discardRefs(h); len(refs) != 0 {
		t.Fatalf("không được tạo ref: %v", refs)
	}
	if _, serr := os.Stat(r.WorktreePath(id)); serr != nil {
		t.Fatalf("worktree bị gỡ: %v", serr)
	}
}
