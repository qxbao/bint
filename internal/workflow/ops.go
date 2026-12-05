// Package workflow là Workflow Orchestrator tối thiểu (mục 2.4, 6): thao tác trên
// tác vụ (dùng chung cho `bint task` do người/agent gọi và cho `bint run`), kiểm
// chứng, đối chiếu tiêu chí, review, duyệt; và điều phối chuỗi b-req → b-feat →
// b-review theo chương trình với giới hạn vận hành (mục 5).
package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"bint/internal/affected"
	"bint/internal/config"
	"bint/internal/ctxengine"
	"bint/internal/eval"
	"bint/internal/flow"
	"bint/internal/gitrepo"
	"bint/internal/knowledge"
	"bint/internal/spool"
	"bint/internal/state"
	"bint/internal/task"
	"bint/internal/ulid"
)

// Biến môi trường do `bint run` đặt cho tiến trình agent.
const (
	EnvRunID         = "BINT_RUN_ID"
	EnvTaskID        = "BINT_TASK_ID"
	EnvApprovedPaths = "BINT_APPROVED_PATHS"
)

// Env là môi trường thao tác tác vụ của một repository.
type Env struct {
	// Root là thư mục gốc repository (nơi chạy lệnh kiểm chứng và agent).
	Root string
	// ConfigRoot là thư mục chứa .bint/ (lớp phủ skill); rỗng = Root.
	ConfigRoot string
	Cfg        config.Config
	Tasks      task.Store
	Spool      string
	Version    string
	// Actor là người/agent thực hiện thao tác ("agent", hoặc danh tính Git của người).
	Actor string
	// Human: thao tác do người dùng (ngoài phiên agent).
	Human bool
	// RunID là lượt chạy hiện tại (BINT_RUN_ID hoặc lượt do orchestrator cấp).
	RunID string
	// Source của sự kiện spool ("cli" hoặc "bint-run").
	Source string
	Now    func() time.Time
	Out    io.Writer
}

