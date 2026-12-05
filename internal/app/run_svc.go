package app

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/ctxengine"
	"bint/internal/flow"
	adapters "bint/internal/harness"
	"bint/internal/harness/claude"
	"bint/internal/task"
	"bint/internal/workflow"
)

// RunCallbacks là các hàm gọi ngược của một lượt điều phối; nil = bỏ qua. Confirm/Ask chỉ được cài khi thao
// tác là của người (ngoài phiên agent): trong phiên agent Runner không tương tác nên những gì cần người duyệt
// làm tác vụ chuyển blocked. Các hàm chạy trong goroutine của Runner và có thể chặn (TUI chờ hộp thoại).
type RunCallbacks struct {
	Confirm func(workflow.Question) bool
	Ask     func(workflow.Question) string
	// Log nhận từng dòng tiến trình của orchestrator (đã định dạng, không có xuống dòng cuối).
	Log func(string)
	// OnStep báo bước agent bắt đầu/kết thúc kèm đường dẫn log của bước.
	OnStep func(workflow.StepEvent)
	// Agent thay cách dựng agent của từng bước (nil = harness theo cấu hình và cờ --harness/--role/--agent-command);
	// dùng trong kiểm thử để tiêm agent giả.
	Agent workflow.AgentFactory
}

// RunWorkflowOptions: `bint run <workflow> [mô tả]`.
type RunWorkflowOptions struct {
	Workflow      string   `arg:"workflow" form:"required,choices=b-do|b-req|b-feat|b-review|b-debug"` // hoặc tên flow tuỳ biến (TUI nạp danh sách flow)
	Request       string   `arg:"description" form:"multiline"`
	Task          string   `flag:"task" form:"suggest=tasks"`
	Step          string   `flag:"step" form:"advanced"`
	Goal          string   `flag:"goal" form:"advanced"`
	VerifyCommand string   `flag:"verify-command" form:"advanced"`
	Criteria      []string `flag:"criteria" form:"advanced"`
	Allow         []string `flag:"allow" form:"advanced,suggest=files"`
	Deny          []string `flag:"deny" form:"advanced,suggest=files"`
	Constraints   []string `flag:"constraint" form:"advanced"`
	Autonomy      string   `flag:"autonomy" form:"advanced,choices=ask_always|ask_on_protected|auto"`
	ClearScope    bool     `flag:"clear-scope" form:"advanced"`
	Plan          bool     `flag:"plan"`
	NoPlan        bool     `flag:"no-plan"`
	Depth         string   `flag:"depth" form:"choices=auto|standard|deep"`
	NoReview      bool     `flag:"no-review"`
	NoWait        bool     `flag:"no-wait" form:"advanced"`
	Fresh         bool     `flag:"fresh" form:"advanced"`
	Worktree      bool     `flag:"worktree" form:"advanced"`
	Shared        bool     `flag:"shared" form:"advanced"`
	Driver        string   `flag:"driver" form:"advanced,choices=auto|process|session"`
	Harness       string   `flag:"harness" form:"choices=claude|codex|antigravity"`
	Roles         []string `flag:"role"`
	Model         string   `flag:"model"`
	AgentCommand  string   `flag:"agent-command" form:"advanced"`

	// Fast: chọn đường nhanh của b-do (`--fast`, chỉ CLI; không có thẻ flag nên form TUI không đổi).
	Fast bool
	// Variant: luồng b-do của phiếu mới (`--variant bprime|classic`, mặc định bprime theo workflow.variant, chỉ CLI; không có thẻ flag nên form TUI không đổi).
	Variant string
	// NoCommit: tắt tự commit cho phiếu mới (`--no-commit`; form TUI: mục nâng cao); mặc định theo workflow.commit.
	NoCommit bool `flag:"no-commit" form:"advanced"`

	GoalSet, VerifyCommandSet, AutonomySet bool
	RunCallbacks
}

// RunWorkflowDefaults: độ sâu và driver tự chọn.
func RunWorkflowDefaults(config.Config) RunWorkflowOptions {
	return RunWorkflowOptions{Depth: task.DepthAuto, Driver: "auto"}
}

func (o RunWorkflowOptions) fields() ticketFields {
	return ticketFields{o.Goal, o.VerifyCommand, o.Autonomy, o.GoalSet, o.VerifyCommandSet, o.AutonomySet,
		o.Criteria, o.Allow, o.Deny, o.Constraints, false, o.ClearScope}
}

