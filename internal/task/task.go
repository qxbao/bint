// Package task quản lý tác vụ của các workflow gốc (mục 6): phiếu tác vụ (mục
// 6.7), trạng thái và bảng chuyển trạng thái, tài liệu đầu ra (requirement, plan,
// tasks), kết quả kiểm chứng, đối chiếu tiêu chí và phát hiện review.
//
// Mỗi tác vụ là một thư mục trong thư mục trạng thái cục bộ (ngoài repository):
//
//	<state>/runtime/tasks/<task-id>/
//	├── task.yml        phiếu tác vụ (người hoặc agent sửa được)
//	├── state.json      trạng thái do Bint quản lý (không sửa tay)
//	├── requirement.md  plan.md  tasks.md
//	├── review.json     review.md
//	└── logs/
//
// Ghi state.json luôn đi qua khoá thư mục để tiến trình điều phối (`bint run`) và
// lệnh `bint task` do agent gọi không ghi đè lẫn nhau.
package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bint/internal/affected"
	"bint/internal/fsafe"
	"bint/internal/fslock"
	"bint/internal/ulid"
)

// Tên tệp trong thư mục tác vụ.
const (
	TicketFile = "task.yml"
	StateFile  = "state.json"
	ReviewFile = "review.json"
	ReviewMD   = "review.md"
	LogsDir    = "logs"
)

// SchemaVersion của state.json.
const SchemaVersion = 1

// Artifacts là các tài liệu đầu ra của b-req và tên tệp tương ứng.
var Artifacts = map[string]string{"requirement": "requirement.md", "plan": "plan.md", "tasks": "tasks.md"}

// ArtifactNames trả về tên tài liệu theo thứ tự cố định.
func ArtifactNames() []string { return []string{"requirement", "plan", "tasks"} }

// Mức tự chủ (mục 6.7).
const (
	AutonomyAskAlways      = "ask_always"
	AutonomyAskOnProtected = "ask_on_protected"
	AutonomyAuto           = "auto"
)

// Autonomies là các giá trị hợp lệ của autonomy.
var Autonomies = []string{AutonomyAskAlways, AutonomyAskOnProtected, AutonomyAuto}

// Ticket là phiếu tác vụ (task.yml).
type Ticket struct {
	ID string `yaml:"id"`
	// Goal là mục tiêu một dòng.
	Goal string `yaml:"goal"`
	// Request là mô tả tự do gốc của người dùng.
	Request string `yaml:"request,omitempty"`
	Verify  Verify `yaml:"verify"`
	Scope   Scope  `yaml:"scope"`
	// References là tài liệu đầu vào (kế hoạch, đặc tả) mà mô tả trỏ tới: agent đọc để làm theo,
	// không phải nơi được sửa nên không nằm trong scope.allow.
	References  []string `yaml:"references,omitempty"`
	Constraints []string `yaml:"constraints"`
	Autonomy    string   `yaml:"autonomy"`
}

// Verify là cách kiểm chứng tác vụ.
type Verify struct {
	Command  string   `yaml:"command"`
	Criteria []string `yaml:"criteria"`
}

// Scope là phạm vi được sửa.
type Scope struct {
	Allow []string `yaml:"allow"`
	Deny  []string `yaml:"deny"`
}

// Validate kiểm tra phiếu.
func (t Ticket) Validate() error {
	var errs []string
	if strings.TrimSpace(t.Goal) == "" {
		errs = append(errs, "goal: không được rỗng")
	}
	if !slices.Contains(Autonomies, t.Autonomy) {
		errs = append(errs, fmt.Sprintf("autonomy: phải là %s", strings.Join(Autonomies, " | ")))
	}
	for _, p := range append(append([]string{}, t.Scope.Allow...), t.Scope.Deny...) {
		if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "../") || p == ".." {
			errs = append(errs, fmt.Sprintf("scope: mẫu %q phải là đường dẫn tương đối trong repository", p))
		}
	}
	for i, c := range t.Verify.Criteria {
		if strings.TrimSpace(c) == "" {
			errs = append(errs, fmt.Sprintf("verify.criteria[%d]: rỗng", i+1))
		}
	}
	if len(errs) > 0 {
		return errors.New("phiếu tác vụ không hợp lệ: " + strings.Join(errs, "; "))
	}
	return nil
}

func encodeTicket(t Ticket) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# Phiếu tác vụ Bint (mục 6.7). Sửa được bằng tay hoặc `bint task set`.\n")
	buf.WriteString("# verify.command chỉ được Bint chạy sau khi người xác nhận (`bint task approve`),\n")
	buf.WriteString("# trừ khi trùng eval.test_command đã xác nhận trong cấu hình.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if t.Constraints == nil {
		t.Constraints = []string{}
	}
	if t.Verify.Criteria == nil {
		t.Verify.Criteria = []string{}
	}
	if t.Scope.Allow == nil {
		t.Scope.Allow = []string{}
	}
	if t.Scope.Deny == nil {
		t.Scope.Deny = []string{}
	}
	if err := enc.Encode(t); err != nil {
		return nil, err
	}
	enc.Close()
	return buf.Bytes(), nil
}

func decodeTicket(data []byte) (Ticket, error) {
	var t Ticket
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return t, err
	}
	return t, nil
}

// Transition là một lần chuyển trạng thái.
type Transition struct {
	From   string `json:"from"`
	To     string `json:"to"`
	At     string `json:"at"`
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"`
}

// Classification là quyết định của bước Classify.
type Classification struct {
	Plan   bool   `json:"plan"`
	Reason string `json:"reason"`
	// Depth là độ sâu phân tích của b-req (DepthStandard | DepthDeep); chỉ có nghĩa khi Plan=true và
	// được chọn một lần lúc tạo tác vụ. Rỗng (state cũ, hoặc Plan=false) được hiểu là standard.
	Depth string `json:"depth,omitempty"`
	// DepthReason: protected_paths | complex_request | default | user_override.
	DepthReason string `json:"depth_reason,omitempty"`
	// Isolation (IsolationShared | IsolationWorktree) được chọn một lần lúc lập phiếu; rỗng (phiếu cũ) = shared.
	Isolation string `json:"isolation,omitempty"`
	// IsolationReason: concurrent_task | user | config | default.
	IsolationReason string `json:"isolation_reason,omitempty"`
	// IsolationTasks là ID các tác vụ khiến chế độ auto chọn worktree (IsolationReason = concurrent_task).
	IsolationTasks []string `json:"isolation_tasks,omitempty"`
	// Driver (DriverProcess | DriverSession) được chọn một lần lúc lập phiếu; rỗng (phiếu cũ) = process.
	Driver string `json:"driver,omitempty"`
	// DriverReason: user | config | default (cùng nghĩa với IsolationReason).
	DriverReason string `json:"driver_reason,omitempty"`
	// Commit (CommitAuto | CommitOff) được chọn một lần lúc lập phiếu: auto = Bint tự commit các tệp của tác vụ khi tác vụ done.
	// Rỗng (phiếu lập trước khi có khoá này) = không commit, giữ hành vi cũ.
	Commit string `json:"commit,omitempty"`
	// CommitReason: user | config | default (cùng nghĩa với IsolationReason).
	CommitReason string `json:"commit_reason,omitempty"`
	// Fast: đường nhanh của b-do cho yêu cầu mơ hồ đơn giản (ReasonVagueShort, rủi ro low, workflow.fast_path bật): bỏ b-req,
	// b-feat một phiên, cổng kiểm chứng, đúng một vòng b-review rồi (nếu còn phát hiện nghiêm trọng) một vòng sửa nối tiếp
	// phiên b-feat và finalize không review lại. Rỗng (phiếu cũ) = false = đường đầy đủ.
	Fast bool `json:"fast,omitempty"`
	// Variant là luồng b-do được chốt một lần lúc lập phiếu từ workflow.variant: chỉ ghi VariantBPrime (luồng B′); rỗng = luồng hiện tại.
	Variant string `json:"variant,omitempty"`
}

// VariantBPrime là giá trị Classification.Variant của luồng B′ (trùng config.VariantBPrime).
const VariantBPrime = "bprime"

// IsBPrime cho biết tác vụ chạy luồng B′ (b-req gọn, lint và cổng cỡ kế hoạch không đòi mục mở rộng).
func IsBPrime(t *Task) bool {
	return t != nil && t.State.Classification != nil && t.State.Classification.Variant == VariantBPrime
}

// Driver của tác vụ (docs/isolation-subagent-plan.md mục 6): ai chạy các bước agent.
const (
	DriverProcess = "process" // `bint run` gọi harness cho từng bước
	DriverSession = "session" // phiên orchestrator chạy bước bằng subagent (bint run next/complete)
)

// Lý do chọn driver (Classification.DriverReason).
const (
	DriverReasonUser    = "user"    // cờ --driver
	DriverReasonConfig  = "config"  // workflow.driver: session
	DriverReasonDefault = "default" // mặc định process
)