func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// emit ghi một sự kiện tác vụ vào spool, gắn vào lượt chạy hiện tại: BINT_RUN_ID,
// phiên Claude Code đang gọi lệnh, hoặc lượt gần nhất của tác vụ. Không xác định
// được lượt nào thì bỏ qua (trạng thái tác vụ vẫn nằm trong tệp).
func (e *Env) emit(t *task.Task, typ string, payload map[string]any) {
	if e.Spool == "" {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["task_id"] = t.State.ID
	ev := spool.Event{SchemaVersion: spool.SchemaVersion, EventID: "ev_task_" + ulid.New(), Type: typ,
		Source: e.source(), Timestamp: e.now().UTC(), Worktree: e.Root, Payload: payload}
	switch {
	case e.RunID != "":
		ev.RunID = e.RunID
	case os.Getenv("CLAUDE_CODE_SESSION_ID") != "":
		ev.Harness, ev.SessionID = "claude", os.Getenv("CLAUDE_CODE_SESSION_ID")
	case t.State.LastRun() != "":
		ev.RunID = t.State.LastRun()
	default:
		return
	}
	spool.Write(e.Spool, ev)
}

func (e *Env) source() string {
	if e.Source != "" {
		return e.Source
	}
	return "cli"
}

func (e *Env) at() string { return task.Now(e.now()) }

// NewTaskOptions điều khiển việc lập phiếu.
type NewTaskOptions struct {
	Request  string
	Workflow string
	Edit     TicketEdit
	// Plan ghi đè kết quả Classify (nil = theo heuristic).
	Plan *bool
	// Depth: ""/auto = tự chọn; standard|deep = người dùng chỉ định (hàm ý có b-req; chỉ b-do/b-req).
	Depth string
	// Fast: người dùng chủ động chọn đường nhanh (--fast): không b-req, một phiên b-feat, cổng kiểm chứng, một lượt review, tối đa một
	// vòng sửa. Chỉ b-do gốc; không đi cùng Plan/Depth; chạm đường dẫn bảo vệ thì giữ b-req. Độc lập với workflow.fast_path.
	Fast bool
	// Variant: ""/auto = theo workflow.variant; classic|bprime = người dùng chỉ định cho riêng phiếu này (--variant).
	Variant string
	// Isolation: ""/auto = theo workflow.isolation; shared|worktree = người dùng chỉ định (--shared/--worktree).
	Isolation string
	// Driver: ""/auto = theo workflow.driver; process|session = người dùng chỉ định (--driver).
	Driver string
	// DriverFlagOnly: bỏ qua workflow.driver, chỉ nhận cờ tường minh (`bint run` tự lập phiếu: bản thân nó là driver
	// process nên không lấy khoá cấu hình của driver session).
	DriverFlagOnly bool
	// NoCommit: người dùng tắt tự commit cho riêng phiếu này (--no-commit); không có thì theo workflow.commit.
	NoCommit bool
	// FromFindings: ID phát hiện review mà phiếu được lập để sửa (`task new --from-findings`); phạm vi suy từ
	// đường dẫn của chúng và Request có thể rỗng.
	FromFindings []string
	// Parent: phiếu cha (kế hoạch) để kế thừa phạm vi/bối cảnh; DependsOn: phiếu phải done trước (ID hoặc tiền tố).
	Parent    string
	DependsOn []string
}

// NewTask lập phiếu tác vụ từ mô tả tự do (bước Classify).
func (e *Env) NewTask(ctx context.Context, o NewTaskOptions) (*task.Task, task.Assessment, error) {
	now := e.now()
	confirmed := ""
	if tc := e.Cfg.Eval.TestCommand; tc != nil {
		confirmed = *tc
	}
	var parentTask *task.Task
	var depIDs []string
	if o.Parent != "" {
		ids, err := e.resolveTaskRefs("--parent", []string{o.Parent})
		if err != nil {
			return nil, task.Assessment{}, err
		}
		if parentTask, err = e.Tasks.Load(ids[0]); err != nil {
			return nil, task.Assessment{}, dependencyInputf("--parent %q: %v", o.Parent, err)
		}
	}
	if len(o.DependsOn) > 0 {
		var err error
		if depIDs, err = e.resolveTaskRefs("--depends-on", o.DependsOn); err != nil {
			return nil, task.Assessment{}, err
		}
	}
	// --clear-scope do người lập đặt: chỉ khi đó phiếu con mới không kế thừa scope của cha. --from-findings cũng bật
	// ClearScope ở dưới nhưng không được làm mất scope.deny của cha.
	userClearScope := o.Edit.ClearScope
	var findViews []FindingView
	if len(o.FromFindings) > 0 {
		var paths []string
		var err error
		if findViews, paths, err = e.fromFindings(o.FromFindings); err != nil {
			return nil, task.Assessment{}, err
		}
		o.Request = findingsRequest(o.Request, findViews)
		o.Edit.ClearScope = true // bỏ phạm vi suy từ lời yêu cầu; KHÔNG phải người lập tự đặt phạm vi (xem userClearScope)
		o.Edit.Allow = appendUnique(append([]string(nil), paths...), o.Edit.Allow...)
	}
	t := task.FromRequest(e.Root, o.Request, confirmed)
	if err := o.Edit.apply(&t); err != nil {
		return nil, task.Assessment{}, err
	}
	var inherited []string
	if parentTask != nil {
		// Trước Classify/Assess: references và đường dẫn bảo vệ kế thừa phải có hiệu lực ở cả hai.
		inherited = task.Inherit(&t, parentTask.Ticket, userClearScope)
	}
	if o.Workflow == "" {
		o.Workflow = "b-do" // workflow mặc định khi không chỉ định (lập phiếu cho flow nhúng b-do)
	}
	depth, err := task.NormalizeDepth(o.Depth)
	if err != nil {
		return nil, task.Assessment{}, err
	}
	fd, err := e.resolveFlow(o.Workflow)
	if err != nil {
		return nil, task.Assessment{}, err
	}
	planning := fd.HasKind(flow.KindPlan)
	if err := checkFastFlag(o.Fast, o.Workflow, fd.IsBuiltin(), o.Plan, depth); err != nil {
		return nil, task.Assessment{}, err
	}
	if depth != "" {
		if !planning {
			return nil, task.Assessment{}, fmt.Errorf("--depth chỉ dùng với workflow b-do hoặc b-req (không dùng với %s)", o.Workflow)
		}
		if o.Plan != nil && !*o.Plan {
			return nil, task.Assessment{}, errors.New("--depth standard|deep hàm ý có b-req: không đi cùng --no-plan")
		}
	}
	cls := task.Classify(o.Request, t.References...)
	if o.Plan != nil {
		cls = task.Classification{Plan: *o.Plan, Reason: e.chooser() + " chỉ định"}
	}
	if !fd.IsBuiltin() && planning && !fd.PlanOptional() {
		// Bước plan của flow tuỳ biến không khai báo optional: luôn chạy, phân loại không bỏ được nó.
		if o.Plan != nil && !*o.Plan {
			return nil, task.Assessment{}, fmt.Errorf("flow %s có bước plan bắt buộc: không đi cùng --no-plan", fd.Name)
		}
		cls = task.Classification{Plan: true, Reason: "flow " + fd.Name + " có bước plan bắt buộc"}
	}
	// Độ sâu là quyết định riêng với rủi ro quyền ghi: chỉ dùng Assess để biết có chạm đường dẫn bảo vệ.
	// Chưa có Task nên gọi thẳng task.Assess trên phiếu.
	assess := task.Assess(t, e.Cfg.Limits.ProtectedPaths, e.commandConfirmed(t.Verify.Command))
	switch {
	case depth != "":
		cls.Plan = true
		if o.Plan == nil {
			cls.Reason = e.chooser() + " chỉ định độ sâu " + depth
		}
	case planning && !cls.Plan && assess.Risk == "high" && (o.Plan == nil || !e.Human):
		cls = protectedPlan(assess.Protected, o.Plan != nil)
	}
	switch {
	case o.Fast && assess.Risk == "high":
		cls = fastProtectedPlan(assess.Protected)
	case o.Fast:
		cls = task.Classification{Plan: false, Fast: true, Reason: fastFlagReason(e.Human)}
	case fastEligible(e.Cfg.Workflow.FastPath, o.Workflow, fd.IsBuiltin(), cls, o.Plan, depth, assess.Risk):
		cls.Plan, cls.Fast, cls.Reason = false, true, fastReason
	}
	if planning && cls.Plan {
		if depth != "" {
			cls.Depth, cls.DepthReason = depth, task.DepthReasonUser
		} else {
			cls.Depth, cls.DepthReason = task.ChoosePlanningDepth(o.Request, assess)
		}
	}
	// Luồng B′ chỉ áp cho b-do gốc có b-req; chốt một lần, đổi cấu hình sau đó không đổi tác vụ. --variant thắng workflow.variant.
	variant := o.Variant
	if variant == "" {
		variant = e.Cfg.Workflow.Variant
	}
	if !slices.Contains(config.Variants, variant) {
		return nil, task.Assessment{}, fmt.Errorf("--variant %q không hợp lệ: phải là %s", variant, strings.Join(config.Variants, " | "))
	}
	if variant == config.VariantBPrime && o.Workflow == StepDo && fd.IsBuiltin() && planning && cls.Plan {
		cls.Variant = task.VariantBPrime
	}
	iso, err := e.chooseIsolation(o.Isolation)
	if err != nil {
		return nil, task.Assessment{}, err
	}
	cls.Isolation, cls.IsolationReason, cls.IsolationTasks = iso.Mode, iso.Reason, iso.Tasks
	drv, err := e.chooseDriver(o.Driver, o.DriverFlagOnly)
	if err != nil {
		return nil, task.Assessment{}, err
	}
	cls.Driver, cls.DriverReason = drv.Mode, drv.Reason
	cls.Commit, cls.CommitReason = e.chooseCommit(o.NoCommit)
	st := task.State{Workflow: o.Workflow, Base: gitrepo.HeadCommit(ctx, e.Root), Branch: gitrepo.Branch(ctx, e.Root),
		Worktree: e.Root, Classification: &cls}
	if planning && (!fd.PlanOptional() || cls.Plan) {
		st.PlanningContractVersion = task.PlanningContractV2
	}
	if !fd.IsBuiltin() {
		st.FlowSHA = flow.Hash(fd) // flow đổi giữa chừng thì tác vụ bị chặn (flowGate)
	}
	for _, v := range findViews {
		st.FromFindings = append(st.FromFindings, v.Finding.ID)
		st.FromFindingsByHuman = e.Human
	}
	if parentTask != nil {
		st.Parent, st.Inherited = parentTask.State.ID, inherited
	}
	st.DependsOn = depIDs
	if e.RunID != "" {
		st.LinkRun(e.RunID)
	}
	tk, err := e.Tasks.Create(t, st, now)
	if err != nil {
		return nil, task.Assessment{}, err
	}
	e.emit(tk, spool.TaskLinked, map[string]any{"workflow": o.Workflow})
	return tk, e.assessWithOverlap(tk), nil
}

// chooseCommit chọn chế độ commit cho phiếu mới: --no-commit > workflow.commit > auto.
func (e *Env) chooseCommit(noCommit bool) (mode, reason string) {
	switch {
	case noCommit:
		return task.CommitOff, task.CommitReasonUser
	case e.Cfg.Workflow.Commit == config.CommitOff:
		return task.CommitOff, task.CommitReasonConfig
	}
	return task.CommitAuto, task.CommitReasonDefault
}

// chooser là bên ghi đè Classify: agent (orchestrator) được nâng/hạ b-req theo phán đoán của
// mình, trừ việc bỏ b-req trên tác vụ chạm đường dẫn bảo vệ (protectedPlan).
func (e *Env) chooser() string {
	if e.Human {
		return "người dùng"
	}
	return "orchestrator"
}

// protectedPlan giữ b-req cho tác vụ chạm đường dẫn bảo vệ. refused: agent đã xin --no-plan;
// chỉ người bỏ được b-req trong trường hợp này.
func protectedPlan(protected []string, refused bool) task.Classification {
	reason := "chạm đường dẫn được bảo vệ (" + strings.Join(protected, ", ") + "): cần b-req"
	if refused {
		reason += "; agent không bỏ được b-req ở đây, người dùng tự chạy với --no-plan nếu muốn"
	}
	return task.Classification{Plan: true, Reason: reason}
}

// Assess đánh giá rủi ro của tác vụ.
func (e *Env) Assess(t *task.Task) task.Assessment {
	return task.Assess(t.Ticket, e.Cfg.Limits.ProtectedPaths, e.VerifyConfirmed(t))
}

// TicketEdit là thay đổi phiếu (`bint task new/set`). Con trỏ nil = giữ nguyên.
type TicketEdit struct {
	Goal          *string
	VerifyCommand *string
	Criteria      []string
	ClearCriteria bool
	Allow, Deny   []string
	ClearScope    bool
	Constraints   []string
	Autonomy      *string
	// CriteriaFromRequirement: đặt lại verify.criteria theo các dòng AC của requirement.md (đồng bộ một chiều requirement.md →
	// task.yml; `bint task set --criteria-from-requirement`). Không đi cùng Criteria/ClearCriteria.
	CriteriaFromRequirement bool
	// DropRequirementOnly: cho phép đổi tiêu chí dù việc đồng bộ sẽ xoá/ghi đè AC chỉ có trong requirement.md
	// (`--drop-requirement-only`); thiếu cờ thì SetTicket từ chối thay vì xoá âm thầm.
	DropRequirementOnly bool
}

// resolveCriteria (gọi trong callback Update đang giữ khoá phiếu, trước apply): CriteriaFromRequirement đổi thành ClearCriteria +
// Criteria đọc từ requirement.md của t.
func (ed *TicketEdit) resolveCriteria(t *task.Task) error {
	if !ed.CriteriaFromRequirement {
		return nil
	}
	if ed.ClearCriteria || len(ed.Criteria) > 0 {
		return fmt.Errorf("%w: --criteria-from-requirement không đi cùng --criteria/--clear-criteria", ErrCriteriaInput)
	}
	body, err := os.ReadFile(t.ArtifactPath("requirement"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: tác vụ %s chưa có requirement.md để lấy tiêu chí", ErrCriteriaInput, t.State.ID)
	}
	if err != nil {
		return fmt.Errorf("không đọc được requirement.md: %w", err)
	}
	crit, err := task.CriteriaFromRequirement(string(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCriteriaInput, err)
	}
	ed.ClearCriteria, ed.Criteria = true, crit
	return nil
}

// ErrCriteriaInput: thay đổi tiêu chí bị từ chối (dùng sai cờ tiêu chí, requirement.md không đọc ra được tiêu chí, hoặc sẽ mất AC
// chỉ có trong requirement.md); errors.Is để nơi gọi phân biệt với lỗi hệ thống.
var ErrCriteriaInput = errors.New("tiêu chí")

// guardRequirementOnlyACs (gọi trong callback Update, sau apply): từ chối khi đổi tiêu chí sẽ làm SyncCriteriaArtifacts xoá hoặc ghi
// đè AC mà b-req chỉ ghi trong requirement.md (task.yml chưa có), trừ khi người dùng chủ động --drop-requirement-only.
func guardRequirementOnlyACs(t *task.Task, before []string, ed TicketEdit) error {
	if ed.DropRequirementOnly || slices.Equal(before, t.Ticket.Verify.Criteria) {
		return nil
	}
	body, err := os.ReadFile(t.ArtifactPath("requirement"))
	if err != nil {
		return nil // chưa có requirement.md thì không có gì để mất; lỗi đọc khác để SyncCriteriaArtifacts báo
	}
	lost := task.LostRequirementOnlyACs(string(body), before, t.Ticket.Verify.Criteria)
	if len(lost) == 0 {
		return nil
	}
	lines := make([]string, 0, len(lost))
	for _, a := range lost {
		lines = append(lines, fmt.Sprintf("AC-%d: %s", a.N, a.Text))
	}
	return fmt.Errorf("%w: requirement.md có AC mà task.yml chưa có (b-req thêm); đổi tiêu chí như vậy sẽ xoá hoặc ghi đè chúng:\n  - %s\n"+
		"Đưa chúng vào phiếu trước bằng `bint task set %s --criteria-from-requirement` (rồi sửa tiếp), "+
		"hoặc thêm --drop-requirement-only nếu muốn bỏ hẳn", ErrCriteriaInput, strings.Join(lines, "\n  - "), t.State.ID)
}

func (ed TicketEdit) apply(t *task.Ticket) error {
	if ed.Goal != nil {
		t.Goal = strings.TrimSpace(*ed.Goal)
	}
	if ed.VerifyCommand != nil {
		t.Verify.Command = strings.TrimSpace(*ed.VerifyCommand)
	}
	if ed.ClearCriteria {
		t.Verify.Criteria = nil
	}
	t.Verify.Criteria = appendUnique(t.Verify.Criteria, ed.Criteria...)
	if ed.ClearScope {
		t.Scope = task.Scope{}
	}
	t.Scope.Allow = appendUnique(t.Scope.Allow, ed.Allow...)
	t.Scope.Deny = appendUnique(t.Scope.Deny, ed.Deny...)
	t.Constraints = appendUnique(t.Constraints, ed.Constraints...)
	if ed.Autonomy != nil {
		t.Autonomy = *ed.Autonomy
	}
	return t.Validate()
}

func appendUnique(xs []string, add ...string) []string {
	for _, a := range add {
		a = strings.TrimSpace(a)
		if a != "" && !slices.Contains(xs, a) {
			xs = append(xs, a)
		}
	}
	return xs
}

// ensurePlanningContract nâng task lên hợp đồng artifact v1 (không bao giờ hạ). Dùng chung
// cho mọi chỗ Plan chuyển false→true hoặc b-req được chọn chạy.
func ensurePlanningContract(t *task.Task) {
	if t.State.PlanningContractVersion < task.PlanningContractV2 {
		t.State.PlanningContractVersion = task.PlanningContractV2
	}
}

// PlanningError: artifact b-req chưa đạt hợp đồng v1.
type PlanningError struct {
	TaskID string
	Report task.ArtifactReport
}

func (e *PlanningError) Error() string {
	var parts []string
	if len(e.Report.Errors) > 0 {
		parts = append(parts, "artifact b-req chưa đạt hợp đồng v1:\n  - "+strings.Join(issueLines(e.Report.Errors), "\n  - "))
	}
	if len(e.Report.OpenQuestions) > 0 {
		parts = append(parts, "còn câu hỏi mở trong requirement.md (ghi `— Trả lời:` rồi tiếp tục):\n  - "+
			strings.Join(questionLines(e.Report.OpenQuestions), "\n  - "))
	}
	return strings.Join(parts, "\n") + "\nKiểm lại bằng `bint task lint " + e.TaskID + "`"
}

func questionLines(is []task.ArtifactIssue) []string {
	out := make([]string, 0, len(is))
	for _, i := range is {
		out = append(out, i.Detail)
	}
	return out
}

func issueLines(is []task.ArtifactIssue) []string {
	out := make([]string, 0, len(is))
	for _, i := range is {
		out = append(out, i.String())
	}
	return out
}

// ErrAgent: thao tác chỉ dành cho người.
var ErrAgent = errors.New("thao tác này chỉ dành cho người dùng, không chạy được từ trong phiên agent")

// SetTicket sửa phiếu. Agent không được nâng autonomy lên auto (mức tự chủ do người quyết).
func (e *Env) SetTicket(ref string, ed TicketEdit) (*task.Task, task.Assessment, error) {
	t, a, _, err := e.SetTicketSynced(ref, ed)
	return t, a, err
}

// SetTicketSynced như SetTicket và trả thêm các ghi chú đồng bộ requirement.md/tasks.md khi danh sách tiêu chí đổi.
func (e *Env) SetTicketSynced(ref string, ed TicketEdit) (*task.Task, task.Assessment, []string, error) {
	if !e.Human && ed.Autonomy != nil && *ed.Autonomy == task.AutonomyAuto {
		return nil, task.Assessment{}, nil, fmt.Errorf("%w: chỉ người mới đặt được autonomy: auto", ErrAgent)
	}
	var sync criteriaSync
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		if task.Terminal(t.State.Status) {
			return fmt.Errorf("tác vụ đã %s", t.State.Status)
		}
		if err := e.guardConfirmedVerify(t, ed); err != nil {
			return err
		}
		before := slices.Clone(t.Ticket.Verify.Criteria)
		if err := ed.resolveCriteria(t); err != nil {
			return err
		}
		if err := ed.apply(&t.Ticket); err != nil {
			return err
		}
		if err := guardRequirementOnlyACs(t, before, ed); err != nil {
			return err
		}
		e.dropFastIfProtected(t)
		return e.syncCriteria(t, before, &sync)
	})
	if err != nil {
		return nil, task.Assessment{}, nil, err
	}
	e.emitSynced(t, sync)
	return t, e.assessWithOverlap(t), sync.notes, nil
}