// Validate: --plan/--no-plan loại trừ nhau, --depth hợp lệ, harness/role hợp lệ và không đi cùng --agent-command.
// Workflow không phải workflow gốc có thể là flow tuỳ biến (cần gốc repository để biết có tồn tại không): Runner kiểm
// và báo lỗi thường (không phải lỗi dùng sai) như CLI cũ.
func (o RunWorkflowOptions) Validate() error {
	if strings.TrimSpace(o.Workflow) == "" {
		return Usagef("thiếu workflow (b-do | b-req | b-feat | b-review | b-debug | tên flow tuỳ biến)")
	}
	if o.Step != "" {
		switch {
		case strings.TrimSpace(o.Task) == "":
			return Usagef("--step chỉ dùng với --task (chạy một bước của tác vụ có sẵn)")
		case flow.Legacy(o.Workflow):
			return Usagef("--step chỉ dùng với flow tuỳ biến hoặc b-debug: workflow gốc %s đã chạy theo tên (bint run %s --task <id>)", o.Workflow, o.Workflow)
		}
	}
	if o.Fresh && strings.TrimSpace(o.Task) == "" {
		return Usagef("--fresh chỉ dùng cùng --task (bỏ nối tiếp phiên cũ của tác vụ có sẵn)")
	}
	if o.Plan && o.NoPlan {
		return Usagef("--plan và --no-plan loại trừ nhau")
	}
	if o.Worktree && o.Shared {
		return Usagef("--worktree và --shared loại trừ nhau")
	}
	if (o.Worktree || o.Shared) && strings.TrimSpace(o.Task) != "" {
		return Usagef("--worktree/--shared chỉ chọn lúc lập phiếu: không dùng cùng --task (chế độ đã ghi trong phiếu)")
	}
	if drv, err := workflow.NormalizeDriverFlag(o.Driver); err != nil {
		return UsageError{err}
	} else if drv != "" && strings.TrimSpace(o.Task) != "" {
		return Usagef("--driver chỉ chọn lúc lập phiếu: không dùng cùng --task (driver đã ghi trong phiếu)")
	}
	if o.NoCommit && strings.TrimSpace(o.Task) != "" {
		return Usagef("--no-commit chỉ chọn lúc lập phiếu: không dùng cùng --task (chế độ commit đã ghi trong phiếu)")
	}
	depth, err := checkDepth(o.Depth, o.NoPlan, o.Workflow)
	if err != nil {
		return err
	}
	if err := checkFast(o.Fast, o.Workflow, o.Plan || o.NoPlan, depth); err != nil {
		return err
	}
	if err := checkVariant(o.Variant, o.Task); err != nil {
		return err
	}
	_, err = harnessSelection(o.Harness, o.Roles, o.AgentCommand)
	return err
}

// RunResumeOptions: `bint run resume <task-id>`.
type RunResumeOptions struct {
	Ref          string   `arg:"task-id" form:"required,suggest=tasks"`
	NoReview     bool     `flag:"no-review"`
	NoWait       bool     `flag:"no-wait" form:"advanced"`
	Rerun        bool     `flag:"rerun" form:"advanced"`
	Fresh        bool     `flag:"fresh" form:"advanced"`
	Harness      string   `flag:"harness" form:"choices=claude|codex|antigravity"`
	Roles        []string `flag:"role"`
	Model        string   `flag:"model"`
	AgentCommand string   `flag:"agent-command" form:"advanced"`
	// Answer: câu trả lời cho b-feat đang chờ (câu hỏi `bint task error --question` hoặc b-feat không đổi tệp nào): b-feat chạy lại
	// trên chính tác vụ với nguyên văn câu hỏi và câu trả lời.
	Answer string `flag:"answer" form:"multiline"`
	// Accept / FixRound: tác vụ đang chờ sau khi hết vòng sửa review — chấp nhận như hiện tại / cho thêm đúng một vòng sửa. Chỉ
	// người dùng (không phải phiên agent).
	Accept   bool `flag:"accept"`
	FixRound bool `flag:"fix-round"`
	// DropGoal: tác vụ luồng B′ có thước đo đóng băng mà người cho là sai: thôi đóng băng (GoalTest và scope.deny). Chỉ người dùng.
	DropGoal bool `flag:"drop-goal" form:"advanced"`
	// RefreezeGoal: người đã xem bản sửa tệp kiểm tra mục tiêu đóng băng (test sai) và chấp nhận: đóng băng lại theo cây hiện tại. Chỉ người dùng.
	RefreezeGoal bool `flag:"refreeze-goal" form:"advanced"`
	// Slice: lựa chọn với lát b-do đang giữ chờ người (quá trần, không đạt, vượt ngân sách, agent lỗi): keep (chốt cây hiện tại) | discard
	// (đưa tệp của tác vụ về điểm xanh) | more (chạy lại lát từ cây hiện tại). Chỉ người dùng (không phải phiên agent).
	Slice string `flag:"slice" form:"advanced"`
	RunCallbacks
}

