package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"bint/internal/app"
	"bint/internal/task"
)

func waitTask(status string, r *task.Runner) *task.Task {
	return &task.Task{State: task.State{ID: "01T", Status: status, Runner: r}}
}

func TestClassifyWaitAndExitCodes(t *testing.T) {
	host, _ := os.Hostname()
	live := &task.Runner{PID: os.Getpid(), Host: host}
	dead := &task.Runner{PID: deadPIDForTest(t), Host: host}
	now := time.Now()
	grace := 10 * time.Second
	withRunner := func(status string, r *task.Runner) *task.Task { return waitTask(status, r) }
	cases := []struct {
		name     string
		t        *task.Task
		elapsed  time.Duration
		outcome  string
		finished bool
		code     int
	}{
		{"done", waitTask(task.StatusDone, nil), 0, waitDone, true, 0},
		{"blocked", waitTask(task.StatusBlocked, nil), 0, waitBlocked, true, 10},
		{"failed", waitTask(task.StatusFailed, nil), 0, waitFailed, true, 1},
		{"interrupted", waitTask(task.StatusInterrupted, nil), 0, waitInterrupted, true, 1},
		{"cancelled", waitTask(task.StatusCancelled, nil), 0, waitCancelled, true, 1},
		{"blocked nhưng runner còn sống (resume vừa nhận)", withRunner(task.StatusBlocked, live), 0, "", false, 0},
		{"failed nhưng runner còn sống", withRunner(task.StatusFailed, live), 0, "", false, 0},
		{"interrupted nhưng runner còn sống", withRunner(task.StatusInterrupted, live), 0, "", false, 0},
		{"blocked, runner đã chết: vẫn là blocked", withRunner(task.StatusBlocked, dead), 0, waitBlocked, true, 10},
		{"đang chạy, runner sống", waitTask(task.StatusInProgress, live), time.Hour, "", false, 0},
		{"đang chạy, runner chết: interrupted (ảo)", waitTask(task.StatusInProgress, dead), 0, waitInterrupted, true, 1},
		{"created, chưa ai nhận, trong ân hạn", waitTask(task.StatusCreated, nil), time.Second, "", false, 0},
		{"created, chưa ai nhận, hết ân hạn", waitTask(task.StatusCreated, nil), 11 * time.Second, waitIdle, true, 11},
		{"planned, hết ân hạn", waitTask(task.StatusPlanned, nil), time.Minute, waitIdle, true, 11},
		{"in_review, hết ân hạn", waitTask(task.StatusInReview, nil), time.Minute, waitIdle, true, 11},
	}
	for _, c := range cases {
		out, fin := classifyWait(c.t, now, c.elapsed, grace, time.Time{})
		if out != c.outcome || fin != c.finished {
			t.Errorf("%s: (%q, %v), muốn (%q, %v)", c.name, out, fin, c.outcome, c.finished)
		}
		if fin && waitExitCode(out) != c.code {
			t.Errorf("%s: mã %d, muốn %d", c.name, waitExitCode(out), c.code)
		}
	}
	if waitExitCode(waitTimeout) != 124 {
		t.Errorf("timeout phải là 124")
	}
	// Mã riêng không trùng mã dùng chung của CLI.
	for _, o := range []string{waitBlocked, waitIdle} {
		if c := waitExitCode(o); c == ExitUsage || c == ExitNotImplemented || c == ExitNotInitialized || c == ExitError || c == ExitOK {
			t.Errorf("%s trùng mã dùng chung: %d", o, c)
		}
	}

	// Bước subagent còn hạn (driver session) coi là đang chạy dù không có Runner; hết hạn thì không.
	ps := waitTask(task.StatusInProgress, nil)
	ps.State.PendingStep = &task.PendingStep{Step: "b-feat", LeaseUntil: now.Add(time.Hour).UTC().Format(time.RFC3339)}
	if _, fin := classifyWait(ps, now, time.Hour, grace, time.Time{}); fin {
		t.Error("bước subagent còn hạn phải là đang chạy")
	}
	ps.State.Status = task.StatusBlocked
	if _, fin := classifyWait(ps, now, time.Hour, grace, time.Time{}); fin {
		t.Error("blocked mà bước subagent còn hạn: chưa xong")
	}
	ps.State.Status = task.StatusInProgress
	ps.State.PendingStep.LeaseUntil = now.Add(-time.Hour).UTC().Format(time.RFC3339)
	if out, fin := classifyWait(ps, now, time.Hour, grace, time.Time{}); !fin || out != waitIdle {
		t.Errorf("bước subagent hết hạn: (%q, %v)", out, fin)
	}

	// --since: trạng thái dừng cũ hơn mốc chưa tính là dừng; không trước mốc thì tính.
	st := waitTask(task.StatusBlocked, nil)
	st.State.UpdatedAt = now.Add(-time.Minute).UTC().Format(time.RFC3339)
	if _, fin := classifyWait(st, now, 0, grace, now); fin {
		t.Error("blocked cũ hơn --since chưa phải dừng")
	}
	if out, fin := classifyWait(st, now, 0, grace, now.Add(-time.Hour)); !fin || out != waitBlocked {
		t.Errorf("updated_at sau --since: (%q, %v)", out, fin)
	}
}