// guardConfirmedVerify chặn agent ghi đè verify.command người đã xác nhận bằng một lệnh khác: lệnh mới chưa được
// duyệt nên mọi lần kiểm chứng sau đó bị bỏ qua và tác vụ chỉ dừng chờ người ở bước cuối. Thu hẹp phạm vi test là
// việc của bgraph (verify chạy phần test bị ảnh hưởng), không phải của lệnh kiểm chứng.
func (e *Env) guardConfirmedVerify(t *task.Task, ed TicketEdit) error {
	if e.Human || ed.VerifyCommand == nil || !e.VerifyConfirmed(t) {
		return nil
	}
	if strings.TrimSpace(*ed.VerifyCommand) == strings.TrimSpace(t.Ticket.Verify.Command) {
		return nil
	}
	return fmt.Errorf("%w: verify.command %q đã được người xác nhận; agent không đổi được (Bint tự chạy phần test bị ảnh hưởng bằng bgraph, "+
		"không cần thu hẹp lệnh)", ErrAgent, t.Ticket.Verify.Command)
}

// criteriaSync gom kết quả đồng bộ tiêu chí trong một lần Update để phát sự kiện sau khi phiếu đã được lưu.
type criteriaSync struct {
	written []string
	notes   []string
}

// syncCriteria (gọi trong callback Update đang giữ khoá phiếu): nếu danh sách tiêu chí đổi so với before thì
// viết lại các dòng AC trong requirement.md và bổ sung TSK trong tasks.md (task.SyncCriteriaArtifacts).
func (e *Env) syncCriteria(t *task.Task, before []string, out *criteriaSync) error {
	if slices.Equal(before, t.Ticket.Verify.Criteria) {
		return nil
	}
	written, notes, err := task.SyncCriteriaArtifacts(t)
	if err != nil {
		return fmt.Errorf("đồng bộ tiêu chí sang requirement.md/tasks.md: %w", err)
	}
	if t.State.Artifacts == nil && len(written) > 0 {
		t.State.Artifacts = map[string]string{}
	}
	for _, n := range written {
		t.State.Artifacts[n] = e.at()
	}
	out.written, out.notes = written, notes
	return nil
}

func (e *Env) emitSynced(t *task.Task, s criteriaSync) {
	for _, n := range s.written {
		e.emit(t, spool.TaskArtifact, map[string]any{"name": n, "path": t.ArtifactPath(n)})
	}
}

// WriteArtifact ghi tài liệu của tác vụ.
func (e *Env) WriteArtifact(ref, name, content string) (*task.Task, string, error) {
	var path string
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		p, err := t.WriteArtifact(name, content)
		if err != nil {
			return err
		}
		path = p
		if t.State.Artifacts == nil {
			t.State.Artifacts = map[string]string{}
		}
		t.State.Artifacts[name] = e.at()
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	e.emit(t, spool.TaskArtifact, map[string]any{"name": name, "path": path})
	return t, path, nil
}

// TransitionOptions điều khiển SetStatus.
type TransitionOptions struct {
	Reason string
	// ReasonCode là mã lý do (task.Code*) khi chuyển sang blocked/failed/interrupted; rỗng thì người đặt tay = human_paused, orchestrator = other.
	ReasonCode string
	// Force: người xác nhận hoàn thành dù thiếu bằng chứng.
	Force bool
	// Orchestrator: lệnh do chính tiến trình điều phối gọi.
	Orchestrator bool
	// Discard: huỷ tác vụ worktree dù còn thay đổi chưa đưa về (chỉ người).
	Discard bool
}

