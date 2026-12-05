package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/app"
	"bint/internal/spool"
	"bint/internal/task"
	"bint/internal/ulid"
)

// updateTask sửa state.json của tác vụ id qua kho tác vụ (như Runner làm), để dựng trạng thái cho các test không chạy agent thật.
func updateTask(t *testing.T, root, id string, fn func(*task.State)) {
	t.Helper()
	ws, err := app.OpenWorkspace(context.Background(), root, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := task.NewStore(ws.Paths.Runtime).Update(id, time.Now(), func(tk *task.Task) error {
		fn(&tk.State)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func liveRunner() *task.Runner {
	host, _ := os.Hostname()
	return &task.Runner{PID: os.Getpid(), Host: host, RunID: "01RUNLIVE", Started: task.Now(time.Now())}
}

// deadPID trả PID của một tiến trình đã kết thúc và đã kiểm lại là không còn sống (thử vài lần phòng PID bị tái dùng).
func deadPID(t *testing.T) int {
	t.Helper()
	for range 5 {
		c := exec.Command(bintBin, "help")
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

// run wait: trả ngay (dưới 5 giây) khi tác vụ đã dừng, mã thoát theo trạng thái, in tóm tắt (lý do, câu hỏi, lệnh tiếp tục).
func TestRunWaitReturnsImmediatelyWhenStopped(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")

	cases := []struct {
		status string
		code   int
	}{
		{task.StatusDone, 0}, {task.StatusBlocked, 10}, {task.StatusFailed, 1}, {task.StatusInterrupted, 1}, {task.StatusCancelled, 1},
	}
	for _, c := range cases {
		updateTask(t, root, id, func(s *task.State) {
			s.Status, s.Reason = c.status, "lý do "+c.status
			if c.status == task.StatusBlocked {
				s.Questions = []task.StepQuestion{{Step: "b-feat", Text: "Dùng cổng nào?"}}
			}
		})
		start := time.Now()
		out, code := run(t, root, "", "run", "wait", id)
		// Đo cả thời gian khởi động tiến trình bint; ngưỡng chặt hơn nhịp thăm dò + ân hạn (3 s + 10 s) nên không có chuyện chờ một vòng.
		if code != c.code || time.Since(start) > 5*time.Second || !strings.Contains(out, c.status+" — lý do "+c.status) {
			t.Fatalf("%s: mã %d (muốn %d), %s\n%s", c.status, code, c.code, time.Since(start), out)
		}
		if c.status == task.StatusBlocked {
			if !strings.Contains(out, "? Dùng cổng nào?") || !strings.Contains(out, "Tiếp tục: bint run resume "+id) {
				t.Fatalf("blocked thiếu câu hỏi/lệnh tiếp tục:\n%s", out)
			}
			if strings.Contains(out, "lỗi:") {
				t.Fatalf("tóm tắt đã đủ, không in thêm dòng lỗi:\n%s", out)
			}
		}
	}

	// --json: kết cục và mã thoát nằm trong kết quả.
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Reason = task.StatusBlocked, "chờ người" })
	out, code := run(t, root, "", "run", "wait", id, "--json")
	var r struct {
		TaskID        string   `json:"task_id"`
		Status        string   `json:"status"`
		Outcome       string   `json:"outcome"`
		ExitCode      int      `json:"exit_code"`
		OpenQuestions []string `json:"open_questions"`
		Resume        string   `json:"resume_command"`
	}
	if code != 10 || json.Unmarshal([]byte(out), &r) != nil || r.TaskID != id || r.Outcome != "blocked" || r.ExitCode != 10 ||
		r.Status != "blocked" || r.Resume != "bint run resume "+id {
		t.Fatalf("run wait --json: %d %+v\n%s", code, r, out)
	}

	// Phiếu không có: thoát ngay với lỗi, không chờ, không giả làm timeout/idle.
	start := time.Now()
	if out, code := run(t, root, "", "run", "wait", "01NOSUCHTASK", "--timeout", "30s"); code != 1 || time.Since(start) > 5*time.Second || !strings.Contains(out, "không tìm thấy") {
		t.Fatalf("phiếu không có: mã %d, %s\n%s", code, time.Since(start), out)
	}
	if _, code := run(t, root, "", "run", "wait", id, "--since", "hôm qua"); code != 2 {
		t.Fatalf("--since sai khuôn dạng phải là lỗi dùng sai, mã %d", code)
	}
}

// --since: trạng thái dừng có updated_at trước mốc chưa tính là dừng (hết --timeout thì 124); mốc quá khứ thì trả ngay.
func TestRunWaitSinceIgnoresOlderStop(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Reason = task.StatusDone, "xong" })
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if out, code := run(t, root, "", "run", "wait", id, "--since", future, "--timeout", "1s"); code != 124 {
		t.Fatalf("bản ghi dừng cũ hơn --since: mã %d\n%s", code, out)
	}
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if out, code := run(t, root, "", "run", "wait", id, "--since", past); code != 0 {
		t.Fatalf("--since quá khứ: mã %d\n%s", code, out)
	}
}

// run wait: tiến trình điều phối còn sống thì chờ tới hết --timeout (mã 124), kể cả khi state còn ghi blocked (resume vừa nhận Runner);
// tiến trình đã chết thì báo interrupted (mã 1) mà KHÔNG ghi state; phiếu không ai chạy thì idle (mã 11) kèm lệnh kế tiếp.
func TestRunWaitTimeoutDeadRunnerAndIdle(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")

	for _, status := range []string{task.StatusInProgress, task.StatusBlocked} {
		updateTask(t, root, id, func(s *task.State) { s.Status, s.Runner = status, liveRunner() })
		start := time.Now()
		out, code := run(t, root, "", "run", "wait", id, "--timeout", "1s")
		if code != 124 || !strings.Contains(out, "hết thời gian chờ") || !strings.Contains(out, status) {
			t.Fatalf("%s, hết --timeout: mã %d\n%s", status, code, out)
		}
		if d := time.Since(start); d < time.Second {
			t.Fatalf("thoát sớm hơn --timeout: %s", d)
		}
	}

	dead := deadPID(t)
	updateTask(t, root, id, func(s *task.State) {
		r := liveRunner()
		r.PID = dead
		s.Status, s.Runner = task.StatusInProgress, r
	})
	out, code := run(t, root, "", "run", "wait", id, "--timeout", "30s", "--json")
	var r struct {
		Outcome string `json:"outcome"`
		Status  string `json:"status"`
		Note    string `json:"note"`
	}
	if code != 1 || json.Unmarshal([]byte(out), &r) != nil || r.Outcome != "interrupted" || r.Status != "in_progress" || !strings.Contains(r.Note, "bint run status "+id) {
		t.Fatalf("tiến trình điều phối chết: mã %d\n%s", code, out)
	}
	// Đọc thẳng kho tác vụ: `task show` tự đối chiếu (ghi) nên không dùng để kiểm.
	ws, err := app.OpenWorkspace(context.Background(), root, true)
	if err != nil {
		t.Fatal(err)
	}
	if tk, err := task.NewStore(ws.Paths.Runtime).Load(id); err != nil || tk.State.Status != task.StatusInProgress || tk.State.Runner == nil {
		t.Fatalf("wait không được ghi state (vẫn in_progress, còn Runner): %v %+v", err, tk)
	}
	// run status mới là nơi ghi nhận.
	if out, _ := run(t, root, "", "run", "status", id); !strings.Contains(out, "interrupted") {
		t.Fatalf("run status phải ghi nhận interrupted:\n%s", out)
	}

	// Không ai chạy phiếu planned: sau ân hạn báo idle (mã 11), không phải lỗi.
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Reason, s.Runner = task.StatusPlanned, "", nil })
	out, code = run(t, root, "", "run", "wait", id, "--json")
	if code != 11 || json.Unmarshal([]byte(out), &r) != nil || r.Outcome != "idle" || !strings.Contains(out, `"resume_command": "bint run b-do --task `+id+`"`) {
		t.Fatalf("idle: mã %d\n%s", code, out)
	}

	if _, code := run(t, root, "", "run", "wait", id, "--timeout", "-1s"); code != 2 {
		t.Fatalf("--timeout âm phải là lỗi dùng sai, mã %d", code)
	}
}