// deadPIDForTest trả PID của tiến trình đã kết thúc và đã kiểm lại là không còn sống (thử vài lần phòng PID bị tái dùng).
func deadPIDForTest(t *testing.T) int {
	t.Helper()
	for range 5 {
		c := exec.Command(os.Args[0], "-test.run=^$")
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
		if pid := c.Process.Pid; !task.ProcessAlive(pid) {
			return pid
		}
	}
	t.Skip("không tìm được PID chắc chắn đã chết")
	return 0
}

func TestWaitSummaryAndPrint(t *testing.T) {
	tk := waitTask(task.StatusBlocked, nil)
	tk.State.Reason = strings.Repeat("dài ", 200)
	tk.State.ReasonCode = task.CodeLargePlan
	tk.State.Questions = []task.StepQuestion{{Step: "b-feat", Text: "Chọn  cổng\nnào?"}, {Step: "b-feat", Text: "đã xong", Answer: "ok"}}
	res := waitSummary(tk, waitBlocked, 95*time.Second)
	if res.ReasonCode != task.CodeLargePlan {
		t.Fatalf("wait --json phải mang reason_code của phiếu: %+v", res)
	}
	if res.ExitCode != 10 || res.WaitedSeconds != 95 || res.ResumeCommand != "bint run resume 01T" || len([]rune(res.Reason)) > 300 {
		t.Fatalf("%+v", res)
	}
	if len(res.OpenQuestions) != 1 || res.OpenQuestions[0] != "Chọn cổng nào?" {
		t.Fatalf("chỉ câu hỏi chưa trả lời, gọn một dòng: %q", res.OpenQuestions)
	}
	cost := 1.5
	res.CostUSD, res.CostPartial = &cost, true
	var b strings.Builder
	printWaitSummary(&b, res)
	for _, want := range []string{"Tác vụ 01T: blocked — dài", "? Chọn cổng nào?", "Chi phí các lượt con: 1.5000 USD (chưa đủ", "Tiếp tục: bint run resume 01T", "bint run status 01T"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("thiếu %q:\n%s", want, b.String())
		}
	}

	// Phiếu ở session driver: lệnh tiếp tục là bint run next --resume.
	sess := waitTask(task.StatusBlocked, nil)
	sess.State.Classification = &task.Classification{Driver: task.DriverSession}
	if got := waitSummary(sess, waitBlocked, 0).ResumeCommand; got != "bint run next 01T --resume" {
		t.Errorf("resume session = %q", got)
	}
}

func TestFormatRunningStepAndWaiting(t *testing.T) {
	started := time.Date(2026, 12, 5, 14, 2, 11, 0, time.Local).UTC().Format(time.RFC3339)
	last := time.Date(2026, 12, 5, 14, 14, 2, 0, time.Local).UTC().Format(time.RFC3339)
	got := formatRunningStep(runningStep{Step: "b-feat", RunID: "01RUN", Started: started, Elapsed: "12m30s",
		LastEvent: &app.TaskRunLastEvent{Type: "file.modified", Detail: "internal/x.go", At: last}})
	want := "Đang chạy: b-feat (run 01RUN) từ 14:02:11, 12m30s; hoạt động cuối: file.modified internal/x.go lúc 14:14:02"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
	if got := formatRunningStep(runningStep{Step: "b-goal", RunID: "01G", Started: started}); !strings.HasSuffix(got, "chưa có sự kiện nào của agent") {
		t.Errorf("chưa có sự kiện: %q", got)
	}

	w := &task.Waiting{Lock: "shared", Step: "worktree", Holder: "01A b-feat giữ khoá exclusive", Since: started, PID: os.Getpid()}
	if got, want := formatWaiting(w), "chờ khoá worktree chỉ đọc cho bước worktree (do 01A b-feat giữ khoá exclusive), từ 14:02:11"; got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
	w.Holder, w.PID = "", 0 // PID không rõ: coi là còn hiệu lực
	if got := formatWaiting(w); !strings.HasPrefix(got, "chờ khoá worktree chỉ đọc cho bước worktree, từ") {
		t.Errorf("không rõ chủ khoá: %q", got)
	}
	if formatWaiting(nil) != "" {
		t.Error("nil phải rỗng")
	}
}