// EffectiveDriver trả về driver đang có hiệu lực (process khi chưa lưu: phiếu cũ).
func (c Classification) EffectiveDriver() string {
	if c.Driver == DriverSession {
		return DriverSession
	}
	return DriverProcess
}

// Chế độ commit của tác vụ (Classification.Commit; trùng config.CommitAuto/CommitOff).
const (
	CommitAuto = "auto" // Bint commit các tệp của tác vụ khi tác vụ done
	CommitOff  = "off"  // không commit: thay đổi để chưa commit trên cây
)

// Lý do chọn chế độ commit (Classification.CommitReason).
const (
	CommitReasonUser    = "user"    // cờ --no-commit
	CommitReasonConfig  = "config"  // workflow.commit: off
	CommitReasonDefault = "default" // mặc định auto
)

// AutoCommit cho biết Bint phải commit các tệp của tác vụ khi nó done (false khi phiếu cũ chưa ghi chế độ).
func (c Classification) AutoCommit() bool { return c.Commit == CommitAuto }

// Chế độ cô lập của tác vụ (docs/isolation-subagent-plan.md mục 5.1).
const (
	IsolationShared   = "shared"   // sửa thẳng trên cây đã lập phiếu
	IsolationWorktree = "worktree" // chạy trong worktree riêng, đưa về cây gốc bằng `bint task land`
)

// Lý do chọn chế độ cô lập (Classification.IsolationReason).
const (
	IsolationReasonConcurrent = "concurrent_task" // auto: cây đang có tác vụ khác chưa kết thúc
	IsolationReasonUser       = "user"            // cờ --worktree / --shared
	IsolationReasonAgent      = "agent"           // `bint task set --worktree/--shared` do agent gõ (không phải lựa chọn có chủ đích của người)
	IsolationReasonConfig     = "config"          // workflow.isolation: shared | worktree
	IsolationReasonDefault    = "default"         // auto, không có tác vụ nào khác
)

// EffectiveIsolation trả về chế độ cô lập đang có hiệu lực (shared khi chưa lưu: phiếu cũ).
func (c Classification) EffectiveIsolation() string {
	if c.Isolation == IsolationWorktree {
		return IsolationWorktree
	}
	return IsolationShared
}

// EffectiveDepth trả về độ sâu đang có hiệu lực (standard khi chưa lưu).
func (c Classification) EffectiveDepth() string {
	if c.Depth == DepthDeep {
		return DepthDeep
	}
	return DepthStandard
}

// CriterionCheck là kết quả đối chiếu một tiêu chí chấp nhận (agent tự đánh giá).
type CriterionCheck struct {
	Index    int    `json:"index"` // từ 1
	Met      bool   `json:"met"`
	Evidence string `json:"evidence"`
	By       string `json:"by"`
	At       string `json:"at"`
}

// Verification là một lần chạy lệnh kiểm chứng.
type Verification struct {
	At        string `json:"at"`
	Command   string `json:"command"`
	Confirmed bool   `json:"confirmed"`
	ExitCode  int    `json:"exit_code"`
	Passed    bool   `json:"passed"`
	TimedOut  bool   `json:"timed_out,omitempty"`
	// Voided: lần đo đỏ thuộc cây của lát đã bị bỏ (--slice discard); redVerification bỏ qua nó (cây đã quay về điểm xanh).
	Voided bool `json:"voided,omitempty"`
	// RedClass phân loại lần kiểm chứng đỏ sau khi Bint chạy lại riêng các test đỏ (workflow: triageRed): "code" (đỏ do mã, mở vòng sửa),
	// "flaky" (chạy lại xanh), "timeout" (chỉ hết giờ, chạy lại với trần gấp đôi xanh), "preexisting" (cũng đỏ ở mốc tác vụ), "unstable" (đỏ cả ở mốc lúc
	// chạy lại nhưng cây mốc từng có lần kiểm chứng xanh phủ các gói đó: nhạy tải, không phải đỏ sẵn), "infra" (cổng mục tiêu đỏ với dấu hiệu lỗi
	// hạ tầng trong log: Docker/testcontainers, kéo image; workflow: goalGate). Rỗng = chưa phân loại.
	RedClass string `json:"red_class,omitempty"`
	// RedTests là các test đỏ (gói + tên) mà phân loại dựa vào.
	RedTests []string `json:"red_tests,omitempty"`
	// AcceptedPreexisting: lần đỏ "preexisting" được chấp nhận ở cổng done theo workflow.preexisting_red: accept (tác vụ không đổi gói
	// của các test đỏ); cổng done không coi nó là kiểm chứng không qua.
	AcceptedPreexisting bool `json:"accepted_preexisting,omitempty"`
	// Partial: kết quả tạm của lần kiểm nền còn đang chạy (gói đầu tiên đã đỏ); lần chạy xong ghi một mục đầy đủ sau nó. Không phải bằng chứng done.
	Partial bool   `json:"partial,omitempty"`
	Log     string `json:"log,omitempty"`
	// Worktree là fingerprint trạng thái mã lúc kiểm chứng (HEAD + thay đổi chưa commit).
	Worktree string `json:"worktree,omitempty"`
	// Tree là mã cây ảnh chụp cây làm việc sau lệnh kiểm chứng ("" nếu không chụp được); dùng để
	// biết tệp nào đổi kể từ lần kiểm chứng.
	Tree  string `json:"tree,omitempty"`
	By    string `json:"by"`
	RunID string `json:"run_id,omitempty"`
	// Reason là lý do chạy khi Bint tự kiểm chứng lại (ví dụ "mã khác đổi sau lần kiểm chứng: a.go"); rỗng
	// khi người/agent gọi bint task verify hoặc Runner chạy sau bước implement. state.json cũ không có trường này.
	Reason string `json:"reason,omitempty"`
	// Scope là phạm vi lần kiểm chứng: "" hoặc "full" (chạy verify.command đầy đủ), hoặc none | graph | package
	// (chỉ test bị ảnh hưởng, Ran là lệnh thực chạy). state.json cũ không có trường này = full.
	Scope string `json:"scope,omitempty"`
	// Ran là lệnh thực chạy khi khác Command (scope affected); rỗng khi không chạy gì (none) hay chạy Command.
	Ran string `json:"ran,omitempty"`
	// Skipped là lý do lần kiểm hẹp được gọi mà không chạy test nào (chỉ ở Checks); Passed=false nhưng không phải kết quả đỏ.
	Skipped string `json:"skipped,omitempty"`
	// Seconds và BaselineSeconds là số đo của cổng hiệu năng (nhỏ nhất của 3 lần, giây) và mốc trước b-feat đầu; chỉ có ở PerfChecks.
	Seconds         float64 `json:"seconds,omitempty"`
	BaselineSeconds float64 `json:"baseline_seconds,omitempty"`
	// Selection là bằng chứng chọn phạm vi (base, head, tệp đổi, lý do nới) của lần kiểm chứng affected.
	Selection *affected.Selection `json:"selection,omitempty"`
}

// GoalFile là một tệp đóng băng của kiểm tra mục tiêu: đường dẫn tương đối (dấu /) và sha256 nội dung lúc b-goal xong.
type GoalFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// GoalTest là tập tệp b-goal tạo/sửa, được Bint đóng băng.
type GoalTest struct {
	Files []GoalFile `json:"files"`
	RunID string     `json:"run_id,omitempty"`
	At    string     `json:"at,omitempty"`
}

// Paths trả đường dẫn các tệp đóng băng.
func (g *GoalTest) Paths() []string {
	if g == nil {
		return nil
	}
	out := make([]string, len(g.Files))
	for i, f := range g.Files {
		out[i] = f.Path
	}
	return out
}

// Trạng thái của một lát mỏng (State.Slices).
const (
	SlicePending   = "pending"   // chưa tới lượt
	SliceActive    = "active"    // đang là lát được chạy (đúng một lát tại một thời điểm)
	SliceAccepted  = "accepted"  // đã chốt: ô đỏ của kiểm tra mục tiêu giảm, test cũ vẫn xanh, điểm xanh đã tiến
	SliceDiscarded = "discarded" // đã bỏ: cây quay về điểm xanh, Backup giữ nội dung lát
	SliceUnsliced  = "unsliced"  // thôi chia lát giữa chừng (slicing off / slice_timeout_minutes 0): phần còn lại chạy một b-feat thường
)

// Slice là một lát mỏng của b-do chạy kế hoạch lớn: một nhóm `## Bề mặt bị ảnh hưởng` của plan.md, chạy bằng một lượt b-feat riêng.
type Slice struct {
	N int `json:"n"`
	// Text là nguyên văn dòng nhóm trong plan.md (không dấu gạch đầu dòng); ACs là các AC-N nhóm nêu.
	Text   string `json:"text"`
	ACs    []int  `json:"acs,omitempty"`
	Status string `json:"status"`
	// Reason: lý do bỏ (có số đo) hoặc ghi chú chốt.
	Reason string `json:"reason,omitempty"`
	// Red là tập ô đỏ của cổng mục tiêu sau lát (chỉ khi đo được: lát đã chốt, hoặc bị bỏ vì không đạt điều kiện chốt).
	Red []string `json:"red,omitempty"`
	// Tree là ảnh chụp cây lúc chốt; Backup là ref giữ nội dung lát bị bỏ (git restore --source=<ref> -- <tệp>).
	Tree   string `json:"tree,omitempty"`
	Backup string `json:"backup,omitempty"`
	RunID  string `json:"run_id,omitempty"`
	// Held: lát đang active nhưng dừng chờ người (quá trần, không đạt số đo, vượt ngân sách, agent lỗi): cây của lát được GIỮ nguyên (Backup là ref
	// ghim nó); người chọn `bint run resume --slice keep|discard|more`.
	Held bool `json:"held,omitempty"`
}