// SetStatus chuyển trạng thái tác vụ theo bảng chuyển. Chuyển sang done cần bằng
// chứng (task.DoneBlockers); chỉ người mới --force được.
func (e *Env) SetStatus(ctx context.Context, ref, to string, o TransitionOptions) (*task.Task, []string, error) {
	if o.Force && !e.Human {
		return nil, nil, fmt.Errorf("%w: --force", ErrAgent)
	}
	if !slices.Contains(task.Statuses, to) {
		return nil, nil, fmt.Errorf("trạng thái %q không hợp lệ (%s)", to, strings.Join(task.Statuses, ", "))
	}
	if o.Discard && !e.Human {
		return nil, nil, fmt.Errorf("%w: --discard", ErrAgent)
	}
	var blockers, donePending []string
	var doneIn task.DoneInput
	var doneErr error
	var pg planGate
	var backup DiscardBackup // sao lưu của huỷ --discard; in hướng dẫn sau khi Update thành công, xoá ref nếu Update lỗi
	if to == task.StatusCancelled {
		// Tác vụ worktree còn thay đổi chưa đưa về: huỷ sẽ mất chúng, cần --discard (chỉ người).
		if t0, err := e.Tasks.Load(ref); err == nil && t0.State.Origin != "" && !task.Terminal(t0.State.Status) {
			if err := e.checkCancelWorktree(ctx, t0, o.Discard); err != nil {
				return nil, nil, err
			}
			if o.Discard {
				// Gỡ worktree sẽ mất thay đổi chưa đưa về: ghim chúng vào refs/bint/discarded/ trước. Sao lưu lỗi thì không huỷ.
				// Cùng điều kiện với Update: tác vụ đang được lượt chạy khác điều phối thì từ chối trước, không tạo ref thừa.
				if !o.Orchestrator && t0.OwnedByOther() {
					return nil, nil, errOwnedByOther(t0)
				}
				var err error
				if backup, err = e.backupBeforeDiscard(ctx, t0); err != nil {
					return nil, nil, fmt.Errorf("không sao lưu được thay đổi của tác vụ %s trước khi huỷ bỏ (chưa huỷ, worktree còn nguyên): %w\n"+
						"muốn bỏ hẳn không sao lưu: `git worktree remove -f %s` (xoá luôn thay đổi chưa đưa về), rồi chạy lại lệnh huỷ", t0.State.ID, err, t0.State.Worktree)
				}
				if backup.Ref != "" {
					o.Reason = strings.TrimSpace(o.Reason + " [đã sao lưu vào " + backup.Ref + "; khôi phục: git checkout -b <tên-nhánh> " + backup.Ref + "]")
				}
			}
		}
	}
	if to == task.StatusDone {
		// Fingerprint tính ở đúng Root của tác vụ (State.Worktree), nên nạp tác vụ trước khi vào khoá.
		t0, err := e.Tasks.Load(ref)
		if err != nil {
			return nil, nil, err
		}
		// Phiếu chỉ lập kế hoạch (ở worktree: diff chỉ gồm mục tri thức candidate) không có mã để chụp/so.
		if pg = e.planGateFor(ctx, t0); !pg.PlanOnly {
			doneIn, doneErr = e.DoneInputDetailed(ctx, t0)
		}
	}
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		if !o.Orchestrator && t.OwnedByOther() {
			return errOwnedByOther(t)
		}
		// Task v1: chuyển tay sang planned phải qua lint; planned → in_progress còn bị chặn khi có câu hỏi
		// mở (created → planned thì không: planned là nơi ghi câu trả lời rồi resume). Runner tự lint ở
		// afterStep/preflight.
		if !o.Orchestrator && t.State.PlanningContractVersion >= task.PlanningContractV1 {
			toPlanned := to == task.StatusPlanned && t.State.Status != task.StatusPlanned
			toImpl := to == task.StatusInProgress && (t.State.Status == task.StatusPlanned ||
				(task.Paused(t.State.Status) && (t.State.ResumeFrom == task.StatusPlanned || t.State.ResumeFrom == task.StatusInProgress)))
			if toPlanned || toImpl {
				rep := task.LintPlanningTask(t, true)
				if rep.Blocking() || (toImpl && len(rep.OpenQuestions) > 0) {
					if !toImpl {
						rep.OpenQuestions = nil
					}
					return &PlanningError{TaskID: t.State.ID, Report: rep}
				}
			}
		}
		reason := o.Reason
		if h := t.State.HeldStep; h != nil && !o.Orchestrator {
			// Người (hoặc agent) tự chuyển trạng thái thay cho `bint run resume`: kết quả bước chỉ đọc đang giữ có thể đã
			// cũ so với cây họ vừa sửa; lượt chạy sau không được áp lại cổng của bước đó. Có dấu vết trong lịch sử.
			t.State.HeldStep = nil
			reason = strings.TrimSpace(reason + " [bỏ kết quả bước giữ " + h.Step + "]")
		}
		if to == task.StatusDone {
			ev, hard, pend, blockCode, _ := e.doneBlockersSplit(ctx, t, doneIn, doneErr, pg)
			blockers = append(ev, hard...)
			if len(blockers) > 0 && !o.Force {
				donePending = pend
				return &NotDoneError{Blockers: blockers, Code: blockCode}
			}
			// --force không bỏ qua "chưa đưa về": done rồi thì Land từ chối và thay đổi kẹt trong worktree
			// (doctor lại gợi ý xoá nó). Muốn bỏ thay đổi thì `cancel --discard`.
			if t.State.NeedsLand() {
				return &NotDoneError{Blockers: append(blockers, "cờ ép không bỏ qua việc đưa về cây gốc: `bint task land "+
					t.State.ID+"`, hoặc người huỷ bằng `bint task cancel "+t.State.ID+"` để bỏ thay đổi"), Code: task.CodeLandRequired}
			}
			if len(blockers) > 0 { // chỉ tới đây khi --force: ghi vào lịch sử người đã ép qua điều chặn nào (kể cả ClosePlan)
				reason = strings.TrimSpace(reason + " [người xác nhận dù thiếu bằng chứng: " + strings.Join(blockers, "; ") + "]")
			}
			if e.planOnlyTask(t) {
				if !pg.PlanOnly {
					// Có thay đổi ngoài mục tri thức candidate: ClosePlan không áp dụng, bảng chuyển không có planned → done.
					// doneBlockersFor đã thêm điều chặn nêu lối ra; --force không mở được lối này.
					return &NotDoneError{Blockers: blockers, Code: task.CodeOther}
				}
				// Bảng chuyển giữ nguyên (planned → done không có): chỉ phiếu chỉ lập kế hoạch mới đóng được bằng ClosePlan.
				return t.State.ClosePlan(e.actor(), reason, e.at())
			}
		}
		if err := t.State.Apply(to, e.actor(), reason, e.at()); err != nil {
			return err
		}
		if task.Paused(to) {
			code := o.ReasonCode
			if code == "" {
				code = task.CodeOther
				if !o.Orchestrator {
					code = task.CodeHumanPaused
				}
			}
			t.State.ReasonCode = code
		}
		return nil
	})
	if err != nil {
		var nd *NotDoneError
		if errors.As(err, &nd) {
			e.recordPending(ref, donePending) // approve không cờ duyệt đúng các tệp vừa chặn done
		}
		if backup.Ref != "" { // không huỷ được: bản sao lưu vừa tạo không còn ý nghĩa
			gitrepo.Run(context.WithoutCancel(ctx), e.Root, "update-ref", "-d", backup.Ref)
		}
		return t, blockers, err
	}
	if backup.Ref != "" && e.Out != nil {
		for _, l := range backup.Guide(t.State.ID) {
			fmt.Fprintln(e.Out, l)
		}
	}
	if task.Terminal(to) {
		// Tác vụ kết thúc: ref giữ cây gốc (base, base-tree) không còn cần (nó giữ cả tệp chưa theo dõi, không bị gc dọn).
		if root, rerr := e.RootFor(t); rerr == nil {
			deleteTaskRefs(ctx, root, t.State.ID)
		}
	}
	if to == task.StatusCancelled {
		// Bước đang chạy bằng subagent: gỡ bước dở và hợp đồng thuê trước, nếu không hợp đồng của chính tác vụ chặn việc dọn.
		e.discardPendingForCancel(t)
		e.removeWorktreeAfterCancel(ctx, t)
	}
	e.emit(t, spool.TaskStatus, map[string]any{"status": to, "reason": o.Reason, "forced": o.Force && len(blockers) > 0})
	return t, blockers, nil
}

