package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"bint/internal/app"
	"bint/internal/task"
)

// Mã thoát riêng của `bint run wait`. 3 và 4 đã là ExitNotImplemented/ExitNotInitialized, 2 là lỗi dùng lệnh, nên blocked và idle dùng
// 10 và 11; 124 và 130 theo quy ước của timeout(1) và shell. Phiên điều phối nên đọc "outcome" của --json thay vì chỉ dựa vào mã.
const (
	exitWaitBlocked  = 10  // outcome blocked: chờ người
	exitWaitIdle     = 11  // outcome idle: phiếu chưa dừng nhưng không có tiến trình nào chạy nó
	exitWaitTimeout  = 124 // outcome timeout
	exitWaitCanceled = 130 // Ctrl-C / ctx huỷ
)

// Nhịp thăm dò state.json, ân hạn chờ tiến trình điều phối nhận phiếu, và thử lại khi đọc state.json lỗi tạm thời; biến để kiểm thử rút ngắn.
var (
	runWaitPoll       = 3 * time.Second
	runWaitGrace      = 10 * time.Second
	runWaitLoadTries  = 4
	runWaitLoadPeriod = 300 * time.Millisecond
)

// Kết cục của `run wait` (trường "outcome" của --json).
const (
	waitDone        = "done"
	waitBlocked     = "blocked"
	waitFailed      = "failed"
	waitCancelled   = "cancelled"
	waitInterrupted = "interrupted"
	waitIdle        = "idle"    // phiếu ở trạng thái đang chạy nhưng không có tiến trình nào chạy nó (không phải lỗi)
	waitTimeout     = "timeout" // hết --timeout, phiếu vẫn đang chạy
)

// waitExitCode ánh xạ kết cục sang mã thoát: 0 done; 10 blocked; 11 idle; 124 hết giờ; còn lại (failed, cancelled, interrupted) 1.
func waitExitCode(outcome string) int {
	switch outcome {
	case waitDone:
		return ExitOK
	case waitBlocked:
		return exitWaitBlocked
	case waitIdle:
		return exitWaitIdle
	case waitTimeout:
		return exitWaitTimeout
	}
	return ExitError
}

// classifyWait cho biết phiếu đã dừng chưa (chỉ đọc, không đối chiếu ghi state). finished=false nghĩa là còn đang chạy.
//
//   - done/cancelled: dừng.
//   - blocked/failed/interrupted: dừng, trừ khi Runner còn sống hoặc bước subagent còn hạn (resume vừa nhận phiếu mà chưa chuyển trạng thái).
//   - created/planned/in_progress/in_review: Runner sống hoặc bước subagent còn hạn thì đang chạy; Runner đã chết thì interrupted (ảo: state.json
//     chưa ghi, `bint run status` sẽ ghi); không có Runner thì chờ hết ân hạn rồi idle.
//
// since khác không: các trạng thái dừng mà State.UpdatedAt trước since coi là bản ghi cũ, chưa tính là dừng.
func classifyWait(t *task.Task, now time.Time, elapsed, grace time.Duration, since time.Time) (outcome string, finished bool) {
	st := &t.State
	alive := st.Runner != nil && task.RunnerAlive(st.Runner) || st.PendingActive(now)
	stale := false
	if !since.IsZero() {
		if u, ok := parseStamp(st.UpdatedAt); ok && u.Before(since) {
			stale = true
		}
	}
	stopped := func(o string) (string, bool) {
		if stale {
			return "", false
		}
		return o, true
	}
	switch s := st.Status; {
	case s == task.StatusDone:
		return stopped(waitDone)
	case s == task.StatusCancelled:
		return stopped(waitCancelled)
	case s == task.StatusBlocked, s == task.StatusFailed, s == task.StatusInterrupted:
		if alive {
			return "", false
		}
		return stopped(map[string]string{task.StatusBlocked: waitBlocked, task.StatusFailed: waitFailed, task.StatusInterrupted: waitInterrupted}[s])
	}
	switch {
	case alive:
		return "", false
	case st.Runner != nil:
		return waitInterrupted, true
	case elapsed < grace:
		return "", false
	}
	return waitIdle, true
}

// idleNextCommand gợi ý lệnh kế tiếp cho phiếu idle: driver session đi tiếp bằng bint run next; còn lại chạy lại workflow trên chính phiếu
// (workflow bước đơn b-req/b-feat/b-review thì b-do, đi tiếp từ chỗ đang dở).
func idleNextCommand(t *task.Task) string {
	if t.State.Classification != nil && t.State.Classification.EffectiveDriver() == task.DriverSession {
		return "bint run next " + t.State.ID
	}
	wf := t.State.Workflow
	switch wf {
	case "", "b-req", "b-feat", "b-review":
		wf = "b-do"
	}
	return "bint run " + wf + " --task " + t.State.ID
}