// OpenSlices trả các lát chưa chốt (pending hoặc active, kể cả lát đang giữ chờ người).
func (s *State) OpenSlices() []Slice {
	var out []Slice
	for _, sl := range s.Slices {
		if sl.Status == SlicePending || sl.Status == SliceActive {
			out = append(out, sl)
		}
	}
	return out
}

// HeldSlice trả lát đang giữ chờ người chọn (nil khi không có).
func (s *State) HeldSlice() *Slice {
	if a := s.ActiveSlice(); a != nil && a.Held {
		return a
	}
	return nil
}

// SliceGreen là điểm xanh của lát: ảnh chụp cây gần nhất mà số đo của cổng mục tiêu được chốt một chiều (chỉ tiến, không lùi).
type SliceGreen struct {
	Tree string `json:"tree"`
	At   string `json:"at,omitempty"`
	// Measured: cổng mục tiêu ở điểm này đo được tập ô đỏ (Red); false là chưa đo được (vd. biên dịch hỏng): lát chỉ cần làm cho đo được.
	Measured bool     `json:"measured"`
	Red      []string `json:"red,omitempty"`
	// OldRed là test cũ (ngoài kiểm tra mục tiêu) đang đỏ mà người đã chấp nhận khi giữ lát (--slice keep): lát sau không bị giữ lại vì đúng các
	// test này (chỉ test cũ MỚI đỏ mới giữ), và đề bài của lát sau nêu chúng để sửa nếu do tác vụ gây ra.
	OldRed []string `json:"old_red,omitempty"`
}

// SliceMark ghi số lần kiểm chứng và số lần chạy cổng mục tiêu lúc lát hiện tại bắt đầu: kết quả của lát là các lần sau mốc này.
type SliceMark struct {
	VerifyN int `json:"verify_n"`
	GoalN   int `json:"goal_n"`
}

// ActiveSlice trả lát đang chạy (nil khi không có).
func (s *State) ActiveSlice() *Slice {
	for i := range s.Slices {
		if s.Slices[i].Status == SliceActive {
			return &s.Slices[i]
		}
	}
	return nil
}

// LastPerfCheck là lần đo hiệu năng gần nhất (nil khi chưa có).
func (s *State) LastPerfCheck() *Verification {
	if len(s.PerfChecks) == 0 {
		return nil
	}
	return &s.PerfChecks[len(s.PerfChecks)-1]
}

// LastUICheck là lần chụp giao diện gần nhất (nil khi chưa có).
func (s *State) LastUICheck() *Verification {
	if len(s.UIChecks) == 0 {
		return nil
	}
	return &s.UIChecks[len(s.UIChecks)-1]
}

// LastBudgetCheck là lần đo ngân sách diff gần nhất (nil khi chưa có).
func (s *State) LastBudgetCheck() *Verification {
	if len(s.BudgetChecks) == 0 {
		return nil
	}
	return &s.BudgetChecks[len(s.BudgetChecks)-1]
}

// LastGoalCheck là lần chạy cổng mục tiêu gần nhất (nil khi chưa có).
func (s *State) LastGoalCheck() *Verification {
	if len(s.GoalChecks) == 0 {
		return nil
	}
	return &s.GoalChecks[len(s.GoalChecks)-1]
}

// Complete cho biết lần kiểm chứng phủ trọn thay đổi của tác vụ so với mốc: phần chọn của bgraph (đi ngược đồ thị phụ thuộc từ mọi tệp đổi, nới
// khi không chắc), hoặc lệnh của phiếu (bản ghi cũ, hay khi bgraph đòi chạy cả bộ). Bản ghi cũ chọn bằng bộ chọn riêng cho Go của Bint (Source
// khác "bgraph") chưa phủ trọn: finalize kiểm chứng lại một lần.
func (v *Verification) Complete() bool {
	return v.Scope == "" || v.Scope == string(affected.TierFull) || v.Selection != nil && v.Selection.Source == "bgraph"
}

// Approval là một lần người duyệt.
type Approval struct {
	Command string `json:"command,omitempty"`
	// SHA256 là băm (hex) của Command đã trim: lệnh setup worktree so theo băm để lệnh đổi phải xác nhận lại.
	SHA256 string   `json:"sha256,omitempty"`
	Paths  []string `json:"paths,omitempty"`
	By     string   `json:"by"`
	At     string   `json:"at"`
}

// CommandSHA256 là băm sha256 (hex) của lệnh đã trim khoảng trắng đầu/cuối.
func CommandSHA256(cmd string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(cmd)))
	return hex.EncodeToString(sum[:])
}

// ErrorRecord là một lỗi hoặc lần thử thất bại được ghi nhận.
type ErrorRecord struct {
	Step    string `json:"step,omitempty"`
	Message string `json:"message"`
	At      string `json:"at"`
	By      string `json:"by"`
	RunID   string `json:"run_id,omitempty"`
}

// Runner là tiến trình `bint run` đang điều phối tác vụ.
type Runner struct {
	PID     int    `json:"pid"`
	Host    string `json:"host"`
	RunID   string `json:"run_id"`
	Started string `json:"started"`
}

// Activity mô tả việc dài đang chạy của tác vụ (State.Activity).
type Activity struct {
	Kind    string `json:"kind"` // Activity*
	Command string `json:"command"`
	Log     string `json:"log,omitempty"`
	Started string `json:"started"`
	PID     int    `json:"pid,omitempty"` // tiến trình Bint chạy lệnh (TUI bỏ qua hoạt động của tiến trình đã chết)
}

// Loại hoạt động của State.Activity.
const (
	ActivityVerify = "verify" // lệnh kiểm chứng của phiếu
	ActivityGoal   = "goal"   // cổng kiểm tra mục tiêu
	ActivityCheck  = "check"  // kiểm hẹp theo gói bị chạm
	ActivityRerun  = "rerun"  // chạy lại riêng test đỏ để phân loại
)

// Waiting ghi tiến trình bint của tác vụ đang chờ khoá worktree (State.Waiting): ghi khi bắt đầu chờ (hoặc chủ khoá đổi), xoá khi lấy được
// khoá hay thôi chờ, để `bint run status` / `bint task list` phân biệt "đang chờ khoá" với "chưa chạy" khi trạng thái vẫn là created.
type Waiting struct {
	Lock   string `json:"lock"`             // chế độ khoá bước cần: "shared" | "exclusive"
	Step   string `json:"step,omitempty"`   // bước cần khoá (b-feat, verify, worktree, ...)
	Holder string `json:"holder,omitempty"` // mô tả chủ khoá ("<tác vụ> <bước> giữ khoá ..."); rỗng nếu chưa rõ
	Since  string `json:"since"`
	PID    int    `json:"pid,omitempty"` // tiến trình bint đang chờ (bản ghi của tiến trình đã chết bị bỏ qua)
}

// Live trả bản ghi chờ khoá còn hiệu lực: nil khi không có hoặc tiến trình đang chờ đã chết.
func (w *Waiting) Live() *Waiting {
	if w == nil || (w.PID > 0 && !RunnerAlive(&Runner{PID: w.PID})) {
		return nil
	}
	return w
}

// Describe là câu ngắn "chờ khoá <loại> cho bước <bước> (do <chủ khoá>)".
func (w *Waiting) Describe() string {
	s := "chờ khoá worktree " + w.lockLabel()
	if w.Step != "" {
		s += " cho bước " + w.Step
	}
	if w.Holder != "" {
		s += " (do " + w.Holder + ")"
	}
	return s
}