// UnapprovedChanges trả về tệp đã sửa của tác vụ cần người duyệt nhưng chưa nằm trong
// ProtectedApproval. Tệp của tác vụ là Touched nếu có theo dõi, ngược lại toàn bộ thay đổi so với
// base (phiếu cũ); tính ở Root của tác vụ.
func (e *Env) UnapprovedChanges(ctx context.Context, t *task.Task) ([]string, error) {
	var files []string
	if t.State.Landed != nil {
		// Đã đưa về (worktree có thể đã gỡ): tập tệp là bản lưu lúc đưa về; cổng done đã kiểm chúng ở worktree.
		files = t.State.Landed.Files
	} else {
		root, err := e.RootFor(t)
		if err != nil {
			return nil, err
		}
		if files, err = ScopeFiles(ctx, root, e.Tasks, t, e.Cfg.Limits.ProtectedPaths); err != nil {
			return nil, err
		}
	}
	if t.State.Landed != nil {
		files = e.withoutIntactGoal("", t, files) // freezeGate đã kiểm trước khi đưa về
	} else if root, err := e.RootFor(t); err == nil {
		files = e.withoutIntactGoal(root, t, files)
	}
	sc := task.CheckScope(files, t.Ticket, e.Cfg.Limits.ProtectedPaths)
	approved := ApprovedPaths(t)
	need := sc.NeedsApproval()
	if t.Ticket.Autonomy == task.AutonomyAskAlways {
		need = append(append([]string{}, need...), sc.OutsideAllow...)
	}
	var out []string
	for _, f := range need {
		if !slices.Contains(approved, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// DoneInputFor dựng DoneInput của tác vụ t ở Root của nó, rẻ (chỉ fingerprint): dùng khi chỉ hiển thị điều
// chặn (app.ShowTask, TUI nạp chi tiết mỗi lần chọn). Lỗi (thư mục làm việc không còn) được trả kèm
// DoneInput còn dùng được.
func (e *Env) DoneInputFor(ctx context.Context, t *task.Task) (task.DoneInput, error) {
	in := task.DoneInput{VerifyConfirmed: e.VerifyConfirmed(t)}
	if l := t.State.Landed; l != nil {
		in.Worktree = l.Fingerprint // worktree có thể đã gỡ: dùng bản lưu lúc đưa về
		in.LandConflicts = landConflictsLeft(t)
		if fp := e.landedVerifyFP(ctx, t); fp != "" {
			in.Worktree = fp
		}
		return in, nil
	}
	root, err := e.RootFor(t)
	if err != nil {
		return in, err
	}
	in.Worktree = task.WorktreeFingerprint(ctx, root)
	return in, nil
}

// landedVerifyFP: tác vụ đã đưa về mà lần kiểm chứng cuối chạy SAU khi đưa về (`bint task verify` khi worktree đã gỡ chạy trên cây gốc,
// RootFor) thì vân tay của nó không bao giờ bằng vân tay worktree lúc land. Lần đó vẫn là bằng chứng hợp lệ nếu cây nó kiểm còn đúng là
// cây hiện tại: vân tay khớp RootFor hiện tại, hoặc (chỉ HEAD đổi vì commit) ảnh chụp cây khớp. Trả vân tay để dùng làm in.Worktree,
// "" khi không áp dụng (giữ vân tay lúc land).
func (e *Env) landedVerifyFP(ctx context.Context, t *task.Task) string {
	l, v := t.State.Landed, t.State.LastVerification()
	if l == nil || v == nil || v.Worktree == "" || v.Worktree == l.Fingerprint || !verifiedAfter(v.At, l.At) {
		return ""
	}
	root, err := e.RootFor(t)
	if err != nil {
		return ""
	}
	if task.WorktreeFingerprint(ctx, root) == v.Worktree {
		return v.Worktree
	}
	if v.Tree != "" {
		if cur, err := WorktreeSnapshot(ctx, root); err == nil && cur == v.Tree {
			return v.Worktree
		}
	}
	return ""
}

// verifiedAfter: thời điểm kiểm chứng at không sớm hơn mốc landAt (RFC 3339); không đọc được thì false.
func verifiedAfter(at, landAt string) bool {
	a, err1 := time.Parse(time.RFC3339Nano, at)
	b, err2 := time.Parse(time.RFC3339Nano, landAt)
	return err1 == nil && err2 == nil && !a.Before(b)
}

// DoneInputDetailed như DoneInputFor, thêm: khi mã đã đổi kể từ lần kiểm chứng cuối, có ảnh chụp lúc kiểm
// chứng và tác vụ theo dõi tập tệp riêng thì liệt kê các tệp đổi mà không thuộc Touched (việc của tác vụ
// khác) để thông báo chặn done chỉ rõ. Đắt hơn (chụp cây + diff) nên chỉ dùng ở SetStatus(done).
func (e *Env) DoneInputDetailed(ctx context.Context, t *task.Task) (task.DoneInput, error) {
	in, err := e.DoneInputFor(ctx, t)
	if err != nil || t.State.Landed != nil {
		return in, err
	}
	root, _ := e.RootFor(t)
	v := t.State.LastVerification()
	if v == nil || in.Worktree == "" || v.Worktree == in.Worktree || v.Tree == "" {
		return in, nil
	}
	cur, err := WorktreeSnapshot(ctx, root)
	if err != nil {
		return in, nil
	}
	if cur == v.Tree {
		// Chỉ HEAD đổi (commit mà cây không đổi): nội dung mã vẫn là thứ lần kiểm chứng đã chạy, vân tay chỉ lệch vì
		// HEAD. Coi lần kiểm chứng là còn mới.
		in.Worktree = v.Worktree
		return in, nil
	}
	if !t.State.TracksTouched() {
		return in, nil
	}
	changed, err := DiffPaths(ctx, root, v.Tree, cur)
	if err != nil {
		return in, nil
	}
	for _, f := range changed {
		if slices.Contains(t.State.Touched, f) {
			in.TouchedSinceVerify = append(in.TouchedSinceVerify, f)
		} else {
			in.OutsideSinceVerify = append(in.OutsideSinceVerify, f)
		}
	}
	return in, nil
}

// NotDoneError: chưa đủ bằng chứng để coi là hoàn thành. Code là mã lý do (task.Code*) của điều chặn nổi bật nhất.
type NotDoneError struct {
	Blockers []string
	Code     string
}

func (e *NotDoneError) Error() string {
	return "chưa đủ bằng chứng để chuyển done:\n  - " + strings.Join(e.Blockers, "\n  - ")
}

func (e *Env) actor() string {
	if e.Actor != "" {
		return e.Actor
	}
	if e.Human {
		return "human"
	}
	return "agent"
}

// VerifyConfirmed: lệnh kiểm chứng hiện tại của phiếu đã được người xác nhận
// (bint task approve), hoặc trùng eval.test_command đã xác nhận trong cấu hình.
func (e *Env) VerifyConfirmed(t *task.Task) bool {
	cmd := strings.TrimSpace(t.Ticket.Verify.Command)
	if cmd == "" {
		return false
	}
	if e.commandConfirmed(cmd) {
		return true
	}
	a := t.State.VerifyApproval
	return a != nil && a.Command == cmd
}

// SetupStatus là trạng thái xác nhận workflow.worktree.setup_command của một tác vụ.
type SetupStatus struct {
	Command string // lệnh setup đang cấu hình (đã trim)
	SHA256  string // băm của Command
	// Required: tác vụ còn cần tạo worktree bằng lệnh này (lệnh khác rỗng, chế độ worktree, chưa tạo xong, chưa kết thúc).
	Required bool
	// Confirmed: người đã xác nhận đúng lệnh này (băm trùng SetupApproval).
	Confirmed bool
}

// Pending: lệnh setup cần người xác nhận mà chưa có.
func (s SetupStatus) Pending() bool { return s.Required && !s.Confirmed }

// SetupStatus tính trạng thái xác nhận lệnh setup của tác vụ t theo cấu hình hiện tại.
func (e *Env) SetupStatus(t *task.Task) SetupStatus {
	cmd := strings.TrimSpace(e.Cfg.Workflow.Worktree.SetupCommand)
	st := SetupStatus{Command: cmd}
	if cmd == "" {
		return st
	}
	st.SHA256 = task.CommandSHA256(cmd)
	s := &t.State
	st.Required = s.Isolation() == task.IsolationWorktree && s.Origin == "" && s.Landed == nil && !task.Terminal(s.Status)
	st.Confirmed = s.SetupApproval != nil && s.SetupApproval.SHA256 == st.SHA256
	return st
}

// PerfConfirmed: workflow.perf.command hiện tại đã được người xác nhận (băm trùng PerfApproval) hoặc trùng eval.test_command đã xác nhận.
func (e *Env) PerfConfirmed(t *task.Task) bool {
	cmd := strings.TrimSpace(e.Cfg.Workflow.Perf.Command)
	if cmd == "" {
		return false
	}
	if e.commandConfirmed(cmd) {
		return true
	}
	a := t.State.PerfApproval
	return a != nil && a.SHA256 == task.CommandSHA256(cmd)
}

// commandConfirmed: lệnh trùng eval.test_command đã xác nhận trong cấu hình.
func (e *Env) commandConfirmed(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	tc := e.Cfg.Eval.TestCommand
	return cmd != "" && tc != nil && strings.TrimSpace(*tc) == cmd
}

// VerifyResult là kết quả kiểm chứng.
type VerifyResult struct {
	Verification task.Verification
	Skipped      string // lý do không chạy
}

// Verify chạy lệnh kiểm chứng của phiếu (mục 6.7) trong thư mục gốc repository và
// ghi kết quả. Lệnh chưa được người xác nhận không được chạy khi
// security.require_approval_for_commands (mặc định); nếu tắt, kết quả chỉ là tín
// hiệu trung bình.
func (e *Env) Verify(ctx context.Context, ref string) (*task.Task, VerifyResult, error) {
	return e.VerifyWith(ctx, ref, "")
}

// VerifyWith như Verify, ghi thêm lý do chạy (Verification.Reason, payload task.verified) khi Bint tự kiểm chứng lại.
func (e *Env) VerifyWith(ctx context.Context, ref, reason string) (*task.Task, VerifyResult, error) {
	return e.verify(ctx, ref, reason, false)
}

// VerifyScoped như VerifyWith (giữ tên cho các chỗ gọi cũ): mọi lần kiểm chứng đều chạy phần chọn của bgraph khi verify.command đã được xác
// nhận: lệnh bgraph dựng cho test bị ảnh hưởng, verify.command khi bgraph đòi cả bộ, hoặc không chạy gì khi không test nào bị ảnh hưởng.
func (e *Env) VerifyScoped(ctx context.Context, ref, reason string) (*task.Task, VerifyResult, error) {
	return e.verify(ctx, ref, reason, true)
}

func (e *Env) verify(ctx context.Context, ref, reason string, scoped bool) (*task.Task, VerifyResult, error) {
	var res VerifyResult
	t, err := e.Tasks.Load(ref)
	if err != nil {
		return nil, res, err
	}
	cmd := strings.TrimSpace(t.Ticket.Verify.Command)
	if cmd == "" {
		res.Skipped = "phiếu chưa có verify.command (bint task set --verify-command)"
		return t, res, nil
	}
	root, err := e.RootFor(t)
	if err != nil {
		return t, res, err
	}
	confirmed := e.VerifyConfirmed(t)
	if !confirmed && e.Cfg.Security.RequireApprovalForCommands {
		res.Skipped = "lệnh kiểm chứng chưa được người xác nhận; Bint không chạy lệnh do agent đề xuất (bint task approve " + t.State.ID + ")"
		return t, res, nil
	}
	n := len(t.State.Verifications) + 1
	log := t.LogPath(fmt.Sprintf("verify-%d.log", n))
	timeout := time.Duration(e.Cfg.Workflow.VerifyTimeoutMinutes) * verifyTimeoutUnit
	// Mọi lần kiểm chứng chạy phần chọn của bgraph so với mốc tác vụ. Lệnh của phiếu chỉ chạy khi bgraph nói phải chạy cả bộ (lý do ghi trong
	// Selection.Widening), hoặc khi lệnh chưa được người xác nhận (khi đó Bint không chạy lệnh do bgraph dựng thay cho lệnh người đã duyệt).
	ran, scope := cmd, ""
	var sel *affected.Selection
	run := true
	if confirmed {
		s := e.selectFor(ctx, t, root, "", nil)
		sel = &s
		ran, run = testRun(&s, cmd, root, RunnersOf(e.Cfg))
		scope = string(s.Scope) // testRun nới ra full khi không đọc được cờ go test của lệnh gốc
	}
	var r eval.CmdResult
	if run {
		env := eval.VerifyEnvFrom(verifyEnviron())
		tmp, cleanup := e.verifyTempDir()
		if tmp != "" {
			env = append(env, verifyTempEnv(tmp)...)
		}
		done := e.beginActivity(t.State.ID, task.ActivityVerify, ran, log)
		r = eval.RunShell(ctx, root, ran, timeout, log, env)
		if sel != nil && ran != cmd && r.OK() && ctx.Err() == nil && coverGap(root, sel, cmd, RunnersOf(e.Cfg), log) {
			// Lần thu hẹp không phủ gói có test chỉ build với tag của lệnh gốc: chạy lại đúng lệnh gốc.
			ran, scope = cmd, string(sel.Scope)
			r = eval.RunShell(ctx, root, ran, timeout, log, env)
		}
		done()
		cleanup()
		if r.Err != nil && ctx.Err() != nil {
			return t, res, ctx.Err()
		}
	} else {
		r = eval.CmdResult{} // không test nào bị ảnh hưởng: qua, không chạy lệnh
		log = ""
	}
	v := task.Verification{At: e.at(), Command: cmd, Confirmed: confirmed, ExitCode: r.ExitCode, Passed: !run || r.OK(),
		TimedOut: r.TimedOut, Log: log, Worktree: task.WorktreeFingerprint(ctx, root), By: e.actor(), RunID: e.RunID, Reason: reason,
		Scope: scope, Selection: sel}
	if run && ran != cmd {
		v.Ran = ran
	}
	// Ảnh chụp sau lệnh kiểm chứng: để thông báo done liệt kê tệp đổi ngoài tác vụ. Lỗi thì để rỗng.
	if t.State.TracksTouched() {
		v.Tree, _ = WorktreeSnapshot(ctx, root)
	}
	t, err = e.Tasks.Update(t.State.ID, e.now(), func(t *task.Task) error {
		t.State.Verifications = append(t.State.Verifications, v)
		return nil
	})
	if err != nil {
		return t, res, err
	}
	res.Verification = v
	e.pinGreen(ctx, root, t.State.ID, v)
	payload := map[string]any{"command": cmd, "passed": v.Passed, "confirmed": confirmed,
		"exit_code": v.ExitCode, "timed_out": v.TimedOut, "scope": string(affected.TierFull)}
	if v.Scope != "" {
		payload["scope"] = v.Scope
		if v.Ran != "" {
			payload["ran"] = v.Ran
		}
	}
	if reason != "" {
		payload["reason"] = reason
	}
	e.emit(t, spool.TaskVerified, payload)
	return t, res, nil
}

// verifyEnviron là môi trường nguồn của lệnh kiểm chứng (đổi được trong kiểm thử).
var verifyEnviron = os.Environ

// verifyTempDir tạo thư mục tạm riêng cho một lần chạy lệnh kiểm chứng trong thư mục trạng thái (state.TmpDirFor), không
// dùng TMPDIR chung với sandbox của harness (Codex workspace-write để lại /tmp/.git làm điểm mount, `go` chạy trong thư
// mục tạm dưới /tmp khi đó báo "error obtaining VCS status" và kiểm chứng đỏ giả). Trả "" khi không tạo được: lần kiểm
// chứng vẫn chạy với TMPDIR kế thừa. cleanup luôn gọi được; lỗi dọn bị bỏ qua. Vị trí cha: verifyTempBase (Windows rút ngắn).
func (e *Env) verifyTempDir() (dir string, cleanup func()) {
	cleanup = func() {}
	if e.Tasks.Dir == "" {
		return "", cleanup
	}
	base := verifyTempBase(e.Tasks.Dir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", cleanup
	}
	pattern := "verify-"
	if runtime.GOOS == "windows" {
		pattern = "" // tên chỉ là số: giữ đường dẫn ngắn
	}
	dir, err := os.MkdirTemp(base, pattern)
	if err != nil {
		return "", cleanup
	}
	return dir, func() { removeAllForce(dir) }
}

// verifyTempBase là thư mục cha của các thư mục tạm kiểm chứng. Unix: <state>/tmp (state.TmpDirFor). Windows:
// <os.TempDir()>/bv: đường dẫn dưới thư mục trạng thái (~80 ký tự) cộng tên thư mục test và cây git của test eval vượt
// MAX_PATH 260 ("Filename too long"), còn lý do tách khỏi /tmp (sandbox Codex để /tmp/.git) chỉ có trên Unix.
func verifyTempBase(tasksDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.TempDir(), "bv")
	}
	return state.TmpDirFor(tasksDir)
}

// verifyTempEnv là các biến thư mục tạm trỏ tới dir: TMPDIR (Unix, Git for Windows sh), thêm TMP/TEMP trên Windows
// (os.TempDir của Go và công cụ Windows đọc chúng). Nối vào cuối môi trường: exec dùng giá trị cuối của khoá trùng.
func verifyTempEnv(dir string) []string {
	env := []string{"TMPDIR=" + dir}
	if runtime.GOOS == "windows" {
		env = append(env, "TMP="+dir, "TEMP="+dir)
	}
	return env
}

// removeAllForce xoá dir, kể cả khi test để lại thư mục chỉ đọc (bộ đệm module Go ghi 0555): lần đầu lỗi thì cấp lại
// quyền ghi cho chủ rồi thử lại. Lỗi bị bỏ qua (thư mục tạm còn sót không làm hỏng lần kiểm chứng).
func removeAllForce(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o700)
		}
		return nil
	})
	os.RemoveAll(dir)
}