func RunResumeDefaults(config.Config) RunResumeOptions { return RunResumeOptions{} }

func (o RunResumeOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if o.Slice != "" {
		if !slices.Contains(workflow.SliceChoices, o.Slice) {
			return Usagef("--slice %q không hợp lệ: chọn %s", o.Slice, strings.Join(workflow.SliceChoices, " | "))
		}
		if err := RequireHuman("bint run resume --slice"); err != nil {
			return err
		}
	}
	if err := validateResumeDecision(o.Accept, o.FixRound); err != nil {
		return err
	}
	if o.DropGoal {
		if err := RequireHuman("bint run resume --drop-goal"); err != nil {
			return err
		}
	}
	if o.RefreezeGoal {
		if err := RequireHuman("bint run resume --refreeze-goal"); err != nil {
			return err
		}
	}
	_, err := harnessSelection(o.Harness, o.Roles, o.AgentCommand)
	return err
}

// validateResumeDecision: --accept và --fix-round loại trừ nhau và chỉ dành cho người (quyết định chấp nhận rủi ro còn lại hay cho
// chạy thêm vòng tốn chi phí thuộc về người dùng, không phải agent điều phối).
func validateResumeDecision(accept, fixRound bool) error {
	if accept && fixRound {
		return Usagef("--accept và --fix-round loại trừ nhau")
	}
	switch {
	case accept:
		return RequireHuman("bint run resume --accept")
	case fixRound:
		return RequireHuman("bint run resume --fix-round")
	}
	return nil
}

// RunWorkflow điều phối một workflow (b-do, b-req, b-feat, b-review, b-debug). Kết quả blocked/failed/interrupted là
// kết quả hợp lệ (Result.Status), không phải lỗi; huỷ ctx thì tác vụ chuyển interrupted.
func RunWorkflow(ctx context.Context, ws *TaskWS, o RunWorkflowOptions) (*workflow.Result, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	wo := workflow.RunOptions{Workflow: o.Workflow, Request: strings.TrimSpace(o.Request), TaskRef: o.Task, Step: o.Step,
		NoReview: o.NoReview, NoWait: o.NoWait, Fresh: o.Fresh, Fast: o.Fast, Variant: o.Variant, Edit: o.fields().edit(), Isolation: isolationFlag(o.Worktree, o.Shared)}
	wo.Driver, _ = workflow.NormalizeDriverFlag(o.Driver) // đã kiểm ở Validate
	wo.NoCommit = o.NoCommit
	if o.Plan || o.NoPlan {
		p := o.Plan
		wo.Plan = &p
	}
	wo.Depth, _ = checkDepth(o.Depth, o.NoPlan, o.Workflow) // đã kiểm ở Validate
	if err := requireHumanForAutonomy(wo.Edit, "bint run"); err != nil {
		return nil, err
	}
	return runWith(ctx, ws, wo, o.Harness, o.Roles, o.AgentCommand, o.Model, o.RunCallbacks)
}

// ResumeWorkflow tiếp tục tác vụ blocked/interrupted/failed từ bước đang dở.
func ResumeWorkflow(ctx context.Context, ws *TaskWS, o RunResumeOptions) (*workflow.Result, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	t, err := ws.Tasks.Load(o.Ref)
	if err != nil {
		return nil, err
	}
	t = ws.Reconcile(t)
	if len(t.State.PendingPaths) > 0 {
		return nil, fmt.Errorf("tác vụ %s có thay đổi chờ người duyệt: %s (bint task approve %s)", t.State.ID,
			strings.Join(t.State.PendingPaths, ", "), t.State.ID)
	}
	wf := t.State.Workflow
	if wf == "" {
		wf = workflow.StepDo
	}
	if o.Rerun && t.State.HeldStep == nil {
		return nil, Usagef("--rerun: tác vụ %s không có bước chỉ đọc nào đang được giữ để chạy lại", t.State.ID)
	}
	wo := workflow.RunOptions{Workflow: wf, TaskRef: t.State.ID, Resume: true, NoReview: o.NoReview, NoWait: o.NoWait, Rerun: o.Rerun, Fresh: o.Fresh,
		Answer: o.Answer, Accept: o.Accept, FixRound: o.FixRound, DropGoal: o.DropGoal, RefreezeGoal: o.RefreezeGoal, Slice: o.Slice}
	return runWith(ctx, ws, wo, o.Harness, o.Roles, o.AgentCommand, o.Model, o.RunCallbacks)
}