// State là trạng thái tác vụ (state.json), chỉ Bint ghi.
type State struct {
	Schema   int    `json:"schema"`
	ID       string `json:"id"`
	Status   string `json:"status"`
	Workflow string `json:"workflow"`
	// FlowStep là id bước của flow đang chạy hoặc kế tiếp (Runner ghi khi mở bước và khi chuyển bước; rỗng = chưa theo
	// dõi, Runner suy từ trạng thái như flow nhúng). FlowSHA là băm định nghĩa flow lúc lập phiếu (flow.Hash), chỉ với
	// flow tuỳ biến: khác băm hiện tại nghĩa là flow đã đổi giữa chừng và tác vụ bị chặn.
	FlowStep string `json:"flow_step,omitempty"`
	FlowSHA  string `json:"flow_sha,omitempty"`
	// Activity là việc dài Bint đang tự chạy cho tác vụ (lệnh kiểm chứng, cổng mục tiêu): ghi khi bắt đầu, xoá khi xong, để TUI và
	// `bint run status` hiện ngay lệnh đang chạy và log của nó thay vì chờ kết quả.
	Activity *Activity `json:"activity,omitempty"`
	// Waiting: tiến trình điều phối đang chờ khoá worktree của bước (xem Waiting).
	Waiting *Waiting `json:"waiting,omitempty"`
	// AgentChoices ghi lựa chọn harness/model hiệu lực theo role để resume không đổi agent khi cấu hình đổi.
	AgentChoices map[string]AgentChoice `json:"agent_choices,omitempty"`
	CreatedAt    string                 `json:"created_at"`
	UpdatedAt    string                 `json:"updated_at"`
	// Base là commit gốc lúc tạo tác vụ (phạm vi diff mặc định của review).
	Base     string `json:"base,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	// BaseTree là mã cây (git tree) của ảnh chụp cây làm việc ngay trước lần b-feat đầu tiên, gồm cả
	// thay đổi chưa commit có sẵn lúc đó; giữ sống bằng refs/bint/tasks/<id>/base-tree (xoá khi tác vụ kết thúc). Rỗng = phiếu cũ
	// (hoặc không chụp được): tập tệp của tác vụ tính theo toàn bộ thay đổi so với Base.
	BaseTree string `json:"base_tree,omitempty"`
	// Touched là hợp các tệp đổi giữa ảnh chụp trước/sau của mọi lượt b-feat (đã sắp xếp, bỏ trùng);
	// chỉ có nghĩa khi TracksTouched().
	Touched []string `json:"touched,omitempty"`
	// Origin là cây (worktree) đã lập phiếu khi tác vụ chạy trong worktree riêng: Worktree là worktree của
	// tác vụ, Origin là nơi thay đổi được đưa về (`bint task land`). Rỗng = tác vụ chạy thẳng trên cây của nó
	// (shared) hoặc chưa tạo worktree.
	Origin string `json:"origin,omitempty"`
	// Landed ghi lần đưa về cây gốc (nil = chưa đưa về).
	Landed *Landing `json:"landed,omitempty"`
	// Committed ghi lần Bint tự commit thay đổi của tác vụ khi nó done (Classification.Commit = auto), hoặc lý do bỏ qua. Chỉ
	// của máy này (không vào sổ phiếu Git: mã commit đổi khi rebase, và ghi nó không được làm sổ phiếu đã commit bị sửa lại).
	Committed *CommitRecord `json:"committed,omitempty"`
	// AwaitingLand: tác vụ đã qua cổng done ở worktree và chỉ còn đưa về (xung đột/lỗi land); tiếp tục thì
	// vào thẳng finalize, không chạy lại b-review.
	AwaitingLand bool `json:"awaiting_land,omitempty"`
	// FinalizeFP là dấu vân tay worktree lúc finalize bị chặn vì thiếu bằng chứng (sau khi review đã duyệt). Resume mà
	// worktree không đổi so với nó thì không mở lượt b-review mới, chỉ chạy lại kiểm chứng một lần rồi áp cổng done.
	FinalizeFP string `json:"finalize_fp,omitempty"`
	// Reason giải thích trạng thái hiện tại (ví dụ vì sao blocked).
	Reason string `json:"reason,omitempty"`
	// ReasonCode là mã ổn định của lý do dừng (reasoncode.go; chữ của Reason có thể đổi, mã thì không). Ghi cùng Reason khi tác vụ
	// chuyển blocked/failed/interrupted; xoá khi rời trạng thái đó. Rỗng = phiếu cũ, hoặc trạng thái không phải dừng.
	ReasonCode string `json:"reason_code,omitempty"`
	// ResumeFrom là trạng thái hoạt động trước khi blocked/interrupted/failed.
	ResumeFrom     string          `json:"resume_from,omitempty"`
	Classification *Classification `json:"classification,omitempty"`
	// PlanningContractVersion: 0 = task cũ (không bị chặn tự động), 1 = artifact b-req theo hợp đồng v1.
	PlanningContractVersion int              `json:"planning_contract_version,omitempty"`
	History                 []Transition     `json:"history"`
	Criteria                []CriterionCheck `json:"criteria,omitempty"`
	Verifications           []Verification   `json:"verifications,omitempty"`
	VerifyApproval          *Approval        `json:"verify_approval,omitempty"`
	ProtectedApproval       *Approval        `json:"protected_approval,omitempty"`
	// SetupApproval là lần người xác nhận workflow.worktree.setup_command cho tác vụ worktree này
	// (bint task approve); so theo băm SHA256 của lệnh, lệnh đổi thì phải xác nhận lại.
	SetupApproval *Approval `json:"setup_approval,omitempty"`
	// PerfApproval là lần người xác nhận workflow.perf.command (bint task approve); so theo băm SHA256 của lệnh,
	// lệnh đổi thì cổng hiệu năng không chạy cho tới khi xác nhận lại.
	PerfApproval *Approval `json:"perf_approval,omitempty"`
	// PerfBaselineTried: đã thử đo mốc hiệu năng một lần (kể cả khi lệnh hỏng); không đo lại để mốc không rơi vào cây đã sửa.
	PerfBaselineTried bool `json:"perf_baseline_tried,omitempty"`
	// PendingPaths là tệp đã sửa chạm đường dẫn bảo vệ/deny đang chờ người duyệt.
	PendingPaths []string `json:"pending_paths,omitempty"`
	// BlockedPaths: các tệp bảo vệ/deny chưa duyệt mà lần land/done bị chặn gần nhất đã nêu. Chỉ để `bint task approve <id>`
	// (không cờ) duyệt đúng danh sách người vừa thấy kể cả khi diff tính lại khác; KHÔNG phải điều chặn (cổng tính từ diff),
	// nên tệp đã hoàn tác không còn chặn land/done.
	BlockedPaths []string      `json:"blocked_paths,omitempty"`
	Errors       []ErrorRecord `json:"errors,omitempty"`
	Runs         []string      `json:"runs,omitempty"`
	Runner       *Runner       `json:"runner,omitempty"`
	ReviewRounds int           `json:"review_rounds"`
	// FromFindings là ID các phát hiện review mà phiếu này được lập để sửa (`task new --from-findings`).
	FromFindings []string `json:"from_findings,omitempty"`
	// FromFindingsByHuman: phiếu được người lập từ phát hiện (không phải agent); chỉ khi đó Bint tự đóng phát hiện gốc lúc phiếu done.
	FromFindingsByHuman bool `json:"from_findings_by_human,omitempty"`
	// Parent là ID phiếu cha (kế hoạch) của phiếu này (`task new --parent`); DependsOn là ID các phiếu phải done
	// trước khi phiếu này sẵn sàng (`bint task ready`). Ở State (không ở task.yml) để chỉ đi qua đường có kiểm
	// ID/chu trình. Inherited là tên các trường đã chép từ phiếu cha lúc lập (scope.allow, scope.deny, references, constraints).
	Parent    string   `json:"parent,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Inherited []string `json:"inherited,omitempty"`
	// AwaitingCheck: b-feat đã xong nhưng chưa qua kiểm tra phạm vi/kiểm chứng (ví dụ
	// đang chờ người duyệt); tiếp tục thì không chạy lại b-feat.
	AwaitingCheck bool              `json:"awaiting_check,omitempty"`
	NextFinding   int               `json:"next_finding"`
	Artifacts     map[string]string `json:"artifacts,omitempty"` // tên → thời điểm ghi
	// ReviewDecided là số vòng review (ReviewRound.Round) đã được áp quyết định (finalize / vòng sửa / chờ người).
	// Vòng review mới hơn mà chưa áp là review chạy riêng bằng tiến trình (`bint run b-review --task`): driver
	// session áp nó ở `bint run next` thay vì review lặp.
	ReviewDecided int `json:"review_decided,omitempty"`
	// FixedReviewRound là vòng review cao nhất mà vòng sửa theo nó (b-feat sau quyết định review) đã chạy xong: phát hiện nghiêm trọng
	// của các vòng tới đây chưa được review kết luận thì mang trạng thái fixed-unverified (FindingStatuses).
	FixedReviewRound int `json:"fixed_review_round,omitempty"`
	// AnswerSentRound: vòng review mới nhất mà lượt `--answer` đang chờ chạy (hoặc đang chạy) đã gửi phát hiện không chặn mức medium trở lên
	// cho b-feat (applyResume, đề bài nêu chúng); 0 = không có. Máy-cục-bộ: chuyển thành AnswerFixedRound khi b-feat kết thúc bình thường.
	AnswerSentRound int `json:"answer_sent_round,omitempty"`
	// AnswerFixedRound là vòng review cao nhất mà lượt b-feat chạy theo `--answer` (chỉ dẫn người) đã nhận phát hiện của nó và kết thúc bình
	// thường: phát hiện (kể cả không chặn) mức medium trở lên của các vòng tới đây chưa được review kết luận thì fixed-unverified (FindingStatuses).
	AnswerFixedRound int `json:"answer_fixed_round,omitempty"`
	// HeldStep là bước chỉ đọc (plan/review) đã kết thúc bình thường nhưng cây làm việc đổi trong lúc nó chạy: tác vụ
	// blocked để người xem, kết quả của bước (artifact b-req, vòng review) được giữ. Resume đi tiếp bằng cổng sau bước
	// của chính bước này (không chạy lại agent), tương tự AwaitingCheck của bước implement. nil = không có.
	HeldStep *HeldStep `json:"held_step,omitempty"`
	// PendingStep là bước đang chạy bằng subagent (driver session): `bint run next` đã mở, `complete`/`abort` chưa
	// đóng. nil = không có bước dở.
	PendingStep *PendingStep `json:"pending_step,omitempty"`
	// SessionRun là lượt cha của driver session (mở ở `next` đầu tiên, đóng khi tác vụ dừng); các lượt con của bước
	// là con của nó, như lượt `bint run` của driver process.
	SessionRun string `json:"session_run,omitempty"`
	// AgentRuns ánh xạ agent_id của subagent (do `complete --agent-id` ghi) sang lượt chạy của bước, để nạp
	// spool gắn sự kiện của subagent vào đúng lượt.
	AgentRuns []AgentRun `json:"agent_runs,omitempty"`
	// SessionSpend cộng dồn chi phí/số lượt của các bước subagent trong lượt cha SessionRun, để ngân sách
	// limits.workflows.b-do (chi phí, lượt) được kiểm qua nhiều lệnh `bint run complete`/`next` (mỗi lệnh là một tiến trình).
	SessionSpend *SessionSpend `json:"session_spend,omitempty"`
	// LastStep là bước dừng gần nhất không hoàn thành (hoặc dừng chờ người ngay sau bước); xoá khi bước mới bắt đầu.
	LastStep *StepStop `json:"last_step,omitempty"`
	// Questions là câu hỏi mà bước agent ghi bằng `bint task error --question` và câu trả lời của người
	// (`bint run resume --answer`). Câu hỏi mở (OpenQuestions) làm tác vụ dừng chờ người sau bước implement.
	Questions []StepQuestion `json:"questions,omitempty"`
	// LastImplement là bước implement vừa kết thúc bình thường (handle phiên + fingerprint cây sau bước): vòng sửa sau
	// review dùng để nối tiếp phiên của chính b-feat đó (lớp dừng review_fix); không xoá khi bước khác bắt đầu.
	LastImplement *StepStop `json:"last_implement,omitempty"`
	// LastPlan là bước plan (b-req) vừa kết thúc bình thường ở driver process (handle phiên + fingerprint cây + model): b-feat
	// đầu tiên nối tiếp phiên đó (lớp dừng plan_handoff). Xoá khi b-feat thực sự bắt đầu.
	LastPlan *StepStop `json:"last_plan,omitempty"`
	// PlanSize là dấu của cổng cỡ kế hoạch (b-do): "" = chưa áp (b-req vừa xong hoặc bị chặn lint/câu hỏi trước cổng), "passed" = kế hoạch
	// nhỏ hoặc người đã đồng ý, "blocked" = cổng dừng chờ người (resume sau đó là quyết định của người, đi tiếp). Chạy lại b-req đặt lại "".
	PlanSize string `json:"plan_size,omitempty"`
	// GoalTest là kiểm tra mục tiêu độc lập do bước b-goal viết (chỉ thấy requirement.md) và Bint đóng băng: tệp và băm lúc b-goal xong.
	// Nil = chưa có (phiếu cũ, --fast, thiếu mục Kiểm tra mục tiêu, b-goal chưa chạy).
	GoalTest *GoalTest `json:"goal_test,omitempty"`
	// GoalDropped (luồng B′): thước đo thăm dò đã bị gỡ (`bint run resume --drop-goal`) hoặc b-goal không để lại tệp thăm dò hợp lệ; b-goal không chạy lại.
	GoalDropped bool `json:"goal_dropped,omitempty"`
	// DroppedGoal là các tệp thước đo người đã gỡ bằng --drop-goal (lúc DroppedGoalAt): tệp vẫn nằm trên đĩa, nên đề bài b-feat kế tiếp
	// phải báo chúng không còn đóng băng (agent được xoá/sửa theo câu trả lời), không thì agent tưởng vẫn bị cấm chạm và dừng hỏi lại.
	DroppedGoal   []string `json:"dropped_goal,omitempty"`
	DroppedGoalAt string   `json:"dropped_goal_at,omitempty"`
	// GoalProbeFixes đếm số lần Bint trả b-goal sửa tệp test trước khi đóng băng vì verify.command đầy đủ báo lỗi biên dịch/typecheck/lint nằm
	// trong chính các tệp đó (goalprobecheck.go); GoalProbeIssues là các lỗi của lần trả gần nhất, đưa vào đề bài b-goal kế tiếp, xoá khi đóng băng.
	GoalProbeFixes  int      `json:"goal_probe_fixes,omitempty"`
	GoalProbeIssues []string `json:"goal_probe_issues,omitempty"`
	// BPrimePhase (luồng B′, giai đoạn 4) là pha của b-feat: "" = lõi (chạy được trước, thăm dò hộp đen chạy song song), "probe" = cần b-goal tuần tự
	// (driver session hoặc thăm dò nền không dùng được), "extend" = lượt mở rộng sau khi lõi xanh và thước đo đã gộp/đóng băng, "done" = xong.
	BPrimePhase string `json:"bprime_phase,omitempty"`
	// BPrimeCoreFix đếm lượt sửa lõi (lõi đỏ thì được đúng 1 lượt sửa trước khi gộp thăm dò).
	BPrimeCoreFix int `json:"bprime_core_fix,omitempty"`
	// BPrimeCoreTouched là Touched lúc lõi xong khi b-goal chạy tuần tự (pha probe): tệp thăm dò = Touched sau b-goal trừ danh sách này.
	BPrimeCoreTouched []string `json:"bprime_core_touched,omitempty"`
	// RequestCriteria là verify.criteria của phiếu LÚC TẠO (do người dùng nêu, trước khi b-req thêm). Thăm dò B′ chỉ thấy danh sách này, không thấy
	// tiêu chí b-req viết (đợt 7: thăm dò nhận nguyên 5 tiêu chí của b-req nên không "khác thông tin"). RequestCriteriaSet=false: phiếu cũ, chưa ghi.
	// BudgetStart là lúc lượt b-feat đầu tiên của tác vụ B′ bắt đầu, mốc tính workflow.budget_minutes (giữ qua resume).
	BudgetStart        string   `json:"budget_start,omitempty"`
	RequestCriteria    []string `json:"request_criteria,omitempty"`
	RequestCriteriaSet bool     `json:"request_criteria_set,omitempty"`
	// GoalChecks là các lần chạy cổng mục tiêu riêng (log goal-N.log); lần cuối quyết định điều kiện done.
	GoalChecks []Verification `json:"goal_checks,omitempty"`
	// BudgetChecks là các lần đo ngân sách diff sau bước b-feat khi không chia lát (workflow.max_diff_lines > 0); Command mô tả số đo, đỏ (Passed=false)
	// coi như kiểm chứng không qua (redVerification).
	BudgetChecks []Verification `json:"budget_checks,omitempty"`
	// UIChecks là các lần Bint chụp giao diện sau bước b-feat (workflow.ui_preview); Command tóm tắt số đo, Log là báo cáo kèm đường dẫn ảnh,
	// đỏ (Passed=false, có trang tràn ngang) coi như kiểm chứng không qua (redVerification).
	UIChecks []Verification `json:"ui_checks,omitempty"`
	// PerfBaseline là mốc hiệu năng (giây, nhỏ nhất của 3 lần) đo trước b-feat đầu tiên khi workflow.perf.command bật; PerfChecks là các lần đo sau mỗi b-feat (log perf-N.log).
	PerfBaseline *float64       `json:"perf_baseline,omitempty"`
	PerfChecks   []Verification `json:"perf_checks,omitempty"`
	// Checks (luồng B′) là các lần kiểm hẹp theo mốc của b-feat (`bint task check`, log check-N.log): chỉ test của gói bị chạm, không tính vào cổng done.
	// BackgroundVerifications là các lần chạy verify.command đầy đủ nền trên ảnh chụp cây (Tree) sau một kiểm hẹp xanh (log bg-N.log).
	Checks                  []Verification `json:"checks,omitempty"`
	BackgroundVerifications []Verification `json:"background_verifications,omitempty"`
	// GoalAwaitingCheck: agent b-goal đã xong nhưng kiểm phạm vi dừng chờ người (tệp test chạm đường dẫn bảo vệ/deny...) nên chưa đóng băng
	// (GoalTest nil). Resume chỉ chạy phần sau kiểm phạm vi (đóng băng đúng nội dung đã duyệt), không gọi lại agent b-goal, tương tự AwaitingCheck.
	GoalAwaitingCheck bool `json:"goal_awaiting_check,omitempty"`
	// GoalCheckRunID là lượt con của agent b-goal đã xong khi GoalAwaitingCheck được đặt; resume (stepGoalCheck) không còn rs.res.Steps
	// nên GoalTest.RunID lấy từ đây.
	GoalCheckRunID string `json:"goal_check_run_id,omitempty"`
	// Slices là các lát mỏng khi b-do chạy kế hoạch lớn theo lát (workflow.slice_timeout_minutes > 0; slice.go): theo thứ tự nhóm trong plan.md,
	// ghi một lần ở b-feat đầu tiên. SliceGreen là điểm xanh của lát (nil trước lát 1); SliceMark là mốc đếm của lát đang chạy.
	Slices     []Slice     `json:"slices,omitempty"`
	SliceGreen *SliceGreen `json:"slice_green,omitempty"`
	SliceMark  *SliceMark  `json:"slice_mark,omitempty"`
	// FastFixed: đường nhanh đã mở vòng sửa duy nhất sau review vòng 1; sau kiểm chứng của vòng sửa tác vụ finalize, không review lại.
	FastFixed bool `json:"fast_fixed,omitempty"`
	// ExtraFixRounds là số vòng sửa người cho thêm bằng `bint run resume --fix-round` ngoài workflow.max_review_rounds.
	ExtraFixRounds int `json:"extra_fix_rounds,omitempty"`
	// ReviewExhausted: tác vụ đang chờ người sau khi hết vòng sửa (còn phát hiện nghiêm trọng): chỉ khi đó
	// `bint run resume --accept` / `--fix-round` có hiệu lực.
	ReviewExhausted bool `json:"review_exhausted,omitempty"`
	// AwaitingAnswer: b-feat dừng chờ người nói rõ (câu hỏi mở hoặc bước kết thúc mà không đổi tệp nào): chỉ khi đó
	// `bint run resume --answer` có hiệu lực. Xoá khi tiếp tục.
	AwaitingAnswer bool `json:"awaiting_answer,omitempty"`
}