// CheckCriterion ghi kết quả đối chiếu một tiêu chí (tự đánh giá; tín hiệu trung bình).
func (e *Env) CheckCriterion(ref string, index int, met bool, evidence string) (*task.Task, error) {
	evidence = strings.TrimSpace(evidence)
	if evidence == "" {
		return nil, errors.New("cần --evidence: bằng chứng cụ thể (lệnh + kết quả, tệp:dòng)")
	}
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		if index < 1 || index > len(t.Ticket.Verify.Criteria) {
			return fmt.Errorf("tiêu chí %d không tồn tại (phiếu có %d tiêu chí)", index, len(t.Ticket.Verify.Criteria))
		}
		t.State.Criteria = append(t.State.Criteria, task.CriterionCheck{Index: index, Met: met, Evidence: evidence, By: e.actor(), At: e.at()})
		return nil
	})
	if err != nil {
		return t, err
	}
	e.emit(t, spool.TaskCriteria, map[string]any{"index": index, "met": met, "evidence": truncate(evidence, 300)})
	return t, nil
}

// RecordError ghi một lỗi hoặc lần thử thất bại.
func (e *Env) RecordError(ref, step, msg string) (*task.Task, error) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return nil, errors.New("thiếu nội dung lỗi")
	}
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		t.State.Errors = append(t.State.Errors, task.ErrorRecord{Step: step, Message: truncate(msg, 2000), At: e.at(), By: e.actor(), RunID: e.RunID})
		return nil
	})
	if err != nil {
		return t, err
	}
	e.emit(t, spool.TaskError, map[string]any{"step": step, "message": truncate(msg, 300)})
	return t, nil
}

