package workflow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bint/internal/eval"
	"bint/internal/flow"
	adapters "bint/internal/harness"
	"bint/internal/harness/hookcore"
	"bint/internal/spool"
	"bint/internal/task"
	"bint/internal/ulid"
)

// Driver session (docs/isolation-subagent-plan.md mục 6): phiên Claude Code đang mở (orchestrator) chạy từng bước
// bằng subagent, còn Bint giữ máy trạng thái và mọi cổng kiểm tra. `next` và `complete` là hai nửa của runStep
// (beginStep / endStep) cắt quanh lời gọi agent; nửa giữa nằm ở task.PendingStep giữa hai lệnh, vì tiến trình
// `bint run next` đã thoát và flock không còn được giữ (xem hợp đồng thuê ở lease.go).
//
//	bint run next <id> --json      → {action: agent|process|done|blocked|failed, …}
//	  Agent(subagent_type, model, prompt)        ← orchestrator chạy subagent
//	bint run complete <id> --run <run_id> [--agent-id <agentId>] [--failed "<lý do>"] --json
//	bint run abort <id>            ← phiên orchestrator chết giữa bước: gỡ bước dở và hợp đồng thuê
//
// Driver session điều phối theo flow của tác vụ: flow tuỳ biến (State.Workflow là tên flow trong .bint/flows) hoặc, với mọi
// tác vụ khác, workflow b-do (Classify → b-req → b-feat → b-review → Finalize). Subagent theo kind của bước
// (bint-planner/implementer/reviewer), model theo role của bước.

// Giá trị của SessionAction.Action.
const (
	ActionAgent   = "agent"   // chạy subagent với prompt này rồi `bint run complete`
	ActionProcess = "process" // role gán harness khác Claude: chạy lệnh Command (bint run <bước|flow> --task [--step]), rồi `bint run next`
	ActionDone    = "done"
	ActionBlocked = "blocked" // chờ người (xem Reason, Questions); người xử lý xong thì `bint run next --resume`
	ActionFailed  = "failed"
	// ActionWait: bước dừng vì lỗi ngoại cảnh (quá tải, hạn mức, mất kết nối) và Bint sẽ tự nối tiếp phiên cũ: chờ tới RetryAt rồi gọi lại
	// `bint run next` (gọi sớm hơn vẫn trả wait). Tác vụ không failed/blocked.
	ActionWait = "wait"
)

// Tên subagent do Bint cài theo role (tệp định nghĩa do `bint init` sinh, phiếu G3b).
const (
	SubagentPlanner     = adapters.SubagentPlanner
	SubagentImplementer = adapters.SubagentImplementer
	SubagentReviewer    = adapters.SubagentReviewer
)

// ErrRunMismatch: `complete --run` không khớp bước đang dở của tác vụ (hoặc tác vụ không có bước dở).
var ErrRunMismatch = errors.New("lượt chạy không khớp bước đang dở của tác vụ")

// PendingStepError: tác vụ có bước đang chạy bằng subagent còn hạn nên `bint run` kiểu tiến trình không chạy được.
type PendingStepError struct {
	TaskID, Step, RunID, Until string
}

func (e *PendingStepError) Error() string {
	return fmt.Sprintf("tác vụ %s có bước %s đang chạy bằng subagent (lượt %s, hết hạn %s): `bint run complete %s --run %s` khi subagent xong, "+
		"hoặc `bint run abort %s` để bỏ bước đó", e.TaskID, e.Step, e.RunID, e.Until, e.TaskID, e.RunID, e.TaskID)
}