// StepQuestion là câu hỏi của một bước agent gửi người (bint task error --question) và câu trả lời.
type StepQuestion struct {
	Step  string `json:"step,omitempty"`
	RunID string `json:"run_id,omitempty"`
	Text  string `json:"text"`
	At    string `json:"at,omitempty"`
	By    string `json:"by,omitempty"`
	// Answer khác rỗng: đã được trả lời (AnsweredAt/AnsweredBy). Closed: bỏ qua (bước chạy lại mà người không trả lời).
	Answer     string `json:"answer,omitempty"`
	AnsweredAt string `json:"answered_at,omitempty"`
	AnsweredBy string `json:"answered_by,omitempty"`
	Closed     bool   `json:"closed,omitempty"`
}

// Open: câu hỏi còn chờ trả lời.
func (q StepQuestion) Open() bool { return q.Answer == "" && !q.Closed }

// OpenQuestions trả câu hỏi còn chờ trả lời của bước step (rỗng = mọi bước). Câu hỏi không gắn bước (ghi khi chưa biết bước
// đang chạy) thuộc về mọi bước, để không bị cổng bỏ qua lặng lẽ.
func (s *State) OpenQuestions(step string) []StepQuestion {
	var out []StepQuestion
	for _, q := range s.Questions {
		if q.Open() && (step == "" || q.Step == step || q.Step == "") {
			out = append(out, q)
		}
	}
	return out
}