// runWaitResult là kết quả `bint run wait` (--json); "outcome" luôn có.
type runWaitResult struct {
	TaskID        string   `json:"task_id"`
	Status        string   `json:"status"`
	Outcome       string   `json:"outcome"`
	ExitCode      int      `json:"exit_code"`
	Reason        string   `json:"reason,omitempty"`
	ReasonCode    string   `json:"reason_code,omitempty"`
	WaitedSeconds int      `json:"waited_seconds"`
	OpenQuestions []string `json:"open_questions,omitempty"`
	ResumeCommand string   `json:"resume_command,omitempty"`
	// Note: điều cần biết thêm (vd. tiến trình điều phối đã chết mà state.json chưa ghi nhận).
	Note string `json:"note,omitempty"`
	// Waiting: tiến trình của phiếu còn đang chờ khoá lúc dừng hoặc hết giờ.
	Waiting     string   `json:"waiting,omitempty"`
	CostUSD     *float64 `json:"cost_usd,omitempty"`
	CostPartial bool     `json:"cost_partial,omitempty"`
	// CostSource: estimated khi tổng có phần do Bint quy từ token (không phải harness báo), reported khi mọi phần do harness báo.
	CostSource string `json:"cost_source,omitempty"`
}

func waitSummary(t *task.Task, outcome string, waited time.Duration) runWaitResult {
	res := runWaitResult{TaskID: t.State.ID, Status: t.State.Status, Outcome: outcome, ExitCode: waitExitCode(outcome),
		ReasonCode: t.State.ReasonCode,
		Reason:     truncateRunes(strings.Join(strings.Fields(t.State.Reason), " "), 300), WaitedSeconds: int(waited.Round(time.Second) / time.Second)}
	for _, q := range t.State.OpenQuestions("") {
		res.OpenQuestions = append(res.OpenQuestions, truncateRunes(strings.Join(strings.Fields(q.Text), " "), 300))
	}
	switch {
	case outcome == waitIdle:
		res.ResumeCommand = idleNextCommand(t)
	case task.Paused(t.State.Status):
		res.ResumeCommand = t.State.ResumeCommand()
	}
	if outcome == waitInterrupted && task.Active(t.State.Status) && t.State.Runner != nil {
		res.Note = "tiến trình điều phối (pid " + strconv.Itoa(t.State.Runner.PID) + ") đã chết mà state.json còn ghi " + t.State.Status +
			": chạy bint run status " + t.State.ID + " để ghi nhận interrupted"
	}
	res.Waiting = liveWaitingText(t)
	return res
}

func printWaitSummary(w io.Writer, res runWaitResult) {
	switch res.Outcome {
	case waitIdle:
		fmt.Fprintf(w, "Tác vụ %s: %s, chưa dừng nhưng không có tiến trình nào đang chạy phiếu (idle)", res.TaskID, res.Status)
	case waitTimeout:
		fmt.Fprintf(w, "Tác vụ %s: hết thời gian chờ (%ds), phiếu vẫn %s", res.TaskID, res.WaitedSeconds, res.Status)
	case waitInterrupted:
		if res.Status == task.StatusInterrupted {
			fmt.Fprintf(w, "Tác vụ %s: interrupted", res.TaskID)
		} else {
			fmt.Fprintf(w, "Tác vụ %s: interrupted (state.json còn ghi %s)", res.TaskID, res.Status)
		}
	default:
		fmt.Fprintf(w, "Tác vụ %s: %s", res.TaskID, res.Status)
	}
	if res.Reason != "" {
		fmt.Fprintf(w, " — %s", res.Reason)
	}
	fmt.Fprintln(w)
	if res.Note != "" {
		fmt.Fprintf(w, "! %s\n", res.Note)
	}
	if res.Waiting != "" {
		fmt.Fprintf(w, "  %s\n", res.Waiting)
	}
	for _, q := range res.OpenQuestions {
		fmt.Fprintf(w, "? %s\n", q)
	}
	if res.CostUSD != nil {
		note := ""
		if res.CostPartial {
			note = " (chưa đủ: có lượt không báo chi phí)"
		}
		fmt.Fprintf(w, "Chi phí các lượt con: %s%s\n", costText(*res.CostUSD, res.CostSource), note)
	}
	if res.ResumeCommand != "" {
		fmt.Fprintf(w, "Tiếp tục: %s\n", res.ResumeCommand)
	}
	fmt.Fprintf(w, "Chi tiết: bint run status %s\n", res.TaskID)
}