// SessionAction là kết quả của `bint run next|complete|abort` (JSON snake_case, mọi trường tuỳ chọn trừ task_id).
type SessionAction struct {
	// Action: agent | process | done | blocked | failed. Rỗng ở `complete` khi tác vụ còn tiếp tục (gọi `next`).
	Action string `json:"action,omitempty"`
	TaskID string `json:"task_id"`
	Status string `json:"task_status,omitempty"`
	// Các trường của action "agent".
	Step       string `json:"step,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Subagent   string `json:"subagent,omitempty"`
	Model      string `json:"model,omitempty"`
	Prompt     string `json:"prompt,omitempty"`
	Worktree   string `json:"worktree,omitempty"`
	ReadOnly   bool   `json:"readonly,omitempty"`
	MaxTurns   *int   `json:"max_turns,omitempty"`
	LeaseUntil string `json:"lease_until,omitempty"`
	// ContinueAgentID khác rỗng: bước nối tiếp phiên của agent này — gửi Prompt (lời nhắn nối tiếp) bằng SendMessage tới agent đó
	// thay vì gọi Agent mới; không gửi được thì `bint run next <id> --fresh` để nhận đề bài đầy đủ.
	ContinueAgentID string `json:"continue_agent_id,omitempty"`
	// RetryAt (RFC3339) và RetryAttempt/RetryMax của action "wait": thời điểm thử lại sớm nhất và lần tự thử đang chờ.
	RetryAt      string `json:"retry_at,omitempty"`
	RetryAttempt int    `json:"retry_attempt,omitempty"`
	RetryMax     int    `json:"retry_max,omitempty"`
	// Command của action "process" (hoặc lệnh kế tiếp ở `complete` khi tác vụ còn tiếp tục).
	Command string `json:"command,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// ReasonCode: như Result.ReasonCode (mã ổn định của Reason; rỗng khi tác vụ không dừng).
	ReasonCode string   `json:"reason_code,omitempty"`
	Questions  []string `json:"questions,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	// Choices: lựa chọn bằng lệnh cho người khi tác vụ blocked chờ quyết định (orchestrator chuyển nguyên văn cho người dùng).
	Choices []Choice `json:"choices,omitempty"`
	// TUIHints: như Result (tầng CLI điền).
	TUIHints []TUIHint `json:"tui_hints,omitempty"`
	// PlanningIssues: lỗi cấu trúc artifact b-req (hợp đồng v1) khiến tác vụ dừng.
	PlanningIssues []task.ArtifactIssue `json:"planning_issues,omitempty"`
	// LastGreen, OpenFindings: như Result (chỉ khi tác vụ dừng blocked/failed).
	LastGreen    *GreenInfo    `json:"last_green,omitempty"`
	OpenFindings []OpenFinding `json:"open_findings,omitempty"`
	// UnaddressedFindings: như Result (khi tác vụ done/blocked/failed).
	UnaddressedFindings []OpenFinding `json:"unaddressed_findings,omitempty"`
	// Commit: như Result.Commit (khi tác vụ done và phiếu bật tự commit).
	Commit *task.CommitRecord `json:"commit,omitempty"`
	// Result: kết quả bước vừa đóng (chỉ ở `complete`).
	Result *StepResult `json:"result,omitempty"`
}

// NextOptions điều khiển Runner.Next.
type NextOptions struct {
	TaskRef string
	// Resume: tiếp tục tác vụ blocked/interrupted/failed (người đã xử lý nguyên nhân).
	Resume bool
	// Answer, Accept, FixRound (cùng Resume): như RunOptions — trả lời b-feat đang chờ; chấp nhận kết quả / cho thêm một vòng sửa
	// sau khi hết vòng sửa review.
	Answer           string
	Accept, FixRound bool
	// NoWait: khoá worktree đang bị giữ thì dừng ngay (blocked) thay vì chờ tới workflow.timeout_minutes.
	NoWait bool
	// Rerun (cùng Resume): bỏ kết quả bước chỉ đọc đang giữ và chạy lại bước đó (như RunOptions.Rerun).
	Rerun bool
	// Fresh: bỏ nối tiếp phiên cũ. Bước dở còn hạn đang là bước nối tiếp được đổi tại chỗ sang đề bài đầy đủ (giữ run_id);
	// không có bước dở thì bước mới dùng đề bài đầy đủ dù bước dừng trước nối tiếp được.
	Fresh bool
}

// CompleteOptions điều khiển Runner.Complete.
type CompleteOptions struct {
	TaskRef string
	// RunID phải khớp lượt của bước đang dở (SessionAction.RunID của `next`).
	RunID string
	// AgentID là agentId của subagent (kết quả công cụ Agent): lưu vào lượt chạy (ghép sự kiện spool theo agent_id) và
	// dùng tìm transcript để tính chi phí (session_cost.go).
	AgentID string
	// Failed khác rỗng: subagent báo thất bại (lý do); bước bị đánh failed.
	Failed string
	NoWait bool
}

// DriverChoice là driver được chọn lúc lập phiếu.
type DriverChoice struct {
	Mode   string // task.DriverProcess | task.DriverSession
	Reason string // task.DriverReason*
}

// NormalizeDriverFlag chuẩn hoá giá trị cờ --driver: ""/auto → ""; process|session giữ nguyên.
func NormalizeDriverFlag(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return "", nil
	case task.DriverProcess:
		return task.DriverProcess, nil
	case task.DriverSession:
		return task.DriverSession, nil
	}
	return "", fmt.Errorf("driver %q không hợp lệ (process | session)", s)
}

// chooseDriver chọn driver cho phiếu mới: cờ tường minh > workflow.driver > process. flagOnly bỏ qua cấu hình.
func (e *Env) chooseDriver(flag string, flagOnly bool) (DriverChoice, error) {
	flag, err := NormalizeDriverFlag(flag)
	if err != nil {
		return DriverChoice{}, err
	}
	switch {
	case flag != "":
		return DriverChoice{Mode: flag, Reason: task.DriverReasonUser}, nil
	case !flagOnly && e.Cfg.Workflow.Driver == "session":
		return DriverChoice{Mode: task.DriverSession, Reason: task.DriverReasonConfig}, nil
	}
	return DriverChoice{Mode: task.DriverProcess, Reason: task.DriverReasonDefault}, nil
}

// sessionEnv đổi Env của Runner sang bản sao cho một lệnh (như Run) và trả hàm khôi phục.
func (r *Runner) sessionEnv() (restore func()) {
	orig := r.Env
	cp := *orig
	r.Env = &cp
	r.Source = "bint-run"
	return func() { r.Env = orig }
}

// sessionState dựng runState cho một lệnh session. Tác vụ của flow tuỳ biến chạy theo flow đó (rs.flowBlock khác rỗng
// nếu flow đã đổi từ lúc lập phiếu hoặc không còn dùng được: lệnh gọi quyết định chặn tác vụ); các tác vụ còn lại theo
// flow nhúng b-do (tên workflow là khoá limits.workflows.b-do và nhãn của lượt cha). Ngân sách của flow và bộ đếm lượt
// sống trong một tiến trình nên mỗi lệnh bắt đầu từ 0 (chưa trừ phần đã dùng ở bước trước).
func (r *Runner) sessionState(t *task.Task, runID string, resume, noWait bool) *runState {
	name, fd, block := StepDo, builtinFlow(StepDo), ""
	if boundFlow(t.State.Workflow) {
		name = t.State.Workflow
		fd, block = r.flowGate(t)
	}
	return &runState{opts: RunOptions{Workflow: name, TaskRef: t.State.ID, Resume: resume, NoWait: noWait}, flow: fd, flowBlock: block,
		t: t, runID: runID, res: &Result{TaskID: t.State.ID, RunID: runID, Steps: []StepResult{}}, ran: map[string]int{},
		limit: r.Cfg.Limits.ForWorkflow(name), session: true}
}

// SessionStep dựng hành động agent từ bước đang dở (gọi lại an toàn: trả đúng prompt đã dựng).
func sessionAgentAction(t *task.Task, ps *task.PendingStep) *SessionAction {
	a := &SessionAction{Action: ActionAgent, TaskID: t.State.ID, Status: t.State.Status, Step: ps.Step, RunID: ps.RunID,
		Subagent: subagentOf(kindOfPending(ps)), Model: ps.Model, Prompt: ps.Prompt, Worktree: t.State.Worktree,
		ReadOnly: readOnlyKind(kindOfPending(ps)), MaxTurns: ps.MaxTurns, LeaseUntil: ps.LeaseUntil, ContinueAgentID: ps.ContinueAgentID}
	if ps.ContinueAgentID != "" {
		a.Notes = append(a.Notes, "bước nối tiếp phiên: gửi `prompt` bằng SendMessage tới agent "+ps.ContinueAgentID+" (KHÔNG gọi Agent mới), rồi `bint run complete "+
			t.State.ID+" --run "+ps.RunID+" --agent-id "+ps.ContinueAgentID+"`; SendMessage không gửi được (agent không còn) thì `bint run next "+t.State.ID+
			" --fresh --json` để nhận đề bài đầy đủ")
	}
	return a
}

// sessionChoice uses the saved effective selection (keyed by the step's role, falling back to the base role's), including
// an intentionally empty model.
func (r *Runner) sessionChoice(t *task.Task, spec StepSpec) (string, string, error) {
	choice, saved := t.State.AgentChoices[spec.Role]
	saved = saved && choice.Harness != ""
	sel := adapters.Selection{Roles: map[string]string{}}
	if saved {
		sel.Roles[spec.Role] = choice.Harness
	}
	if bc := t.State.AgentChoices[spec.Base]; spec.Base != spec.Role && bc.Harness != "" {
		sel.Roles[spec.Base] = bc.Harness // role tuỳ biến chưa cấu hình đi theo lựa chọn đã chụp của role gốc
	}
	h, _, err := adapters.ForRole(r.Cfg, sel, spec.Role, spec.Base)
	if err != nil {
		return "", "", err
	}
	if saved {
		return h, choice.Model, nil
	}
	return h, adapters.RoleModelFor(r.Cfg, h, spec.Role, spec.Base, ""), nil
}