// AnsweredQuestions trả câu hỏi đã được trả lời của bước step (rỗng = mọi bước), theo thứ tự ghi.
func (s *State) AnsweredQuestions(step string) []StepQuestion {
	var out []StepQuestion
	for _, q := range s.Questions {
		if q.Answer != "" && (step == "" || q.Step == step || q.Step == "") {
			out = append(out, q)
		}
	}
	return out
}

// HeldStep ghi bước chỉ đọc đang được giữ vì cây đổi trong lúc chạy (State.HeldStep).
type HeldStep struct {
	Step  string   `json:"step"`
	RunID string   `json:"run_id"` // lượt con của bước (BINT_RUN_ID của agent; vòng review do bước này ghi mang lượt này)
	Kind  string   `json:"kind,omitempty"`
	Files []string `json:"files"` // tệp đổi mà không do người ghi qua Bint
	At    string   `json:"at,omitempty"`
}

// StepStop là bước dừng gần nhất của tác vụ (State.LastStep): lý do dừng đã phân loại, handle phiên harness và dấu vân
// tay cây làm việc lúc dừng. Giai đoạn 1 của docs/step-continuation-plan.md chỉ ghi nhận; resume chưa đọc nó.
type StepStop struct {
	Step    string `json:"step"`
	RunID   string `json:"run_id"`
	Harness string `json:"harness,omitempty"`
	// StopClass: external | awaiting_human | intrinsic | timeout (workflow.ClassifyStop).
	StopClass string `json:"stop_class"`
	// SessionID là handle phiên harness (Claude session UUID, Codex thread_id, agent_id của subagent); rỗng = không có.
	SessionID string `json:"session_id,omitempty"`
	// Fingerprint là ảnh chụp cây làm việc lúc dừng (workflow.WorktreeSnapshot); rỗng = không chụp được.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Continuable: lớp dừng cho phép nối tiếp, có handle và có fingerprint.
	Continuable bool   `json:"continuable"`
	At          string `json:"at,omitempty"`
	// Via: "subagent" khi bước chạy bằng subagent của driver session (SessionID là agent_id, nối tiếp bằng SendMessage);
	// rỗng ở driver process và ở phiếu cũ (không nối tiếp được ở giai đoạn 2).
	Via string `json:"via,omitempty"`
	// Profile là profile `bint iso` mà bước chạy trong đó, dạng <tool>/<tên> (vd codex/work); rỗng = tài khoản thật (hoặc
	// subagent, phiếu cũ). Phiên harness nằm trong thư mục cấu hình của profile nên chỉ nối tiếp được khi profile không đổi.
	Profile string `json:"profile,omitempty"`
	// Model là model yêu cầu của bước (harness chạy theo role); chỉ dùng để quyết định nối tiếp b-req → b-feat (cùng model mới nối tiếp).
	Model string `json:"model,omitempty"`
	// Continuations: số lần nối tiếp external/timeout liên tiếp đã dùng cho bước này; OriginRunID: lượt đầu của agent.
	Continuations int    `json:"continuations,omitempty"`
	OriginRunID   string `json:"origin_run_id,omitempty"`
	// RetryAt (RFC3339, driver session): thời điểm sớm nhất Bint tự nối tiếp phiên sau lỗi ngoại cảnh (workflow.external_retry); trước đó
	// `bint run next` trả action wait. Rỗng = không có lần tự thử đang chờ.
	RetryAt string `json:"retry_at,omitempty"`
	// ReasonCode là mã lý do (reasoncode.go) của lần dừng ngoại cảnh: external_error | quota; rỗng ở các lớp dừng khác.
	ReasonCode string `json:"reason_code,omitempty"`
	// Usage là usage cộng dồn của agent lúc dừng (mốc để bước nối tiếp không tính trùng).
	Usage *UsageMark `json:"usage,omitempty"`
}

// SessionSpend là phần ngân sách b-do đã dùng trong một lượt cha của driver session.
type SessionSpend struct {
	RunID string  `json:"run_id"` // lượt cha; lượt cha mới (sau resume) bắt đầu từ 0
	Cost  float64 `json:"cost_usd"`
	// CostUnknown: có bước chạy xong mà không biết chi phí (không có transcript hoặc model không có giá).
	CostUnknown bool `json:"cost_unknown,omitempty"`
	// CostEstimated: có bước có chi phí do Bint quy từ token (không phải harness báo); lượt cha mang nguồn estimated.
	CostEstimated bool `json:"cost_estimated,omitempty"`
	// SourceKnown: CostEstimated đã được ghi từ đầu lượt cha (bản mới). Trạng thái cũ (trước khi có trường này) không có: nguồn của tổng
	// không chắc nên cost_source của lượt cha để trống thay vì reported.
	SourceKnown bool  `json:"source_known,omitempty"`
	Turns       int64 `json:"turns"`
}