// run status và task list nêu việc chờ khoá của tiến trình còn sống, bỏ qua bản ghi của tiến trình đã chết.
func TestRunStatusShowsLockWaiting(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")

	updateTask(t, root, id, func(s *task.State) {
		s.Waiting = &task.Waiting{Lock: "exclusive", Step: "b-feat", Holder: "01OTHER b-feat giữ khoá exclusive, tiến trình 4242",
			Since: task.Now(time.Now()), PID: os.Getpid()}
	})
	const want = "chờ khoá worktree có quyền ghi cho bước b-feat (do 01OTHER b-feat giữ khoá exclusive, tiến trình 4242)"
	out, code := run(t, root, "", "run", "status", id)
	if code != 0 || !strings.Contains(out, "Đang chờ:") || !strings.Contains(out, want) {
		t.Fatalf("run status thiếu dòng chờ khoá: %d\n%s", code, out)
	}
	out, _ = run(t, root, "", "task", "list")
	if !strings.Contains(out, id+": "+want) {
		t.Fatalf("task list thiếu dòng phụ chờ khoá:\n%s", out)
	}
	out, _ = run(t, root, "", "run", "status", id, "--json")
	var js struct {
		Waiting struct {
			Lock   string `json:"lock"`
			Step   string `json:"step"`
			Holder string `json:"holder"`
		} `json:"waiting"`
	}
	if json.Unmarshal([]byte(out), &js) != nil || js.Waiting.Lock != "exclusive" || js.Waiting.Step != "b-feat" || !strings.Contains(js.Waiting.Holder, "01OTHER") {
		t.Fatalf("run status --json thiếu waiting:\n%s", out)
	}
	out, _ = run(t, root, "", "task", "list", "--json")
	if !strings.Contains(out, `"waiting"`) {
		t.Fatalf("task list --json thiếu waiting:\n%s", out)
	}

	dead := deadPID(t)
	updateTask(t, root, id, func(s *task.State) { s.Waiting.PID = dead })
	if out, _ := run(t, root, "", "run", "status", id); strings.Contains(out, "chờ khoá") {
		t.Fatalf("PID đã chết thì không in:\n%s", out)
	}
	if out, _ := run(t, root, "", "task", "list"); strings.Contains(out, "chờ khoá") {
		t.Fatalf("PID đã chết thì task list không in:\n%s", out)
	}
}

