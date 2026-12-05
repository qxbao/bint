package task

import (
	"os"
	"strconv"
	"time"
)

// ClaimRunner ghi tiến trình hiện tại là tiến trình điều phối tác vụ. Trả lỗi nếu
// một tiến trình khác còn sống đang điều phối.
func (t *Task) ClaimRunner(runID string, now time.Time) error {
	if r := t.State.Runner; r != nil && RunnerAlive(r) && r.PID != os.Getpid() {
		return &BusyError{Runner: *r}
	}
	host, _ := os.Hostname()
	t.State.Runner = &Runner{PID: os.Getpid(), Host: host, RunID: runID, Started: Now(now)}
	return nil
}

// BusyError: tác vụ đang được tiến trình khác điều phối.
type BusyError struct{ Runner Runner }

func (e *BusyError) Error() string {
	return "tác vụ đang được `bint run` điều phối (pid " + strconv.Itoa(e.Runner.PID) + ", lượt " + e.Runner.RunID + ")"
}

// EnvRunnerPID: PID của tiến trình `bint run` đang điều phối, truyền cho tiến trình
// agent của từng bước. Agent chạy trong sandbox có không gian PID riêng (Codex,
// Antigravity) không thấy được PID đó; tiến trình con của chính runner thì runner
// chắc chắn còn sống (nó đang chờ bước kết thúc).
const EnvRunnerPID = "BINT_RUNNER_PID"

// RunnerAlive cho biết tiến trình điều phối còn sống. Tiến trình ở máy khác (thư
// mục trạng thái dùng chung qua mạng) được coi là còn sống.
func RunnerAlive(r *Runner) bool {
	if r == nil {
		return false
	}
	if p := os.Getenv(EnvRunnerPID); p != "" && p == strconv.Itoa(r.PID) {
		return true
	}
	host, _ := os.Hostname()
	if r.Host != "" && host != "" && r.Host != host {
		return true
	}
	return processAlive(r.PID)
}

// OwnedByOther cho biết tác vụ đang được một tiến trình `bint run` khác điều phối.
func (t *Task) OwnedByOther() bool {
	r := t.State.Runner
	return r != nil && r.PID != os.Getpid() && RunnerAlive(r)
}

// Reconcile phát hiện tiến trình điều phối đã chết mà không kết thúc tác vụ (bị
// kill, mất điện): tác vụ đang hoạt động chuyển interrupted. Trả về run ID của
// tiến trình đó (để đóng lượt chạy) và true nếu đã thay đổi.
func (t *Task) Reconcile(now time.Time) (string, bool) {
	r := t.State.Runner
	if r == nil || RunnerAlive(r) {
		return "", false
	}
	t.State.Runner = nil
	t.State.Waiting = nil // tiến trình đang chờ khoá cũng đã chết
	if Active(t.State.Status) {
		if err := t.State.Apply(StatusInterrupted, "bint", "tiến trình bint run (pid "+strconv.Itoa(r.PID)+") kết thúc bất thường", Now(now)); err == nil {
			t.State.ReasonCode = CodeRunnerDied
		}
		t.State.Errors = append(t.State.Errors, ErrorRecord{Message: "tiến trình điều phối kết thúc bất thường", At: Now(now), By: "bint", RunID: r.RunID})
	}
	return r.RunID, true
}
