package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/spool"
	"bint/internal/task"
	"bint/internal/ulid"
)

// Máy tắt giữa chừng: tiến trình điều phối chết, lượt con b-do/b-review vẫn ghi "running" trong cơ sở dữ liệu (chỉ lượt điều phối được
// đóng bằng interrupted). `run status` phải hiện các lượt đó là interrupted, không để "running" cạnh dòng interrupted; tiến trình
// điều phối còn sống thì giữ nguyên "running".
func TestRunStatusOrphanRunsShownInterrupted(t *testing.T) {
	root := newLintRepo(t)
	id := newTaskID(t, root, "--no-plan", "Đổi app.txt")

	parent, do, review := ulid.New(), ulid.New(), ulid.New()
	at := time.Now().Add(-5 * time.Minute).UTC()
	ev := func(run, typ string, off time.Duration, p map[string]any) spool.Event {
		return spool.Event{EventID: ulid.New(), Type: typ, Source: "bint-run", Timestamp: at.Add(off), RunID: run, Worktree: root, Payload: p}
	}
	if _, err := spool.Write(filepath.Join(stateRoot(t, root), "spool"),
		ev(parent, spool.WorkflowStarted, 0, map[string]any{"workflow": "b-do", "task_id": id}),
		ev(do, spool.WorkflowStarted, time.Second, map[string]any{"workflow": "b-do", "parent_run_id": parent, "task_id": id}),
		ev(review, spool.WorkflowStarted, 2*time.Second, map[string]any{"workflow": "b-review", "parent_run_id": parent, "task_id": id}),
	); err != nil {
		t.Fatal(err)
	}

	// Tiến trình điều phối còn sống: các lượt còn đang chạy.
	live := liveRunner()
	live.RunID = parent
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Runner = task.StatusInProgress, live })
	out, code := run(t, root, "", "run", "status", id)
	if code != 0 || strings.Count(out, "running") < 3 || strings.Contains(out, "interrupted") {
		t.Fatalf("runner sống: các lượt phải là running: %d\n%s", code, out)
	}

	// Tiến trình điều phối chết: run status ghi nhận interrupted cho tác vụ và hiện mọi lượt mồ côi là interrupted.
	dead := task.Runner{PID: deadPID(t), Host: live.Host, RunID: parent, Started: live.Started}
	updateTask(t, root, id, func(s *task.State) { s.Status, s.Runner = task.StatusInProgress, &dead })
	out, code = run(t, root, "", "run", "status", id)
	if code != 0 || !strings.Contains(out, "Tác vụ "+id+": interrupted") {
		t.Fatalf("run status phải ghi nhận interrupted: %d\n%s", code, out)
	}
	if strings.Contains(out, "running") || strings.Count(out, "interrupted") < 4 { // dòng tác vụ + 3 lượt
		t.Fatalf("lượt của tiến trình đã chết không được hiện running:\n%s", out)
	}
	out, _ = run(t, root, "", "run", "status", id, "--json")
	var js struct {
		Runs []struct {
			RunID  string `json:"run_id"`
			Status string `json:"status"`
		} `json:"runs"`
		Running []any `json:"running"`
	}
	if err := json.Unmarshal([]byte(out), &js); err != nil || len(js.Runs) != 3 || len(js.Running) != 0 {
		t.Fatalf("--json: %v\n%s", err, out)
	}
	for _, r := range js.Runs {
		if r.Status != "interrupted" {
			t.Errorf("lượt %s: %q, mong interrupted", r.RunID, r.Status)
		}
	}
}