// loadForWait đọc phiếu id, thử lại vài lần khi đọc lỗi tạm thời (tệp đang được ghi, I/O).
func loadForWait(ws *app.TaskWS, id string) (*task.Task, error) {
	var err error
	for i := 0; i < max(runWaitLoadTries, 1); i++ {
		var t *task.Task
		if t, err = ws.Tasks.Load(id); err == nil {
			return t, nil
		}
		if errors.Is(err, task.ErrNotFound) {
			return nil, err
		}
		time.Sleep(runWaitLoadPeriod)
	}
	return nil, err
}

func newRunWaitCmd(stdio IO) *cobra.Command {
	var (
		asJSON  bool
		timeout time.Duration
		sinceS  string
	)
	c := &cobra.Command{
		Use:   "wait <task-id>",
		Short: "Chờ phiếu do tiến trình khác chạy dừng (xong, chờ người, lỗi) rồi in tóm tắt gọn",
		Long: `Chặn tới khi phiếu rời các trạng thái đang chạy (created / planned / in_progress / in_review), rồi in tóm tắt: trạng thái, lý do,
câu hỏi đang mở, lệnh tiếp tục và tổng chi phí các lượt con. Dành cho phiếu do TIẾN TRÌNH KHÁC chạy (TUI, phiên khác, bint run chạy tách
rời): phiên điều phối chạy lệnh này ở chế độ nền của harness rồi chờ thông báo, thay cho vòng sleep/grep trên bint run status. Lệnh bint run
tự chạy phiếu (kể cả chạy nền) đã báo khi thoát, không cần wait. Driver session (bint run next/complete) không dùng wait.

Đọc state.json theo nhịp vài giây và không ghi state (tiến trình điều phối đã chết chỉ được báo là interrupted kèm gợi ý
bint run status để ghi nhận). Duy nhất ở cuối lệnh nạp spool vào cơ sở dữ liệu để tính chi phí.

Phiếu đã ở trạng thái dừng (done, blocked, failed, interrupted, cancelled) thì trả ngay, trừ khi tiến trình điều phối của nó còn sống
(resume vừa nhận phiếu mà chưa đổi trạng thái thì vẫn chờ). Gọi lệnh SAU khi phiếu đã rời trạng thái dừng; muốn chắc chắn thì thêm
--since <RFC3339>: chỉ coi là dừng khi updated_at của phiếu không trước mốc đó (vd. mốc lấy ngay trước khi resume).

Phiếu ở trạng thái đang chạy mà không có tiến trình nào chạy nó (sau bước đơn bint run b-req|b-feat, hoặc driver session giữa hai
lệnh) không phải lỗi: sau ân hạn vài giây lệnh báo "idle", in trạng thái hiện tại và lệnh kế tiếp gợi ý. Tiến trình điều phối đã chết thì
báo "interrupted". Nên đọc "outcome" trong --json thay vì chỉ dựa vào mã thoát.

Mã thoát: 0 done; 1 failed, cancelled, interrupted hoặc lỗi; 2 dùng sai lệnh; 10 blocked (chờ người); 11 idle (không ai chạy phiếu);
124 hết --timeout (0 = không giới hạn); 130 bị huỷ (Ctrl-C). (3 và 4 đã dành cho chưa hiện thực và chưa init.)
Harness không có chế độ chạy nền: đặt --timeout dưới giới hạn thời gian của lệnh và gọi lại khi outcome là timeout.`,
		Example: `  bint run wait 01J…
  bint run wait 01J… --timeout 30m --json
  bint run wait 01J… --since 2026-12-05T14:00:00Z`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if timeout < 0 {
				return usageError{errors.New("--timeout phải >= 0")}
			}
			var since time.Time
			if sinceS != "" {
				var err error
				if since, err = time.Parse(time.RFC3339, sinceS); err != nil {
					return usageError{fmt.Errorf("--since phải là thời điểm RFC 3339 (vd. 2026-12-05T14:00:00Z): %w", err)}
				}
			}
			ws, err := openTasks(cmd)
			if err != nil {
				return err
			}
			id, err := ws.Tasks.Resolve(args[0])
			if err != nil {
				return err // không tìm thấy (hoặc mơ hồ): thoát ngay
			}
			ctx := cmd.Context()
			start := time.Now()
			var deadline <-chan time.Time
			if timeout > 0 {
				tm := time.NewTimer(timeout)
				defer tm.Stop()
				deadline = tm.C
			}
			for {
				t, err := loadForWait(ws, id)
				if err != nil {
					return err
				}
				outcome, finished := classifyWait(t, time.Now(), time.Since(start), runWaitGrace, since)
				if !finished {
					select {
					case <-ctx.Done():
						return &exitError{code: exitWaitCanceled, err: ctx.Err(), quiet: true}
					case <-deadline:
						outcome = waitTimeout
					case <-time.After(runWaitPoll):
						continue
					}
				}
				res := waitSummary(t, outcome, time.Since(start))
				if outcome != waitTimeout {
					// Chi phí cần nạp spool vào cơ sở dữ liệu: chỉ làm một lần ở cuối, không đối chiếu ghi state.
					if tr, err := app.TaskRuns(ctx, ws, app.TaskRunsOptions{Ref: t.State.ID, NoReconcile: true}); err == nil && tr.TotalUSD != nil {
						res.CostUSD, res.CostPartial = tr.TotalUSD, tr.TotalPartial
						res.CostSource = tr.TotalSource
					}
				}
				if asJSON {
					if err := writeJSON(stdio.Out, res); err != nil {
						return err
					}
				} else {
					printWaitSummary(stdio.Out, res)
				}
				if res.ExitCode == ExitOK {
					return nil
				}
				// Tóm tắt đã nói đủ: không in thêm dòng "lỗi:" (mã thoát là tín hiệu cho phiên điều phối).
				return &exitError{code: res.ExitCode, err: fmt.Errorf("tác vụ %s: %s", res.TaskID, outcome), quiet: true}
			}
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "in kết quả dạng JSON")
	c.Flags().DurationVar(&timeout, "timeout", 0, "thôi chờ sau khoảng này (vd. 30m) và thoát 124; 0 = không giới hạn")
	c.Flags().StringVar(&sinceS, "since", "", "thời điểm RFC 3339: trạng thái dừng có updated_at trước mốc này chưa tính là dừng (dùng ngay sau khi resume)")
	return c
}