// RecordQuestion ghi câu hỏi của một bước agent gửi người (`bint task error --question`). Câu hỏi mở làm tác vụ dừng chờ
// người sau bước implement (afterStep); người trả lời bằng `bint run resume <id> --answer`.
func (e *Env) RecordQuestion(ref, step, text string) (*task.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("thiếu nội dung câu hỏi")
	}
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		// Agent quên --step: gán cho bước đang chạy của tác vụ để cổng sau bước và lần trả lời tìm thấy câu hỏi.
		if step == "" {
			step = t.State.FlowStep
		}
		t.State.Questions = append(t.State.Questions, task.StepQuestion{Step: step, RunID: e.RunID, Text: truncate(text, 2000), At: e.at(), By: e.actor()})
		return nil
	})
	if err != nil {
		return t, err
	}
	e.emit(t, spool.TaskError, map[string]any{"step": step, "message": truncate("câu hỏi: "+text, 300)})
	return t, nil
}

// answerQuestions ghi câu trả lời của người cho các câu hỏi mở của bước step (cùng một lời cho mọi câu đang mở); không có
// câu hỏi mở thì ghi thành mục "người nói rõ thêm" để b-feat chạy lại vẫn nhận được lời đó. Trả tác vụ đã cập nhật.
func (e *Env) answerQuestions(ref, step, answer string) (*task.Task, error) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return nil, errors.New("--answer rỗng")
	}
	return e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		hit := false
		for i := range t.State.Questions {
			q := &t.State.Questions[i]
			if q.Open() && (q.Step == step || q.Step == "") {
				q.Answer, q.AnsweredAt, q.AnsweredBy = truncate(answer, 4000), e.at(), e.actor()
				hit = true
			}
		}
		if !hit {
			t.State.Questions = append(t.State.Questions, task.StepQuestion{Step: step, Text: "(người nói rõ thêm, không có câu hỏi nào đang mở)",
				At: e.at(), By: e.actor(), Answer: truncate(answer, 4000), AnsweredAt: e.at(), AnsweredBy: e.actor()})
		}
		return nil
	})
}

// SubmitReview ghi một vòng review.
func (e *Env) SubmitReview(ref string, data []byte) (*task.Task, task.ReviewRound, error) {
	sub, errs := task.ParseSubmission(data, e.Root)
	if len(errs) > 0 {
		return nil, task.ReviewRound{}, errors.New("dữ liệu review không hợp lệ:\n  - " + strings.Join(errs, "\n  - "))
	}
	var round task.ReviewRound
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		// Kết luận đã sửa/chưa sửa cho phát hiện vòng trước (checks): bắt buộc ở vòng xác nhận sau vòng sửa duy nhất của đường nhanh/B′
		// (recheckRequired); phát hiện chưa sửa được mang sang vòng này.
		req := recheckRequired(t)
		if len(sub.Checks) > 0 || len(req) > 0 {
			rev, err := t.LoadReview()
			if err != nil {
				return err
			}
			if errs := rev.ResolveChecks(&sub, req); len(errs) > 0 {
				return errors.New("dữ liệu review không hợp lệ:\n  - " + strings.Join(errs, "\n  - "))
			}
		}
		sub.Recheck = len(req) > 0
		r, err := t.AddRound(sub, e.actor(), e.RunID, e.at())
		round = r
		return err
	})
	if err != nil {
		return t, round, err
	}
	e.emit(t, spool.ReviewCompleted, map[string]any{"round": round.Round, "findings": len(round.Findings),
		"blocking": len(round.Blocking()), "path": t.Dir + string(os.PathSeparator) + task.ReviewFile})
	return t, round, nil
}

// Approval là những gì người vừa duyệt.
type Approval struct {
	VerifyCommand string
	SetupCommand  string
	// PerfCommand: workflow.perf.command vừa được xác nhận (cổng hiệu năng chạy lệnh này ngoài sandbox).
	PerfCommand string
	Paths       []string
	// SetupWaiting: lệnh setup còn chờ xác nhận vì người chưa đưa băm của lệnh đã xem (ApproveInput.SetupSHA rỗng);
	// SetupWaitingSHA là băm đầy đủ của lệnh đó để in lệnh xác nhận.
	SetupWaiting    string
	SetupWaitingSHA string
}

// ApproveInput là điều người duyệt. SetupSHA là băm sha256 (hoặc tiền tố từ MinSetupSHAPrefix ký tự hex) của lệnh setup
// mà người đã XEM; Approve chỉ ghi SetupApproval khi băm của lệnh trong cấu hình lúc ghi trùng nó, để agent đổi
// .bint/config.yml giữa lúc người xem và lúc ghi không làm lệnh mới được duyệt (review .1 của tác vụ 01M785XQ…).
type ApproveInput struct {
	Paths    []string
	SetupSHA string
}

// MinSetupSHAPrefix là độ dài tối thiểu của tiền tố băm lệnh setup khi xác nhận.
const MinSetupSHAPrefix = 12

// ErrSetupChanged: băm người đưa không khớp lệnh setup hiện tại trong cấu hình.
var ErrSetupChanged = errors.New("lệnh setup worktree đã đổi so với lệnh bạn đã xem")

// setupSHAMatches: seen là tiền tố (≥ MinSetupSHAPrefix ký tự, không phân biệt hoa thường) của băm cur.
func setupSHAMatches(seen, cur string) bool {
	seen = strings.ToLower(strings.TrimSpace(seen))
	return len(seen) >= MinSetupSHAPrefix && cur != "" && strings.HasPrefix(cur, seen)
}

// Approve duyệt mà không kèm băm lệnh setup đã xem: lệnh setup đang chờ KHÔNG được xác nhận (báo ở Approval.SetupWaiting).
func (e *Env) Approve(ref string, requestedPaths ...string) (*task.Task, Approval, error) {
	return e.ApproveWith(ref, ApproveInput{Paths: requestedPaths})
}