func runWith(ctx context.Context, ws *TaskWS, wo workflow.RunOptions, harnessName string, roles []string, agentCommand, model string,
	cb RunCallbacks) (*workflow.Result, error) {
	if ws.RunID != "" {
		return nil, fmt.Errorf("không chạy `bint run` lồng trong một bước workflow khác (BINT_RUN_ID=%s)", ws.RunID)
	}
	k := ws.K
	r := &workflow.Runner{Env: ws.Env, OnStep: cb.OnStep}
	wo.ResolveAgentChoices = func(t *task.Task, fd flow.Def) (map[string]task.AgentChoice, error) {
		// A custom command does not use a harness. Keep existing snapshots for a
		// later resume, without resolving or recording unused configured roles.
		if agentCommand != "" {
			r.Agent = workflow.HarnessAgentsWithChoices(k.Config, agentCommand, adapters.Selection{}, nil)
			if cb.Agent != nil {
				r.Agent = cb.Agent
			}
			return t.State.AgentChoices, nil
		}
		choices, err := agentChoicesForDriver(k.Config, t.State.AgentChoices, harnessName, roles, model,
			rolesForRun(fd, t, wo.NoReview), roleBases(fd), sessionDriver(t))
		if err != nil {
			return nil, err
		}
		sel := adapters.Selection{Roles: map[string]string{}}
		models := map[string]string{}
		efforts := map[string]string{}
		for role, choice := range choices {
			if choice.Harness != "" {
				sel.Roles[role] = choice.Harness
			}
			models[role] = choice.Model
			efforts[role] = choice.Effort
		}
		r.Agent = workflow.HarnessAgentsWithEfforts(k.Config, agentCommand, sel, models, efforts)
		if cb.Agent != nil {
			r.Agent = cb.Agent
		}
		return choices, nil
	}
	if cb.Log != nil {
		r.Logf = func(format string, a ...any) { cb.Log(fmt.Sprintf(format, a...)) }
	}
	if ws.Human { // trong phiên agent không tương tác: cần người duyệt thì tác vụ chuyển blocked
		r.Confirm, r.Ask = cb.Confirm, cb.Ask
	}
	if k.Config.Context.Interfaces.CLI {
		r.Context = func(ctx context.Context, goal string, paths []string) (ctxengine.Pack, error) {
			c, err := OpenContext(ctx, k.Root)
			if err != nil {
				return ctxengine.Pack{}, err
			}
			defer c.Close()
			return c.Engine.ForTask(ctx, goal, paths)
		}
	}
	res, err := r.Run(ctx, wo)
	if err != nil {
		return nil, err
	}
	// Nạp sự kiện ngay để `bint runs` thấy lượt vừa chạy.
	if s, err := k.OpenStore(context.Background()); err == nil {
		k.Ingest(context.Background(), s, time.Now())
		s.Close()
	}
	return res, nil
}

// ActiveStepsWatch là thứ cần để đọc lại các bước đang chạy mà không phải mở lại workspace (đọc và phân tích
// .bint/config.yml, mở repo): thư mục tác vụ và gốc worktree, dựng một lần bằng ResolveActiveSteps.
type ActiveStepsWatch struct {
	TasksDir, Root string
}

// ResolveActiveSteps dựng ActiveStepsWatch cho repository chứa dir. Chưa init hoặc không mở được thì ok=false.
func ResolveActiveSteps(ctx context.Context, dir string) (ActiveStepsWatch, bool) {
	ws, err := OpenWorkspace(ctx, dir, true)
	if err != nil {
		return ActiveStepsWatch{}, false
	}
	return ActiveStepsWatch{TasksDir: task.NewStore(ws.Paths.Runtime).Dir, Root: ws.Repo.Toplevel}, true
}

// Steps liệt kê các bước đang giữ khoá (chỉ đọc tệp chủ khoá; không đụng cấu hình nên vẫn chạy khi
// .bint/config.yml hỏng sau lần dựng).
func (w ActiveStepsWatch) Steps() []workflow.ActiveStep {
	return workflow.ActiveSteps(w.TasksDir, w.Root)
}

// ActiveSteps liệt kê các bước `bint run` đang chạy trên cây làm việc của repository chứa dir (đọc tệp chủ khoá
// của worktree, chỉ đọc). TUI dùng để báo "<bước> của <tác vụ> đang chạy trên cây này". Chưa init hoặc không
// đọc được thì trả rỗng: đây chỉ là thông tin, không phải điều kiện cho thao tác nào. Gọi lặp thì dùng
// ResolveActiveSteps một lần rồi Steps() để khỏi mở workspace mỗi lượt.
func ActiveSteps(ctx context.Context, dir string) []workflow.ActiveStep {
	w, ok := ResolveActiveSteps(ctx, dir)
	if !ok {
		return nil
	}
	return w.Steps()
}