// stopAction dựng hành động dừng (done | blocked | failed) từ trạng thái tác vụ hiện tại.
func (r *Runner) stopAction(rs *runState) *SessionAction {
	st := rs.t.State
	a := &SessionAction{TaskID: st.ID, Status: st.Status, Reason: st.Reason, ReasonCode: st.ReasonCode, Questions: rs.res.Questions,
		Notes: rs.res.Notes, PlanningIssues: rs.res.PlanningIssues, Choices: choicesFor(rs.t)}
	if pr := rs.retry; pr != nil && rs.session && !task.Paused(st.Status) {
		// Bước dừng vì lỗi ngoại cảnh, Bint tự nối tiếp: không failed/blocked, driver chờ tới RetryAt.
		a.Action, a.RetryAt, a.RetryAttempt, a.RetryMax = ActionWait, pr.retryAt, pr.dec.Attempt, pr.dec.Max
		a.Reason = fmt.Sprintf("bước %s dừng vì lỗi ngoại cảnh (%s): tự thử lại lần %d/%d lúc %s", pr.step, pr.reason, pr.dec.Attempt, pr.dec.Max, pr.retryAt)
		a.ReasonCode = pr.code
		return a
	}
	switch st.Status {
	case task.StatusDone:
		a.Action = ActionDone
		a.Commit = st.Committed
	case task.StatusFailed:
		a.Action = ActionFailed
	default:
		a.Action = ActionBlocked
		if a.Reason == "" {
			a.Reason = rs.res.Reason
		}
		if a.ReasonCode == "" {
			a.ReasonCode = rs.res.ReasonCode
		}
	}
	if st.Status == task.StatusBlocked || st.Status == task.StatusFailed {
		a.LastGreen, a.OpenFindings = r.Env.GreenReport(context.Background(), rs.t)
	}
	if st.Status == task.StatusDone || st.Status == task.StatusBlocked || st.Status == task.StatusFailed {
		a.UnaddressedFindings = unaddressedFindings(rs.t)
	}
	return a
}

// claimSession nhận quyền điều phối tác vụ cho một lệnh session và, nếu open, mở lượt cha mới khi cần. Lượt cha
// (State.SessionRun) mở ở `next` đầu tiên và đóng khi tác vụ dừng; tác vụ đang dừng (paused) thì lượt cũ đã đóng nên
// `next` mở lượt mới. `complete`/`abort` (open=false) dùng lại lượt đang có. Trả lỗi (BusyError) nếu tiến trình điều
// phối khác đang sống.
func (r *Runner) claimSession(rs *runState, open bool) error {
	id := rs.t.State.ID
	var run, parent string
	var spend *task.SessionSpend
	opened := false
	nt, err := r.Tasks.Update(id, r.now(), func(t *task.Task) error {
		// Mọi quyết định dựa trên bản phiếu nạp dưới khoá, không dựa trên bản nạp trước đó: giữa hai lần nạp một `next`
		// khác có thể đã mở bước, ghi PendingStep và nhả quyền (TOCTOU). Bước dở còn hạn thì không nhận quyền để đóng nó.
		if open && t.State.PendingActive(leaseNow()) {
			return errPendingActive
		}
		run, opened = t.State.SessionRun, false
		switch {
		case open && (run == "" || task.Paused(t.State.Status)):
			run, opened = ulid.New(), true
		case run == "":
			if ps := t.State.PendingStep; ps != nil && ps.ParentRunID != "" {
				run = ps.ParentRunID
			} else {
				run = ulid.New()
			}
		}
		parent = t.State.LastRun()
		spend = nil
		if sp := t.State.SessionSpend; sp != nil && sp.RunID == run {
			c := *sp
			spend = &c
		}
		if err := t.ClaimRunner(run, r.now()); err != nil {
			return err
		}
		if opened || t.State.SessionRun == "" {
			t.State.SessionRun = run
			t.State.LinkRun(run)
		}
		return nil
	})
	if err != nil {
		if nt != nil {
			rs.t = nt // bản mới nhất, để người gọi xử lý errPendingActive theo đúng trạng thái hiện tại
		}
		return err
	}
	rs.t, rs.runID, rs.res.RunID = nt, run, run
	if spend != nil { // ngân sách b-do đã dùng ở các lệnh trước của cùng lượt cha
		rs.spent, rs.turns, rs.costMissing, rs.costKnown, rs.costEstimated = spend.Cost, spend.Turns, spend.CostUnknown, spend.Cost > 0, spend.CostEstimated
		rs.costSourceUnknown = spend.Cost > 0 && !spend.SourceKnown
	}
	r.RunID = run
	if opened {
		r.emitRun(run, spool.WorkflowStarted, map[string]any{"workflow": StepDo, "parent_run_id": parent, "driver": task.DriverSession,
			"bint_version": r.Version, "task_id": nt.State.ID})
	}
	return nil
}

// errPendingActive: claimSession(open) thấy bước dở còn hạn (do một `next` khác vừa mở) nên không nhận quyền.
var errPendingActive = errors.New("tác vụ có bước dở còn hạn")

// pendingAction là hành động cho tác vụ có bước dở còn hạn (nil nếu không có). Tác vụ đang chạy: trả lại đúng bước
// (gọi lại an toàn). Tác vụ đang dừng (blocked/interrupted vì `complete` bị ngắt hoặc khoá bị chặn): bước và hợp đồng
// còn nguyên, subagent đã xong việc — KHÔNG trả action agent (orchestrator sẽ chạy lại subagent) mà chỉ lệnh đóng bước.
func pendingAction(t *task.Task) *SessionAction {
	ps := t.State.PendingStep
	if ps == nil || !t.State.PendingActive(leaseNow()) {
		return nil
	}
	if !task.Paused(t.State.Status) {
		return sessionAgentAction(t, ps)
	}
	id := t.State.ID
	return &SessionAction{Action: ActionBlocked, TaskID: id, Status: t.State.Status, Step: ps.Step, RunID: ps.RunID,
		ReasonCode: task.CodeStepPending,
		LeaseUntil: ps.LeaseUntil, Command: "bint run complete " + id + " --run " + ps.RunID + " --json",
		Reason: fmt.Sprintf("tác vụ %s đang %s (%s) nhưng bước %s (lượt %s) vẫn còn hạn tới %s: KHÔNG chạy lại subagent; "+
			"gọi `bint run complete %s --run %s` để đóng bước, hoặc `bint run abort %s` để bỏ nó",
			id, t.State.Status, t.State.Reason, ps.Step, ps.RunID, ps.LeaseUntil, id, ps.RunID, id)}
}

// releaseSession nhả quyền điều phối sau một lệnh mà tác vụ còn tiếp tục (không đóng lượt cha).
func (r *Runner) releaseSession(rs *runState) {
	if t, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
		if t.State.Runner != nil && t.State.Runner.RunID == rs.runID {
			t.State.Runner = nil
		}
		return nil
	}); err == nil {
		rs.t = t
	}
}

// endSession đóng lượt cha khi tác vụ dừng (done/blocked/failed/interrupted): nhả quyền, ghi workflow.finished và
// xoá State.SessionRun. Trả hành động dừng.
func (r *Runner) endSession(rs *runState) *SessionAction {
	r.finish(rs)
	if t, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
		if t.State.SessionRun == rs.runID {
			t.State.SessionRun = ""
		}
		return nil
	}); err == nil {
		rs.t = t
	}
	return r.stopAction(rs)
}

// pendingReview trả vòng review mới nhất khi nó chưa được áp quyết định (review chạy riêng bằng tiến trình).
func pendingReview(t *task.Task) *task.ReviewRound {
	if t.State.Status != task.StatusInReview || t.State.AwaitingLand || t.State.Landed != nil {
		return nil
	}
	rev, err := t.LoadReview()
	if err != nil {
		return nil
	}
	if last := rev.Last(); last != nil && last.Round > t.State.ReviewDecided {
		return last
	}
	return nil
}