// run status nêu từng lượt bước đang chạy (kể cả b-goal chạy song song) kèm sự kiện mới nhất của lượt đó.
func TestRunStatusShowsRunningStepsWithLastEvent(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")

	parent, feat, goal := ulid.New(), ulid.New(), ulid.New()
	at := time.Now().Add(-5 * time.Minute).UTC()
	ev := func(run, typ string, off time.Duration, p map[string]any) spool.Event {
		return spool.Event{EventID: ulid.New(), Type: typ, Source: "bint-run", Timestamp: at.Add(off), RunID: run, Worktree: root, Payload: p}
	}
	evs := []spool.Event{
		ev(parent, spool.WorkflowStarted, 0, map[string]any{"workflow": "b-do", "task_id": id}),
		ev(feat, spool.WorkflowStarted, time.Second, map[string]any{"workflow": "b-feat", "parent_run_id": parent, "task_id": id}),
		ev(goal, spool.WorkflowStarted, 2*time.Second, map[string]any{"workflow": "b-goal", "parent_run_id": parent, "task_id": id}),
		ev(feat, spool.FileRead, 10*time.Second, map[string]any{"paths": []any{"internal/old.go"}}),
		ev(feat, spool.FileModified, 20*time.Second, map[string]any{"path": "internal/new_file.go"}),
		// Sự kiện không phải của agent (guardrail, ngữ cảnh...) mới hơn không được che hoạt động cuối của agent.
		ev(feat, spool.GuardrailTriggered, 25*time.Second, map[string]any{"guardrail": "g1", "outcome": "fired"}),
		ev(goal, spool.TestCompleted, 30*time.Second, map[string]any{"command": "go test ./internal/x", "ok": false}),
	}
	if _, err := spool.Write(filepath.Join(stateRoot(t, root), "spool"), evs...); err != nil {
		t.Fatal(err)
	}

	out, code := run(t, root, "", "run", "status", id)
	if code != 0 {
		t.Fatalf("run status: %d\n%s", code, out)
	}
	for _, want := range []string{
		"Đang chạy: b-feat (run " + feat + ")", "hoạt động cuối: file.modified internal/new_file.go lúc",
		"Đang chạy: b-goal (run " + goal + ")", "hoạt động cuối: test.completed go test ./internal/x lúc",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("thiếu %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Đang chạy: b-do") {
		t.Fatalf("lượt điều phối cha (có bước con đang chạy) không được liệt kê là bước:\n%s", out)
	}

	out, _ = run(t, root, "", "run", "status", id, "--json")
	var js struct {
		Running []struct {
			Step      string `json:"step"`
			RunID     string `json:"run_id"`
			LastEvent *struct {
				Type   string `json:"type"`
				Detail string `json:"detail"`
			} `json:"last_event"`
		} `json:"running"`
	}
	if err := json.Unmarshal([]byte(out), &js); err != nil || len(js.Running) != 2 {
		t.Fatalf("run status --json running: %v\n%s", err, out)
	}
	for _, r := range js.Running {
		if r.LastEvent == nil || (r.Step == "b-feat") != (r.LastEvent.Type == "file.modified") {
			t.Fatalf("sự kiện cuối của %s: %+v", r.Step, r.LastEvent)
		}
	}

	// Phiếu đã dừng thì lượt còn ghi running của tiến trình đã chết không được coi là đang chạy.
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Reason = task.StatusBlocked, "chờ người" })
	if out, _ := run(t, root, "", "run", "status", id); strings.Contains(out, "Đang chạy: b-feat") {
		t.Fatalf("phiếu blocked không in bước đang chạy:\n%s", out)
	}
}
