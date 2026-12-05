package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/task"
)

// Lệnh kiểm chứng chạy với State.Activity đã ghi (TUI thấy ngay lệnh đang chạy và log), và Activity được xoá khi xong.
func TestVerifyRecordsActivityWhileRunning(t *testing.T) {
	h := newHarness(t)
	out := filepath.Join(t.TempDir(), "state-during.json")
	id := h.finishFeat()
	state := filepath.Join(h.load(id).Dir, "state.json")
	q := func(p string) string { return "'" + strings.ReplaceAll(filepath.ToSlash(p), "'", `'\''`) + "'" }
	cmd := "cp " + q(state) + " " + q(out)
	h.cfg.Eval.TestCommand = &cmd
	if _, err := h.tasks.Update(id, h.runner().now(), func(x *task.Task) error { x.Ticket.Verify.Command = cmd; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, vr, err := h.runner().Verify(context.Background(), id); err != nil || !vr.Verification.Passed {
		t.Fatalf("verify: %+v %v", vr, err)
	}
	during, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(during), `"activity"`) || !strings.Contains(string(during), `"verify"`) {
		t.Fatalf("trong lúc chạy, state.json phải có activity của lệnh kiểm chứng:\n%s", during)
	}
	if a := h.load(id).State.Activity; a != nil {
		t.Fatalf("xong kiểm chứng phải xoá activity: %+v", a)
	}
}

// Bước chờ khoá worktree ghi State.Waiting (khoá, bước, chủ khoá, PID) để `run status` / `task list` không chỉ hiện "created", và xoá nó khi lấy được khoá.
func TestLockWaitRecordsWaitingState(t *testing.T) {
	shortPoll(t)
	h := newHarness(t)
	lock, err := AcquireLock(h.tasks.Dir, h.root, "phiên khác", LockExclusive)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	sink := newLogSink()
	done := make(chan *Result, 1)
	go func() {
		r := h.runner()
		r.Logf = sink.logf
		res, _ := r.Run(context.Background(), RunOptions{Workflow: StepFeat, Request: "Thêm tính năng phiên bản v2 cho app.txt"})
		done <- res
	}()
	select {
	case <-sink.wait:
	case <-time.After(20 * time.Second):
		t.Fatal("không báo chờ khoá")
	}
	ts, _ := h.tasks.List()
	if len(ts) != 1 {
		t.Fatalf("muốn đúng một tác vụ, có %d", len(ts))
	}
	w := ts[0].State.Waiting
	if w == nil || w.Lock != "exclusive" || w.Step != StepFeat || !strings.Contains(w.Holder, "phiên khác") || w.PID != os.Getpid() || w.Since == "" {
		t.Fatalf("State.Waiting khi đang chờ: %+v", w)
	}
	if w.Live() == nil || !strings.Contains(w.Describe(), "chờ khoá worktree có quyền ghi cho bước "+StepFeat+" (do ") {
		t.Fatalf("Describe: %q", w.Describe())
	}
	lock.Release()
	res := <-done
	if res == nil || res.Status != task.StatusInReview {
		t.Fatalf("sau khi nhả khoá b-feat phải chạy tiếp: %+v", res)
	}
	if got := h.load(res.TaskID).State.Waiting; got != nil {
		t.Fatalf("lấy được khoá phải xoá Waiting: %+v", got)
	}
}

// Hết hạn chờ khoá (blocked) cũng xoá State.Waiting; bản ghi của bước khác (b-goal song song) không bị done của bước này xoá.
func TestLockWaitExpiryClearsWaitingAndParallelStepsKeepEachOther(t *testing.T) {
	shortPoll(t)
	old := lockWaitUnit
	lockWaitUnit = 40 * time.Millisecond
	defer func() { lockWaitUnit = old }()
	h := newHarness(t)
	h.cfg.Workflow.TimeoutMinutes = 1
	lock, err := AcquireLock(h.tasks.Dir, h.root, "phiên khác", LockExclusive)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepFeat, Request: "Thêm tính năng phiên bản v2 cho app.txt"})
	if err != nil || res.Status != task.StatusBlocked {
		t.Fatalf("hết hạn chờ: %+v %v", res, err)
	}
	if w := h.load(res.TaskID).State.Waiting; w != nil {
		t.Fatalf("hết hạn chờ khoá phải xoá Waiting: %+v", w)
	}

	// Hai bước chờ song song trong cùng tiến trình và cùng giây: done của bước này chỉ xoá bản ghi của chính nó.
	e := h.runner().Env
	setA, doneA := e.beginWaiting(res.TaskID, "b-feat", LockExclusive)
	setB, doneB := e.beginWaiting(res.TaskID, "b-goal", LockShared)
	setA("chủ A")
	setB("chủ B") // bản ghi hiện tại là của bước B
	doneA()
	if w := h.load(res.TaskID).State.Waiting; w == nil || w.Step != "b-goal" {
		t.Fatalf("done của b-feat không được xoá bản ghi của b-goal: %+v", w)
	}
	doneB()
	doneB() // idempotent
	if w := h.load(res.TaskID).State.Waiting; w != nil {
		t.Fatalf("done của b-goal phải xoá: %+v", w)
	}
}