func TestRunningStepsOnlyForActiveTasks(t *testing.T) {
	started := time.Now().Add(-90 * time.Second).UTC().Format(time.RFC3339)
	rows := []app.TaskRunRow{
		{RunID: "P", Workflow: "b-do", Status: "running", Started: started},
		{RunID: "F", Workflow: "b-feat", Parent: "P", Status: "running", Started: started},
		{RunID: "G", Workflow: "b-goal", Parent: "P", Status: "running", Started: started},
		{RunID: "R", Workflow: "b-req", Parent: "P", Status: "completed", Started: started},
	}
	got := runningSteps(task.StatusInProgress, rows, time.Now())
	if len(got) != 2 || got[0].Step != "b-feat" || got[1].Step != "b-goal" || got[0].Elapsed == "" {
		t.Fatalf("%+v", got)
	}
	if got := runningSteps(task.StatusBlocked, rows, time.Now()); got != nil {
		t.Errorf("phiếu đã dừng không có bước đang chạy: %+v", got)
	}
	// Lượt chạy riêng (không cha, không con đang chạy) vẫn là một bước.
	solo := []app.TaskRunRow{{RunID: "S", Workflow: "b-feat", Status: "running", Started: started}}
	if got := runningSteps(task.StatusInProgress, solo, time.Now()); len(got) != 1 || got[0].Step != "b-feat" {
		t.Errorf("lượt riêng: %+v", got)
	}
}

func TestWaitSummaryIdleAndVirtualInterrupt(t *testing.T) {
	pl := waitTask(task.StatusPlanned, nil)
	pl.State.Workflow = "b-req"
	res := waitSummary(pl, waitIdle, 12*time.Second)
	if res.ExitCode != 11 || res.Outcome != "idle" || res.ResumeCommand != "bint run b-do --task 01T" {
		t.Fatalf("idle: %+v", res)
	}
	var b strings.Builder
	printWaitSummary(&b, res)
	if !strings.Contains(b.String(), "Tác vụ 01T: planned, chưa dừng nhưng không có tiến trình nào") || !strings.Contains(b.String(), "Tiếp tục: bint run b-do --task 01T") {
		t.Errorf("idle in ra:\n%s", b.String())
	}
	sess := waitTask(task.StatusInProgress, nil)
	sess.State.Classification = &task.Classification{Driver: task.DriverSession}
	if got := waitSummary(sess, waitIdle, 0).ResumeCommand; got != "bint run next 01T" {
		t.Errorf("idle của driver session: %q", got)
	}
	custom := waitTask(task.StatusPlanned, nil)
	custom.State.Workflow = "testfirst"
	if got := waitSummary(custom, waitIdle, 0).ResumeCommand; got != "bint run testfirst --task 01T" {
		t.Errorf("idle của flow tuỳ biến: %q", got)
	}

	host, _ := os.Hostname()
	dead := waitTask(task.StatusInProgress, &task.Runner{PID: deadPIDForTest(t), Host: host})
	v := waitSummary(dead, waitInterrupted, 0)
	if v.Status != task.StatusInProgress || !strings.Contains(v.Note, "bint run status 01T") || v.Outcome != "interrupted" {
		t.Fatalf("interrupted ảo: %+v", v)
	}
	b.Reset()
	printWaitSummary(&b, v)
	if !strings.Contains(b.String(), "! tiến trình điều phối") {
		t.Errorf("thiếu ghi chú:\n%s", b.String())
	}
}