// ---- driver session: bint run next | complete | abort (docs/isolation-subagent-plan.md mục 6) ----

// RunNextOptions: `bint run next <task-id>` — hành động kế tiếp của tác vụ (phiên điều phối chạy bước bằng subagent).
type RunNextOptions struct {
	Ref    string `arg:"task-id" form:"required,suggest=tasks"`
	Resume bool   `flag:"resume"`
	Rerun  bool   `flag:"rerun" form:"advanced"`
	NoWait bool   `flag:"no-wait" form:"advanced"`
	Fresh  bool   `flag:"fresh" form:"advanced"`
	// Answer, Accept, FixRound (cùng --resume): như RunResumeOptions.
	Answer   string `flag:"answer" form:"multiline"`
	Accept   bool   `flag:"accept"`
	FixRound bool   `flag:"fix-round"`
}

func RunNextDefaults(config.Config) RunNextOptions { return RunNextOptions{} }

func (o RunNextOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if o.Rerun && !o.Resume {
		return Usagef("--rerun chỉ dùng cùng --resume")
	}
	if (o.Answer != "" || o.Accept || o.FixRound) && !o.Resume {
		return Usagef("--answer/--accept/--fix-round chỉ dùng cùng --resume")
	}
	return validateResumeDecision(o.Accept, o.FixRound)
}

// RunCompleteOptions: `bint run complete <task-id> --run <run_id>` — đóng bước subagent vừa chạy.
type RunCompleteOptions struct {
	Ref     string `arg:"task-id" form:"required,suggest=tasks"`
	Run     string `flag:"run" form:"required"`
	AgentID string `flag:"agent-id" form:"advanced"`
	Failed  string `flag:"failed" form:"advanced"`
	NoWait  bool   `flag:"no-wait" form:"advanced"`
}

func RunCompleteDefaults(config.Config) RunCompleteOptions { return RunCompleteOptions{} }

func (o RunCompleteOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if strings.TrimSpace(o.Run) == "" {
		return Usagef("thiếu --run <run_id> (lượt của bước do `bint run next` trả về)")
	}
	return nil
}

// RunAbortOptions: `bint run abort <task-id>` — bỏ bước subagent đang dở (gỡ hợp đồng thuê khoá).
type RunAbortOptions struct {
	Ref    string `arg:"task-id" form:"required,suggest=tasks"`
	Reason string `flag:"reason"`
}

func RunAbortDefaults(config.Config) RunAbortOptions { return RunAbortOptions{} }