// nextAfterLoad, runAfterLoad: chỉ để kiểm thử — chạy giữa lần nạp phiếu và lần nhận quyền điều phối (khe TOCTOU).
var nextAfterLoad, runAfterLoad func()

// Next trả hành động kế tiếp của tác vụ (driver session). Bước agent: mở bước (chuyển trạng thái, giới hạn, khoá,
// ảnh chụp, prompt), ghi State.PendingStep và hợp đồng thuê rồi trả flock — gọi lại khi bước còn hạn trả đúng
// bước đó, không mở bước mới. Bước gán harness khác Claude trả `process`. Phần việc không cần agent (kiểm phạm vi và
// kiểm chứng sau b-feat, quyết định sau review chạy riêng, finalize) chạy ngay trong lệnh này.
func (r *Runner) Next(ctx context.Context, o NextOptions) (*SessionAction, error) {
	defer r.sessionEnv()()
	if o.Rerun && !o.Resume {
		return nil, fmt.Errorf("--rerun chỉ dùng cùng --resume")
	}
	t, err := r.Tasks.Load(o.TaskRef)
	if err != nil {
		return nil, err
	}
	t = r.Reconcile(t)
	id := t.State.ID
	if !o.Resume && (o.Answer != "" || o.Accept || o.FixRound) {
		return nil, fmt.Errorf("--answer/--accept/--fix-round chỉ dùng cùng --resume (bint run next %s --resume …)", id)
	}
	if err := checkResumeFlags(t, o.Answer, o.Accept, o.FixRound, r.Cfg.Workflow.MaxReviewRounds); err != nil {
		return nil, err
	}
	switch t.State.Status {
	case task.StatusDone:
		return &SessionAction{Action: ActionDone, TaskID: id, Status: t.State.Status, Reason: t.State.Reason, Commit: t.State.Committed}, nil
	case task.StatusCancelled:
		return nil, fmt.Errorf("tác vụ %s đã %s", id, t.State.Status)
	}
	freshNote := ""
	if o.Fresh {
		if nt := r.freshenPending(t); nt != nil {
			t = nt
			freshNote = "--fresh: bước " + t.State.PendingStep.Step + " (lượt " + t.State.PendingStep.RunID + ") đổi sang đề bài đầy đủ; gọi Agent mới với `prompt`, không SendMessage"
		}
	}
	// Bước còn hạn: trả lại đúng nó (gọi lại an toàn); tác vụ đang dừng thì chỉ lệnh đóng bước.
	if a := pendingAction(t); a != nil {
		if freshNote != "" {
			a.Notes = append(a.Notes, freshNote)
		}
		return a, nil
	}
	if !o.Resume && !o.Fresh {
		// Bước dừng vì lỗi ngoại cảnh, đang chờ lần tự thử lại: chưa tới giờ thì vẫn trả wait (gọi sớm an toàn). --resume/--fresh bỏ chờ.
		if a := r.retryWaitAction(t); a != nil {
			return a, nil
		}
	}
	if nextAfterLoad != nil {
		nextAfterLoad()
	}
	if task.Paused(t.State.Status) {
		rs := r.sessionState(t, "", false, o.NoWait) // chỉ để dựng hành động dừng
		rs.res.Reason, rs.res.ReasonCode = t.State.Reason, t.State.ReasonCode
		switch {
		case !o.Resume:
			a := r.stopAction(rs)
			if t.State.PendingStep == nil {
				a.Notes = append(a.Notes, "tiếp tục sau khi xử lý nguyên nhân: bint run next "+id+" --resume")
			}
			return a, nil
		case len(t.State.PendingPaths) > 0:
			a := r.stopAction(rs)
			a.Action, a.ReasonCode = ActionBlocked, task.CodeProtectedPaths
			a.Reason = fmt.Sprintf("tác vụ %s có thay đổi chờ người duyệt: %s (bint task approve %s)", id, strings.Join(t.State.PendingPaths, ", "), id)
			return a, nil
		}
	}
	rs := r.sessionState(t, "", o.Resume, o.NoWait)
	if err := r.claimSession(rs, true); err != nil {
		if !errors.Is(err, errPendingActive) {
			return nil, err
		}
		// Một `next` khác vừa mở bước giữa lúc nạp và nhận quyền: trả lại đúng bước đó, không đóng nó như hết hạn.
		if a := pendingAction(rs.t); a != nil {
			return a, nil
		}
		// Bước còn hạn lúc claimSession kiểm nhưng hết hạn ngay trước pendingAction: không có gì để trả lại, nên nhận quyền
		// lại một lần — lần này bước đã hết hạn và đi tiếp nhánh "bước dở đã hết hạn" bên dưới. Không bao giờ trả (nil, nil).
		if err := r.claimSession(rs, true); err != nil {
			if errors.Is(err, errPendingActive) {
				return nil, fmt.Errorf("tác vụ %s: bước dở đổi trạng thái liên tục khi nhận quyền điều phối, thử lại `bint run next %s`: %w", id, id, err)
			}
			return nil, err
		}
	}
	stopped := false
	defer func() {
		if !stopped {
			r.releaseSession(rs)
		}
	}()
	stop := func() (*SessionAction, error) {
		stopped = true
		return r.endSession(rs), nil
	}

	rerunMsg := ""
	var pre *ContinueDecision // quyết định nối tiếp tính trước chuyển trạng thái (câu hỏi b-req đã trả lời)
	var contNotes []string
	if !o.Resume && rs.t.State.Status == task.StatusCreated {
		contNotes = append(contNotes, r.ScopeOverlapNotes(rs.t)...) // cảnh báo chồng phạm vi chỉ ở bước đầu tiên của phiếu (còn created), không lặp mỗi next
	}
	if task.Paused(rs.t.State.Status) { // chỉ tới đây khi o.Resume
		note := noteResume(rs.t, o.Answer)
		to, why := r.resumeTarget(rs, o.Accept, o.FixRound, note)
		// Câu hỏi mở của b-req đã được trả lời: nối tiếp planner cũ (mở lại bước plan từ created) thay vì vào thẳng b-feat. Không
		// nối tiếp được (không handle, cây đổi, --fresh) thì giữ hành vi cũ: to = ResumeFrom, vào thẳng bước sau plan.
		if cd, ok := r.planContinuation(ctx, rs, o.Fresh, true, rs.t.State.ResumeFrom); ok && !o.Accept && !o.FixRound && !note {
			if cd.Continue {
				to, pre = task.StatusCreated, &cd
			} else if planDocsMissing(rs.t) {
				// Planner dừng hỏi trước khi viết kế hoạch: chạy lại bước plan với đề bài đầy đủ (b-feat không chạy được khi thiếu plan.md/tasks.md).
				to = task.StatusCreated
				contNotes = append(contNotes, "chạy lại bước plan (đề bài đầy đủ kèm câu trả lời) để viết plan.md/tasks.md: "+cd.Why)
			} else if cd.Why != "" {
				contNotes = append(contNotes, "không nối tiếp planner cũ: "+cd.Why)
			}
		}
		if o.Rerun {
			// Bỏ kết quả bước giữ trước (kể cả vòng review của nó: không áp lại quyết định đó, review sẽ chạy lại).
			var dropped *task.HeldStep
			if t, err := r.Tasks.Update(id, r.now(), func(t *task.Task) error {
				h, err := dropHeldForRerun(t, true)
				dropped = h
				return err
			}); err != nil {
				return nil, err
			} else {
				rs.t = t
			}
			rerunMsg = rerunNote(dropped)
			rs.res.Notes = append(rs.res.Notes, rerunMsg)
		}
		if held := rs.t.State.HeldStep; to == task.StatusInReview && !(held != nil && held.Kind == string(flow.KindReview)) {
			// Người đã xem phát hiện review lúc tác vụ dừng; resume không áp lại quyết định cũ (sẽ dừng lại y hệt).
			// Bước review đang giữ (cây đổi trong lúc chạy) thì ngược lại: vòng review của nó chưa được áp, để cổng sau bước áp.
			if rev, err := rs.t.LoadReview(); err == nil {
				if last := rev.Last(); last != nil {
					if t, err := r.Tasks.Update(id, r.now(), func(t *task.Task) error {
						t.State.ReviewDecided = max(t.State.ReviewDecided, last.Round)
						return nil
					}); err == nil {
						rs.t = t
					}
				}
			}
		}
		if err := r.transition(rs, to, why); err != nil {
			return stop()
		}
		r.applyResume(rs, o.Answer, o.FixRound, note, rs.reviewFixStep(rs.currentReview()))
		rs.goalResume = true
		if o.Accept {
			rs.acceptReview, rs.accepted = true, true
		} else if !note { // chỉ dẫn cho b-feat: chạy lại b-feat, không vào thẳng finalize hay bỏ vòng sửa
			r.markFinalizeResume(ctx, rs, to, o.Rerun)
			r.markVerifiedFixResume(ctx, rs, to, o.Rerun)
		}
	}
	// Bước dở đã hết hạn (claimSession đã loại bước còn hạn dưới khoá phiếu): đóng như bước quá giờ (vẫn kiểm chỉ đọc để báo vi phạm).
	if ps := rs.t.State.PendingStep; ps != nil {
		r.closePending(ctx, rs, ps, closeArgs{reason: "hết hạn thuê khoá, không có lệnh complete", timedOut: true})
		if t, err := r.Tasks.Load(id); err == nil {
			rs.t = t
		}
		return stop()
	}
	if rs.flowBlock != "" {
		// Flow tuỳ biến đã đổi từ lúc lập phiếu (hoặc không còn dùng được): không mở bước nào.
		r.block(rs, task.CodeFlowChanged, rs.flowBlock)
		return stop()
	}
	taskRoot, rootErr := r.RootFor(rs.t)
	if rootErr == nil && taskRoot != r.Root {
		r.Env.Root = taskRoot
	}
	if rootErr != nil {
		r.fail(rs, "", task.CodeWorktreeFailed, "thư mục làm việc của tác vụ không còn: "+rootErr.Error())
		return stop()
	}
	if !r.ensureWorktree(ctx, rs) {
		return stop()
	}
	r.refreshSharedBase(ctx, rs) // tác vụ shared chưa bắt đầu: mốc Base theo HEAD lúc chạy, không phải lúc lập phiếu
	if a := r.Assess(rs.t); len(a.Questions) > 0 && strings.TrimSpace(rs.t.Ticket.Verify.Command) == "" {
		if !r.askVerify(rs, a) {
			return stop()
		}
	}

	if rs.acceptReview {
		rs.acceptReview = false // --accept: vào thẳng finalize (như Run)
		if !r.finalize(ctx, rs) {
			return stop()
		}
	}
	for guard := 0; guard < rs.loopGuard(r.fixCeiling(rs)); guard++ {
		if ctx.Err() != nil {
			r.interrupt(rs, task.CodeUserCancelled, "người dùng huỷ")
			return stop()
		}
		if rs.t.State.HeldStep != nil {
			// Bước chỉ đọc đã xong (cây đổi trong lúc chạy, người đã xem rồi resume): chỉ áp cổng sau bước, trước quyết
			// định review chưa áp (vòng của chính bước giữ).
			if h := r.takeHeld(rs); h != nil { // nil: bước giữ thuộc flow khác, đã bỏ kèm ghi chú
				if !r.afterHeld(ctx, rs, h.Step) {
					return stop()
				}
			}
			continue
		}
		if last := pendingReview(rs.t); last != nil {
			// Review chạy riêng bằng tiến trình (role reviewer gán harness khác) đã ghi kết quả nhưng chưa ai áp quyết định.
			if !r.reviewDecision(ctx, rs, last) {
				return stop()
			}
			continue
		}
		step := r.nextStep(rs)
		if step == "" {
			return stop()
		}
		if step == stepGoalCheck {
			// b-goal đã xong ở lượt trước và người vừa duyệt phạm vi; chỉ còn đóng băng và cổng mốc.
			if !r.afterGoal(ctx, rs) {
				return stop()
			}
			continue
		}
		if step == stepCheck {
			// Bước implement đã xong (kể cả chạy riêng bằng tiến trình); chỉ còn kiểm phạm vi và kiểm chứng.
			if !r.afterStep(ctx, rs, rs.currentImplement().ID) {
				return stop()
			}
			continue
		}
		spec := rs.spec(step)
		h, _, err := r.sessionChoice(rs.t, spec)
		if err != nil {
			r.fail(rs, step, task.CodeInternalError, err.Error())
			return stop()
		}
		if h != "claude" {
			// Role gán harness khác Claude: không có subagent cho nó, bước chạy kiểu tiến trình.
			a := &SessionAction{Action: ActionProcess, TaskID: id, Status: rs.t.State.Status, Step: step, Worktree: rs.t.State.Worktree,
				Command: processCommand(rs.flow, step, id, o.Fresh), Notes: []string{fmt.Sprintf("role %s gán harness %s: chạy lệnh này rồi `bint run next %s --json`",
					spec.Role, h, id)}}
			return a, nil
		}
		last := rs.t.State.LastStep // grantPending xoá LastStep: chụp trước để dựng lời nhắn nối tiếp
		dec := r.decideContinuation(ctx, rs, step, o.Fresh, ViaSubagent, "", "")
		if pre != nil && pre.Step == step {
			dec = *pre
		}
		sr, ok := r.beginStep(ctx, rs, step, true)
		if !ok {
			return stop()
		}
		ps := r.pendingFrom(rs, sr)
		if dec.Continue {
			r.armContinuation(rs, ps, last)
		} else if dec.Why != "" {
			contNotes = append(contNotes, "không nối tiếp phiên cũ: "+dec.Why)
		}
		if err := r.grantPending(rs, sr, ps); err != nil {
			r.fail(rs, step, task.CodeInternalError, "ghi bước dở và hợp đồng thuê khoá: "+err.Error())
			return stop()
		}
		sr.release() // trả flock: từ đây hợp đồng thuê giữ chỗ
		act := sessionAgentAction(rs.t, ps)
		act.Notes = append(act.Notes, contNotes...)
		if rerunMsg != "" {
			act.Notes = append(act.Notes, rerunMsg)
		}
		return act, nil
	}
	r.fail(rs, "", task.CodeInternalError, "vòng điều phối không dừng (bất thường)")
	return stop()
}