// runningStep là một lượt bước đang chạy của tác vụ (run status): bước, thời điểm bắt đầu và hoạt động cuối của agent.
type runningStep struct {
	Step      string                `json:"step"`
	RunID     string                `json:"run_id"`
	Started   string                `json:"started_at"`
	Elapsed   string                `json:"elapsed,omitempty"`
	LastEvent *app.TaskRunLastEvent `json:"last_event,omitempty"`
}

// runningSteps liệt kê các lượt bước đang chạy (kể cả b-goal chạy song song của B′) của tác vụ đang ở trạng thái hoạt động; tác vụ đã dừng
// thì rỗng (lượt còn ghi "running" của tiến trình đã chết không được coi là đang chạy).
func runningSteps(status string, rows []app.TaskRunRow, now time.Time) []runningStep {
	if !task.Active(status) {
		return nil
	}
	var out []runningStep
	for _, i := range app.RunningRows(rows) {
		r := rows[i]
		rs := runningStep{Step: orDash(r.Workflow), RunID: r.RunID, Started: r.Started, LastEvent: r.LastEvent}
		if t, ok := parseStamp(r.Started); ok {
			rs.Elapsed = now.Sub(t).Round(time.Second).String()
		}
		out = append(out, rs)
	}
	return out
}

func parseStamp(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// clock định dạng thời điểm (RFC 3339) thành giờ địa phương HH:MM:SS; không đọc được thì giữ nguyên.
func clock(s string) string {
	if t, ok := parseStamp(s); ok {
		return t.Local().Format("15:04:05")
	}
	return s
}

// formatRunningStep là dòng "Đang chạy: <bước> (run …) từ <giờ>, <thời lượng>; hoạt động cuối: …".
func formatRunningStep(rs runningStep) string {
	s := fmt.Sprintf("Đang chạy: %s (run %s) từ %s", rs.Step, rs.RunID, clock(rs.Started))
	if rs.Elapsed != "" {
		s += ", " + rs.Elapsed
	}
	if e := rs.LastEvent; e != nil {
		s += "; hoạt động cuối: " + e.Type
		if e.Detail != "" {
			s += " " + e.Detail
		}
		s += " lúc " + clock(e.At)
	} else {
		s += "; chưa có sự kiện nào của agent"
	}
	return s
}

// formatWaiting là dòng "Chờ khoá: …" của tiến trình đang chờ khoá worktree (rỗng khi không có hoặc tiến trình đã chết).
func formatWaiting(w *task.Waiting) string {
	w = w.Live()
	if w == nil {
		return ""
	}
	s := w.Describe()
	if w.Since != "" {
		s += ", từ " + clock(w.Since)
	}
	return s
}

// liveWaitingText là dòng chờ khoá của tác vụ t: chỉ khi phiếu còn ở trạng thái hoạt động và tiến trình đang chờ còn sống.
func liveWaitingText(t *task.Task) string {
	if !task.Active(t.State.Status) {
		return ""
	}
	return formatWaiting(t.State.Waiting)
}