// PendingStep là nửa giữa của một bước chạy bằng subagent: mọi thứ `complete` cần để làm nửa sau của bước
// (kiểm chỉ đọc, ghi kết quả) mà không phải dựng lại từ tiến trình `next` đã thoát.
type PendingStep struct {
	RunID       string `json:"run_id"` // lượt con của bước
	ParentRunID string `json:"parent_run_id,omitempty"`
	Step        string `json:"step"`
	// Kind là kind của bước trong flow lúc mở (plan | implement | review): nguồn của chế độ chỉ đọc và subagent khi
	// `next` được gọi lại hoặc `complete` đóng bước, không phụ thuộc flow còn nguyên hay không. Rỗng ở bước mở bởi bản cũ.
	Kind string `json:"kind,omitempty"`
	// Mode: chế độ khoá của bước ("shared" | "exclusive").
	Mode string `json:"mode"`
	// Snapshot: cây làm việc trước bước chỉ đọc; FeatBefore: cây trước b-feat (cho Touched); FirstFeat: lần b-feat đầu.
	Snapshot   string `json:"snapshot,omitempty"`
	FeatBefore string `json:"feat_before,omitempty"`
	FirstFeat  bool   `json:"first_feat,omitempty"`
	// TasksBefore: tasks.md trước bước implement (tác vụ v1 đang đạt hợp đồng); Runner phục hồi khi bước làm hỏng hợp đồng.
	TasksBefore string `json:"tasks_before,omitempty"`
	Harness     string `json:"harness,omitempty"`
	Model       string `json:"model,omitempty"`
	Subagent    string `json:"subagent,omitempty"`
	// Prompt là đề bài đã dựng lúc `next` (gọi lại `next` trả đúng nó, không dựng lại).
	Prompt   string `json:"prompt"`
	MaxTurns *int   `json:"max_turns,omitempty"`
	// StartedAt, LeaseUntil: RFC 3339 UTC. Quá LeaseUntil là bước hết hạn (hợp đồng thuê khoá cũng hết).
	StartedAt  string `json:"started_at"`
	LeaseUntil string `json:"lease_until"`
	// Nối tiếp phiên (docs/step-continuation-plan.md GĐ2): ContinueAgentID khác rỗng ⇒ Prompt là lời nhắn nối tiếp để
	// orchestrator SendMessage tới agent cũ; FullPrompt là đề bài đầy đủ (`bint run next --fresh` đổi sang nó).
	ContinueAgentID string `json:"continue_agent_id,omitempty"`
	FullPrompt      string `json:"full_prompt,omitempty"`
	// Continuations: số lần nối tiếp liên tiếp (external/timeout) tính cả lần này; OriginRunID: lượt đầu của agent (chuỗi nối
	// tiếp), nơi prompt đầu của subagent nêu run ID mà guardrail worktree ánh xạ về tác vụ.
	Continuations int    `json:"continuations,omitempty"`
	OriginRunID   string `json:"origin_run_id,omitempty"`
	// UsageBase là usage cộng dồn của agent lúc bước trước đóng: chi phí của bước nối tiếp chỉ tính phần vượt mốc này.
	UsageBase *UsageMark `json:"usage_base,omitempty"`
}

// UsageMark là usage cộng dồn của một agent tại một thời điểm, kèm transcript nó được đọc ra (chỉ trừ khi cùng transcript).
type UsageMark struct {
	Transcript string       `json:"transcript,omitempty"`
	Turns      int          `json:"turns,omitempty"`
	Models     []UsageModel `json:"models,omitempty"`
}

// UsageModel là token của một model (một bậc giá) trong UsageMark.
type UsageModel struct {
	Model      string `json:"model"`
	Long       bool   `json:"long,omitempty"`
	Input      int64  `json:"input_tokens,omitempty"`
	Output     int64  `json:"output_tokens,omitempty"`
	CacheWrite int64  `json:"cache_creation_input_tokens,omitempty"`
	CacheRead  int64  `json:"cache_read_input_tokens,omitempty"`
}

// AgentRun ghép agent_id của một subagent với lượt chạy của bước nó đã làm.
type AgentRun struct {
	AgentID string `json:"agent_id"`
	RunID   string `json:"run_id"`
}

// PendingActive cho biết có bước dở (subagent) còn hạn tại thời điểm now.
func (s *State) PendingActive(now time.Time) bool {
	if s.PendingStep == nil {
		return false
	}
	until, err := time.Parse(time.RFC3339, s.PendingStep.LeaseUntil)
	return err != nil || now.Before(until) // hạn không đọc được: coi như còn hạn (không mở khoá nhầm)
}

// CommitRecord là kết quả bước tự commit khi tác vụ done: SHA khác rỗng = đã commit Files; SHA rỗng = đã bỏ qua vì Skipped
// (tác vụ vẫn done, thay đổi để chưa commit trên cây).
type CommitRecord struct {
	SHA     string   `json:"sha,omitempty"`
	At      string   `json:"at"`
	Files   []string `json:"files,omitempty"`
	Skipped string   `json:"skipped,omitempty"`
	// Note: điều đáng biết dù đã commit (HEAD tách rời, tệp ngoài b-feat không vào commit...).
	Note string `json:"note,omitempty"`
}

// Landing là kết quả đưa thay đổi của tác vụ worktree về cây gốc.
type Landing struct {
	At string `json:"at"`
	By string `json:"by"`
	// Files là tệp đã đưa về (tương đối với gốc repo); Conflicts là tệp còn dấu xung đột/chưa trộn được (--3way).
	Files     []string `json:"files"`
	Conflicts []string `json:"conflicts,omitempty"`
	// Unmerged ⊂ Conflicts: tệp không trộn được (cây gốc giữ nguyên, bản của tác vụ chỉ còn ở worktree).
	Unmerged []string `json:"unmerged,omitempty"`
	ThreeWay bool     `json:"three_way,omitempty"`
	// Fingerprint và Tree là trạng thái worktree lúc đưa về (worktree có thể đã gỡ): cổng done, diff và kiểm tra
	// phạm vi của tác vụ đã đưa về dùng bản lưu này thay vì đọc worktree.
	Fingerprint string `json:"fingerprint,omitempty"`
	Tree        string `json:"tree,omitempty"`
	// PreDirty ⊂ Files: tệp mà cây gốc đã có thay đổi chưa commit TRƯỚC khi đưa về (của người dùng hay tác vụ khác): bước tự
	// commit không commit tệp lẫn thay đổi như vậy. Chỉ của máy này.
	PreDirty []string `json:"pre_dirty,omitempty"`
	// Kept: worktree được giữ lại (--keep).
	Kept bool `json:"kept,omitempty"`
	// Note ghi chú dọn dẹp lỗi (worktree không gỡ được...).
	Note string `json:"note,omitempty"`
	// Forced: người đưa về bằng `land --force --reason`, bỏ qua các điều chặn về bằng chứng (Bypassed) vì ForceReason.
	Forced      bool     `json:"forced,omitempty"`
	ForceReason string   `json:"force_reason,omitempty"`
	Bypassed    []string `json:"bypassed,omitempty"`
}

// Isolation trả về chế độ cô lập của tác vụ (shared khi chưa ghi).
func (s *State) Isolation() string {
	if s.Classification == nil {
		return IsolationShared
	}
	return s.Classification.EffectiveIsolation()
}

// InWorktree cho biết tác vụ đã có worktree riêng (đã tạo, chưa đưa về).
func (s *State) InWorktree() bool { return s.Origin != "" && s.Landed == nil }

// NeedsLand cho biết tác vụ chạy trong worktree riêng mà chưa đưa về cây gốc: chưa được done.
func (s *State) NeedsLand() bool { return s.Origin != "" && s.Landed == nil }

// ResumeCommand là lệnh tiếp tục tác vụ bị chặn/dừng theo driver: driver session tiếp bằng `bint run next <id> --resume`
// (phiên điều phối chạy bước bằng subagent), driver process bằng `bint run resume <id>`. Một nguồn cho mọi lời nhắc.
func (s *State) ResumeCommand() string {
	if s.Classification != nil && s.Classification.EffectiveDriver() == DriverSession {
		return "bint run next " + s.ID + " --resume"
	}
	return "bint run resume " + s.ID
}

// TracksTouched cho biết tác vụ theo dõi tập tệp riêng của mình (BaseTree/Touched). Khi false
// (phiếu cũ), phạm vi và diff của tác vụ tính theo toàn bộ thay đổi so với Base.
func (s *State) TracksTouched() bool { return s.BaseTree != "" }

// EverInProgress cho biết tác vụ đã từng vào in_progress (đã có hoặc đang có b-feat, kể cả làm tay).
func (s *State) EverInProgress() bool {
	for _, h := range s.History {
		if h.To == StatusInProgress {
			return true
		}
	}
	return false
}

// AgentChoice là harness/model đã chọn cho một role của workflow.
type AgentChoice struct {
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	// Effort là mức suy luận đã chọn (harnesses.<h>.efforts); rỗng = Bint không truyền, harness tự quyết. Chụp cùng harness/model nên resume không đổi.
	Effort string `json:"effort,omitempty"`
}

// LastVerification trả về lần kiểm chứng gần nhất (nil nếu chưa có).
func (s *State) LastVerification() *Verification {
	if len(s.Verifications) == 0 {
		return nil
	}
	return &s.Verifications[len(s.Verifications)-1]
}

// LinkRun ghi nhận một lượt chạy gắn với tác vụ.
func (s *State) LinkRun(runID string) {
	if runID != "" && !slices.Contains(s.Runs, runID) {
		s.Runs = append(s.Runs, runID)
	}
}

// LastRun trả về lượt chạy gắn gần nhất.
func (s *State) LastRun() string {
	if len(s.Runs) == 0 {
		return ""
	}
	return s.Runs[len(s.Runs)-1]
}