// processCommand là lệnh chạy một bước bằng tiến trình (role gán harness khác Claude). Bốn workflow gốc ban đầu: tên bước
// cũng là tên workflow một bước (`bint run b-feat --task`); flow tuỳ biến và b-debug: chạy đúng một bước của flow bằng --step.
// fresh (`bint run next --fresh`) truyền tiếp thành --fresh để lệnh tiến trình cũng bỏ nối tiếp phiên của bước dừng gần nhất.
func processCommand(fd flow.Def, step, id string, fresh bool) string {
	cmd := "bint run " + step + " --task " + id
	if !flow.Legacy(fd.Name) {
		cmd = "bint run " + fd.Name + " --task " + id + " --step " + step
	}
	if fresh {
		cmd += " --fresh"
	}
	return cmd + " --json"
}

// pendingFrom dựng PendingStep từ bước vừa mở.
func (r *Runner) pendingFrom(rs *runState, sr *stepRun) *task.PendingStep {
	now := leaseNow()
	until := now.Add(time.Duration(r.Cfg.Workflow.TimeoutMinutes) * lockWaitUnit)
	return &task.PendingStep{RunID: sr.child, ParentRunID: rs.runID, Step: sr.step, Mode: leaseModeName(sr.mode),
		Snapshot: sr.snapBefore, FeatBefore: sr.featBefore, TasksBefore: sr.tasksBefore, FirstFeat: sr.firstFeat, Harness: sr.harness, Model: sr.reqModel,
		Kind: string(sr.kind), Subagent: subagentOf(sr.kind), Prompt: sr.prompt, MaxTurns: sr.maxTurns,
		StartedAt: sr.started.UTC().Format(time.RFC3339Nano), LeaseUntil: until.UTC().Format(time.RFC3339Nano)}
}