func (o RunAbortOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// sessionRunner dựng Runner cho lệnh session. Driver session không gọi harness từ tiến trình Bint (Agent nil) và
// không tương tác: những gì cần người duyệt làm tác vụ chuyển blocked. Cấm chạy lồng trong một bước workflow khác.
func sessionRunner(ws *TaskWS) (*workflow.Runner, error) {
	if ws.RunID != "" {
		return nil, fmt.Errorf("không chạy `bint run next/complete/abort` lồng trong một bước workflow khác (BINT_RUN_ID=%s)", ws.RunID)
	}
	k := ws.K
	r := &workflow.Runner{Env: ws.Env}
	if k.Config.Context.Interfaces.CLI {
		r.Context = func(ctx context.Context, goal string, paths []string) (ctxengine.Pack, error) {
			c, err := OpenContext(ctx, k.Root)
			if err != nil {
				return ctxengine.Pack{}, err
			}
			defer c.Close()
			return c.Engine.ForTask(ctx, goal, paths)
		}
	}
	return r, nil
}

// ingestAfterSession nạp sự kiện ngay để `bint runs` thấy lượt vừa chạy.
func ingestAfterSession(ws *TaskWS) {
	if s, err := ws.K.OpenStore(context.Background()); err == nil {
		ws.K.Ingest(context.Background(), s, time.Now())
		s.Close()
	}
}

// RunNext trả hành động kế tiếp của tác vụ: agent (chạy subagent với prompt rồi RunComplete), process (chạy lệnh
// bint run <bước> --task rồi RunNext), done, blocked hoặc failed. Gọi lại khi bước còn hạn trả đúng bước đó.
func RunNext(ctx context.Context, ws *TaskWS, o RunNextOptions) (*workflow.SessionAction, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	r, err := sessionRunner(ws)
	if err != nil {
		return nil, err
	}
	a, err := r.Next(ctx, workflow.NextOptions{TaskRef: o.Ref, Resume: o.Resume, Rerun: o.Rerun, NoWait: o.NoWait, Fresh: o.Fresh,
		Answer: o.Answer, Accept: o.Accept, FixRound: o.FixRound})
	if err != nil {
		return nil, err
	}
	ingestAfterSession(ws)
	if a.Action == workflow.ActionAgent && !subagentHookInstalled(ws.K.Root) {
		a.Notes = append(a.Notes, SubagentHookWarning)
	}
	if a.Action == workflow.ActionAgent && len(claudeEffortRoles(ws.K.Config)) > 0 {
		// Một lần mỗi phiếu: chỉ ở bước subagent đầu tiên (lượt đầu của phiếu).
		if tk, err := ws.Tasks.Load(a.TaskID); err == nil && len(tk.State.Runs) <= 1 {
			a.Notes = append(a.Notes, SessionEffortNote)
		}
	}
	return a, nil
}

// SubagentHookWarning là ghi chú của `bint run next` khi repo chưa cài hook SubagentStop của Bint: không có nó chi phí
// của subagent không đo được (cost_usd null, nghiệm thu mục 12.16 của docs/isolation-subagent-plan.md). Skill b-do tìm
// ghi chú này theo chuỗi "SubagentStop" và "bint init --hooks".
const SubagentHookWarning = "chưa cài hook SubagentStop của Bint cho Claude Code (phạm vi local, project hay user): chi phí subagent không đo được " +
	"(cost_usd null). Đề nghị người dùng chạy `bint init --hooks`; phiên đang chạy nhận hook mới không cần khởi động lại"

// subagentHookInstalled cho biết một trong ba phạm vi settings của Claude Code (local, project, user) có hook SubagentStop
// của Bint. Lỗi đọc settings coi như chưa cài: đây chỉ là cảnh báo.
func subagentHookInstalled(root string) bool {
	for _, sc := range []claude.Scope{claude.ScopeLocal, claude.ScopeProject, claude.ScopeUser} {
		p, err := claude.SettingsPath(sc, root)
		if err != nil {
			continue
		}
		if ok, _ := claude.SubagentHookInstalled(p); ok {
			return true
		}
	}
	return false
}

// RunComplete đóng bước đang dở của tác vụ (subagent đã xong hoặc báo thất bại): kiểm chỉ đọc, phạm vi, kiểm chứng,
// tài liệu, quyết định sau review. run_id sai ⇒ lỗi (workflow.ErrRunMismatch).
func RunComplete(ctx context.Context, ws *TaskWS, o RunCompleteOptions) (*workflow.SessionAction, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	r, err := sessionRunner(ws)
	if err != nil {
		return nil, err
	}
	a, err := r.Complete(ctx, workflow.CompleteOptions{TaskRef: o.Ref, RunID: o.Run, AgentID: o.AgentID, Failed: o.Failed, NoWait: o.NoWait})
	if err != nil {
		return nil, err
	}
	ingestAfterSession(ws)
	return a, nil
}

// RunAbort bỏ bước đang dở: gỡ bước, hợp đồng thuê khoá, đưa tác vụ về interrupted.
func RunAbort(ctx context.Context, ws *TaskWS, o RunAbortOptions) (*workflow.SessionAction, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	r, err := sessionRunner(ws)
	if err != nil {
		return nil, err
	}
	a, err := r.Abort(ctx, o.Ref, o.Reason)
	if err != nil {
		return nil, err
	}
	ingestAfterSession(ws)
	return a, nil
}

// agentChoices chụp lựa chọn harness/model theo role của một workflow gốc (dùng cho kiểm thử và `bint task` khi chưa có
// flow tuỳ biến trong tay); flow tuỳ biến đi qua agentChoicesForRoles với tập role của chính nó.
func agentChoices(cfg config.Config, previous map[string]task.AgentChoice, harnessName string, roleFlags []string, model, workflowName string) (map[string]task.AgentChoice, error) {
	fd, ok := flow.GetBuiltin(workflowName)
	if !ok {
		fd, _ = flow.GetBuiltin(workflow.StepDo)
	}
	return agentChoicesForRoles(cfg, previous, harnessName, roleFlags, model, workflowRoles(fd), roleBases(fd))
}

// agentChoicesForRoles chụp lựa chọn hiệu lực cho mọi role của flow (role gốc planner/implementer/reviewer luôn được xét,
// cộng role tuỳ biến của các bước). active là tập role lượt này có thể dùng; bases ánh xạ role → role gốc theo kind của bước
// (role tuỳ biến chưa cấu hình rơi về role gốc). Role không active chỉ giữ lại lựa chọn đã chụp trước đó.
func agentChoicesForRoles(cfg config.Config, previous map[string]task.AgentChoice, harnessName string, roleFlags []string, model string,
	active map[string]bool, bases map[string]string) (map[string]task.AgentChoice, error) {
	return agentChoicesForDriver(cfg, previous, harnessName, roleFlags, model, active, bases, false)
}

// agentChoicesForDriver như agentChoicesForRoles; session = phiếu chạy theo driver session: role claude chạy bằng subagent nên
// không ghi effort (subagent không nhận effort), role harness khác vẫn ghi vì chạy bằng tiến trình Bint dựng.
func agentChoicesForDriver(cfg config.Config, previous map[string]task.AgentChoice, harnessName string, roleFlags []string, model string,
	active map[string]bool, bases map[string]string, session bool) (map[string]task.AgentChoice, error) {
	sel, err := harnessSelection(harnessName, roleFlags, "")
	if err != nil {
		return nil, err
	}
	roles := map[string]bool{"planner": true, "implementer": true, "reviewer": true}
	for role := range active {
		roles[role] = true
	}
	for role, c := range previous {
		if c.Harness != "" {
			roles[role] = true
		}
	}
	choices := make(map[string]task.AgentChoice, len(roles))
	for role := range roles {
		base := bases[role]
		if base == "" {
			base = role
		}
		choice, saved := previous[role]
		// Older snapshots wrote zero values for roles not selected by a single
		// step. Only a resolved harness identifies an effective snapshot.
		saved = saved && choice.Harness != ""
		if !saved && base != role && cfg.Roles.For(role) == "" {
			// Role kế thừa role gốc (goal → planner) chưa được chụp (phiếu tạo trước khi có role này, hoặc lượt trước nó
			// chưa chạy) và không cấu hình harness riêng: theo lựa chọn đã chụp của role gốc, như lúc chưa tách role.
			if bc := previous[base]; bc.Harness != "" {
				choice, saved = bc, true
				if m := cfg.Harnesses.Models(bc.Harness).For(role); m != "" {
					choice.Model = m // models.<role> riêng trên harness đó vẫn thắng model của role gốc
				}
				if e := cfg.Harnesses.Efforts(bc.Harness).For(role); e != "" && config.EffortSupported(bc.Harness) {
					choice.Effort = e // efforts.<role> riêng thắng effort của role gốc, như model
				}
			}
		}
		if !active[role] {
			if saved {
				choices[role] = choice
			}
			continue
		}
		// A resume with no explicit override keeps the prior effective choice.
		explicitRole := sel.Roles[role] != "" || sel.All != "" || sel.Roles[base] != ""
		if saved && !explicitRole {
			choice.Harness, _, err = adapters.ForRole(cfg, adapters.Selection{Roles: map[string]string{role: choice.Harness}}, role, base)
		} else {
			choice.Harness, _, err = adapters.ForRole(cfg, sel, role, base)
		}
		if err != nil {
			return nil, err
		}
		if model != "" {
			choice.Model = model
		} else if !saved || explicitRole {
			choice.Model = configuredRoleModel(cfg, choice.Harness, role, base)
		}
		if !saved || explicitRole {
			// Effort đi theo harness (chọn lại cùng lúc với harness) và không bị --model ghi đè.
			choice.Effort = adapters.RoleEffortFor(cfg, choice.Harness, role, base)
		}
		if session && choice.Harness == "claude" {
			// Driver session chạy role claude bằng subagent: effort không áp được, nên không ghi vào bản chụp (số đo A/B không sai).
			choice.Effort = ""
		}
		choices[role] = choice
	}
	return choices, nil
}

// rolesForRun excludes steps skipped by the workflow's persisted classification
// or state. The implementer remains possible after a review requests changes.
func rolesForRun(fd flow.Def, t *task.Task, noReview bool) map[string]bool {
	active := workflowRoles(fd)
	if !fd.Multi() {
		return active
	}
	// Flow nhiều bước: bước review bỏ qua khi --no-review, bước plan chỉ chạy ở trạng thái created theo phân loại.
	if rv, ok := fd.FirstOfKind(flow.KindReview); ok {
		active[rv.EffectiveRole()] = !noReview
	}
	planRole := ""
	if pl, ok := fd.FirstOfKind(flow.KindPlan); ok {
		planRole = pl.EffectiveRole()
	}
	if t == nil {
		return active
	}
	status := t.State.Status
	if task.Paused(status) {
		status = t.State.ResumeFrom
		if status == "" {
			status = task.StatusCreated
		}
	}
	if status != task.StatusCreated {
		delete(active, planRole)
	} else if c := t.State.Classification; c != nil && planRole != "" {
		if pl, _ := fd.FirstOfKind(flow.KindPlan); !pl.Optional {
			active[planRole] = true // bước plan bắt buộc luôn chạy, phân loại không bỏ được
		} else {
			active[planRole] = c.Plan
		}
	}
	if g, ok := fd.FirstOfKind(flow.KindGoal); ok && g.EffectiveRole() != planRole && !goalMayRun(t, planRole != "" && active[planRole]) {
		delete(active, g.EffectiveRole())
	}
	return active
}

// goalMayRun: bước b-goal (role goal) còn có thể chạy ở lượt này. b-goal chỉ chạy khi phiếu có lệnh kiểm chứng, chưa đóng
// băng/gỡ thước đo, và requirement.md có mục kiểm tra mục tiêu (workflow.goalPending) hoặc là phiếu B′ (bprimeSplit). Bước plan sẽ chạy
// thì chưa biết requirement.md nên vẫn tính; không thì đọc requirement.md hiện có. Không tính thì harness của role goal
// (mặc định theo planner) không chặn lượt chạy không dùng tới nó.
func goalMayRun(t *task.Task, planRuns bool) bool {
	st := &t.State
	if st.GoalTest != nil || st.GoalDropped || (st.Classification != nil && st.Classification.Fast) {
		return false
	}
	if planRuns {
		return true
	}
	if strings.TrimSpace(t.Ticket.Verify.Command) == "" {
		return false
	}
	if task.IsBPrime(t) {
		return true // B′: thăm dò hộp đen chạy theo tiêu chí của yêu cầu, không cần mục kiểm tra trong requirement.md (bprimeSplit)
	}
	data, err := os.ReadFile(t.ArtifactPath("requirement"))
	return err == nil && task.GoalCheck(string(data)) != ""
}

// configuredRoleModel là model hiệu lực của role trên harness: models.<role> → models.<role gốc> → model chung của harness.
func configuredRoleModel(cfg config.Config, harnessName, role, base string) string {
	if model := adapters.RoleModelFor(cfg, harnessName, role, base, ""); model != "" {
		return model
	}
	switch harnessName {
	case "claude":
		if cfg.Workflow.Agent.Model != nil {
			return *cfg.Workflow.Agent.Model
		}
	case "codex":
		if cfg.Harnesses.Codex.Model != nil {
			return *cfg.Harnesses.Codex.Model
		}
	case "antigravity":
		if cfg.Harnesses.Antigravity.Model != nil {
			return *cfg.Harnesses.Antigravity.Model
		}
	case "omp":
		if cfg.Harnesses.Omp.Model != nil {
			return *cfg.Harnesses.Omp.Model
		}
	}
	return ""
}

// workflowRoles là tập role của các bước trong flow.
func workflowRoles(fd flow.Def) map[string]bool {
	roles := make(map[string]bool, len(fd.Steps))
	for _, s := range fd.Steps {
		roles[s.EffectiveRole()] = true
	}
	return roles
}

// roleBases ánh xạ role của các bước trong flow → role gốc theo kind (flow.DefaultRole).
func roleBases(fd flow.Def) map[string]string {
	out := make(map[string]string, len(fd.Steps))
	for _, s := range fd.Steps {
		if _, ok := out[s.EffectiveRole()]; !ok {
			out[s.EffectiveRole()] = flow.BaseRole(s.Kind)
		}
	}
	return out
}

// sessionDriver cho biết phiếu chạy theo driver session (bước claude chạy bằng subagent của phiên đang mở).
func sessionDriver(t *task.Task) bool {
	return t != nil && t.State.Classification != nil && t.State.Classification.EffectiveDriver() == task.DriverSession
}

// SessionEffortNote là ghi chú của `bint run next` khi cấu hình có efforts cho Claude mà bước chạy bằng subagent của driver
// session: subagent không nhận effort (Bint chưa có cách truyền đã kiểm chứng), nên effort chỉ áp cho bước chạy bằng tiến
// trình harness của Bint (role gán codex/antigravity → action process).
const SessionEffortNote = "harnesses.claude.efforts không áp cho subagent của driver session (subagent theo effort của phiên đang mở); " +
	"chỉ role gán harness khác Claude (action process) nhận efforts"

// claudeEffortRoles liệt kê role có efforts khác rỗng trong harnesses.claude.efforts (đã sắp xếp).
func claudeEffortRoles(cfg config.Config) []string {
	e := cfg.Harnesses.Claude.Efforts
	var roles []string
	for _, r := range config.RoleNames {
		if e.For(r) != "" {
			roles = append(roles, r)
		}
	}
	for r, v := range e.Extra {
		if v != "" {
			roles = append(roles, r)
		}
	}
	slices.Sort(roles)
	return roles
}