// CriterionStatus trả về lần đối chiếu mới nhất của tiêu chí i (từ 1).
func (s *State) CriterionStatus(i int) *CriterionCheck {
	for j := len(s.Criteria) - 1; j >= 0; j-- {
		if s.Criteria[j].Index == i {
			return &s.Criteria[j]
		}
	}
	return nil
}

// Task là một tác vụ đã nạp.
type Task struct {
	Dir    string
	Ticket Ticket
	State  State
}

// ArtifactPath trả về đường dẫn tài liệu của tác vụ.
func (t *Task) ArtifactPath(name string) string { return filepath.Join(t.Dir, Artifacts[name]) }

// LogPath trả về đường dẫn tệp log trong thư mục tác vụ.
func (t *Task) LogPath(name string) string { return filepath.Join(t.Dir, LogsDir, name) }

// Store là thư mục chứa các tác vụ.
type Store struct {
	Dir string
	// Ledger bật sổ phiếu trong Git (`.bint/tasks/`, xem ledger.go); false = chỉ thư mục cục bộ (tasks.ledger: local).
	Ledger bool
	// Root là gốc cây làm việc hiện tại: nơi tự nhập đọc `.bint/tasks` và nơi phiếu mới được xuất (cây lập phiếu).
	Root string
	// Import cho phép tự nhập từ cây vào thư mục cục bộ; false trong phiên agent (chỉ người nhập).
	Import bool
	// Warn nhận cảnh báo của sổ (lỗi xuất, xung đột, thay đổi chờ nhập); nil = bỏ qua.
	Warn func(string)
}

// NewStore trả về kho tác vụ trong thư mục runtime.
func NewStore(runtimeDir string) Store { return Store{Dir: filepath.Join(runtimeDir, "tasks")} }

// Now định dạng thời điểm lưu trong state.json.
func Now(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Create tạo tác vụ mới. ticket.ID được cấp nếu trống.
func (s Store) Create(t Ticket, st State, now time.Time) (*Task, error) {
	if t.ID == "" {
		t.ID = ulid.At(now)
	}
	if t.Autonomy == "" {
		t.Autonomy = AutonomyAskOnProtected
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Dir, t.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st.Schema, st.ID = SchemaVersion, t.ID
	if st.Status == "" {
		st.Status = StatusCreated
	}
	st.CreatedAt, st.UpdatedAt = Now(now), Now(now)
	if !st.RequestCriteriaSet {
		st.RequestCriteria, st.RequestCriteriaSet = slices.Clone(t.Verify.Criteria), true
	}
	st.History = append(st.History, Transition{From: "", To: st.Status, At: Now(now), By: "bint", Reason: "tạo tác vụ"})
	task := &Task{Dir: dir, Ticket: t, State: st}
	data, err := encodeTicket(t)
	if err != nil {
		return nil, err
	}
	if err := fsafe.WriteAtomic(filepath.Join(dir, TicketFile), data, 0o600); err != nil {
		return nil, err
	}
	if err := writeState(task); err != nil {
		return task, err
	}
	if s.Ledger {
		m := loadMeta(dir)
		if st.Origin == "" {
			m.Home = s.Root
		}
		_ = saveMeta(dir, m)
		s.export(task)
	}
	return task, nil
}

func writeState(t *Task) error {
	data, err := json.MarshalIndent(t.State, "", "  ")
	if err != nil {
		return err
	}
	return fsafe.WriteAtomic(filepath.Join(t.Dir, StateFile), append(data, '\n'), 0o600)
}

func loadDir(dir string) (*Task, error) {
	t := &Task{Dir: dir}
	data, err := fsafe.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &t.State); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, StateFile), err)
	}
	raw, err := fsafe.ReadFile(filepath.Join(dir, TicketFile))
	if err != nil {
		return nil, err
	}
	if t.Ticket, err = decodeTicket(raw); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, TicketFile), err)
	}
	if t.Ticket.ID != t.State.ID {
		return nil, fmt.Errorf("%s: id %q không khớp thư mục %q", TicketFile, t.Ticket.ID, t.State.ID)
	}
	return t, nil
}

// ErrNotFound: không có tác vụ khớp.
var ErrNotFound = errors.New("không tìm thấy tác vụ")

// Resolve tìm ID tác vụ theo ID đầy đủ hoặc tiền tố (không phân biệt hoa thường).
func (s Store) Resolve(ref string) (string, error) {
	ref = strings.ToUpper(strings.TrimSpace(ref))
	if ref == "" {
		return "", fmt.Errorf("%w: thiếu task ID", ErrNotFound)
	}
	s.pullMatching(ref)
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, ref)
	}
	if err != nil {
		return "", err
	}
	var hits []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ref) {
			if e.Name() == ref {
				return ref, nil
			}
			hits = append(hits, e.Name())
		}
	}
	switch len(hits) {
	case 0:
		return "", fmt.Errorf("%w: %s", ErrNotFound, ref)
	case 1:
		return hits[0], nil
	}
	return "", fmt.Errorf("tiền tố %s khớp %d tác vụ", ref, len(hits))
}

// Load nạp tác vụ theo ID hoặc tiền tố.
func (s Store) Load(ref string) (*Task, error) {
	id, err := s.Resolve(ref)
	if err != nil {
		return nil, err
	}
	return loadDir(filepath.Join(s.Dir, id))
}

// List nạp mọi tác vụ, mới nhất trước. Thư mục hỏng bị bỏ qua và trả về riêng.
func (s Store) List() ([]*Task, []error) {
	s.pullMatching("")
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{err}
	}
	var out []*Task
	var bad []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t, err := loadDir(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			bad = append(bad, err)
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].State.ID > out[j].State.ID })
	return out, bad
}

// Update nạp lại tác vụ dưới khoá, gọi fn rồi ghi state.json (và task.yml nếu fn
// đổi phiếu). fn trả lỗi thì không ghi gì.
func (s Store) Update(ref string, now time.Time, fn func(*Task) error) (*Task, error) {
	id, err := s.Resolve(ref)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Dir, id)
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := loadDir(dir)
	if err != nil {
		return nil, err
	}
	before, _ := encodeTicket(t.Ticket)
	if err := fn(t); err != nil {
		return t, err
	}
	if err := t.Ticket.Validate(); err != nil {
		return t, err
	}
	after, err := encodeTicket(t.Ticket)
	if err != nil {
		return t, err
	}
	if !bytes.Equal(before, after) {
		if err := fsafe.WriteAtomic(filepath.Join(dir, TicketFile), after, 0o600); err != nil {
			return t, err
		}
	}
	t.State.UpdatedAt = Now(now)
	if err := writeState(t); err != nil {
		return t, err
	}
	s.export(t)
	return t, nil
}

// Annotate như Update nhưng chỉ cho trường chỉ của máy này (ghi chú không vào bản chiếu bền): không đổi UpdatedAt và không
// xuất sổ phiếu, để sổ phiếu đã commit không bị sửa lại chỉ vì một ghi chú cục bộ (State.Committed). fn không được đổi phiếu.
func (s Store) Annotate(ref string, fn func(*Task) error) (*Task, error) {
	id, err := s.Resolve(ref)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.Dir, id)
	unlock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := loadDir(dir)
	if err != nil {
		return nil, err
	}
	if err := fn(t); err != nil {
		return t, err
	}
	if err := writeState(t); err != nil {
		return t, err
	}
	return t, nil
}

// lockDir lấy khoá độc quyền của thư mục tác vụ bằng flock/LockFileEx trên tệp .ticket.lock: hệ điều hành tự nhả khi
// tiến trình chết, nên không cần (và không được) thu hồi khoá "cũ" theo thời gian — kiểu mkdir + xoá khoá quá 2 phút
// trước đây để hai tiến trình cùng vào khi thao tác dài (snapshot git trong callback) vượt ngưỡng. Tệp khoá không bao
// giờ bị xoá: xoá tệp đang khoá rồi tạo lại cho phép hai chủ trên hai inode khác nhau.
func lockDir(dir string) (func(), error) {
	p := filepath.Join(dir, ".ticket.lock")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		busy, err := fslock.Try(f, true)
		if err != nil {
			f.Close()
			return nil, err
		}
		if !busy {
			return func() { f.Close() }, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("tác vụ đang bị khoá bởi tiến trình khác (%s)", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// WriteArtifact ghi một tài liệu của tác vụ (requirement, plan, tasks).
func (t *Task) WriteArtifact(name, content string) (string, error) {
	file, ok := Artifacts[name]
	if !ok {
		return "", fmt.Errorf("tài liệu %q không hợp lệ (requirement | plan | tasks)", name)
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("nội dung %s rỗng", name)
	}
	p := filepath.Join(t.Dir, file)
	return p, fsafe.WriteAtomic(p, []byte(strings.TrimRight(content, "\n")+"\n"), 0o600)
}

// lockLabel là tên chế độ khoá cho người đọc (cùng chữ với log "chờ khoá": có quyền ghi | chỉ đọc).
func (w *Waiting) lockLabel() string {
	switch w.Lock {
	case "exclusive":
		return "có quyền ghi"
	case "shared":
		return "chỉ đọc"
	}
	return w.Lock
}