// grantPending ghi hợp đồng thuê (đang giữ flock của bước) rồi bước dở vào phiếu. Lỗi thì gỡ cả hai và nhả khoá.
func (r *Runner) grantPending(rs *runState, sr *stepRun, ps *task.PendingStep) error {
	id := rs.t.State.ID
	err := grantLease(r.Tasks.Dir, r.Root, leaseEntry{Task: id, Step: ps.Step, RunID: ps.RunID, Mode: ps.Mode,
		At: ps.StartedAt, Until: ps.LeaseUntil})
	if err == nil {
		var nt *task.Task
		nt, err = r.Tasks.Update(id, r.now(), func(t *task.Task) error {
			t.State.PendingStep = ps
			t.State.LastStep = nil // bước thật sự bắt đầu: bước dừng cũ không còn là "gần nhất" (cùng lần ghi với PendingStep)
			return nil
		})
		if err == nil {
			rs.t = nt
			r.writeSessionStep(rs, ps)
			return nil
		}
		releaseLease(r.Tasks.Dir, r.Root, id, ps.RunID, false)
	}
	removeSessionSteps(r.Tasks.Dir, ps)
	sr.release()
	return err
}

// sessionStepGrace: tệp session-steps quá hạn lâu hơn mức này (phiên chết giữa bước) bị dọn ở lần mở bước kế tiếp.
const sessionStepGrace = 24 * time.Hour

// writeSessionStep ghi runtime/session-steps/<run_id>.json cho hook (guardrail bint-worktree, mục 12.14): worktree của bước và
// việc tác vụ có chạy trong worktree riêng không. Ghi cho MỌI bước subagent (cả shared) để hook phân biệt "tác vụ shared" với
// "không ánh xạ được". Lỗi chỉ ghi chú, không làm hỏng bước: không có tệp thì guardrail rơi về fail-closed có giới hạn.
func (r *Runner) writeSessionStep(rs *runState, ps *task.PendingStep) {
	runtimeDir := filepath.Dir(r.Tasks.Dir)
	hookcore.PruneSessionSteps(runtimeDir, leaseNow(), sessionStepGrace)
	wt, err := filepath.Abs(r.Root)
	if err != nil {
		wt = r.Root
	}
	rec := hookcore.SessionStepRecord{RunID: ps.RunID, TaskID: rs.t.State.ID, Step: ps.Step,
		Subagent: ps.Subagent, Worktree: wt, Isolated: rs.t.State.Origin != "", Until: ps.LeaseUntil}
	if task.IsBPrime(rs.t) {
		// Luồng B′: subagent không có biến môi trường riêng, rào đọc đi qua bản ghi này (hook: hookcore.denyReadEnv).
		switch flow.Kind(ps.Kind) {
		case flow.KindGoal:
			rec.DenyRead = probeDenyRead(rs.t)
		case flow.KindReview:
			rec.DenyRead = []string{rs.t.ArtifactPath("plan"), rs.t.ArtifactPath("tasks")}
		}
	}
	err = hookcore.WriteSessionStep(runtimeDir, rec)
	if err == nil && ps.OriginRunID != "" {
		// Bước nối tiếp: prompt đầu của subagent nêu run ID của lượt gốc, nên hook tra theo run ID đó (bản ghi alias).
		rec.RunID = ps.OriginRunID
		err = hookcore.WriteSessionStep(runtimeDir, rec)
	}
	if err != nil {
		rs.res.Notes = append(rs.res.Notes, "không ghi được tệp ánh xạ worktree cho hook ("+err.Error()+"): rào chắn đường dẫn rơi về chính sách fail-closed")
	}
}

// removeSessionStep gỡ tệp session-steps của bước (nơi nào bước dở bị gỡ thì gọi nơi đó). Lỗi bị bỏ qua: tệp mồ côi chỉ còn
// tác dụng tới hết hạn thuê.
func removeSessionStep(tasksDir, runID string) {
	if runID != "" {
		hookcore.RemoveSessionStep(filepath.Dir(tasksDir), runID)
	}
}

// removeSessionSteps gỡ tệp session-steps của bước dở và bản ghi alias của lượt gốc (bước nối tiếp).
func removeSessionSteps(tasksDir string, ps *task.PendingStep) {
	removeSessionStep(tasksDir, ps.RunID)
	removeSessionStep(tasksDir, ps.OriginRunID)
}

// closeArgs là thông tin đóng một bước dở.
type closeArgs struct {
	failed  string // lý do subagent báo thất bại
	agentID string
	// timedOut: bước quá hạn thuê. reason ghi vào kết quả khi timedOut.
	timedOut bool
	reason   string
}