// ApproveWith: người xác nhận lệnh kiểm chứng hiện tại, lệnh setup worktree (workflow.worktree.setup_command, chỉ khi
// in.SetupSHA khớp lệnh hiện tại) và duyệt các thay đổi đang chờ (đường dẫn bảo vệ/deny). Không đổi trạng thái;
// `bint run resume` tiếp tục.
func (e *Env) ApproveWith(ref string, in ApproveInput) (*task.Task, Approval, error) {
	var a Approval
	requestedPaths := in.Paths
	if !e.Human {
		return nil, a, fmt.Errorf("%w: bint task approve", ErrAgent)
	}
	var explicit []string
	for _, p := range requestedPaths {
		p = path.Clean(strings.ReplaceAll(p, `\`, "/"))
		if err := knowledge.ValidRelPath(p); err != nil {
			return nil, a, err
		}
		if p == "." || strings.ContainsAny(p, "*?[]\x00\r\n") {
			return nil, a, fmt.Errorf("--path cần tên tệp cụ thể trong repository, không phải glob: %q", p)
		}
		explicit = appendUnique(explicit, p)
	}
	t, err := e.Tasks.Update(ref, e.now(), func(t *task.Task) error {
		if len(explicit) > 0 && task.Terminal(t.State.Status) {
			return fmt.Errorf("không duyệt trước đường dẫn cho tác vụ đã %s", t.State.Status)
		}
		if cmd := strings.TrimSpace(t.Ticket.Verify.Command); cmd != "" && !e.VerifyConfirmed(t) {
			t.State.VerifyApproval = &task.Approval{Command: cmd, By: e.actor(), At: e.at()}
			a.VerifyCommand = cmd
		}
		if pc := strings.TrimSpace(e.Cfg.Workflow.Perf.Command); pc != "" && !e.PerfConfirmed(t) {
			t.State.PerfApproval = &task.Approval{Command: pc, SHA256: task.CommandSHA256(pc), By: e.actor(), At: e.at()}
			a.PerfCommand = pc
		}
		if ss := e.SetupStatus(t); ss.Pending() {
			switch {
			case strings.TrimSpace(in.SetupSHA) == "":
				a.SetupWaiting, a.SetupWaitingSHA = ss.Command, ss.SHA256
			case !setupSHAMatches(in.SetupSHA, ss.SHA256):
				return fmt.Errorf("%w: lệnh hiện tại là %q (sha256 %s…); xem lại rồi xác nhận: bint task approve %s --setup-sha %s",
					ErrSetupChanged, ss.Command, ss.SHA256[:MinSetupSHAPrefix], t.State.ID, ss.SHA256[:MinSetupSHAPrefix])
			default:
				t.State.SetupApproval = &task.Approval{Command: ss.Command, SHA256: ss.SHA256, By: e.actor(), At: e.at()}
				a.SetupCommand = ss.Command
			}
		}
		// Tính lại từ diff hiện tại (task chưa qua Runner/checkScope thì PendingPaths rỗng).
		pending := append([]string{}, t.State.PendingPaths...)
		pending = appendUnique(pending, t.State.BlockedPaths...) // danh sách lần land/done bị chặn gần nhất đã nêu (recordPending)
		pending = appendUnique(pending, explicit...)
		cur, derr := e.UnapprovedChanges(context.Background(), t)
		if derr == nil {
			pending = appendUnique(pending, cur...)
		} else if len(pending) == 0 && a.VerifyCommand == "" && a.PerfCommand == "" && a.SetupCommand == "" && !task.Terminal(t.State.Status) {
			// Không tính được tệp chờ duyệt và không có gì khác để duyệt: báo lỗi thay vì "không có gì chờ duyệt" (người tưởng đã
			// duyệt xong rồi bị chặn lại y hệt). Có tệp cụ thể thì duyệt bằng --path.
			return fmt.Errorf("không xác định được thay đổi chờ duyệt của tác vụ %s: %w; duyệt từng tệp bằng `bint task approve %s --path <tệp>`",
				t.State.ID, derr, t.State.ID)
		}
		if len(pending) > 0 {
			prev := []string{}
			if t.State.ProtectedApproval != nil {
				prev = t.State.ProtectedApproval.Paths
			}
			t.State.ProtectedApproval = &task.Approval{Paths: appendUnique(prev, pending...), By: e.actor(), At: e.at()}
			a.Paths = pending
			t.State.PendingPaths, t.State.BlockedPaths = nil, nil
		}
		if len(explicit) > 0 && task.Paused(t.State.Status) && t.State.ResumeFrom != task.StatusPlanned {
			// Hook deny trước khi sửa nên không có diff và b-feat chưa thực hiện
			// phần việc này. Chỉ lựa chọn --path mới yêu cầu chạy lại b-feat.
			// Tác vụ dừng ở `planned` thì b-feat chưa bắt đầu (b-feat chuyển in_progress ngay khi chạy): lần dừng là của b-goal
			// (hook deny tệp test, hoặc chờ duyệt phạm vi) hay cổng cỡ kế hoạch; giữ `planned` để resume chạy lại b-goal (hoặc
			// phần sau kiểm phạm vi của nó) thay vì nhảy thẳng sang b-feat và bỏ kiểm tra mục tiêu độc lập.
			t.State.ResumeFrom = task.StatusInProgress
			t.State.AwaitingCheck = false
		}
		return nil
	})
	return t, a, err
}

// ApprovedPaths trả về các tệp được bảo vệ mà người đã duyệt cho tác vụ.
func ApprovedPaths(t *task.Task) []string {
	if t.State.ProtectedApproval == nil {
		return nil
	}
	return t.State.ProtectedApproval.Paths
}

// Reconcile phát hiện tiến trình điều phối đã chết (mục 9.4): tác vụ → interrupted
// và lượt chạy của tiến trình đó được đóng ở trạng thái interrupted.
func (e *Env) Reconcile(t *task.Task) *task.Task {
	if t.State.Runner == nil || task.RunnerAlive(t.State.Runner) {
		return t
	}
	var runID string
	nt, err := e.Tasks.Update(t.State.ID, e.now(), func(t *task.Task) error {
		id, changed := t.Reconcile(e.now())
		if !changed {
			return errNoChange
		}
		runID = id
		return nil
	})
	if err != nil {
		return t
	}
	if runID != "" && e.Spool != "" {
		spool.Write(e.Spool, spool.Event{SchemaVersion: spool.SchemaVersion, EventID: "ev_wf_reconcile_" + runID,
			Type: spool.WorkflowFinished, Source: "bint-run", Timestamp: e.now().UTC(), RunID: runID, Worktree: e.Root,
			Payload: map[string]any{"status": "interrupted", "end_reason": "tiến trình điều phối kết thúc bất thường", "task_id": nt.State.ID}})
	}
	return nt
}

var errNoChange = errors.New("không đổi")

// ContextEventFor dựng sự kiện truy xuất ngữ cảnh gắn với lượt chạy.
func ContextEventFor(runID, worktree, channel string, p ctxengine.Pack, now time.Time) spool.Event {
	ev := ctxengine.ContextEvent("", runID, worktree, channel, runID, p, now)
	ev.SessionID = ""
	ev.RunID = runID
	return ev
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// verifyTimeoutUnit là đơn vị của workflow.verify_timeout_minutes (biến để test rút ngắn).
var verifyTimeoutUnit = time.Minute

// beginWaiting ghi State.Waiting của tác vụ id (tiến trình này bắt đầu chờ khoá worktree) để `bint run status` / `bint task list` hiện "chờ
// khoá" thay vì chỉ created. Trả hàm ghi lại chủ khoá (gọi mỗi lần OnWait) và hàm xoá bản ghi (gọi khi hết chờ, kể cả khi lỗi); lỗi ghi chỉ
// làm mất phần hiển thị, không làm hỏng việc.
func (e *Env) beginWaiting(id, step string, mode LockMode) (set func(holders string), done func()) {
	w := &task.Waiting{Lock: leaseModeName(mode), Step: step, Since: e.at(), PID: os.Getpid()}
	wrote := false
	write := func(holders string) {
		wrote = true
		cp := *w
		cp.Holder = truncate(holders, 160)
		_, _ = e.Tasks.Update(id, e.now(), func(t *task.Task) error {
			t.State.Waiting = &cp
			return nil
		})
	}
	// done idempotent (gọi được cả ngay sau khi lấy khoá lẫn qua defer). Chỉ xoá bản ghi của chính lượt chờ này: so cả bước, để hai bước chạy
	// song song (b-goal của B′) không xoá bản ghi của nhau. Lỗi ghi thì thử lại một lần.
	return write, func() {
		if !wrote {
			return
		}
		wrote = false
		clear := func(t *task.Task) error {
			if cur := t.State.Waiting; cur != nil && cur.Since == w.Since && cur.PID == w.PID && cur.Step == w.Step {
				t.State.Waiting = nil
			}
			return nil
		}
		if _, err := e.Tasks.Update(id, e.now(), clear); err != nil {
			_, _ = e.Tasks.Update(id, e.now(), clear)
		}
	}
}

// beginActivity ghi State.Activity của tác vụ id (việc dài vừa bắt đầu) để TUI hiện ngay lệnh đang chạy; lỗi ghi chỉ làm mất phần
// hiển thị, không làm hỏng việc. Trả hàm xoá Activity (gọi khi xong, kể cả khi lỗi).
func (e *Env) beginActivity(id, kind, cmd, log string) func() {
	act := &task.Activity{Kind: kind, Command: cmd, Log: log, Started: e.at(), PID: os.Getpid()}
	if _, err := e.Tasks.Update(id, e.now(), func(t *task.Task) error {
		t.State.Activity = act
		return nil
	}); err != nil {
		return func() {}
	}
	return func() {
		_, _ = e.Tasks.Update(id, e.now(), func(t *task.Task) error {
			if t.State.Activity != nil && t.State.Activity.Started == act.Started && t.State.Activity.Kind == act.Kind {
				t.State.Activity = nil
			}
			return nil
		})
	}
}

// errOwnedByOther là lỗi chuyển trạng thái khi tác vụ đang được một lượt `bint run` khác điều phối.
func errOwnedByOther(t *task.Task) error {
	return fmt.Errorf("tác vụ đang được `bint run` điều phối (lượt %s): trạng thái do Bint Core chuyển", t.State.Runner.RunID)
}
