package workflow

import (
	"context"
	"slices"
	"strings"
	"testing"

	"bint/internal/task"
)

// Chuỗi phiếu shared có depends_on: phiếu sau lập khi HEAD = C0, nhưng chạy sau khi phiếu trước đã tự commit (C1). State.Base phải theo HEAD lúc
// phiếu thật sự bắt đầu, nếu không (a) kiểm hẹp tính cả tệp của phiếu trước, (b) mixedFiles coi tệp đã commit ở phiếu trước là thay đổi có sẵn của
// người dùng và bỏ qua tự commit.

// priorTaskCommit giả lập phiếu phụ thuộc đã xong và tự commit (C1): sửa tệp X mà phiếu đang xét không đụng tới và cả app.txt mà nó sẽ sửa.
func (h *harness) priorTaskCommit() (x, c1 string) {
	h.t.Helper()
	x = "migrations/001.sql"
	h.write(x, "-- do phiếu trước sửa\n")
	h.write("app.txt", "v1.5 do phiếu trước\n") // tệp phiếu đang xét cũng sửa: blob ở BaseTree khác blob ở Base cũ
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "phiếu trước đã commit")
	return x, h.head()
}

// checkChainedTaskResult kiểm kết quả sau khi phiếu chạy tới done: Base theo C1, commit không bị bỏ qua và chỉ chứa tệp của phiếu, kiểm hẹp
// không tính tệp X của phiếu trước.
func checkChainedTaskResult(t *testing.T, h *harness, id, x, c0, c1 string, commit *task.CommitRecord) {
	t.Helper()
	got := loadTask(t, h, id)
	if got.State.Base != c1 {
		t.Errorf("Base = %s, muốn HEAD lúc chạy %s (lúc lập phiếu %s)", got.State.Base, c1, c0)
	}
	if commit == nil || commit.SHA == "" || commit.Skipped != "" {
		t.Fatalf("tự commit bị bỏ qua: %+v", commit)
	}
	if want := []string{"A done.txt", "M app.txt"}; !slices.Equal(h.changedIn(commit.SHA), want) {
		t.Errorf("tệp trong commit = %v, muốn %v", h.changedIn(commit.SHA), want)
	}
	sel := SelectAffected(context.Background(), h.root, got.State.Base, SelectOpts{})
	if slices.Contains(sel.Changed, x) {
		t.Errorf("tập changed của kiểm hẹp còn tệp của phiếu trước %s: %v", x, sel.Changed)
	}
	if !slices.Contains(sel.Changed, "done.txt") || !slices.Contains(sel.Changed, "app.txt") {
		t.Errorf("tập changed thiếu tệp của phiếu: %v", sel.Changed)
	}
}

func TestSharedBaseFollowsHeadForChainedTask(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id, c0 := tk.State.ID, h.head()
	if tk.State.Base != c0 {
		t.Fatalf("Base lúc lập phiếu = %s, muốn %s", tk.State.Base, c0)
	}
	x, c1 := h.priorTaskCommit()

	res := h.runDone(r, id)
	checkChainedTaskResult(t, h, id, x, c0, c1, res.Commit)
	if !hasNote(res.Notes, "mốc tác vụ (base) dời từ "+c0[:7]+" sang HEAD "+c1[:7]) {
		t.Errorf("thiếu ghi chú dời base: %v", res.Notes)
	}
}

func TestSharedBaseFollowsHeadSessionDriver(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newSession(r, NewTaskOptions{Plan: ptr(false)})
	id, c0 := tk.State.ID, h.head()
	x, c1 := h.priorTaskCommit()

	_, last := h.drive(r, id, false)
	if last.Action != ActionDone {
		t.Fatalf("session: %+v", last)
	}
	checkChainedTaskResult(t, h, id, x, c0, c1, last.Commit)
}

// Các bước trước b-feat (b-req) cũng thấy mốc mới: Base dời ở đầu lượt chạy đầu tiên, không đợi tới b-feat.
func TestSharedBaseRefreshedBeforeFirstStep(t *testing.T) {
	h := commitHarness(t)
	var atReq string
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepReq {
			atReq = loadTask(t, h, id).State.Base
		}
		return h.happy(ctx, step, e, id)
	}
	r := h.runner()
	tk, _, err := r.NewTask(context.Background(), NewTaskOptions{Request: "Thêm tính năng phiên bản v2 cho app.txt", Workflow: StepDo})
	if err != nil {
		t.Fatal(err)
	}
	_, c1 := h.priorTaskCommit()
	if _, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID}); err != nil {
		t.Fatal(err)
	}
	if atReq == "" {
		t.Skip("b-req không chạy trong cấu hình này")
	}
	if atReq != c1 {
		t.Errorf("Base lúc b-req = %s, muốn HEAD lúc chạy %s", atReq, c1)
	}
}

// Tác vụ đã bắt đầu (BaseTree đã đặt) giữ Base: lượt sau không dời mốc dù HEAD đã đổi (thay đổi của chính phiếu có thể đã commit).
func TestSharedBaseKeptOnceStarted(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	h.runDone(r, id)
	started := loadTask(t, h, id).State.Base
	h.write("later.txt", "x\n")
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "commit sau khi phiếu bắt đầu")

	rs := &runState{t: loadTask(t, h, id), res: &Result{}}
	r.refreshSharedBase(context.Background(), rs)
	if got := loadTask(t, h, id).State.Base; got != started || len(rs.res.Notes) != 0 {
		t.Errorf("Base đổi sau khi phiếu bắt đầu: %s -> %s, notes %v", started, got, rs.res.Notes)
	}
}

// Tác vụ worktree có Base riêng là commit "bint base <id>" do ensureWorktree dựng: HEAD của cây gốc đổi sau khi lập phiếu không được kéo Base đi.
func TestWorktreeBaseNotMovedBySharedRefresh(t *testing.T) {
	h := commitHarness(t).wtHarness()
	inner := featWrites(h, nil)
	var atFeat string
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			atFeat = loadTask(t, h, id).State.Base
		}
		return inner(ctx, step, e, id)
	}
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	_, c1 := h.priorTaskCommit()

	if res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id}); err != nil || res.Status != task.StatusDone {
		t.Fatalf("run: %+v %v", res, err)
	}
	if atFeat == "" || atFeat == c1 {
		t.Fatalf("Base của tác vụ worktree = %q (HEAD cây gốc %s): không được dời theo HEAD", atFeat, c1)
	}
	if subj := h.git("log", "-1", "--format=%s", atFeat); !strings.HasPrefix(subj, "bint base "+id) {
		t.Errorf("Base của tác vụ worktree phải là commit bint base, được %q", subj)
	}
}