// closePending là nửa sau của bước dở: lấy lại khoá đúng chế độ của bước, kiểm chỉ đọc, ghi kết quả (endStep), rồi gỡ
// bước dở và hợp đồng thuê (trong lúc còn giữ khoá). Dùng chung cho Complete, Next và Run khi bước hết hạn. Trả
// true nếu bước hoàn thành (afterStep còn việc); false thì trạng thái tác vụ đã đặt.
func (r *Runner) closePending(ctx context.Context, rs *runState, ps *task.PendingStep, a closeArgs) bool {
	mode := LockExclusive
	if ps.Mode == leaseModeName(LockShared) {
		mode = LockShared
	}
	lock, ok := r.lockStep(ctx, rs, ps.Step, mode)
	if !ok {
		return false
	}
	started, err := time.Parse(time.RFC3339Nano, ps.StartedAt)
	if err != nil {
		started = leaseNow()
	}
	id := rs.t.State.ID
	kind := kindOfPending(ps)
	sr := &stepRun{step: ps.Step, kind: kind, child: ps.RunID, stepID: "st_" + ps.RunID, readOnly: readOnlyKind(kind), mode: mode,
		snapBefore: ps.Snapshot, featBefore: ps.FeatBefore, tasksBefore: ps.TasksBefore, firstFeat: ps.FirstFeat, started: started, maxTurns: ps.MaxTurns,
		reqModel: ps.Model, harness: ps.Harness, stepLog: rs.t.LogPath(ps.Step + "-" + ps.RunID + ".log"), lock: lock,
		agentID: a.agentID, timedOut: a.timedOut, agentFailed: a.failed != "", continuations: ps.Continuations,
		originRunID: ps.OriginRunID, usageBase: ps.UsageBase}
	root := r.Root
	sr.onEnd = func() {
		r.Tasks.Update(id, r.now(), func(t *task.Task) error {
			if t.State.PendingStep != nil && t.State.PendingStep.RunID == ps.RunID {
				t.State.PendingStep = nil
			}
			return nil
		})
		releaseLease(r.Tasks.Dir, root, id, ps.RunID, false)
		removeSessionSteps(r.Tasks.Dir, ps)
	}
	res := eval.AgentResult{Duration: max(leaseNow().Sub(started), 0), TimedOut: a.timedOut, Model: ps.Model}
	switch {
	case a.failed != "":
		res.ExitCode, res.Error = 1, a.failed
		// Lý do khớp bộ phân loại lỗi hạ tầng của eval (429/5xx/quá tải): bước dừng vì nguyên nhân ngoại cảnh, nối tiếp được.
		res.Infra, res.QuotaHit = eval.ClassifyInfraMessage(a.failed)
	case a.timedOut && a.reason != "":
		res.Error = a.reason
	}
	r.fillSubagentUsage(rs, &res, sr, a.agentID)
	sr.isoLeak = r.auditIsolation(rs, ps, a.agentID)
	ok = r.endStep(ctx, rs, sr, res)
	r.saveSessionSpend(rs)
	return ok
}

// Complete đóng bước đang dở: subagent đã xong (hoặc báo thất bại). Làm phần sau của bước như `bint run` (kiểm chỉ
// đọc, phạm vi, kiểm chứng, tài liệu, quyết định sau review). Không mở bước mới: tác vụ còn tiếp tục thì Action
// rỗng, gọi `bint run next`. run_id sai (hoặc không có bước dở) ⇒ ErrRunMismatch, không đổi gì.
func (r *Runner) Complete(ctx context.Context, o CompleteOptions) (*SessionAction, error) {
	defer r.sessionEnv()()
	t, err := r.Tasks.Load(o.TaskRef)
	if err != nil {
		return nil, err
	}
	t = r.Reconcile(t)
	id := t.State.ID
	ps := t.State.PendingStep
	if ps == nil || o.RunID == "" || ps.RunID != o.RunID {
		have := "tác vụ không có bước dở"
		if ps != nil {
			have = "bước dở là lượt " + ps.RunID
		}
		return nil, fmt.Errorf("%w: --run %q (%s)", ErrRunMismatch, o.RunID, have)
	}
	root, rerr := r.RootFor(t)
	if rerr != nil {
		return nil, fmt.Errorf("thư mục làm việc của tác vụ không còn: %w", rerr)
	}
	r.Env.Root = root
	rs := r.sessionState(t, "", false, o.NoWait)
	if err := r.claimSession(rs, false); err != nil {
		return nil, err
	}
	stopped := false
	defer func() {
		if !stopped {
			r.releaseSession(rs)
		}
	}()
	stop := func() (*SessionAction, error) {
		stopped = true
		return r.endSession(rs), nil
	}
	if task.Paused(rs.t.State.Status) {
		// Lệnh complete trước đó bị ngắt giữa chừng (hoặc khoá bị chặn): bước vẫn dở nên tiếp tục đóng nó.
		to := rs.t.State.ResumeFrom
		if to == "" {
			to = task.StatusInProgress
		}
		if err := r.transition(rs, to, "tiếp tục (bint run complete)"); err != nil {
			return stop()
		}
	}
	if o.AgentID != "" {
		if nt, err := r.Tasks.Update(id, r.now(), func(t *task.Task) error {
			for _, ar := range t.State.AgentRuns {
				if ar.AgentID == o.AgentID && ar.RunID == ps.RunID {
					return nil
				}
			}
			t.State.AgentRuns = append(t.State.AgentRuns, task.AgentRun{AgentID: o.AgentID, RunID: ps.RunID})
			return nil
		}); err == nil {
			rs.t = nt
		}
	}
	expired := !rs.t.State.PendingActive(leaseNow())
	ok := r.closePending(ctx, rs, ps, closeArgs{failed: strings.TrimSpace(o.Failed), agentID: o.AgentID, timedOut: expired})
	if t, err := r.Tasks.Load(id); err == nil {
		rs.t = t
	}
	if ok && rs.flowBlock != "" {
		// Bước đã được đóng (kết quả ghi đủ), nhưng flow đã đổi giữa chừng nên không áp cổng sau bước theo định nghĩa mới.
		r.block(rs, task.CodeFlowChanged, rs.flowBlock)
		ok = false
	}
	if ok {
		ok = r.afterStep(ctx, rs, ps.Step)
	}
	var result *StepResult
	if n := len(rs.res.Steps); n > 0 {
		result = &rs.res.Steps[n-1]
	}
	if !ok {
		a, _ := stop()
		a.Result = result
		return a, nil
	}
	a := &SessionAction{TaskID: id, Status: rs.t.State.Status, Notes: rs.res.Notes, Result: result,
		Command: "bint run next " + id + " --json"}
	a.Notes = append(a.Notes, "gọi `bint run next "+id+" --json` để lấy bước tiếp theo")
	if o.AgentID == "" {
		a.Notes = append(a.Notes, "thiếu --agent-id: sự kiện của subagent không gắn được vào lượt chạy này")
	}
	return a, nil
}

// Abort bỏ bước đang dở (phiên orchestrator chết hoặc người muốn dừng): xoá State.PendingStep và hợp đồng thuê,
// đóng lượt con của bước là interrupted, đưa tác vụ về interrupted và đóng lượt cha. Tiếp tục bằng
// `bint run next <id> --resume` (bước dở chạy lại từ đầu).
func (r *Runner) Abort(ctx context.Context, taskRef, reason string) (*SessionAction, error) {
	defer r.sessionEnv()()
	t, err := r.Tasks.Load(taskRef)
	if err != nil {
		return nil, err
	}
	t = r.Reconcile(t)
	id := t.State.ID
	if task.Terminal(t.State.Status) {
		return nil, fmt.Errorf("tác vụ %s đã %s", id, t.State.Status)
	}
	if root, rerr := r.RootFor(t); rerr == nil {
		r.Env.Root = root
	} else if t.State.Worktree != "" {
		r.Env.Root = t.State.Worktree // chỉ để tìm tệp khoá/hợp đồng của worktree đã mất
	}
	rs := r.sessionState(t, "", false, true)
	if err := r.claimSession(rs, false); err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "người dùng chạy bint run abort"
	}
	notes := r.discardPending(ctx, rs, reason)
	if task.Active(rs.t.State.Status) {
		r.interrupt(rs, task.CodeAborted, "bint run abort: "+reason)
	}
	rs.res.Notes = append(rs.res.Notes, notes...)
	a := r.endSession(rs)
	if len(notes) == 0 && t.State.PendingStep == nil {
		a.Notes = append(a.Notes, "tác vụ không có bước dở")
	}
	a.Action = "" // abort không đưa ra hành động tiếp theo
	return a, nil
}

