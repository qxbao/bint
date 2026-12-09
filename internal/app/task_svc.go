package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/flow"
	"bint/internal/harness"
	"bint/internal/runlog"
	"bint/internal/task"
	"bint/internal/workflow"
)

// Dịch vụ tác vụ dùng chung cho CLI và TUI (docs/tui-plan.md mục 7.3): mỗi lệnh `task *` có kiểu Options
// (thẻ `flag`/`arg`/`form`), Validate() và Defaults(cfg). CLI chỉ còn phân tích cờ và in văn bản.

// TaskWS là môi trường thao tác tác vụ của một repository (cần `bint init` trên máy này).
type TaskWS struct {
	*workflow.Env
	K *KnowledgeWS
}

// OpenTasks mở môi trường tác vụ của repository chứa dir. version là phiên bản Bint ghi vào sự kiện.
// Ngoài phiên agent thì thao tác là của người (Env.Human) và Actor là danh tính Git.
func OpenTasks(ctx context.Context, dir, version string) (*TaskWS, error) {
	k, err := OpenKnowledge(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !k.Paths.Initialized() {
		return nil, ErrNotInitialized
	}
	inAgent, _ := InAgentSession()
	env := &workflow.Env{
		Root: k.Repo.Toplevel, ConfigRoot: k.Root, Cfg: k.Config, Tasks: taskStore(k.Workspace),
		Spool: k.Paths.Spool, Version: version, Human: !inAgent, Actor: "agent",
		RunID: strings.TrimSpace(os.Getenv(workflow.EnvRunID)), Now: time.Now,
	}
	if env.Human {
		env.Actor = GitIdentity(ctx, k.Repo.Toplevel)
	}
	return &TaskWS{Env: env, K: k}, nil
}

// ---- phần sửa phiếu dùng chung cho task new / task set / run ----

// ticketFields gom các cờ sửa phiếu; *Set = người đặt tường minh (kể cả giá trị rỗng, vd. xoá lệnh kiểm chứng).
type ticketFields struct {
	goal, verify, autonomy             string
	goalSet, verifySet, autonomySet    bool
	criteria, allow, deny, constraints []string
	clearCriteria, clearScope          bool
}

// empty: không có trường sửa phiếu nào được đặt.
func (f ticketFields) empty() bool {
	return !f.goalSet && !f.verifySet && !f.autonomySet && f.goal == "" && f.verify == "" && f.autonomy == "" &&
		len(f.criteria)+len(f.allow)+len(f.deny)+len(f.constraints) == 0 && !f.clearCriteria && !f.clearScope
}

func (f ticketFields) edit() workflow.TicketEdit {
	ed := workflow.TicketEdit{Criteria: f.criteria, Allow: f.allow, Deny: f.deny, Constraints: f.constraints,
		ClearCriteria: f.clearCriteria, ClearScope: f.clearScope}
	if f.goalSet || f.goal != "" {
		g := f.goal
		ed.Goal = &g
	}
	if f.verifySet || f.verify != "" {
		v := f.verify
		ed.VerifyCommand = &v
	}
	if f.autonomySet || f.autonomy != "" {
		a := f.autonomy
		ed.Autonomy = &a
	}
	return ed
}

// requireHumanForAutonomy: đặt autonomy: auto chỉ dành cho người (kiểm ở dịch vụ, không chỉ ở CLI).
func requireHumanForAutonomy(ed workflow.TicketEdit, op string) error {
	if ed.Autonomy != nil && *ed.Autonomy == task.AutonomyAuto {
		if err := RequireHuman(op + " --autonomy auto"); err != nil {
			return fmt.Errorf("%w: chỉ người mới đặt được autonomy: auto", err)
		}
	}
	return nil
}

// DepthFlagHelp là mô tả cờ --depth dùng chung.
const DepthFlagHelp = "độ sâu phân tích của b-req: auto | standard | deep (chỉ b-do/b-debug/b-req; standard|deep hàm ý có b-req)"

func wfOrDefault(wf string) string {
	if wf == "" {
		return workflow.StepDo
	}
	return wf
}

// checkDepth kiểm cờ --depth: `auto` hoặc rỗng không đổi nghĩa --plan/--no-plan. Trả "" khi tự chọn.
func checkDepth(value string, noPlan bool, wf string) (string, error) {
	d, err := task.NormalizeDepth(value)
	if err != nil {
		return "", UsageError{err}
	}
	if d == "" {
		return "", nil
	}
	if noPlan {
		return "", Usagef("--depth standard|deep hàm ý có b-req: không đi cùng --no-plan")
	}
	// Flow tuỳ biến có bước plan hay không do NewTask/applyOverrides kiểm (cần đọc flow từ gốc repository).
	if fd, ok := flow.GetBuiltin(wf); ok && !fd.HasKind(flow.KindPlan) {
		return "", Usagef("--depth chỉ dùng với workflow b-do hoặc b-req (không dùng với %s)", wf)
	}
	return d, nil
}

// isolationFlag đổi cặp cờ --worktree/--shared thành giá trị của workflow.NewTaskOptions.Isolation ("" = theo cấu hình).
func isolationFlag(worktree, shared bool) string {
	switch {
	case worktree:
		return task.IsolationWorktree
	case shared:
		return task.IsolationShared
	}
	return ""
}

// ---- task new ----

// TaskNewOptions: `bint task new [mô tả | -]`. Request là mô tả (CLI điền từ đối số, stdin hoặc --file).
type TaskNewOptions struct {
	Request          string   `arg:"description" form:"required,multiline"`
	Goal             string   `flag:"goal" form:"advanced"`
	VerifyCommand    string   `flag:"verify-command"`
	Criteria         []string `flag:"criteria"`
	Allow            []string `flag:"allow" form:"suggest=files"`
	Deny             []string `flag:"deny" form:"advanced,suggest=files"`
	Constraints      []string `flag:"constraint" form:"advanced"`
	Autonomy         string   `flag:"autonomy" form:"advanced,choices=ask_always|ask_on_protected|auto"`
	ClearScope       bool     `flag:"clear-scope" form:"advanced"`
	Workflow         string   `flag:"workflow" form:"choices=b-do|b-req|b-feat|b-review|b-debug"`
	Plan             bool     `flag:"plan"`
	NoPlan           bool     `flag:"no-plan"`
	Depth            string   `flag:"depth" form:"advanced,choices=auto|standard|deep"`
	Worktree         bool     `flag:"worktree" form:"advanced"`
	Shared           bool     `flag:"shared" form:"advanced"`
	Driver           string   `flag:"driver" form:"advanced,choices=auto|process|session"`
	GoalSet          bool     // đặt tường minh dù rỗng (CLI: cờ có mặt)
	VerifyCommandSet bool
	AutonomySet      bool
	// FromFindings: ID phát hiện review (`--from-findings`, chỉ CLI; không có thẻ flag nên form TUI không đổi).
	FromFindings []string
	// Parent, DependsOn: phiếu cha và phiếu phụ thuộc (`--parent`, `--depends-on`, chỉ CLI; không có thẻ flag).
	Parent    string
	DependsOn []string
	// Fast: người dùng chọn đường nhanh của b-do (`--fast`, chỉ CLI; không có thẻ flag nên form TUI không đổi).
	Fast bool
	// Variant: luồng b-do của phiếu (`--variant classic|bprime`, chỉ CLI; không có thẻ flag nên form TUI không đổi); rỗng theo workflow.variant.
	Variant string
	// NoCommit: tắt tự commit cho phiếu này (`--no-commit`; form TUI: mục nâng cao); mặc định theo workflow.commit.
	NoCommit bool `flag:"no-commit" form:"advanced"`
}

// TaskNewDefaults: workflow b-do, độ sâu và driver tự chọn (như mặc định của cờ).
func TaskNewDefaults(config.Config) TaskNewOptions {
	return TaskNewOptions{Workflow: workflow.StepDo, Depth: task.DepthAuto, Driver: "auto"}
}

func (o TaskNewOptions) fields() ticketFields {
	return ticketFields{o.Goal, o.VerifyCommand, o.Autonomy, o.GoalSet, o.VerifyCommandSet, o.AutonomySet,
		o.Criteria, o.Allow, o.Deny, o.Constraints, false, o.ClearScope}
}

// Validate: --plan/--no-plan loại trừ nhau, cần mô tả, --depth hợp lệ với workflow.
func (o TaskNewOptions) Validate() error {
	if o.Plan && o.NoPlan {
		return Usagef("--plan và --no-plan loại trừ nhau")
	}
	if o.Worktree && o.Shared {
		return Usagef("--worktree và --shared loại trừ nhau")
	}
	if strings.TrimSpace(o.Request) == "" && len(o.FromFindings) == 0 {
		return Usagef("thiếu mô tả tác vụ")
	}
	if _, err := workflow.NormalizeDriverFlag(o.Driver); err != nil {
		return UsageError{err}
	}
	depth, err := checkDepth(o.Depth, o.NoPlan, wfOrDefault(o.Workflow))
	if err != nil {
		return err
	}
	if err := checkVariant(o.Variant, ""); err != nil {
		return err
	}
	return checkFast(o.Fast, wfOrDefault(o.Workflow), o.Plan || o.NoPlan, depth)
}

// checkVariant kiểm --variant: rỗng hoặc một giá trị của workflow.variant; không đi cùng --task (luồng chốt lúc lập phiếu).
func checkVariant(v, taskRef string) error {
	if v == "" {
		return nil
	}
	if !slices.Contains(config.Variants, v) {
		return Usagef("--variant phải là %s (nhận %q)", strings.Join(config.Variants, " | "), v)
	}
	if strings.TrimSpace(taskRef) != "" {
		return Usagef("--variant chỉ chọn lúc lập phiếu: không dùng cùng --task (luồng đã ghi trong phiếu)")
	}
	return nil
}

// checkFast kiểm lỗi dùng sai của --fast (chỉ b-do, không đi cùng --plan/--no-plan/--depth). Runner kiểm lại cùng luật.
func checkFast(fast bool, wf string, planFlag bool, depth string) error {
	switch {
	case !fast:
		return nil
	case wf != workflow.StepDo:
		return Usagef("--fast chỉ dùng với workflow b-do (không dùng với %s)", wf)
	case planFlag:
		return Usagef("--fast không đi cùng --plan/--no-plan: đường nhanh là không có b-req")
	case depth != "":
		return Usagef("--fast không đi cùng --depth: đường nhanh không có b-req nên không có độ sâu phân tích")
	}
	return nil
}

// TaskCreated là kết quả lập phiếu.
type TaskCreated struct {
	Task            *task.Task
	Assessment      task.Assessment
	VerifyConfirmed bool
}

// NewTask lập phiếu tác vụ từ mô tả (bước Classify). Đặt autonomy: auto chỉ dành cho người.
func NewTask(ctx context.Context, ws *TaskWS, o TaskNewOptions) (TaskCreated, error) {
	var res TaskCreated
	if ws.RunID != "" {
		return res, fmt.Errorf("không chạy `bint task new` trong một bước workflow (BINT_RUN_ID=%s): tác vụ do người hoặc orchestrator ngoài bint run lập", ws.RunID)
	}
	if err := o.Validate(); err != nil {
		return res, err
	}
	wo := workflow.NewTaskOptions{Request: o.Request, Workflow: o.Workflow, Edit: o.fields().edit(), Isolation: isolationFlag(o.Worktree, o.Shared)}
	wo.FromFindings = o.FromFindings
	wo.Parent, wo.DependsOn = o.Parent, o.DependsOn
	wo.Driver, _ = workflow.NormalizeDriverFlag(o.Driver) // đã kiểm ở Validate
	wo.Fast = o.Fast
	wo.Variant = o.Variant
	wo.NoCommit = o.NoCommit
	if o.Plan || o.NoPlan {
		p := o.Plan
		wo.Plan = &p
	}
	var err error
	if wo.Depth, err = checkDepth(o.Depth, o.NoPlan, wfOrDefault(o.Workflow)); err != nil {
		return res, err
	}
	if err := requireHumanForAutonomy(wo.Edit, "bint task new"); err != nil {
		return res, err
	}
	t, a, err := ws.NewTask(ctx, wo)
	if err != nil {
		if errors.Is(err, workflow.ErrFindingInput) || errors.Is(err, workflow.ErrDependencyInput) {
			return res, UsageError{err}
		}
		return res, err
	}
	return TaskCreated{Task: t, Assessment: a, VerifyConfirmed: ws.VerifyConfirmed(t)}, nil
}

// ---- task list ----

// TaskListOptions: `bint task list`. NoReconcile không phải cờ: chế độ chỉ đọc của TUI không ghi lại
// trạng thái của tiến trình điều phối đã chết.
type TaskListOptions struct {
	All         bool `flag:"all"`
	NoReconcile bool
}

func TaskListDefaults(config.Config) TaskListOptions { return TaskListOptions{} }
func (o TaskListOptions) Validate() error            { return nil }

// TaskList là danh sách tác vụ (đã đối chiếu tiến trình điều phối) kèm lỗi đọc từng tệp.
type TaskList struct {
	Tasks []*task.Task
	Bad   []error
}

// ListTasks liệt kê tác vụ; không All thì bỏ done/cancelled.
func ListTasks(_ context.Context, ws *TaskWS, o TaskListOptions) (TaskList, error) {
	ts, bad := ws.Tasks.List()
	out := TaskList{Bad: bad}
	for _, t := range ts {
		if !o.NoReconcile {
			t = ws.Reconcile(t)
		}
		if !o.All && task.Terminal(t.State.Status) {
			continue
		}
		out.Tasks = append(out.Tasks, t)
	}
	return out, nil
}

// ---- task show ----

// TaskShowOptions: `bint task show <task-id>`. NoReconcile như TaskListOptions.
type TaskShowOptions struct {
	Ref         string `arg:"task-id" form:"required,suggest=tasks"`
	NoReconcile bool
	// NoOverlap: không tính cảnh báo chồng phạm vi (Assessment.Notes); TUI đặt vì nó nạp lại chi tiết rất thường xuyên.
	NoOverlap bool
}

func TaskShowDefaults(config.Config) TaskShowOptions { return TaskShowOptions{} }

func (o TaskShowOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskArtifact là một tài liệu của tác vụ (requirement/plan/tasks...).
type TaskArtifact struct {
	Name   string
	Path   string
	Exists bool
}

// TaskDetail là chi tiết một tác vụ.
type TaskDetail struct {
	Task            *task.Task
	Assessment      task.Assessment
	Review          *task.Review
	Blockers        []string // điều còn thiếu để chuyển done
	VerifyConfirmed bool
	// Setup là trạng thái xác nhận workflow.worktree.setup_command của tác vụ (Command rỗng = không có lệnh setup).
	Setup     workflow.SetupStatus
	Artifacts []TaskArtifact
	// Lint là kết quả kiểm tài liệu (nil nếu chưa có tài liệu nào).
	Lint *task.ArtifactReport
	// Parent, Deps, Children: quan hệ giữa các phiếu (rỗng khi phiếu không có quan hệ). Phiếu không đọc được
	// chỉ có ID và Status rỗng.
	Parent   *RelatedTask
	Deps     []RelatedTask
	Children []RelatedTask
	// LastGreen, OpenFindings: điểm verify xanh cuối (kèm tệp đã đổi từ đó) và phát hiện còn mở của vòng review mới nhất; chỉ có khi
	// tác vụ dừng (blocked/interrupted/failed).
	LastGreen    *workflow.GreenInfo
	OpenFindings []workflow.OpenFinding
}

// ShowTask dựng chi tiết tác vụ: phiếu, đánh giá, review, điều chặn done, tài liệu và kết quả lint.
func ShowTask(ctx context.Context, ws *TaskWS, o TaskShowOptions) (TaskDetail, error) {
	var d TaskDetail
	t, err := ws.Tasks.Load(o.Ref)
	if err != nil {
		return d, err
	}
	if !o.NoReconcile {
		t = ws.Reconcile(t)
	}
	rev, err := t.LoadReview()
	if err != nil {
		return d, err
	}
	d = TaskDetail{Task: t, Assessment: ws.Assess(t), Review: rev, VerifyConfirmed: ws.VerifyConfirmed(t), Setup: ws.SetupStatus(t)}
	if !o.NoOverlap {
		d.Assessment.Notes = append(d.Assessment.Notes, ws.ScopeOverlapNotes(t)...)
	}
	in, derr := ws.DoneInputFor(ctx, t)
	d.Blockers = task.DoneBlockers(t, in)
	if derr != nil {
		d.Blockers = append(d.Blockers, derr.Error())
	}
	any := false
	for _, n := range task.ArtifactNames() {
		a := TaskArtifact{Name: n, Path: t.ArtifactPath(n)}
		if _, err := os.Stat(a.Path); err == nil {
			a.Exists, any = true, true
		}
		d.Artifacts = append(d.Artifacts, a)
	}
	d.Parent, d.Deps, d.Children = relations(ws, t)
	if task.Paused(t.State.Status) {
		d.LastGreen, d.OpenFindings = ws.GreenReport(ctx, t)
	}
	if any {
		rep := task.LintPlanningTask(t, t.State.PlanningContractVersion >= task.PlanningContractV1)
		d.Lint = &rep
	}
	return d, nil
}

// ReadTaskArtifact đọc nội dung một tài liệu của tác vụ ("" nếu chưa có).
func ReadTaskArtifact(a TaskArtifact) (string, error) {
	if !a.Exists {
		return "", nil
	}
	b, err := os.ReadFile(a.Path)
	return string(b), err
}

// ---- task set ----

// TaskSetOptions: `bint task set <task-id>`. Danh sách (criteria/allow/deny/constraint) thêm vào danh sách hiện có.
type TaskSetOptions struct {
	Ref           string   `arg:"task-id" form:"required,suggest=tasks"`
	Goal          string   `flag:"goal"`
	VerifyCommand string   `flag:"verify-command"`
	Criteria      []string `flag:"criteria"`
	Allow         []string `flag:"allow" form:"suggest=files"`
	Deny          []string `flag:"deny" form:"advanced,suggest=files"`
	Constraints   []string `flag:"constraint" form:"advanced"`
	Autonomy      string   `flag:"autonomy" form:"advanced,choices=ask_always|ask_on_protected|auto"`
	ClearCriteria bool     `flag:"clear-criteria" form:"advanced"`
	ClearScope    bool     `flag:"clear-scope" form:"advanced"`
	// CriteriaFromRequirement: đặt lại tiêu chí theo các dòng AC của requirement.md (đồng bộ một chiều requirement.md → task.yml).
	CriteriaFromRequirement bool `flag:"criteria-from-requirement" form:"advanced"`
	// DropRequirementOnly: cho đổi tiêu chí dù sẽ xoá/ghi đè AC chỉ có trong requirement.md (mặc định từ chối).
	DropRequirementOnly bool `flag:"drop-requirement-only" form:"advanced"`
	// Worktree, Shared: đổi chế độ cô lập của phiếu chưa sửa mã (created/planned, chưa có tệp đổi, không có lượt chạy sống); loại trừ nhau.
	Worktree         bool `flag:"worktree" form:"advanced"`
	Shared           bool `flag:"shared" form:"advanced"`
	GoalSet          bool
	VerifyCommandSet bool
	AutonomySet      bool
	// DependsOn, ClearDependsOn: quan hệ phụ thuộc (`--depends-on`, `--clear-depends-on`, chỉ CLI; không có thẻ flag).
	DependsOn      []string
	ClearDependsOn bool
}

func TaskSetDefaults(config.Config) TaskSetOptions { return TaskSetOptions{} }

// TaskSetFrom dựng giá trị khởi đầu của form sửa phiếu từ phiếu hiện có (mục tiêu, lệnh kiểm chứng, autonomy
// đã điền sẵn và coi là đặt tường minh nên xoá trắng lệnh kiểm chứng được).
func TaskSetFrom(t *task.Task) TaskSetOptions {
	return TaskSetOptions{Ref: t.State.ID, Goal: t.Ticket.Goal, VerifyCommand: t.Ticket.Verify.Command, Autonomy: t.Ticket.Autonomy,
		GoalSet: true, VerifyCommandSet: true, AutonomySet: true}
}

func (o TaskSetOptions) fields() ticketFields {
	return ticketFields{o.Goal, o.VerifyCommand, o.Autonomy, o.GoalSet, o.VerifyCommandSet, o.AutonomySet,
		o.Criteria, o.Allow, o.Deny, o.Constraints, o.ClearCriteria, o.ClearScope}
}

func (o TaskSetOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if o.CriteriaFromRequirement && (o.ClearCriteria || len(o.Criteria) > 0) {
		return Usagef("--criteria-from-requirement không đi cùng --criteria/--clear-criteria: tiêu chí lấy từ requirement.md")
	}
	if o.Worktree && o.Shared {
		return Usagef("--worktree và --shared loại trừ nhau")
	}
	return nil
}

// TaskUpdated là kết quả sửa phiếu.
type TaskUpdated struct {
	Task       *task.Task
	Assessment task.Assessment
	// Notes: ghi chú đồng bộ tiêu chí sang requirement.md/tasks.md (rỗng khi tiêu chí không đổi hoặc chưa có artifact).
	Notes []string
	// Isolation: kết quả đổi chế độ cô lập (--worktree/--shared); nil khi không yêu cầu.
	Isolation *workflow.IsolationSwitch
}

// SetTask sửa phiếu. Đặt autonomy: auto chỉ dành cho người. --worktree/--shared đổi chế độ cô lập của phiếu chưa sửa mã:
// kiểm điều kiện trước, rồi sửa phiếu, rồi mới đổi chế độ, nên lỗi điều kiện không để lại sửa phiếu dở.
func SetTask(ctx context.Context, ws *TaskWS, o TaskSetOptions) (TaskUpdated, error) {
	if err := o.Validate(); err != nil {
		return TaskUpdated{}, err
	}
	mode := isolationFlag(o.Worktree, o.Shared)
	if mode == "" {
		return setTaskFields(ws, o)
	}
	if err := ws.CheckIsolationSwitch(ctx, o.Ref, mode); err != nil {
		return TaskUpdated{}, err
	}
	var u TaskUpdated
	if o.fields().empty() && !o.CriteriaFromRequirement && len(o.DependsOn) == 0 && !o.ClearDependsOn {
		// Chỉ đổi chế độ cô lập: không chạm phiếu.
		sw, err := ws.SwitchIsolation(ctx, o.Ref, mode)
		if err != nil {
			return TaskUpdated{}, err
		}
		return TaskUpdated{Task: sw.Task, Assessment: ws.Assess(sw.Task), Isolation: sw}, nil
	}
	u, err := setTaskFields(ws, o)
	if err != nil {
		return TaskUpdated{}, err
	}
	sw, err := ws.SwitchIsolation(ctx, o.Ref, mode)
	if err != nil {
		return TaskUpdated{}, fmt.Errorf("đã sửa phiếu nhưng chưa đổi được chế độ cô lập: %w", err)
	}
	u.Task, u.Isolation = sw.Task, sw
	return u, nil
}

// setTaskFields sửa phiếu (các trường phiếu, phụ thuộc). Đặt autonomy: auto chỉ dành cho người.
func setTaskFields(ws *TaskWS, o TaskSetOptions) (TaskUpdated, error) {
	if err := o.Validate(); err != nil {
		return TaskUpdated{}, err
	}
	ed := o.fields().edit()
	ed.CriteriaFromRequirement, ed.DropRequirementOnly = o.CriteriaFromRequirement, o.DropRequirementOnly
	if err := requireHumanForAutonomy(ed, "bint task set"); err != nil {
		return TaskUpdated{}, err
	}
	if len(o.DependsOn) == 0 && !o.ClearDependsOn {
		t, a, notes, err := ws.SetTicketSynced(o.Ref, ed)
		return TaskUpdated{Task: t, Assessment: a, Notes: notes}, err
	}
	if o.fields().empty() && !o.CriteriaFromRequirement {
		t, err := ws.SetDependencies(o.Ref, o.DependsOn, o.ClearDependsOn)
		if err != nil {
			return TaskUpdated{}, depUsageErr(err)
		}
		return TaskUpdated{Task: t, Assessment: ws.Assess(t)}, nil
	}
	// Có cờ sửa phiếu đi kèm: kiểm hết rồi ghi một lần, lỗi thì state.json không đổi.
	t, a, notes, err := ws.SetTicketAndDependencies(o.Ref, ed, o.DependsOn, o.ClearDependsOn)
	if err != nil {
		return TaskUpdated{}, depUsageErr(err)
	}
	return TaskUpdated{Task: t, Assessment: a, Notes: notes}, nil
}

func depUsageErr(err error) error {
	if errors.Is(err, workflow.ErrDependencyInput) {
		return UsageError{err}
	}
	return err
}

// ---- task ready ----

// TaskReadyOptions: `bint task ready`. Parent (ID hoặc tiền tố) chỉ giữ phiếu con của phiếu đó.
type TaskReadyOptions struct {
	Parent string
}

// ReadyTasks liệt kê phiếu chưa kết thúc mà mọi phụ thuộc đã done, cũ nhất trước. Đọc toàn bộ phiếu (kể cả
// done/cancelled) để biết trạng thái phụ thuộc; phiếu hỏng trả ở Bad và coi như không đọc được.
func ReadyTasks(_ context.Context, ws *TaskWS, o TaskReadyOptions) (TaskList, error) {
	ts, bad := ws.Tasks.List()
	out := TaskList{Bad: bad}
	parent := ""
	if strings.TrimSpace(o.Parent) != "" {
		id, err := ws.Tasks.Resolve(o.Parent)
		if err != nil {
			return out, Usagef("--parent %q: %v", o.Parent, err)
		}
		parent = id
	}
	for i, t := range ts {
		ts[i] = ws.Reconcile(t)
	}
	for _, t := range task.Ready(ts) {
		if parent == "" || t.State.Parent == parent {
			out.Tasks = append(out.Tasks, t)
		}
	}
	return out, nil
}

// ---- task write ----

// TaskWriteOptions: `bint task write <task-id> <requirement|plan|tasks> [tệp | -]`. Content là nội dung
// (CLI điền từ tệp hoặc stdin).
type TaskWriteOptions struct {
	Ref     string `arg:"task-id" form:"required,suggest=tasks"`
	Name    string `arg:"document" form:"required,choices=requirement|plan|tasks"`
	Content string `arg:"content" form:"multiline"`
}

func TaskWriteDefaults(config.Config) TaskWriteOptions { return TaskWriteOptions{Name: "requirement"} }
func (o TaskWriteOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// WriteTaskArtifact ghi tài liệu của tác vụ; trả đường dẫn đã ghi.
func WriteTaskArtifact(_ context.Context, ws *TaskWS, o TaskWriteOptions) (string, error) {
	_, p, err := ws.WriteArtifact(o.Ref, o.Name, o.Content)
	return p, err
}

// ---- task status ----

// TaskStatusOptions: `bint task status <task-id> <trạng thái>`.
type TaskStatusOptions struct {
	Ref    string `arg:"task-id" form:"required,suggest=tasks"`
	To     string `arg:"status" form:"required,choices=created|planned|in_progress|in_review|done|blocked|interrupted|failed|cancelled"`
	Reason string `flag:"reason"`
	Force  bool   `flag:"force" form:"advanced"`
}

func TaskStatusDefaults(config.Config) TaskStatusOptions { return TaskStatusOptions{} }
func (o TaskStatusOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskStatusResult là kết quả đổi trạng thái.
type TaskStatusResult struct {
	Task     *task.Task
	Blockers []string // điều thiếu khi người --force xác nhận done
}

// SetTaskStatus chuyển trạng thái theo bảng chuyển. --force chỉ dành cho người (kiểm ở dịch vụ).
func SetTaskStatus(ctx context.Context, ws *TaskWS, o TaskStatusOptions) (TaskStatusResult, error) {
	if ws.RunID != "" {
		return TaskStatusResult{}, fmt.Errorf("không chạy `bint task status` trong một bước workflow (BINT_RUN_ID=%s): Bint Core chuyển trạng thái", ws.RunID)
	}
	if o.Force {
		if err := RequireHuman("bint task status --force"); err != nil {
			return TaskStatusResult{}, err
		}
	}
	t, blockers, err := ws.SetStatus(ctx, o.Ref, o.To, workflow.TransitionOptions{Reason: o.Reason, Force: o.Force})
	return TaskStatusResult{Task: t, Blockers: blockers}, err
}

// TaskTransition là một dòng của bảng chuyển trạng thái.
type TaskTransition = task.TransitionRow

// TaskTransitions trả bảng chuyển trạng thái tác vụ.
func TaskTransitions() []TaskTransition { return task.TransitionTable() }

// ---- task verify ----

// TaskVerifyOptions: `bint task verify <task-id>`.
type TaskVerifyOptions struct {
	Ref string `arg:"task-id" form:"required,suggest=tasks"`
}

func TaskVerifyDefaults(config.Config) TaskVerifyOptions { return TaskVerifyOptions{} }
func (o TaskVerifyOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskVerified là kết quả chạy kiểm chứng.
type TaskVerified struct {
	Task   *task.Task
	Result workflow.VerifyResult
}

// VerifyTask chạy lệnh kiểm chứng của phiếu (chỉ khi người đã xác nhận); ctx huỷ thì dừng lệnh.
func VerifyTask(ctx context.Context, ws *TaskWS, o TaskVerifyOptions) (TaskVerified, error) {
	t, res, err := ws.Verify(ctx, o.Ref)
	return TaskVerified{Task: t, Result: res}, err
}

// ---- task criteria ----

// TaskCriteriaOptions: `bint task criteria <task-id> <số> met|unmet`.
type TaskCriteriaOptions struct {
	Ref      string `arg:"task-id" form:"required,suggest=tasks"`
	Index    int    `arg:"number" form:"required"`
	Result   string `arg:"result" form:"required,choices=met|unmet"`
	Evidence string `flag:"evidence" form:"required,multiline"`
}

func TaskCriteriaDefaults(config.Config) TaskCriteriaOptions {
	return TaskCriteriaOptions{Result: "met"}
}

func (o TaskCriteriaOptions) Validate() error {
	if o.Index < 1 {
		return Usagef("số tiêu chí không hợp lệ %d (từ 1)", o.Index)
	}
	switch strings.ToLower(o.Result) {
	case "met", "unmet":
		return nil
	}
	return Usagef("kết quả phải là met hoặc unmet")
}

// CheckTaskCriterion ghi kết quả đối chiếu một tiêu chí.
func CheckTaskCriterion(_ context.Context, ws *TaskWS, o TaskCriteriaOptions) (*task.Task, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return ws.CheckCriterion(o.Ref, o.Index, strings.ToLower(o.Result) == "met", o.Evidence)
}

// ---- task error ----

// TaskErrorOptions: `bint task error <task-id> <nội dung>`.
type TaskErrorOptions struct {
	Ref     string `arg:"task-id" form:"required,suggest=tasks"`
	Message string `arg:"message" form:"multiline"`
	Step    string `flag:"step" form:"choices=b-req|b-feat|b-review"`
	// Question: ghi nội dung như câu hỏi gửi người (tác vụ dừng chờ người sau bước; trả lời bằng `bint run resume --answer`).
	// Không có Message thì câu hỏi là nội dung duy nhất.
	Question string `flag:"question" form:"multiline"`
}

func TaskErrorDefaults(config.Config) TaskErrorOptions { return TaskErrorOptions{} }
func (o TaskErrorOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if strings.TrimSpace(o.Message) == "" && strings.TrimSpace(o.Question) == "" {
		return Usagef("cần nội dung lỗi hoặc --question \"<câu hỏi>\"")
	}
	return nil
}

// RecordTaskError ghi một lỗi hoặc lần thử sửa thất bại; có Question thì ghi câu hỏi gửi người.
func RecordTaskError(_ context.Context, ws *TaskWS, o TaskErrorOptions) (*task.Task, error) {
	if q := strings.TrimSpace(o.Question); q != "" {
		if m := strings.TrimSpace(o.Message); m != "" {
			q = m + "\n" + q
		}
		return ws.RecordQuestion(o.Ref, o.Step, q)
	}
	return ws.RecordError(o.Ref, o.Step, o.Message)
}

// ---- task review ----

// TaskReviewOptions: `bint task review <task-id> [tệp | -]`. JSON là nội dung vòng review (CLI điền từ tệp/stdin).
type TaskReviewOptions struct {
	Ref  string `arg:"task-id" form:"required,suggest=tasks"`
	JSON string `arg:"json" form:"required,multiline"`
}

func TaskReviewDefaults(config.Config) TaskReviewOptions { return TaskReviewOptions{} }
func (o TaskReviewOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskReviewTemplate là mẫu JSON của một vòng review (TUI mở trong $EDITOR).
const TaskReviewTemplate = `{
  "summary": "",
  "findings": [
    {"kind": "bug", "severity": "medium", "title": "", "path": "", "lines": "", "evidence": "", "body": "", "criterion": 0}
  ]
}
`

// TaskReviewed là kết quả ghi vòng review.
type TaskReviewed struct {
	Task  *task.Task
	Round task.ReviewRound
}

// SubmitTaskReview ghi một vòng review.
func SubmitTaskReview(_ context.Context, ws *TaskWS, o TaskReviewOptions) (TaskReviewed, error) {
	t, r, err := ws.SubmitReview(o.Ref, []byte(o.JSON))
	return TaskReviewed{Task: t, Round: r}, err
}

// ---- task lint ----

// TaskLintOptions: `bint task lint <task-id>`.
type TaskLintOptions struct {
	Ref    string `arg:"task-id" form:"required,suggest=tasks"`
	Strict bool   `flag:"strict"`
}

func TaskLintDefaults(config.Config) TaskLintOptions { return TaskLintOptions{} }
func (o TaskLintOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskLinted là kết quả kiểm tài liệu.
type TaskLinted struct {
	Task            *task.Task
	ContractVersion int
	Report          task.ArtifactReport
}

// LintTask kiểm ba tài liệu của b-req (không ghi gì). Task theo hợp đồng v1 luôn kiểm nghiêm ngặt.
func LintTask(_ context.Context, ws *TaskWS, o TaskLintOptions) (TaskLinted, error) {
	t, err := ws.Tasks.Load(o.Ref)
	if err != nil {
		return TaskLinted{}, err
	}
	v1 := t.State.PlanningContractVersion >= task.PlanningContractV1
	return TaskLinted{Task: t, ContractVersion: t.State.PlanningContractVersion, Report: task.LintPlanningTask(t, o.Strict || v1)}, nil
}

// ---- task approve ----

// TaskApproveOptions: `bint task approve <task-id>`.
type TaskApproveOptions struct {
	Ref   string   `arg:"task-id" form:"required,suggest=tasks"`
	Paths []string `flag:"path" form:"advanced,suggest=files"`
	// SetupSHA: băm (tiền tố ≥ 12 ký tự hex) của lệnh setup worktree người đã xem; thiếu thì lệnh setup không được xác nhận.
	SetupSHA string `flag:"setup-sha" form:"advanced"`
}

func TaskApproveDefaults(config.Config) TaskApproveOptions { return TaskApproveOptions{} }
func (o TaskApproveOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// ApprovePlan là những gì `task approve` SẼ xác nhận/duyệt, tính trước khi ghi (chỉ đọc).
type ApprovePlan struct {
	Task *task.Task
	// VerifyCommand là lệnh kiểm chứng sẽ được xác nhận ("" nếu không có lệnh hoặc đã xác nhận).
	VerifyCommand string
	// SetupCommand là lệnh workflow.worktree.setup_command sẽ được xác nhận ("" nếu không cần hoặc đã xác nhận);
	// SetupSHA là băm của đúng lệnh đó, gửi kèm lúc ghi để Approve từ chối nếu cấu hình đổi sau khi người xem.
	SetupCommand string
	SetupSHA     string
	// PerfCommand là workflow.perf.command sẽ được xác nhận ("" nếu không có lệnh hoặc đã xác nhận).
	PerfCommand string
	// Paths là các đường dẫn sẽ được duyệt: đang chờ (PendingPaths), thay đổi chưa duyệt tính từ diff hiện tại,
	// và đường dẫn --path.
	Paths []string
	// Resumable: tác vụ đang tạm dừng nên sau khi duyệt có thể `run resume`.
	Resumable bool
}

// Empty: không có gì để duyệt.
func (p ApprovePlan) Empty() bool {
	return p.VerifyCommand == "" && p.SetupCommand == "" && p.PerfCommand == "" && len(p.Paths) == 0
}

// PlanTaskApprove tính điều sẽ được duyệt mà không ghi gì (không đổi state.json). Cùng quy tắc với Approve.
func PlanTaskApprove(ctx context.Context, ws *TaskWS, o TaskApproveOptions) (ApprovePlan, error) {
	var p ApprovePlan
	t, err := ws.Tasks.Load(o.Ref)
	if err != nil {
		return p, err
	}
	p.Task = t
	if cmd := strings.TrimSpace(t.Ticket.Verify.Command); cmd != "" && !ws.VerifyConfirmed(t) {
		p.VerifyCommand = cmd
	}
	if ss := ws.SetupStatus(t); ss.Pending() {
		p.SetupCommand, p.SetupSHA = ss.Command, ss.SHA256
	}
	if pc := strings.TrimSpace(ws.Cfg.Workflow.Perf.Command); pc != "" && !ws.PerfConfirmed(t) {
		p.PerfCommand = pc
	}
	add := func(xs ...string) {
		for _, x := range xs {
			if x = strings.TrimSpace(x); x != "" && !slices.Contains(p.Paths, x) {
				p.Paths = append(p.Paths, x)
			}
		}
	}
	add(t.State.PendingPaths...)
	add(o.Paths...)
	if cur, err := ws.UnapprovedChanges(ctx, t); err == nil {
		add(cur...)
	}
	p.Resumable = task.Paused(t.State.Status)
	return p, nil
}

// ApproveTask: người xác nhận lệnh kiểm chứng và duyệt thay đổi đang chờ. Chỉ dành cho người (RequireHuman).
func ApproveTask(_ context.Context, ws *TaskWS, o TaskApproveOptions) (*task.Task, workflow.Approval, error) {
	if err := RequireHuman("bint task approve"); err != nil {
		return nil, workflow.Approval{}, err
	}
	return ws.ApproveWith(o.Ref, workflow.ApproveInput{Paths: o.Paths, SetupSHA: o.SetupSHA})
}

// ---- task land ----

// TaskLandOptions: `bint task land <task-id> [--3way] [--keep]`.
type TaskLandOptions struct {
	Ref      string `arg:"task-id" form:"required,suggest=tasks"`
	ThreeWay bool   `flag:"3way"`
	Keep     bool   `flag:"keep"`
	// Force + Reason (chỉ người): bỏ qua điều chặn về bằng chứng; lý do ghi vào phiếu.
	Force  bool   `flag:"force"`
	Reason string `flag:"reason"`
}

func TaskLandDefaults(config.Config) TaskLandOptions { return TaskLandOptions{} }
func (o TaskLandOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	if o.Force && strings.TrimSpace(o.Reason) == "" {
		return Usagef("--force cần --reason: lý do bỏ qua điều chặn về bằng chứng")
	}
	if !o.Force && strings.TrimSpace(o.Reason) != "" {
		return Usagef("--reason chỉ dùng cùng --force")
	}
	return nil
}

// LandTask đưa thay đổi của tác vụ chạy trong worktree riêng về cây gốc (xem workflow.Env.Land). --3way chỉ
// dành cho người (RequireHuman): nó ghi dấu xung đột vào tệp ở cây gốc.
func LandTask(ctx context.Context, ws *TaskWS, o TaskLandOptions) (*workflow.LandResult, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if o.ThreeWay {
		if err := RequireHuman("bint task land --3way"); err != nil {
			return nil, err
		}
	}
	if o.Force {
		if err := RequireHuman("bint task land --force"); err != nil {
			return nil, err
		}
	}
	return ws.Land(ctx, o.Ref, workflow.LandOptions{ThreeWay: o.ThreeWay, Keep: o.Keep, Force: o.Force, Reason: o.Reason})
}

// ---- task restore-green ----

// TaskRestoreGreenOptions: `bint task restore-green <task-id> [--apply]`. Chỉ dành cho người (RequireHuman).
type TaskRestoreGreenOptions struct {
	Ref   string `arg:"task-id" form:"required,suggest=tasks"`
	Apply bool   `flag:"apply"`
}

func TaskRestoreGreenDefaults(config.Config) TaskRestoreGreenOptions {
	return TaskRestoreGreenOptions{}
}
func (o TaskRestoreGreenOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// RestoreGreenTask đưa tệp của tác vụ về điểm verify xanh cuối (xem workflow.Env.RestoreGreen). Chỉ dành cho người: nó ghi đè
// tệp ở cây làm việc, nên phiên agent bị từ chối kể cả khi chỉ xem trước (agent không cần biết kế hoạch ghi đè).
func RestoreGreenTask(ctx context.Context, ws *TaskWS, o TaskRestoreGreenOptions) (*workflow.RestoreResult, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if err := RequireHuman("bint task restore-green"); err != nil {
		return nil, err
	}
	return ws.RestoreGreen(ctx, o.Ref, o.Apply)
}

// ---- task cancel ----

// TaskCancelOptions: `bint task cancel <task-id> [--reason …] [--discard]`.
type TaskCancelOptions struct {
	Ref     string `arg:"task-id" form:"required,suggest=tasks"`
	Reason  string `flag:"reason"`
	Discard bool   `flag:"discard"`
}

func TaskCancelDefaults(config.Config) TaskCancelOptions { return TaskCancelOptions{} }
func (o TaskCancelOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// CancelTask huỷ tác vụ (cùng đường với `task status <id> cancelled`). Tác vụ worktree: gỡ worktree, nhánh, ref
// base, tệp khoá; còn thay đổi chưa đưa về thì cần --discard (chỉ người, RequireHuman).
func CancelTask(ctx context.Context, ws *TaskWS, o TaskCancelOptions) (*task.Task, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if o.Discard {
		if err := RequireHuman("bint task cancel --discard"); err != nil {
			return nil, err
		}
	}
	t, _, err := ws.SetStatus(ctx, o.Ref, task.StatusCancelled, workflow.TransitionOptions{Reason: o.Reason, Discard: o.Discard})
	return t, err
}

// ---- run status ----

// TaskRunsOptions: `bint run status <task-id | run-id>`. NoIngest (không phải cờ): chế độ chỉ đọc của TUI không
// nạp spool vào cơ sở dữ liệu.
type TaskRunsOptions struct {
	Ref      string `arg:"id" form:"required,suggest=tasks"`
	NoIngest bool
	// NoReconcile: vẫn nạp spool nhưng không đối chiếu tiến trình điều phối (không ghi state.json); `bint run wait` dùng.
	NoReconcile bool
}

func TaskRunsDefaults(config.Config) TaskRunsOptions { return TaskRunsOptions{} }
func (o TaskRunsOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ hoặc lượt chạy")
	}
	return nil
}

// TaskRunRow là một lượt chạy gắn với tác vụ.
type TaskRunRow struct {
	RunID    string   `json:"run_id"`
	Workflow string   `json:"workflow"`
	Parent   string   `json:"parent_run_id,omitempty"`
	Status   string   `json:"status"`
	Started  string   `json:"started_at"`
	Duration string   `json:"duration"`
	CostUSD  *float64 `json:"cost_usd"`
	Verify   string   `json:"verification_status,omitempty"`
	Reason   string   `json:"end_reason,omitempty"`

	// CostSource: reported | estimated (runlog.CostReported/CostEstimated); rỗng = chưa rõ (hàng cũ) hoặc không có chi phí.
	CostSource   string `json:"cost_source,omitempty"`
	Model        string `json:"model,omitempty"`
	Harness      string `json:"harness,omitempty"`
	InputTokens  *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	// DurationMS không vào JSON (Duration đã là chuỗi); dùng để cộng thời lượng theo bước.
	DurationMS *int64 `json:"-"`
	// LastEvent: sự kiện agent mới nhất của lượt bước đang chạy (nil với lượt đã xong hay chưa có). Không vào JSON của runs[]: run status --json
	// nêu nó ở running[].
	LastEvent *TaskRunLastEvent `json:"-"`
}

// TaskStepCost là tổng hợp các lượt con của một bước flow.
type TaskStepCost struct {
	Step  string
	Count int
	// CostUSD là phần chi phí đã biết; nil khi không lượt nào báo chi phí.
	CostUSD *float64
	// CostMissing: có lượt con đã kết thúc không báo chi phí (tổng chỉ là một phần).
	CostMissing bool
	// CostEstimated: có lượt con có chi phí do Bint quy từ token (không phải harness báo).
	CostEstimated bool
	InputTokens   int64
	OutputTokens  int64
	// LastStatus là trạng thái lượt gần nhất của bước ("" khi chưa chạy).
	LastStatus string
	Duration   time.Duration
	// InFlow false: bước không thuộc flow (bước lạ).
	InFlow bool
}

// TaskRunsResult là tác vụ và các lượt chạy gắn với nó.
type TaskRunsResult struct {
	Task *task.Task
	Runs []TaskRunRow
	// Steps: tổng hợp theo bước của flow (đúng thứ tự flow, bước chưa chạy vẫn có), rồi bước lạ.
	Steps []TaskStepCost
	// TotalUSD là tổng phần đã biết (nil khi không lượt con nào báo); TotalPartial khi thiếu chi phí ở đâu đó.
	TotalUSD     *float64
	TotalPartial bool
	// TotalSource: nguồn của tổng — estimated nếu có lượt con do Bint quy từ token (hiển thị ≈), reported nếu mọi lượt con có chi phí đều do
	// harness báo, rỗng khi không có tổng hoặc có lượt con cũ chưa rõ nguồn.
	TotalSource string
}

// StepCosts tổng hợp chi phí theo bước. Chỉ cộng lượt con (có Parent): lượt điều phối mang tổng của các con nên cộng
// chung sẽ đếm đôi. Workflow của lượt con là id bước. Lượt còn chạy chưa tính là thiếu chi phí.
func StepCosts(rows []TaskRunRow, flowSteps []string) (steps []TaskStepCost, total *float64, partial bool) {
	idx := map[string]int{}
	for _, id := range flowSteps {
		if _, dup := idx[id]; dup {
			continue
		}
		idx[id] = len(steps)
		steps = append(steps, TaskStepCost{Step: id, InFlow: true})
	}
	for _, r := range rows {
		if r.Parent == "" {
			continue
		}
		i, ok := idx[r.Workflow]
		if !ok {
			i = len(steps)
			idx[r.Workflow] = i
			steps = append(steps, TaskStepCost{Step: r.Workflow})
		}
		st := &steps[i]
		st.Count++
		st.LastStatus = r.Status
		if r.CostUSD != nil {
			c := *r.CostUSD
			if st.CostUSD != nil {
				c += *st.CostUSD
			}
			st.CostUSD = &c
			st.CostEstimated = st.CostEstimated || r.CostSource == runlog.CostEstimated
			if total == nil {
				z := 0.0
				total = &z
			}
			*total += *r.CostUSD
		} else if r.Status != "running" {
			st.CostMissing = true
			partial = true
		}
		if r.InputTokens != nil {
			st.InputTokens += *r.InputTokens
		}
		if r.OutputTokens != nil {
			st.OutputTokens += *r.OutputTokens
		}
		if r.DurationMS != nil {
			st.Duration += time.Duration(*r.DurationMS) * time.Millisecond
		}
	}
	return steps, total, partial
}

// flowStepIDs trả id các bước của flow (nhúng trước, rồi flow tuỳ biến); lỗi thì rỗng.
func flowStepIDs(ws *TaskWS, name string) []string {
	if name == "" {
		return nil
	}
	d, ok := flow.GetBuiltin(name)
	if !ok {
		root := ws.ConfigRoot
		if root == "" {
			root = ws.Root
		}
		var err error
		if d, err = flow.Get(root, name); err != nil {
			return nil
		}
	}
	ids := make([]string, 0, len(d.Steps))
	for _, s := range d.Steps {
		ids = append(ids, s.ID)
	}
	return ids
}

// TaskRuns liệt kê lượt chạy của tác vụ (hoặc của tác vụ chứa lượt run-id).
func TaskRuns(ctx context.Context, ws *TaskWS, o TaskRunsOptions) (TaskRunsResult, error) {
	var res TaskRunsResult
	s, err := ws.K.OpenStore(ctx)
	if err != nil {
		return res, err
	}
	defer s.Close()
	if !o.NoIngest {
		if _, err := ws.K.Ingest(ctx, s, time.Now()); err != nil {
			return res, err
		}
	}
	t, terr := ws.Tasks.Load(o.Ref)
	if terr != nil {
		r, err := runlog.GetRun(ctx, s.DB, o.Ref)
		if err != nil {
			return res, fmt.Errorf("không tìm thấy tác vụ hay lượt chạy %s", o.Ref)
		}
		m, err := runlog.GetRunMeta(ctx, s.DB, r.RunID)
		if err != nil || !m.TaskID.Valid {
			return res, fmt.Errorf("lượt %s không gắn với tác vụ nào (bint runs show %s)", r.RunID, r.RunID)
		}
		if t, err = ws.Tasks.Load(m.TaskID.String); err != nil {
			return res, err
		}
	}
	if !o.NoIngest && !o.NoReconcile {
		t = ws.Reconcile(t)
	}
	res.Task = t
	runs, err := runlog.RunsForTask(ctx, s.DB, t.State.ID)
	if err != nil {
		return res, err
	}
	res.Runs = []TaskRunRow{}
	for _, r := range runs {
		m, _ := runlog.GetRunMeta(ctx, s.DB, r.RunID)
		dur := "-"
		if r.DurationMS.Valid {
			dur = (time.Duration(r.DurationMS.Int64) * time.Millisecond).Round(time.Second).String()
		}
		row := TaskRunRow{RunID: r.RunID, Workflow: r.Workflow.String, Parent: m.ParentRunID.String, Status: r.Status,
			Started: r.StartedAt.String, Duration: dur, Verify: m.VerificationStatus.String, Reason: r.EndReason.String,
			Model: r.Model.String, Harness: r.Harness.String}
		if r.DurationMS.Valid {
			d := r.DurationMS.Int64
			row.DurationMS = &d
		}
		if m.InputTokens.Valid {
			n := m.InputTokens.Int64
			row.InputTokens = &n
		}
		if m.OutputTokens.Valid {
			n := m.OutputTokens.Int64
			row.OutputTokens = &n
		}
		if m.CostUSD.Valid {
			c := m.CostUSD.Float64
			row.CostUSD = &c
			row.CostSource = m.CostSource.String
		}
		res.Runs = append(res.Runs, row)
	}
	markOrphanRuns(t, res.Runs)
	attachLastEvents(ctx, s.DB, res.Runs)
	res.Steps, res.TotalUSD, res.TotalPartial = StepCosts(res.Runs, flowStepIDs(ws, t.State.Workflow))
	res.TotalSource = totalCostSource(res.Runs)
	return res, nil
}

// markOrphanRuns hiển thị lượt còn ghi "running" của tiến trình điều phối đã chết là interrupted. Đối chiếu (Reconcile) chỉ đóng lượt
// của chính tiến trình điều phối (Runner.RunID) bằng sự kiện qua spool, còn các lượt bước con (b-do, b-review...) không ai đóng và nằm
// "running" tới khi quá DefaultStaleAfter (12 giờ): sau khi máy tắt giữa chừng, `bint run status` vừa báo tác vụ interrupted vừa liệt kê
// các lượt con đang "running". Lượt bị coi là mồ côi khi tiến trình điều phối đã chết (Runner còn ghi nhưng RunnerAlive sai), hoặc không
// có Runner mà tác vụ đã dừng (blocked/interrupted/failed/done/cancelled); Runner còn sống (kể cả tác vụ blocked vừa resume) thì giữ
// nguyên. Chỉ đổi cách hiển thị (không ghi cơ sở dữ liệu); không dựa vào PID để thu hồi khoá nào.
func markOrphanRuns(t *task.Task, rows []TaskRunRow) {
	r := t.State.Runner
	if r != nil && task.RunnerAlive(r) || r == nil && task.Active(t.State.Status) {
		return
	}
	for i := range rows {
		if rows[i].Status != "running" {
			continue
		}
		rows[i].Status = "interrupted"
		if rows[i].Reason == "" {
			rows[i].Reason = "tiến trình điều phối kết thúc bất thường"
		}
	}
}

// TaskRunLastEvent là sự kiện mới nhất của một lượt đang chạy (hoạt động cuối của agent).
type TaskRunLastEvent struct {
	Type   string `json:"type"`
	Detail string `json:"detail,omitempty"` // đường dẫn / lệnh / skill rút gọn
	At     string `json:"at"`
}

// RunningRows chọn các lượt "bước" đang chạy: lượt con (có cha) ở trạng thái running, và lượt chạy riêng (không cha, vd. b-feat --task)
// chỉ khi nó không có lượt con đang chạy (lượt điều phối cha chỉ bọc các bước). Trả chỉ số trong rows.
func RunningRows(rows []TaskRunRow) []int {
	hasChild := map[string]bool{}
	for _, r := range rows {
		if r.Status == "running" && r.Parent != "" {
			hasChild[r.Parent] = true
		}
	}
	var out []int
	for i, r := range rows {
		if r.Status != "running" || (r.Parent == "" && hasChild[r.RunID]) {
			continue
		}
		out = append(out, i)
	}
	return out
}

// attachLastEvents ghi sự kiện mới nhất (một truy vấn LIMIT 1 mỗi lượt) cho các lượt bước đang chạy; lỗi truy vấn chỉ làm mất phần
// hiển thị.
func attachLastEvents(ctx context.Context, db *sql.DB, rows []TaskRunRow) {
	for _, i := range RunningRows(rows) {
		r := &rows[i]
		ev, ok, err := runlog.LastAgentEvent(ctx, db, r.RunID)
		if err != nil || !ok {
			continue
		}
		r.LastEvent = &TaskRunLastEvent{Type: ev.Type, Detail: EventDetail(ev.Payload), At: ev.Timestamp}
	}
}

// EventDetail rút gọn payload JSON của sự kiện thành một cụm ngắn: đường dẫn, lệnh hay skill (rỗng nếu không có gì đáng nêu).
func EventDetail(payload string) string {
	var p map[string]any
	if json.Unmarshal([]byte(payload), &p) != nil {
		return ""
	}
	str := func(k string) string { s, _ := p[k].(string); return strings.TrimSpace(s) }
	d := ""
	switch {
	case str("path") != "":
		d = str("path")
	case str("command") != "":
		d = str("command")
	case str("skill") != "":
		d = str("skill")
	case str("tool") != "":
		d = str("tool")
	case str("step") != "":
		d = str("step")
	default:
		if ps, ok := p["paths"].([]any); ok && len(ps) > 0 {
			if s, ok := ps[0].(string); ok {
				d = s
				if len(ps) > 1 {
					d += fmt.Sprintf(" (+%d)", len(ps)-1)
				}
			}
		}
	}
	d = strings.Join(strings.Fields(d), " ")
	if r := []rune(d); len(r) > 100 {
		d = string(r[:99]) + "…"
	}
	return d
}

// harnessSelection dựng lựa chọn harness từ cờ (dùng chung run và run resume); lỗi là UsageError.
func harnessSelection(harnessName string, roles []string, agentCommand string) (harness.Selection, error) {
	sel := harness.Selection{All: harnessName}
	if harnessName != "" {
		if _, ok := harness.Get(harnessName); !ok {
			return sel, Usagef("--harness: harness không hỗ trợ %q (%s)", harnessName, strings.Join(harness.Names(), ", "))
		}
	}
	var err error
	if sel.Roles, err = harness.ParseRoleOverrides(roles); err != nil {
		return sel, UsageError{err}
	}
	if agentCommand != "" && (harnessName != "" || len(roles) > 0) {
		return sel, Usagef("--agent-command không đi cùng --harness/--role")
	}
	return sel, nil
}

// RelatedTask là phiếu có quan hệ với phiếu đang xem (cha, phụ thuộc, con).
type RelatedTask struct {
	ID     string `json:"id"`
	Status string `json:"status,omitempty"` // rỗng: không đọc được
	Goal   string `json:"goal,omitempty"`
}

func relatedOf(t *task.Task) RelatedTask {
	return RelatedTask{ID: t.State.ID, Status: t.State.Status, Goal: t.Ticket.Goal}
}

// relations dựng quan hệ của t; phiếu cha/phụ thuộc không đọc được vẫn hiện ID.
func relations(ws *TaskWS, t *task.Task) (parent *RelatedTask, deps, children []RelatedTask) {
	load := func(id string) RelatedTask {
		if r, err := ws.Tasks.Load(id); err == nil {
			return relatedOf(r)
		}
		return RelatedTask{ID: id}
	}
	if t.State.Parent != "" {
		p := load(t.State.Parent)
		parent = &p
	}
	for _, id := range t.State.DependsOn {
		deps = append(deps, load(id))
	}
	for _, c := range ws.Children(t.State.ID) {
		children = append(children, relatedOf(c))
	}
	return
}

// WriteTaskArtifactFor như WriteTaskArtifact, trả thêm tác vụ (ID đầy đủ cho đầu ra --json).
func WriteTaskArtifactFor(_ context.Context, ws *TaskWS, o TaskWriteOptions) (*task.Task, string, error) {
	return ws.WriteArtifact(o.Ref, o.Name, o.Content)
}

// ---- task check ----

// TaskCheckOptions: `bint task check <task-id>` (kiểm hẹp theo mốc của b-feat, luồng B′).
type TaskCheckOptions struct {
	Ref string `arg:"task-id" form:"required,suggest=tasks"`
}

func TaskCheckDefaults(config.Config) TaskCheckOptions { return TaskCheckOptions{} }
func (o TaskCheckOptions) Validate() error {
	if strings.TrimSpace(o.Ref) == "" {
		return Usagef("cần ID tác vụ")
	}
	return nil
}

// TaskChecked là kết quả một lần kiểm hẹp.
type TaskChecked struct {
	Task   *task.Task
	Result workflow.CheckResult
}

// CheckTask chạy test của gói bị chạm (không bao giờ chạy toàn repo) và ghi vào state.checks; agent được gọi.
func CheckTask(ctx context.Context, ws *TaskWS, o TaskCheckOptions) (TaskChecked, error) {
	t, res, err := ws.Check(ctx, o.Ref)
	return TaskChecked{Task: t, Result: res}, err
}

// totalCostSource là nguồn của tổng chi phí các lượt con (cùng tập lượt với StepCosts: chỉ lượt có Parent): estimated nếu có ít nhất
// một lượt ước tính, reported nếu mọi lượt có chi phí đều báo reported, rỗng khi không có lượt nào có chi phí hoặc có lượt chưa rõ nguồn.
func totalCostSource(rows []TaskRunRow) string {
	src := ""
	for _, r := range rows {
		if r.Parent == "" || r.CostUSD == nil {
			continue
		}
		switch r.CostSource {
		case runlog.CostEstimated:
			return runlog.CostEstimated
		case runlog.CostReported:
			if src == "" {
				src = runlog.CostReported
			}
		default:
			src = "?"
		}
	}
	if src == "?" {
		return ""
	}
	return src
}