// otherPendingOnRoot liệt kê tác vụ khác chưa kết thúc trên cùng cây làm việc còn bước dở của driver session (tức có thể
// đang giữ hợp đồng thuê trong tệp khoá của cây này).
func (e *Env) otherPendingOnRoot(id, root string) []string {
	all, _ := e.Tasks.List()
	var out []string
	for _, o := range all {
		if o.State.ID == id || task.Terminal(o.State.Status) || o.State.PendingStep == nil || o.State.Worktree == "" ||
			!samePath(o.State.Worktree, root) {
			continue
		}
		out = append(out, o.State.ID)
	}
	return out
}

// discardPending gỡ bước đang dở của tác vụ (nếu có): ghi nhận tệp b-feat đã đổi, đóng lượt con, xoá PendingStep và hợp
// đồng thuê. Trả ghi chú. Dùng khi abort và khi huỷ tác vụ.
func (r *Runner) discardPending(ctx context.Context, rs *runState, reason string) []string {
	id := rs.t.State.ID
	ps := rs.t.State.PendingStep
	var notes []string
	if ps != nil {
		if k := kindOfPending(ps); (k == flow.KindImplement || k == flow.KindGoal) && ps.FeatBefore != "" {
			// Tệp subagent đã sửa trước khi bị bỏ vẫn thuộc tác vụ: ghi vào Touched (dưới khoá độc quyền nếu lấy được).
			l, err := AcquireLock(r.Tasks.Dir, r.Root, id+" "+ps.Step, LockExclusive)
			if err != nil && errors.Is(err, errLeaseUnreadable) {
				// Tệp hợp đồng thuê hỏng chặn khoá, còn abort chính là đường người chủ động khôi phục: gỡ tệp hỏng (releaseLease
				// theo tác vụ xoá nó) rồi lấy khoá lại để ghi Touched. Khoá bận vì chủ khác thì không vào nhánh này.
				// Gỡ tệp hỏng xoá hợp đồng của MỌI tác vụ trên cùng gốc: chỉ làm khi không tác vụ nào khác ở đó còn bước dở
				// (driver session), nếu không tác vụ kia mất hợp đồng và tệp nó sửa bị ghi nhầm vào Touched của tác vụ này.
				if others := r.otherPendingOnRoot(id, r.Root); len(others) > 0 {
					notes = append(notes, "tệp hợp đồng thuê khoá hỏng nhưng tác vụ khác trên cùng cây còn bước dở ("+
						strings.Join(others, ", ")+"): không gỡ tệp; ghi nhận tệp b-feat đã sửa bị bỏ qua. Người xử lý: kiểm tệp "+
						leaseFilePath(lockPath(r.Tasks.Dir, r.Root))+" rồi abort các tác vụ đó hoặc xoá tệp")
				} else if rerr := releaseLease(r.Tasks.Dir, r.Root, id, "", true); rerr == nil {
					notes = append(notes, "đã xoá tệp hợp đồng thuê khoá hỏng để ghi nhận tệp b-feat đã sửa")
					l, err = AcquireLock(r.Tasks.Dir, r.Root, id+" "+ps.Step, LockExclusive)
				}
			}
			if err == nil {
				r.endTouched(ctx, rs, ps.FeatBefore)
				l.Release()
			} else {
				notes = append(notes, "không ghi nhận được tệp b-feat đã sửa (khoá worktree đang bị giữ): "+err.Error())
			}
		}
		r.emitRun(ps.RunID, spool.WorkflowFinished, map[string]any{"status": "interrupted", "end_reason": "bint run abort: " + reason, "task_id": id})
		parent := ps.ParentRunID
		if parent == "" {
			parent = rs.runID
		}
		r.emitRun(parent, spool.StepFinished, map[string]any{"step_id": "st_" + ps.RunID, "name": ps.Step, "status": "interrupted"})
		r.RecordError(id, ps.Step, "bước "+ps.Step+" bị bỏ (bint run abort): "+reason)
		// Bỏ bước: không có handle để nối tiếp, nhưng `run status` vẫn giải thích được vì sao bước dừng.
		stop := &task.StepStop{Step: ps.Step, RunID: ps.RunID, Harness: ps.Harness, StopClass: StopExternal, At: r.at()}
		if t, err := r.Tasks.Update(id, r.now(), func(t *task.Task) error {
			t.State.PendingStep = nil
			t.State.LastStep = stop
			return nil
		}); err == nil {
			rs.t = t
		}
		removeSessionSteps(r.Tasks.Dir, ps)
	}
	// Hợp đồng của tác vụ bị xoá kể cả khi phiếu không còn bước dở (trạng thái hỏng): không để khoá kẹt tới hết hạn.
	if err := releaseLease(r.Tasks.Dir, r.Root, id, "", len(r.otherPendingOnRoot(id, r.Root)) == 0); err != nil {
		notes = append(notes, "không xoá được hợp đồng thuê khoá: "+err.Error())
	}
	return notes
}

// discardPendingForCancel gỡ bước dở của tác vụ sắp bị huỷ (Env, không cần Runner): xoá PendingStep và hợp đồng thuê
// để việc dọn worktree không bị chính hợp đồng của tác vụ chặn.
func (e *Env) discardPendingForCancel(t *task.Task) {
	root := t.State.Worktree
	if root == "" {
		root = e.Root
	}
	if ps := t.State.PendingStep; ps != nil {
		e.emitRun(ps.RunID, spool.WorkflowFinished, map[string]any{"status": "interrupted", "end_reason": "tác vụ bị huỷ", "task_id": t.State.ID})
		e.Tasks.Update(t.State.ID, e.now(), func(t *task.Task) error { t.State.PendingStep = nil; return nil })
		removeSessionSteps(e.Tasks.Dir, ps)
	}
	releaseLease(e.Tasks.Dir, root, t.State.ID, "", len(e.otherPendingOnRoot(t.State.ID, root)) == 0)
}

// emitRun ghi sự kiện của một lượt chạy do Bint cấp (Runner có bản gắn nhật ký lỗi ghi).
func (e *Env) emitRun(runID, typ string, payload map[string]any) error {
	ev := spool.Event{SchemaVersion: spool.SchemaVersion, EventID: "ev_wf_" + ulid.New(), Type: typ, Source: "bint-run",
		Timestamp: e.now().UTC(), RunID: runID, Worktree: e.Root, Payload: payload}
	_, err := spool.Write(e.Spool, ev)
	return err
}
