// Package config định nghĩa schema cấu hình v1 của Bint (.bint/config.yml),
// giá trị mặc định, nạp theo lớp và kiểm tra hợp lệ.
//
// Thứ tự ghép lớp (lớp sau ghi đè lớp trước):
//
//	mặc định → cấu hình toàn cục (<UserConfigDir>/bint/config.yml)
//	         → cấu hình dự án (.bint/config.yml)
//	         → cấu hình cục bộ máy cá nhân (.bint/local.yml, không commit)
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"bint/internal/flow"
	"gopkg.in/yaml.v3"
)

// SchemaVersion là phiên bản schema cấu hình hiện hành.
const SchemaVersion = 1

// DefaultReviewReserveMinutes là phần của workflow.budget_minutes giữ cho review và một vòng sửa khi workflow.review_reserve_minutes = 0.
const DefaultReviewReserveMinutes = 25

// DefaultIdleTimeoutMinutes là workflow.idle_timeout_minutes khi khoá = 0.
const DefaultIdleTimeoutMinutes = 30

// IdleTimeout là trần im lặng hiệu dụng của một bước agent (0 = tắt).
func (w Workflow) IdleTimeout() time.Duration {
	switch {
	case w.IdleTimeoutMinutes < 0:
		return 0
	case w.IdleTimeoutMinutes == 0:
		return DefaultIdleTimeoutMinutes * time.Minute
	}
	return time.Duration(w.IdleTimeoutMinutes) * time.Minute
}

// DefaultGoalIdleTimeoutMinutes là trần im lặng của role goal khi người dùng chưa đặt idle_timeout_role_minutes.goal lẫn idle_timeout_minutes.
// Đo ở 20 lượt b-goal Codex (effort high) chạy xong ở dự án Conek_VOIP: khoảng im lặng dài nhất giữa hai dòng đầu ra của một lượt có median
// ~90 giây, p90 ~135 giây, tối đa 506 giây (8,4 phút, lúc suy luận đầu lượt); 20 phút gấp ~2,4 lần mức tối đa đó (thăm dò chạy song song b-feat
// nên máy tải nặng hơn lúc đo) mà vẫn bắt treo sớm hơn trần chung 30 phút.
const DefaultGoalIdleTimeoutMinutes = 20

// idleTimeoutNoRoles là các role không chạy bước agent của workflow (evolve, reflect, bint skill test, phiên tương tác): idle_timeout_role_minutes từ chối chúng.
var idleTimeoutNoRoles = []string{"evolver", "reflector", RoleSkillTester, MCPRoleInteractive}

// IdleTimeoutFor là trần im lặng hiệu dụng của một bước agent chạy ở role đó (0 = tắt). Thứ tự: idle_timeout_role_minutes[role] đặt tay (> 0 là số
// phút, -1 tắt, 0 dùng trần chung); không có khoá thì role goal dùng DefaultGoalIdleTimeoutMinutes khi idle_timeout_minutes còn để mặc định (0);
// còn lại dùng trần chung IdleTimeout.
func (w Workflow) IdleTimeoutFor(role string) time.Duration {
	d, _ := w.IdleTimeoutSource(role)
	return d
}

// IdleTimeoutSource như IdleTimeoutFor, kèm mô tả khoá đã quyết định trần (để thông báo dừng vì im lặng nêu đúng chỗ chỉnh).
func (w Workflow) IdleTimeoutSource(role string) (time.Duration, string) {
	if m, ok := w.IdleTimeoutRoleMinutes[role]; ok && m != 0 {
		key := fmt.Sprintf("workflow.idle_timeout_role_minutes.%s = %d", role, m)
		if m < 0 {
			return 0, key
		}
		return time.Duration(m) * time.Minute, key
	} else if !ok && role == flow.DefaultRole(flow.KindGoal) && w.IdleTimeoutMinutes == 0 {
		return DefaultGoalIdleTimeoutMinutes * time.Minute, fmt.Sprintf("mặc định %d phút của role goal; đổi bằng workflow.idle_timeout_role_minutes.goal", DefaultGoalIdleTimeoutMinutes)
	}
	key := fmt.Sprintf("workflow.idle_timeout_minutes = %d", w.IdleTimeoutMinutes)
	if w.IdleTimeoutMinutes == 0 {
		key = fmt.Sprintf("workflow.idle_timeout_minutes mặc định %d phút", DefaultIdleTimeoutMinutes)
	}
	return w.IdleTimeout(), key
}

// ExternalRetrySchedule là lịch chờ đã giải mã của workflow.external_retry (phần tử không đọc được hoặc <= 0 bị bỏ; Validate đã từ chối chúng).
func (w Workflow) ExternalRetrySchedule() []time.Duration {
	var out []time.Duration
	for _, s := range w.ExternalRetry {
		if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil && d > 0 {
			out = append(out, d)
		}
	}
	return out
}

const (
	DirName       = ".bint"
	FileName      = "config.yml"
	LocalFileName = "local.yml"
)

// KnownHarnesses là các harness mà schema v1 chấp nhận.
var KnownHarnesses = []string{"claude", "codex", "antigravity", "omp"}

// WorkflowNames là các workflow gốc (mục 6).
var WorkflowNames = []string{"b-do", "b-req", "b-feat", "b-review", "b-debug"}

var knowledgeKinds = []string{"rule", "fact", "pattern", "decision", "lesson", "warning"}

type Config struct {
	Version   int       `yaml:"version"`
	Project   Project   `yaml:"project"`
	State     State     `yaml:"state"`
	Harnesses Harnesses `yaml:"harnesses"`
	Roles     Roles     `yaml:"roles"`
	Context   Context   `yaml:"context"`
	Knowledge Knowledge `yaml:"knowledge"`
	Memory    Memory    `yaml:"memory"`
	Eval      Eval      `yaml:"eval"`
	Evolution Evolution `yaml:"evolution"`
	Workflow  Workflow  `yaml:"workflow"`
	Tasks     Tasks     `yaml:"tasks"`
	Limits    Limits    `yaml:"limits"`
	Security  Security  `yaml:"security"`
	UI        UI        `yaml:"ui"`
	MCP       MCP       `yaml:"mcp"`
	Iso       Iso       `yaml:"iso"`

	// contextBase: Context khi KHÔNG có strategy.yml (nil nếu không có strategy được áp).
	// Đo lường (eval) cần cấu hình gốc để nhánh không-strategy không bị strategy chi phối.
	contextBase *Context
}

// BaseContext trả về cấu hình ngữ cảnh chưa trộn strategy.yml (H1): nhánh đo `harness=off`
// và nhánh base của đề xuất phải chạy với giá trị gốc, chỉ tập strategy của nhánh mới được áp.
func (c Config) BaseContext() Context {
	if c.contextBase != nil {
		return *c.contextBase
	}
	return c.Context
}

type Project struct {
	Name string `yaml:"name"`
	Root string `yaml:"root"`
}

type State struct {
	// Dir là "auto" hoặc đường dẫn tuyệt đối tới thư mục trạng thái của repository này.
	Dir string `yaml:"dir"`
}

type Harnesses struct {
	Enabled []string `yaml:"enabled"`
	Default string   `yaml:"default"`
	// Tham số gọi harness khi Bint điều phối (bint run, bint eval). Claude Code dùng
	// workflow.agent / eval.agent (có quyền theo công cụ) và chỉ khai model theo role ở
	// đây; Codex, Antigravity và omp dùng các khoá dưới đây.
	Claude      ClaudeHarness `yaml:"claude"`
	Codex       HarnessAgent  `yaml:"codex"`
	Antigravity HarnessAgent  `yaml:"antigravity"`
	Omp         HarnessAgent  `yaml:"omp"`
}

// RoleNames là các role của workflow (thứ tự hiển thị).
var RoleNames = []string{"planner", "implementer", "reviewer", "evolver", "reflector"}

// RoleSkillTester là role của `bint skill test` (kiểm thử skill tuỳ biến): không phải role cố định nên đặt qua
// roles.skill-tester và harnesses.<h>.models.skill-tester (khoá Extra); chưa đặt thì theo role planner.
const RoleSkillTester = "skill-tester"

// RoleModels là model của từng role khi role đó chạy trên một harness. Rỗng = dùng
// model chung của harness (workflow.agent.model với Claude, harnesses.<h>.model với
// Codex/Antigravity), rồi mặc định của harness.
type RoleModels struct {
	Planner     string `yaml:"planner"`
	Implementer string `yaml:"implementer"`
	Reviewer    string `yaml:"reviewer"`
	Evolver     string `yaml:"evolver"`
	// Reflector rút bài học từ thất bại (bint evolve propose, mục E2); tách khỏi evolver
	// vì nó chỉ đọc bản tóm tắt và nên dùng model mạnh nhất.
	Reflector string `yaml:"reflector"`
	// Extra là model của role tuỳ biến do flow trong .bint/flows khai báo (khoá cùng cấp với role cố định).
	// yaml.v3 đưa khoá không khớp trường nào vào đây nên KnownFields không còn bắt lỗi gõ sai dưới models:
	// (bint doctor cảnh báo role không thuộc flow nào).
	Extra map[string]string `yaml:",inline"`
}

// For trả về model của role: trường cố định rồi Extra ("" nếu không đặt hoặc role lạ).
func (m RoleModels) For(role string) string {
	switch role {
	case "planner":
		return m.Planner
	case "implementer":
		return m.Implementer
	case "reviewer":
		return m.Reviewer
	case "evolver":
		return m.Evolver
	case "reflector":
		return m.Reflector
	}
	return m.Extra[role]
}

// RoleEfforts là mức suy luận (reasoning effort) của từng role khi role đó chạy trên một harness: cùng hình dạng với
// RoleModels (role cố định + Extra cho role tuỳ biến như goal) nên dùng chung kiểu. Rỗng = Bint không truyền gì, harness
// tự quyết theo cấu hình của chính nó (vd. model_reasoning_effort trong ~/.codex/config.toml).
type RoleEfforts = RoleModels

// EffortLevels là các mức effort mỗi harness nhận được, đo bằng CLI thật (không có mục = Bint chưa biết cách truyền).
//   - claude: `claude --effort <low|medium|high|xhigh|max>` (claude --help, 2.1.x).
//   - codex: `-c model_reasoning_effort="<v>"`; codex-cli 0.172 nhận minimal|low|medium|high|xhigh (giá trị lạ bị máy chủ từ chối).
//     Tập này là phần CLI nhận; mức dùng được còn phụ thuộc model: model không hỗ trợ một mức thì máy chủ có thể từ chối lượt
//     chạy, Bint không kiểm trước.
//   - antigravity: `agy --effort <low|medium|high|xhigh|max>` (agy --help, 1.5.x).
//   - omp: chưa có cách truyền đã kiểm chứng; `bint doctor` cảnh báo khi đặt (dùng extra_args nếu cần).
var EffortLevels = map[string][]string{
	"claude":      {"low", "medium", "high", "xhigh", "max"},
	"codex":       {"minimal", "low", "medium", "high", "xhigh"},
	"antigravity": {"low", "medium", "high", "xhigh", "max"},
}

// EffortSupported cho biết Bint truyền được effort cho harness.
func EffortSupported(harness string) bool { return len(EffortLevels[harness]) > 0 }

// Efforts trả về bảng effort theo role của harness name.
func (h Harnesses) Efforts(name string) RoleEfforts {
	switch name {
	case "claude":
		return h.Claude.Efforts
	case "codex":
		return h.Codex.Efforts
	case "antigravity":
		return h.Antigravity.Efforts
	case "omp":
		return h.Omp.Efforts
	}
	return RoleEfforts{}
}

// ClaudeHarness là phần cấu hình riêng của Claude Code dưới harnesses.claude.
type ClaudeHarness struct {
	Models RoleModels `yaml:"models"`
	// Efforts: mức suy luận theo role (xem RoleEfforts); rỗng = để Claude Code tự quyết.
	Efforts RoleEfforts `yaml:"efforts"`
	// Pricing: giá theo model (khoá = id model, ví dụ claude-sonnet-5-5) ghi đè bảng giá dựng sẵn khi tính chi phí bước
	// chạy bằng subagent của driver session (docs/isolation-subagent-plan.md mục 6.6). Rỗng = chỉ dùng bảng dựng sẵn.
	Pricing map[string]ModelPrice `yaml:"pricing"`
	// Profile là tên profile `bint iso` mà bước bint run / lượt bint eval của Claude chạy trong ("" = không dùng
	// profile, docs/iso-plan.md mục 5.7). Nên đặt ở cấu hình toàn cục hoặc local.yml (tên profile là của máy).
	Profile string `yaml:"profile"`
}

// ModelPrice là giá một model, USD cho mỗi triệu token. Giá cache để 0 thì suy từ giá input (ghi bộ nhớ đệm 1,25 lần,
// đọc 0,1 lần); đặt rõ khi model có tỉ lệ khác.
type ModelPrice struct {
	InputUSDPerMTok      float64 `yaml:"input_usd_per_mtok"`
	OutputUSDPerMTok     float64 `yaml:"output_usd_per_mtok"`
	CacheWriteUSDPerMTok float64 `yaml:"cache_write_usd_per_mtok"`
	CacheReadUSDPerMTok  float64 `yaml:"cache_read_usd_per_mtok"`
}

// Models trả về bảng model theo role của harness name.
func (h Harnesses) Models(name string) RoleModels {
	switch name {
	case "claude":
		return h.Claude.Models
	case "codex":
		return h.Codex.Models
	case "antigravity":
		return h.Antigravity.Models
	case "omp":
		return h.Omp.Models
	}
	return RoleModels{}
}

// HarnessAgent là tham số gọi một harness không phải Claude Code.
type HarnessAgent struct {
	// Binary: đường dẫn chương trình (rỗng = tìm trong PATH).
	Binary string `yaml:"binary"`
	// Model: null = mặc định của harness.
	Model     *string  `yaml:"model"`
	ExtraArgs []string `yaml:"extra_args"`
	// Models: model theo role (ưu tiên hơn Model).
	Models RoleModels `yaml:"models"`
	// Efforts: mức suy luận theo role (xem RoleEfforts); rỗng = để harness tự quyết. omp chưa hỗ trợ (bint doctor cảnh báo).
	Efforts RoleEfforts `yaml:"efforts"`
	// Profile là tên profile `bint iso` (cùng tool) mà bint run / bint eval chạy harness trong ("" = không dùng
	// profile). Antigravity và omp chưa hỗ trợ profile: Validate bắt buộc rỗng.
	Profile string `yaml:"profile"`
}

// ProfileFor trả tên profile `bint iso` đã cấu hình cho harness name ("" = không dùng profile).
func (h Harnesses) ProfileFor(name string) string {
	switch name {
	case "claude":
		return h.Claude.Profile
	case "codex":
		return h.Codex.Profile
	case "antigravity":
		return h.Antigravity.Profile
	case "omp":
		return h.Omp.Profile
	}
	return ""
}

// ProfileNameRE là mẫu tên profile; bản chép của iso.ValidName (iso import config nên không dùng chung được, test so hai bản).
var ProfileNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidProfileName kiểm tên profile: ProfileNameRE, không phải "." hay "..".
func ValidProfileName(s string) bool { return s != "." && s != ".." && ProfileNameRE.MatchString(s) }

// Agent trả về tham số của harness h (rỗng với claude).
func (h Harnesses) Agent(name string) HarnessAgent {
	switch name {
	case "codex":
		return h.Codex
	case "antigravity":
		return h.Antigravity
	case "omp":
		return h.Omp
	}
	return HarnessAgent{}
}

type Roles struct {
	Planner     string `yaml:"planner"`
	Implementer string `yaml:"implementer"`
	Reviewer    string `yaml:"reviewer"`
	Evolver     string `yaml:"evolver"`
	Reflector   string `yaml:"reflector"`
	// Extra là harness của role tuỳ biến do flow trong .bint/flows khai báo (xem RoleModels.Extra).
	Extra map[string]string `yaml:",inline"`
}

// For trả về harness cấu hình cho role: trường cố định rồi Extra ("" nếu không đặt hoặc role lạ).
func (r Roles) For(role string) string {
	switch role {
	case "planner":
		return r.Planner
	case "implementer":
		return r.Implementer
	case "reviewer":
		return r.Reviewer
	case "evolver":
		return r.Evolver
	case "reflector":
		return r.Reflector
	}
	return r.Extra[role]
}

type Context struct {
	MaxTokens  int              `yaml:"max_tokens"`
	Interfaces ContextInterface `yaml:"interfaces"`
	Retrieval  Retrieval        `yaml:"retrieval"`
	Freshness  Freshness        `yaml:"freshness"`
	// PathMaxItems giới hạn số mục được chèn cho một lần truy xuất theo đường dẫn.
	PathMaxItems int `yaml:"path_max_items"`
	// PathHookTimeoutMS: hook chèn theo đường dẫn quá hạn thì bỏ qua, không chặn agent.
	PathHookTimeoutMS int `yaml:"path_hook_timeout_ms"`
	// Lessons: thư viện bài học từ thất bại (mục E5), có ngân sách token riêng.
	Lessons Lessons `yaml:"lessons"`
	// History: công cụ MCP lịch sử theo tệp (history_for_paths, run_get); tắt mặc định (mục B4).
	History History `yaml:"history"`
}

// Khoảng giá trị của context.history.max_runs.
const MaxHistoryRuns = 50

// History cấu hình công cụ MCP lịch sử lượt chạy theo đường dẫn.
type History struct {
	// Enabled: bật hai công cụ history_for_paths và run_get trong bint mcp serve (không áp cho chế độ đánh giá).
	Enabled bool `yaml:"enabled"`
	// MaxRuns: số lượt chạy mặc định history_for_paths trả về (1..50).
	MaxRuns int `yaml:"max_runs"`
}

// Lessons cấu hình cách chèn bài học từ thất bại vào ngữ cảnh.
type Lessons struct {
	// GlobalK: số bài học chung (scope global) luôn được chèn mỗi lượt; 0 = không chèn.
	GlobalK int `yaml:"global_k"`
	// MaxTokens: ngân sách token của toàn bộ phần bài học, tách khỏi ngân sách tri thức;
	// 0 = tắt phần bài học.
	MaxTokens int `yaml:"max_tokens"`
}

type ContextInterface struct {
	MCP       bool `yaml:"mcp"`
	PathHooks bool `yaml:"path_hooks"`
	CLI       bool `yaml:"cli"`
}

type Retrieval struct {
	Lexical    bool `yaml:"lexical"`
	Structural bool `yaml:"structural"`
	Semantic   bool `yaml:"semantic"`
}

type Freshness struct {
	VerifyChangedSources bool   `yaml:"verify_changed_sources"`
	Fingerprint          string `yaml:"fingerprint"`
}

type Knowledge struct {
	RequireHumanApprovalFor []string `yaml:"require_human_approval_for"`
	// AgentsMDMaxItems giới hạn số mục tri thức trong khối Bint của AGENTS.md (mục 8.5).
	AgentsMDMaxItems int `yaml:"agents_md_max_items"`
	// StaleDeprecateDays: mục stale quá số ngày này mà chưa được xác thực lại thì
	// được đề xuất chuyển sang deprecated (mục 8.4); Bint không tự chuyển.
	StaleDeprecateDays int `yaml:"stale_deprecate_days"`
}

type Memory struct {
	Enabled       bool   `yaml:"enabled"`
	Scope         string `yaml:"scope"`
	RetentionDays int    `yaml:"retention_days"`
}

type Eval struct {
	TestCommand  *string `yaml:"test_command"`
	SetupCommand *string `yaml:"setup_command"`
	// Suggested* do `bint init` phát hiện; chỉ là đề xuất, Bint không bao giờ chạy
	// chúng cho tới khi người dùng chép sang test_command/setup_command.
	SuggestedTestCommand  *string  `yaml:"suggested_test_command,omitempty"`
	SuggestedSetupCommand *string  `yaml:"suggested_setup_command,omitempty"`
	Repeats               int      `yaml:"repeats"`
	Arms                  []string `yaml:"arms"`
	LeakageMode           string   `yaml:"leakage_mode"`
	BudgetUSD             *float64 `yaml:"budget_usd"`
	// PriorRunUSD: chi phí tiên nghiệm mỗi lượt khi chưa có lịch sử đo được (lượt đầu của
	// đợt đầu tiên). Chọn thận trọng ($0,50) để lượt đầu không chạy lọt ngân sách nhỏ; từ
	// khi có lượt thật thì dùng chi phí đo được. 0 = tắt (không chặn lượt đầu).
	PriorRunUSD float64 `yaml:"prior_run_usd"`
	// Kho đệm commit gốc (<eval-work>/bases). Mặc định dọn khi mọi lượt dùng base đã xong.
	// KeepBases giữ kho giữa các đợt (nhanh hơn, tốn đĩa: ~60 MB/base trên monorepo).
	KeepBases bool `yaml:"keep_bases"`
	// BaseCacheMaxMB: khi KeepBases, trần tổng dung lượng kho đệm (xoá kho dùng lâu nhất
	// trước); 0 = không giới hạn.
	BaseCacheMaxMB int `yaml:"base_cache_max_mb"`
	// BaseDepth: số commit nạp cho kho đệm; 0 = đầy đủ lịch sử (mặc định, để số liệu so
	// sánh được với các đợt cũ). > 0 nạp nông, nhỏ hơn nhiều nhưng agent mất `git log` sâu.
	BaseDepth int `yaml:"base_depth"`
	// MinFreeMB: dung lượng trống tối thiểu còn lại sau khi tạo một kho đệm; thiếu thì dừng
	// có thông báo thay vì làm đầy đĩa giữa đợt chạy.
	MinFreeMB int `yaml:"min_free_mb"`
	// Harness dùng để chạy tác vụ đánh giá (claude | codex | antigravity | omp).
	Harness        string `yaml:"harness"`
	TimeoutMinutes int    `yaml:"timeout_minutes"`
	MinimalContext string `yaml:"minimal_context"`
	// MinimalSource: "knowledge" = AGENTS.md của nhánh minimal dựng từ tri thức
	// (P2); "file" = dùng tệp viết tay minimal_context (P1).
	MinimalSource string `yaml:"minimal_source"`
	// MinimalIncludeCandidates đưa cả mục chưa duyệt vào nhánh minimal (luôn bật với
	// ảnh chụp tri thức do `bint eval bootstrap` sinh).
	MinimalIncludeCandidates bool      `yaml:"minimal_include_candidates"`
	Agent                    EvalAgent `yaml:"agent"`
	Mine                     EvalMine  `yaml:"mine"`
}

// EvalAgent là tham số gọi harness khi chạy đánh giá.
type EvalAgent struct {
	Model          *string  `yaml:"model"`
	PermissionMode string   `yaml:"permission_mode"`
	AllowedTools   []string `yaml:"allowed_tools"`
	SettingSources string   `yaml:"setting_sources"`
	ExtraArgs      []string `yaml:"extra_args"`
}

// EvalMine là tiêu chí chọn commit làm tác vụ đánh giá (mục 12.2).
type EvalMine struct {
	MaxCommits      int      `yaml:"max_commits"`
	MinSourceLines  int      `yaml:"min_source_lines"`
	MaxSourceLines  int      `yaml:"max_source_lines"`
	MaxFiles        int      `yaml:"max_files"`
	MinMessageChars int      `yaml:"min_message_chars"`
	TestPatterns    []string `yaml:"test_patterns"`
	IgnorePatterns  []string `yaml:"ignore_patterns"`
}

// Limits là giới hạn vận hành (mục 5).
type Limits struct {
	PerRun PerRunLimits `yaml:"per_run"`
	// Workflows ghi đè per_run cho từng workflow (b-do, b-req, b-feat, b-review).
	// Với b-do, giới hạn áp cho tổng mọi bước của một lượt điều phối.
	Workflows      map[string]PerRunLimits `yaml:"workflows"`
	ProtectedPaths []string                `yaml:"protected_paths"`
}

// ForWorkflow trả về giới hạn của một workflow: giá trị riêng nếu có, không thì per_run.
func (l Limits) ForWorkflow(name string) PerRunLimits {
	out := l.PerRun
	if w, ok := l.Workflows[name]; ok {
		if w.MaxCostUSD != nil {
			out.MaxCostUSD = w.MaxCostUSD
		}
		if w.MaxTurns != nil {
			out.MaxTurns = w.MaxTurns
		}
	}
	return out
}

// Tasks cấu hình nơi lưu phiếu tác vụ.
type Tasks struct {
	// Ledger: git (mặc định) = bản chiếu bền của phiếu nằm trong cây làm việc ở `.bint/tasks/<ID>/`, commit cùng mã và
	// tự nhập sau git pull/merge; local = chỉ thư mục trạng thái cục bộ (không đọc, không ghi `.bint/tasks`).
	Ledger string `yaml:"ledger"`
}

// Giá trị của tasks.ledger.
const (
	LedgerGit   = "git"
	LedgerLocal = "local"
)

// LedgerModes là các giá trị hợp lệ của tasks.ledger.
var LedgerModes = []string{LedgerGit, LedgerLocal}

// Workflow cấu hình các workflow gốc do Bint điều phối (`bint run`, mục 6).
type Workflow struct {
	// MaxReviewRounds: số vòng SỬA tối đa sau review của b-do (b-review đòi sửa → b-feat chạy lại) trước khi dừng chờ người; n vòng sửa
	// nghĩa là tối đa n+1 vòng review. Hết vòng, người chọn chấp nhận / cho sửa thêm một vòng / huỷ (bint run resume --accept | --fix-round).
	// Review còn đang hội tụ (số phát hiện nghiêm trọng giảm hẳn so với vòng trước) thì vòng sửa tiếp tục ngoài n, tới trần 2n (+ vòng người
	// cho thêm); review không giảm thì dừng ngay như cũ.
	MaxReviewRounds int `yaml:"max_review_rounds"`
	// FastPath bật việc Bint TỰ chọn đường nhanh của b-do cho yêu cầu ngắn, mơ hồ, rủi ro thấp: bỏ b-req, một phiên b-feat, cổng
	// kiểm chứng, đúng một vòng b-review (còn phát hiện nghiêm trọng thì một vòng sửa nối tiếp phiên rồi finalize, không review lại).
	// Mặc định false: Classify không tự chọn đường nhanh (yêu cầu mơ hồ đi b-req; việc nhỏ hay yêu cầu ngắn nêu rõ chỗ sửa có thể bỏ b-req); người dùng chủ động chọn đường nhanh bằng `bint run b-do --fast` (hoặc `bint task new
	// --fast`, skill /b-do-fast), độc lập với khoá này.
	FastPath bool `yaml:"fast_path"`
	// SmallPlanMaxFiles là ngưỡng "kế hoạch nhỏ" của b-do: sau b-req, kế hoạch chỉ là nhỏ (b-feat chạy ngay, không dừng chờ người)
	// khi số tệp liệt kê trong plan.md và số nhóm của `## Bề mặt bị ảnh hưởng` đều không quá ngưỡng này (và các điều kiện khác của
	// cổng cỡ kế hoạch đều đạt). 0 = không kế hoạch nào là nhỏ (luôn dừng chờ người sau b-req).
	SmallPlanMaxFiles int `yaml:"small_plan_max_files"`
	// TimeoutMinutes giới hạn thời gian mỗi bước agent.
	TimeoutMinutes int `yaml:"timeout_minutes"`
	// SliceTimeoutMinutes là trần thời gian của MỘT lát khi b-do chạy kế hoạch lớn theo lát mỏng (mỗi nhóm `## Bề mặt bị ảnh hưởng` là một
	// lượt b-feat riêng; thời gian agent của lát là min(timeout_minutes, khoá này)). Lát quá trần được giữ cây và tác vụ blocked chờ người (resume --slice keep|discard|more). 0 = tắt lát
	// mỏng (kế hoạch lớn chạy một b-feat như trước).
	SliceTimeoutMinutes int `yaml:"slice_timeout_minutes"`
	// Slicing chọn khi nào b-do chia kế hoạch lớn thành lát mỏng: auto (theo dòng `Chia lát:` của `## Chiến lược thực thi` trong plan.md;
	// plan không ghi thì không chia) | off (không bao giờ; tác vụ đang chia lát thì thôi chia) | always (như hành vi cũ, không cần plan chọn).
	// Chia lát còn cần slice_timeout_minutes > 0.
	Slicing string `yaml:"slicing"`
	// GoalCheck chọn khi nào b-do chạy b-goal (kiểm tra mục tiêu độc lập): auto (theo dòng `Kiểm tra mục tiêu độc lập (b-goal):` trong plan.md;
	// plan không ghi thì chạy như cũ) | off (không bao giờ) | always (như hành vi cũ). `--fast` bỏ cả hai.
	GoalCheck string `yaml:"goal_check"`
	// Variant chọn luồng b-do cho tác vụ MỚI (chốt một lần vào classification.variant): bprime (mặc định, luồng B′: b-req chỉ hỏi khi
	// thiếu đặc tả và chỉ ghi danh sách "xong là gì" ngắn) | classic (luồng cũ, chỉ để chọn lui).
	Variant string `yaml:"variant"`
	// ProbeCatalog (luồng B′) là tệp danh mục loại đầu vào, đường dẫn tương đối gốc repo (ví dụ danh sách quy tắc của một công cụ quét bí mật): đề bài
	// thăm dò chép nó và đòi phủ từng mục hoặc ghi lý do loại trừ. Nguồn thông tin ngoài model, vì thước đo cùng model viết bỏ sót cùng loại với mã
	// (đợt 7: PEM). Rỗng = không dùng.
	ProbeCatalog string `yaml:"probe_catalog"`
	// ProbeConfirm (luồng B′): true = sau khi thăm dò được đóng băng, dừng chờ người xem dòng `Loại đầu vào:` và bổ sung loại còn thiếu.
	ProbeConfirm bool `yaml:"probe_confirm"`
	// BudgetMinutes (luồng B′) là trần tổng thời gian các lượt b-feat trong một lần chạy b-do; Bint trừ sẵn ReviewReserveMinutes cho review và một
	// vòng sửa, nên lượt b-feat bị rút trần khi gần hết (đợt 6–7: trần ngoài cắt trước review). 0 = tắt.
	BudgetMinutes int `yaml:"budget_minutes"`
	// ReviewReserveMinutes là phần của BudgetMinutes giữ cho review và một vòng sửa; 0 = mặc định 25 phút (để trống trong mẫu cấu hình để binary cũ
	// vẫn đọc được .bint/config.yml).
	ReviewReserveMinutes int `yaml:"review_reserve_minutes"`
	// MaxDiffLines là trần số dòng thêm+xoá (git diff --numstat, bỏ tệp kiểm tra mục tiêu đóng băng) trên tệp của tác vụ: của mỗi lát so với điểm
	// xanh, hoặc của phần b-feat đã làm so với mốc tác vụ khi không chia lát. Vượt sau một bước b-feat thì coi như kiểm chứng không qua. 0 = tắt.
	MaxDiffLines int `yaml:"max_diff_lines"`
	// VerifyTimeoutMinutes giới hạn thời gian lệnh kiểm chứng của phiếu tác vụ.
	VerifyTimeoutMinutes int `yaml:"verify_timeout_minutes"`
	// IdleTimeoutMinutes dừng một bước agent khi harness không có đầu ra trong số phút này (treo), thay vì chờ hết timeout_minutes; bước dừng kiểu
	// này nối tiếp được khi resume. 0 = mặc định DefaultIdleTimeoutMinutes, -1 = tắt. Phải lớn hơn lệnh công cụ dài nhất agent hay chạy (go test).
	IdleTimeoutMinutes int `yaml:"idle_timeout_minutes"`
	// IdleTimeoutRoleMinutes là trần im lặng riêng theo role (vd. goal: 25), thắng IdleTimeoutMinutes cho role đó: 0 = dùng trần chung, -1 = tắt
	// cho role đó. Mặc định rỗng; không có khoá thì role goal dùng DefaultGoalIdleTimeoutMinutes khi IdleTimeoutMinutes còn 0, role khác dùng
	// trần chung. Chỉ áp cho role của bước workflow (không áp evolver, reflector, skill-tester); lớp cấu hình sau ghép theo từng khoá.
	IdleTimeoutRoleMinutes map[string]int `yaml:"idle_timeout_role_minutes"`
	// ExternalRetry là lịch chờ (chuỗi thời lượng Go, ví dụ "30s", "2m") giữa các lần Bint tự nối tiếp phiên cũ khi một bước dừng vì lỗi ngoại cảnh
	// (5xx/529 quá tải, hạn mức, mất kết nối, harness chết) mà nối tiếp được: phần tử thứ N là thời gian chờ trước lần tự thử thứ N. Danh sách rỗng = tắt.
	ExternalRetry []string `yaml:"external_retry"`
	// Isolation chọn nơi tác vụ chạy, một lần lúc lập phiếu: auto | shared | worktree
	// (docs/isolation-subagent-plan.md mục 5.1).
	Isolation string `yaml:"isolation"`
	// Driver chọn ai chạy các bước của tác vụ mới: process (`bint run` tự gọi harness) | session (phiên đang mở
	// chạy bước bằng subagent qua `bint run next/complete`); docs/isolation-subagent-plan.md mục 6.
	Driver string `yaml:"driver"`
	// Commit chọn Bint có tự commit thay đổi của tác vụ khi tác vụ hoàn thành (done) không: auto (mặc định) | off. Chọn một lần lúc lập phiếu
	// và ghi vào phiếu (task.Classification.Commit); phiếu đã lập trước đó (trường rỗng) không bị commit.
	Commit string `yaml:"commit"`
	// PreexistingRed: cổng done gặp test đỏ cả ở mốc tác vụ (đỏ sẵn, vẫn đỏ khi chạy lại tuần tự lúc máy rảnh): "" hoặc ask = chờ người
	// quyết; accept = cho done khi tác vụ không đổi tệp nào trong gói của các test đó (ghi chú rõ). Khoá bật tay: mẫu chỉ ghi chú thích.
	PreexistingRed string           `yaml:"preexisting_red"`
	Worktree       WorkflowWorktree `yaml:"worktree"`
	Agent          WorkflowAgent    `yaml:"agent"`
	// Verify chọn phạm vi lệnh kiểm chứng ở vòng kiểm chứng của tác vụ (sau bước implement).
	Verify WorkflowVerify `yaml:"verify"`
	// Perf là cổng hồi quy hiệu năng tuỳ chọn (Command rỗng = tắt).
	Perf WorkflowPerf `yaml:"perf"`
	// UIPreview là bước Bint chụp giao diện sau b-feat (docs/b-ui-plan.md mục 7).
	UIPreview WorkflowUIPreview `yaml:"ui_preview"`
}

// Chế độ của workflow.ui_preview.mode.
const (
	UIPreviewAuto = "auto"
	UIPreviewOff  = "off"
)

// WorkflowUIPreview cấu hình bước chụp giao diện: sau b-feat cuối, khi tác vụ sửa tệp giao diện, Bint (không phải agent) chụp toàn trang
// ở mỗi độ rộng bằng Chrome/Edge/Chromium của máy và đo tràn ngang; ảnh vào đề bài b-review và vòng sửa, tràn ngang coi như kiểm chứng
// không qua. URL rỗng: chụp các tệp .html (tài liệu đầy đủ) tác vụ đã sửa qua file://; có URL: chụp URL+Routes, Command (nếu có) chạy
// app trước rồi tắt sau khi chụp. Không có trình duyệt hay app không lên thì bỏ bước kèm ghi chú, không chặn.
type WorkflowUIPreview struct {
	Mode    string   `yaml:"mode"`
	Command string   `yaml:"command"`
	URL     string   `yaml:"url"`
	Routes  []string `yaml:"routes"`
	Widths  []int    `yaml:"widths"`
	Browser string   `yaml:"browser"`
}

// WorkflowPerf cấu hình cổng hồi quy hiệu năng: Bint đo Command trước b-feat đầu tiên (mốc) và sau mỗi b-feat (nhỏ nhất của 3 lần);
// chậm hơn mốc quá MaxSlowdown lần (và quá sàn nhiễu 0,1 giây) hoặc lệnh thoát khác 0 thì coi như kiểm chứng không qua.
type WorkflowPerf struct {
	Command     string  `yaml:"command"`
	MaxSlowdown float64 `yaml:"max_slowdown"`
}

// WorkflowVerify cấu hình kiểm chứng của tác vụ. Mọi lần chạy test (kiểm chứng sau b-feat, kiểm hẹp, kiểm nền, cổng done, bint task verify) chạy
// các test bị ảnh hưởng do bgraph chọn so với mốc tác vụ; verify.command của phiếu chỉ chạy khi bgraph đòi chạy cả bộ (kèm lý do).
type WorkflowVerify struct {
	// BintConfigFull: true (mặc định) thì thay đổi trong .bint/** là thay đổi như mọi tệp khác (bgraph thường nới vì không ai tham chiếu);
	// false thì bỏ .bint/** khỏi tập thay đổi.
	BintConfigFull bool `yaml:"bint_config_full"`
	// AffectedCommand: lệnh chạy một danh sách tệp test ({test_files}/{test_dirs}), chỉ dùng khi bgraph không dựng được lệnh cho các tệp đó
	// (ví dụ kiểm tra mục tiêu viết bằng shell). Rỗng thì chạy verify.command của phiếu.
	AffectedCommand string `yaml:"affected_command"`
	// RunnerArgs: tham số thêm vào lệnh chạy test do bgraph dựng, theo runner của lệnh (go, pytest, django, cargo, dotnet, maven, gradle,
	// vitest, jest, phpunit, pest, rspec, minitest…). Lệnh chọn lọc của bgraph không mang cờ của verify.command (`-timeout`, `--runInBand`, `-n auto`…), nên kiểm hẹp và
	// kiểm rộng có thể chạy khác nhau. Runner go không có khoá thì Bint tự chép cờ từ verify.command khi đó là `go test …` thuần; đặt
	// `go: []` để tắt việc đó.
	// Monorepo: khoá `<runner>@<thư mục project>` (vd. `go@server`, `vitest@apps/web`; thư mục là project của lệnh bgraph dựng, tương đối gốc
	// repo) chỉ áp cho lệnh của project đó và thắng khoá `<runner>`.
	RunnerArgs map[string][]string `yaml:"runner_args"`
	// RunnerEnv: biến môi trường (KEY=VALUE) đặt cho lệnh chạy test do bgraph dựng, cùng khoá với RunnerArgs (vd. go: ["CGO_ENABLED=0"]).
	// Cả RunnerArgs lẫn RunnerEnv đều được chuyển cho bgraph: lớp dynamic ghi từng test với chúng và chỉ dùng bản ghi khi chúng không đổi.
	RunnerEnv map[string][]string `yaml:"runner_env"`
	// Dynamic: lớp dynamic của bgraph (bản ghi theo từng test thu hẹp thêm các đơn vị bị nới, xem docs/dynamic-layer.md của bgraph): auto hoặc
	// rỗng (mặc định) theo `[dynamic_layer] ecosystems` của bgraph.toml; on bật cho mọi hệ sinh thái có lớp dynamic; off tắt kể cả khi bgraph.toml bật.
	// Lớp này chỉ thu hẹp khi đã có bản ghi (`bgraph record`).
	Dynamic string `yaml:"dynamic,omitempty"`
	// DynamicRecord: làm mới bản ghi của lớp dynamic ngầm (`bint test record --if-stale` tách khỏi lần chọn test): auto hoặc rỗng (mặc định) tự
	// ghi khi lớp dynamic bật (dynamic: on, hoặc bgraph.toml bật mà chưa có bản ghi, hoặc đã có bản ghi của hệ sinh thái đó) và bản ghi thiếu/cũ:
	// mỗi khi HEAD của cây chính đổi (kể cả ngay sau commit của Bint), không thì tối đa vài giờ một lần; chỉ khi cây làm việc chính sạch;
	// off không bao giờ tự ghi (vẫn có `bint test record` tay).
	DynamicRecord string `yaml:"dynamic_record,omitempty"`
	// Scope, SuggestedAffectedCommand, Done: khoá của bộ chọn cũ, đã bỏ. Còn đọc được để cấu hình cũ nạp không lỗi; Bint không dùng
	// (DeprecatedVerifyKeys liệt kê khoá còn đặt).
	Scope                    string  `yaml:"scope,omitempty"`
	SuggestedAffectedCommand *string `yaml:"suggested_affected_command,omitempty"`
	Done                     string  `yaml:"done,omitempty"`
}

// Giá trị của workflow.verify.dynamic.
const (
	VerifyDynamicAuto = "auto" // theo bgraph.toml [dynamic_layer]; rỗng cũng là auto
	VerifyDynamicOn   = "on"
	VerifyDynamicOff  = "off"
)

// DeprecatedVerifyKeys trả các khoá đã bỏ của workflow.verify còn đặt trong cấu hình.
func (v WorkflowVerify) DeprecatedVerifyKeys() []string {
	var out []string
	if v.Scope != "" {
		out = append(out, "workflow.verify.scope")
	}
	if v.SuggestedAffectedCommand != nil {
		out = append(out, "workflow.verify.suggested_affected_command")
	}
	if v.Done != "" {
		out = append(out, "workflow.verify.done")
	}
	return out
}

// Giá trị của workflow.slicing và workflow.goal_check.
const (
	GateAuto   = "auto"   // theo plan.md của tác vụ
	GateOff    = "off"    // không bao giờ
	GateAlways = "always" // luôn (hành vi cũ)
)

// Giá trị của workflow.variant.
const (
	VariantClassic = "classic"
	VariantBPrime  = "bprime"
)

// Variants là các giá trị hợp lệ của workflow.variant.
var Variants = []string{VariantClassic, VariantBPrime}

// GateModes là các giá trị hợp lệ của workflow.slicing và workflow.goal_check.
var GateModes = []string{GateAuto, GateOff, GateAlways}

// Giá trị của workflow.isolation.
const (
	IsolationAuto     = "auto"     // sửa thẳng trên cây đang làm; vào worktree riêng khi cây đó đang có tác vụ khác
	IsolationShared   = "shared"   // luôn sửa thẳng trên cây đang làm
	IsolationWorktree = "worktree" // luôn chạy trong worktree riêng của tác vụ
)

// Giá trị của workflow.preexisting_red.
const (
	PreexistingAsk    = "ask"
	PreexistingAccept = "accept"
)

// IsolationModes là các giá trị hợp lệ của workflow.isolation.
var IsolationModes = []string{IsolationAuto, IsolationShared, IsolationWorktree}

// Giá trị của workflow.driver.
const (
	DriverProcess = "process" // `bint run` chạy từng bước bằng một tiến trình harness riêng (mặc định)
	DriverSession = "session" // phiên orchestrator chạy từng bước bằng subagent: bint run next → Agent → bint run complete
)

// DriverModes là các giá trị hợp lệ của workflow.driver.
var DriverModes = []string{DriverProcess, DriverSession}

// Giá trị của workflow.commit.
const (
	CommitAuto = "auto" // Bint commit các tệp của tác vụ khi tác vụ done (mặc định)
	CommitOff  = "off"  // Bint không commit: thay đổi để chưa commit trên cây
)

// CommitModes là các giá trị hợp lệ của workflow.commit.
var CommitModes = []string{CommitAuto, CommitOff}

// WorkflowWorktree cấu hình worktree riêng của tác vụ (workflow.isolation: worktree, hoặc auto khi chạy song song).
type WorkflowWorktree struct {
	// Copy là các mẫu glob (tương đối với gốc repo) của tệp cần chép từ cây gốc vào worktree, thường là tệp bị
	// gitignore như .env.
	Copy []string `yaml:"copy"`
	// SetupCommand chạy trong worktree mới tạo (vd. npm ci); lỗi thì tác vụ failed. Rỗng = không chạy.
	SetupCommand string `yaml:"setup_command"`
	// Regenerate khai báo tệp sinh tự động và lệnh sinh lại chúng. Khi đưa về (bint task land) mà xung đột thật chỉ
	// nằm ở tệp khớp Paths, Bint giữ bản ở cây gốc cho các tệp đó, đưa phần còn lại về rồi chạy Command ở cây gốc
	// (security.require_approval_for_commands bật, mặc định: chỉ nhắc lệnh, không tự chạy). Khoá bật tay: mẫu chỉ
	// ghi chú thích để binary cũ vẫn nạp được cấu hình.
	Regenerate []WorktreeRegenerate `yaml:"regenerate"`
}

// WorktreeRegenerate là một nhóm tệp sinh tự động cùng lệnh sinh lại chúng (workflow.worktree.regenerate).
type WorktreeRegenerate struct {
	// Paths là glob (tương đối với gốc repo) của tệp sinh, ví dụ ["gen/**", "testdata/golden.json"].
	Paths []string `yaml:"paths"`
	// Command chạy bằng shell ở cây gốc, ví dụ "make gen".
	Command string `yaml:"command"`
}

// WorkflowAgent là tham số gọi harness cho các bước workflow.
type WorkflowAgent struct {
	Model          *string `yaml:"model"`
	PermissionMode string  `yaml:"permission_mode"`
	// AllowedTools cho bước có quyền ghi (b-feat). Monitor (theo dõi lệnh chạy nền) và TaskStop (dừng nó) đi kèm Bash:
	// hook PreToolUse của Bint coi lệnh của Monitor như lệnh shell (guardrail, chặn test diện rộng, rào worktree).
	AllowedTools []string `yaml:"allowed_tools"`
	// ReadonlyTools cho bước chỉ đọc (b-req, b-review); công cụ sửa tệp bị cấm thêm
	// bằng --disallowedTools.
	ReadonlyTools  []string `yaml:"readonly_tools"`
	SettingSources string   `yaml:"setting_sources"`
	ExtraArgs      []string `yaml:"extra_args"`
}

type PerRunLimits struct {
	MaxCostUSD *float64 `yaml:"max_cost_usd"`
	MaxTurns   *int     `yaml:"max_turns"`
}

type Evolution struct {
	Enabled bool   `yaml:"enabled"`
	Mode    string `yaml:"mode"`
	// Execution: manual (người gọi bint evolve) | deferred (Bint đánh dấu yêu cầu tiến hoá và
	// xử lý ở lần gọi CLI phù hợp tiếp theo, mục 13.4). Managed (tiến trình nền) chưa có.
	Execution  string              `yaml:"execution"`
	Deferred   EvolutionDeferred   `yaml:"deferred"`
	Trigger    EvolutionTrigger    `yaml:"trigger"`
	Evaluation EvolutionEvaluation `yaml:"evaluation"`
	Adoption   EvolutionAdoption   `yaml:"adoption"`
}

type EvolutionDeferred struct {
	// MaxPerRun: số yêu cầu xử lý tối đa mỗi lần gọi CLI.
	MaxPerRun int `yaml:"max_per_run"`
	// BudgetUSD: ngân sách agent evolver cho yêu cầu cần mô hình khi xử lý tự động; null =
	// chỉ xử lý yêu cầu không cần mô hình (loại bỏ, gộp), phần còn lại chờ `bint evolve process --budget`.
	BudgetUSD *float64 `yaml:"budget_usd"`
}

type EvolutionTrigger struct {
	MinSimilarRuns int `yaml:"min_similar_runs"`
	MinNewEvidence int `yaml:"min_new_evidence"`
	// GroupDepth: số cấp thư mục đầu của khu vực mã khi nhóm tác vụ (mục 10.3); 0 = 2. Nhóm
	// chiếm quá nửa số lượt tự được hạ sâu thêm để tách monorepo.
	GroupDepth int `yaml:"group_depth"`
}

type EvolutionEvaluation struct {
	Enabled       bool `yaml:"enabled"`
	MaxCandidates int  `yaml:"max_candidates"`
	// Metric là thước đo chính, chọn trước khi đánh giá (mục 12.7): pass_rate |
	// cost_usd | turns. Đề xuất loại bỏ tri thức luôn được đo theo "không kém" về tỷ lệ đạt.
	Metric string `yaml:"metric"`
	// MinEffect: mức cải thiện tỷ lệ đạt muốn phát hiện, dùng ước tính cỡ mẫu (mục 12.5).
	MinEffect float64 `yaml:"min_effect"`
	// NonInferiorityMargin: tỷ lệ đạt được phép giảm tối đa (cận dưới CI95) khi thước đo
	// chính không phải tỷ lệ đạt, hoặc khi loại bỏ tri thức.
	NonInferiorityMargin float64 `yaml:"non_inferiority_margin"`
	// Repeats: số lần lặp mỗi nhánh. 0 = để bộ lập kế hoạch Probe chọn R (1..MaxRepeats)
	// sao cho tổng số lượt thấp nhất; > 0 = cố định R.
	Repeats int `yaml:"repeats"`
	// MaxRepeats: R tối đa mà bộ lập kế hoạch được chọn.
	MaxRepeats int `yaml:"max_repeats"`
	// EffectSD (σ_b): độ lệch chuẩn giữa các tác vụ của hiệu ứng thật, dùng khi lịch sử
	// không đủ để ước lượng (dữ liệu một nhánh không xác định được đại lượng này).
	EffectSD float64 `yaml:"effect_sd"`
	// BudgetUSD: ngân sách đã duyệt cho một lần đối chiếu (Probe); null = chưa duyệt.
	BudgetUSD *float64 `yaml:"budget_usd"`
	// Delivery: cách đưa tri thức tới agent ở cả hai nhánh: bint (Context Engine) | minimal (AGENTS.md).
	Delivery string `yaml:"delivery"`
	// LeakageMode: strict | economy (mục 12.3) cho đánh giá đề xuất.
	LeakageMode string `yaml:"leakage_mode"`
}

type EvolutionAdoption struct {
	AutoLowRisk        bool `yaml:"auto_low_risk"`
	BindToModelVersion bool `yaml:"bind_to_model_version"`
}

type Security struct {
	AllowExternalAgents        bool `yaml:"allow_external_agents"`
	AllowNetworkInEvals        bool `yaml:"allow_network_in_evals"`
	RequireApprovalForCommands bool `yaml:"require_approval_for_commands"`
}

// UILanguages là các giá trị hợp lệ của ui.language. "auto": theo BINT_LANG, rồi LC_ALL/LANG
// của hệ thống, cuối cùng tiếng Việt.
var UILanguages = []string{"auto", "vi", "en"}

// UI là cấu hình giao diện (TUI).
type UI struct {
	Language string `yaml:"language"`
	// Layout: tỉ lệ (phần trăm độ rộng pane trái, UILayoutMin–UILayoutMax) của màn hai pane, theo tên màn (UILayoutScreens).
	// TUI ghi khi người dùng đổi tỉ lệ (phím < > hoặc kéo đường chia) vào .bint/local.yml.
	Layout map[string]int `yaml:"layout"`
	// Advanced: TUI mở ở chế độ nâng cao (hiện đủ tab và thao tác); false = cơ bản (chỉ tab và thao tác hằng ngày, phím tắt của phần ẩn vẫn chạy).
	// Phím M trong TUI đổi và ghi vào .bint/local.yml; cờ `bint tui --advanced` bật nâng cao cho phiên đó.
	Advanced bool `yaml:"advanced"`
}

// UILayoutScreens là các màn hai pane nhận tỉ lệ trong ui.layout.
var UILayoutScreens = []string{"knowledge", "tasks", "runs", "eval", "evolve", "system", "mcp"}

// Giới hạn tỉ lệ của ui.layout (phần trăm).
const (
	UILayoutMin = 20
	UILayoutMax = 80
)

// IsoShareNames là các mục chia sẻ cache mà iso.share chấp nhận (docs/iso-plan.md mục 5.4).
// Danh mục chi tiết (đường dẫn, biến env) nằm ở internal/iso; test của iso buộc hai nơi khớp nhau
// (config không import iso để tránh vòng).
var IsoShareNames = []string{"cache", "npm", "pnpm-store", "uv-data", "go-mod", "cargo-registry", "bun"}

// IsoCacheModes là các giá trị hợp lệ của iso.cache.
var IsoCacheModes = []string{"shared", "private"}

// IsoManagedEnv là các biến môi trường do `bint iso` tự đặt cho tiến trình con; iso.pass_env không
// được nêu chúng (iso đặt lại sau cùng nên pass_env vô nghĩa và dễ gây hiểu lầm). Test của iso buộc
// tập này chứa mọi biến mà iso.Env đặt.
var IsoManagedEnv = []string{
	"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
	"TMPDIR", "TMP", "TEMP", "CODEX_HOME", "CLAUDE_CONFIG_DIR",
	"DISABLE_UPDATES", "DISABLE_AUTOUPDATER",
	"BINT_STATE_DIR", "BINT_CONFIG_HOME",
	"BINT_ISO_HOME", "BINT_ISO_PROFILE", "BINT_ISO_REAL_HOME",
	"npm_config_cache", "npm_config_store_dir", "GOMODCACHE", "BUN_INSTALL_CACHE_DIR",
}

// Iso là cấu hình profile tài khoản/cấu hình của harness (`bint iso`, docs/iso-plan.md mục 5.9).
// Là cài đặt của máy: nên đặt ở cấu hình toàn cục hoặc .bint/local.yml.
type Iso struct {
	// Home là "auto" (<thư mục dữ liệu người dùng>/bint/iso) hoặc đường dẫn tuyệt đối; BINT_ISO_HOME ghi đè.
	Home string `yaml:"home"`
	// Cache: "shared" dùng chung cache thật, "private" giữ cache trong profile.
	Cache string `yaml:"cache"`
	// Share là các mục chia sẻ (chỉ có tác dụng khi cache là shared); xem IsoShareNames.
	Share []string `yaml:"share"`
	// CacheTTL, SessionsTTL, GCInterval, TmpTTL là khoảng thời gian dạng time.ParseDuration ("720h"); không âm.
	// SessionsTTL "0" nghĩa là không dọn lịch sử phiên.
	CacheTTL    string `yaml:"cache_ttl"`
	SessionsTTL string `yaml:"sessions_ttl"`
	GCInterval  string `yaml:"gc_interval"`
	TmpTTL      string `yaml:"tmp_ttl"`
	// PassEnv giữ lại các biến mà iso gỡ theo mặc định (credential); DropEnv gỡ thêm biến.
	PassEnv []string `yaml:"pass_env"`
	DropEnv []string `yaml:"drop_env"`
}

// DefaultRoleModels là model mặc định theo role của từng harness: bước suy luận nặng
// (lập kế hoạch, review, tiến hoá, rút bài học) dùng model mạnh nhất, bước thực thi dùng
// model cân bằng (sonnet; haiku rẻ hơn nhưng yếu hơn ở các bước sửa mã). Tên model theo bậc chính thức của nhà cung cấp; đổi trong .bint/config.yml.
func DefaultRoleModels(harness string) RoleModels {
	switch harness {
	case "claude":
		return RoleModels{Planner: "opus", Implementer: "sonnet", Reviewer: "opus", Evolver: "opus", Reflector: "opus"}
	case "codex":
		return RoleModels{Planner: "gpt-6-astra", Implementer: "gpt-6-luna", Reviewer: "gpt-6-astra", Evolver: "gpt-6-astra",
			Reflector: "gpt-6-astra"}
	case "antigravity":
		return RoleModels{Planner: "gemini-4-argon-high", Implementer: "gemini-3.8-flash-medium",
			Reviewer: "gemini-4-argon-high", Evolver: "gemini-4-argon-high", Reflector: "gemini-4-argon-high"}
	}
	return RoleModels{}
}

// Default trả về cấu hình mặc định của Bint.
func Default() Config {
	return Config{
		Version: SchemaVersion,
		Project: Project{Root: "auto"},
		State:   State{Dir: "auto"},
		Harnesses: Harnesses{
			Enabled:     []string{"claude"},
			Default:     "claude",
			Claude:      ClaudeHarness{Models: DefaultRoleModels("claude"), Pricing: map[string]ModelPrice{}},
			Codex:       HarnessAgent{ExtraArgs: []string{}, Models: DefaultRoleModels("codex")},
			Antigravity: HarnessAgent{ExtraArgs: []string{}, Models: DefaultRoleModels("antigravity")},
			Omp:         HarnessAgent{ExtraArgs: []string{}, Models: DefaultRoleModels("omp")},
		},
		Roles: Roles{Planner: "claude", Implementer: "claude", Reviewer: "claude", Evolver: "claude", Reflector: "claude"},
		Context: Context{
			MaxTokens:         6000,
			Interfaces:        ContextInterface{MCP: true, PathHooks: true, CLI: true},
			Retrieval:         Retrieval{Lexical: true, Structural: true},
			Freshness:         Freshness{VerifyChangedSources: true, Fingerprint: "symbol"},
			PathMaxItems:      5,
			PathHookTimeoutMS: 1500,
			Lessons:           Lessons{GlobalK: 3, MaxTokens: 600},
			History:           History{Enabled: false, MaxRuns: 10},
		},
		Knowledge: Knowledge{RequireHumanApprovalFor: []string{"rule"}, AgentsMDMaxItems: 15, StaleDeprecateDays: 30},
		Memory:    Memory{Enabled: true, Scope: "project", RetentionDays: 90},
		Eval: Eval{
			Repeats:        3,
			Arms:           []string{"none", "minimal", "bint"},
			LeakageMode:    "strict",
			PriorRunUSD:    0.5,
			MinFreeMB:      1024,
			Harness:        "claude",
			TimeoutMinutes: 30,
			MinimalContext: ".bint/evals/minimal.md",
			MinimalSource:  "knowledge",
			Agent: EvalAgent{
				PermissionMode: "acceptEdits",
				AllowedTools:   []string{"Read", "Edit", "Write", "Glob", "Grep", "Bash"},
				SettingSources: "project,local",
				ExtraArgs:      []string{},
			},
			Mine: EvalMine{
				MaxCommits: 2000, MinSourceLines: 3, MaxSourceLines: 400, MaxFiles: 12, MinMessageChars: 20,
				TestPatterns: []string{}, IgnorePatterns: []string{},
			},
		},
		Evolution: Evolution{
			Enabled:   true,
			Mode:      "propose",
			Execution: "manual", Deferred: EvolutionDeferred{MaxPerRun: 2},
			Trigger: EvolutionTrigger{MinSimilarRuns: 3, MinNewEvidence: 2},
			Evaluation: EvolutionEvaluation{Enabled: true, MaxCandidates: 2, Metric: "pass_rate", MinEffect: 0.15,
				NonInferiorityMargin: 0.10, MaxRepeats: 8, EffectSD: 0.15, Delivery: "bint", LeakageMode: "economy"},
			Adoption: EvolutionAdoption{BindToModelVersion: true},
		},
		Tasks: Tasks{Ledger: LedgerGit},
		Workflow: Workflow{
			MaxReviewRounds: 2, FastPath: false, SmallPlanMaxFiles: 5, TimeoutMinutes: 60, SliceTimeoutMinutes: 30, Slicing: GateAuto, GoalCheck: GateAuto, Variant: VariantBPrime, MaxDiffLines: 0, VerifyTimeoutMinutes: 15,
			ExternalRetry: []string{"30s", "2m", "5m"},
			Isolation:     IsolationAuto, Driver: DriverProcess, Commit: CommitAuto, Worktree: WorkflowWorktree{Copy: []string{}},
			Verify: WorkflowVerify{BintConfigFull: true}, Perf: WorkflowPerf{MaxSlowdown: 1.5},
			UIPreview: WorkflowUIPreview{Mode: UIPreviewAuto, Routes: []string{"/"}, Widths: []int{375, 1280}},
			Agent: WorkflowAgent{
				PermissionMode: "acceptEdits",
				AllowedTools:   []string{"Read", "Edit", "Write", "NotebookEdit", "Glob", "Grep", "Bash", "Monitor", "TaskStop", "WebSearch", "mcp__bint__*"},
				ReadonlyTools:  []string{"Read", "Glob", "Grep", "Bash(bint:*)", "Bash(git diff:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git status:*)", "Bash(grep:*)", "Bash(git grep:*)", "Bash(git ls-files:*)", "WebSearch", "mcp__bint__*"},
				ExtraArgs:      []string{},
			},
		},
		Limits:   Limits{Workflows: map[string]PerRunLimits{}, ProtectedPaths: []string{"migrations/**", ".github/workflows/**"}},
		Security: Security{RequireApprovalForCommands: true},
		UI:       UI{Language: "auto", Layout: map[string]int{}, Advanced: false},
		MCP:      MCP{Services: map[string]MCPService{}, Grants: map[string][]string{}},
		Iso: Iso{Home: "auto", Cache: "shared", Share: slices.Clone(IsoShareNames),
			CacheTTL: "720h", SessionsTTL: "2160h", GCInterval: "6h", TmpTTL: "24h",
			PassEnv: []string{}, DropEnv: []string{}},
	}
}

// Khoảng giá trị của context.path_max_items và context.lessons.global_k. Dùng chung cho
// Validate và hcomp.checkStrategy để strategy.yml hợp lệ ở hcomp thì cũng hợp lệ ở config.
const (
	MinPathMaxItems   = 1
	MaxPathMaxItems   = 30
	MaxLessonsGlobalK = 10
)

// Sources ghi lại các tệp đã được ghép vào cấu hình cuối cùng (rỗng nếu không có).
type Sources struct {
	Global  string
	Project string
	Local   string
	// Strategy: .bint/harness/strategy.yml đã áp (chỉ khi verified); xem mergeStrategy.
	Strategy string
	// StrategyProblem: lý do strategy.yml verified bị bỏ qua (hỏng); rỗng nếu không có vấn đề.
	StrategyProblem string
}

// ProjectPath trả về đường dẫn .bint/config.yml của repository.
func ProjectPath(root string) string { return filepath.Join(root, DirName, FileName) }

// LocalPath trả về đường dẫn .bint/local.yml của repository.
func LocalPath(root string) string { return filepath.Join(root, DirName, LocalFileName) }

// GlobalPath trả về đường dẫn cấu hình toàn cục. BINT_CONFIG_HOME ghi đè thư mục.
func GlobalPath() string { return GlobalPathFrom(os.LookupEnv) }

// GlobalPathFrom như GlobalPath nhưng đọc biến môi trường qua lookup (env của tiến trình con sắp
// chạy, không phải của tiến trình này): `bint iso` dùng nó để ghim BINT_CONFIG_HOME. Thư mục cấu
// hình người dùng tính như os.UserConfigDir (test đối chiếu); chuỗi rỗng khi không xác định được.
func GlobalPathFrom(lookup func(string) (string, bool)) string {
	if d, _ := lookup("BINT_CONFIG_HOME"); d != "" {
		return filepath.Join(d, FileName)
	}
	d := userConfigDir(runtime.GOOS, lookup)
	if d == "" {
		return ""
	}
	return filepath.Join(d, "bint", FileName)
}

// userConfigDir là os.UserConfigDir theo goos và lookup cho trước.
func userConfigDir(goos string, lookup func(string) (string, bool)) string {
	get := func(k string) string { v, _ := lookup(k); return v }
	switch goos {
	case "windows":
		return get("AppData")
	case "darwin", "ios":
		if h := get("HOME"); h != "" {
			return h + "/Library/Application Support"
		}
	case "plan9":
		if h := get("home"); h != "" {
			return h + "/lib"
		}
	default:
		if d := get("XDG_CONFIG_HOME"); d != "" {
			if !filepath.IsAbs(d) {
				return "" // như os.UserConfigDir: đường dẫn tương đối là lỗi
			}
			return d
		}
		if h := get("HOME"); h != "" {
			return h + "/.config"
		}
	}
	return ""
}

// ErrNoProjectConfig: repository chưa được khởi tạo Bint.
var ErrNoProjectConfig = errors.New("chưa có .bint/config.yml (chạy `bint init`)")

// Load nạp cấu hình đã ghép lớp cho repository có thư mục gốc root.
// Nếu requireProject là true mà thiếu .bint/config.yml thì trả ErrNoProjectConfig;
// nếu false thì lớp dự án dùng giá trị mặc định.
func Load(root string, requireProject bool) (Config, Sources, error) {
	cfg, src, err := load(root, requireProject, true, true, nil)
	if err != nil || src.Strategy == "" {
		return cfg, src, err
	}
	// Cấu hình nền chỉ để lấy Context: không Validate, vì strategy có thể đang che một giá
	// trị sai của config.yml (lần nạp đầu đã Validate bản cuối).
	base, _, err := load(root, requireProject, false, false, nil)
	if err != nil {
		return cfg, src, err
	}
	b := base.Context
	cfg.contextBase = &b
	return cfg, src, nil
}

func load(root string, requireProject, withStrategy, validate bool, over map[string][]byte) (Config, Sources, error) {
	cfg := Default()
	var src Sources
	if g := GlobalPath(); g != "" {
		ok, err := mergeFile(&cfg, g, over)
		if err != nil {
			return cfg, src, err
		}
		if ok {
			src.Global = g
		}
	}
	p := ProjectPath(root)
	ok, err := mergeFile(&cfg, p, over)
	if err != nil {
		return cfg, src, err
	}
	if ok {
		src.Project = p
	} else if requireProject {
		return cfg, src, ErrNoProjectConfig
	}
	// Chiến lược ngữ cảnh đã duyệt (H1) nằm giữa lớp dự án và lớp cục bộ: người vẫn ghi đè
	// được bằng .bint/local.yml.
	if withStrategy {
		if ok, src.StrategyProblem, err = mergeStrategy(&cfg, root); err != nil {
			return cfg, src, err
		} else if ok {
			src.Strategy = StrategyPath(root)
		}
	}
	l := LocalPath(root)
	ok, err = mergeFile(&cfg, l, over)
	if err != nil {
		return cfg, src, err
	}
	if ok {
		src.Local = l
	}
	if validate {
		if err := cfg.Validate(); err != nil {
			return cfg, src, err
		}
	}
	return cfg, src, nil
}

// LoadGlobal nạp cấu hình mặc định ghép với tệp toàn cục của máy (GlobalPath) rồi Validate, bỏ qua
// .bint/config.yml và local.yml của repository. Dùng cho thiết lập thuộc về máy, không thuộc về dự án
// (khối `iso:` của `bint iso`, chạy được ngoài repository).
func LoadGlobal() (Config, error) {
	cfg := Default()
	if g := GlobalPath(); g != "" {
		if _, err := mergeFile(&cfg, g, nil); err != nil {
			return cfg, err
		}
	}
	return cfg, cfg.Validate()
}

// LoadFirst giống Load nhưng dùng thư mục đầu tiên trong roots có
// .bint/config.yml. Nếu không thư mục nào có, dùng roots[0].
func LoadFirst(roots []string, requireProject bool) (Config, Sources, error) {
	for _, r := range roots {
		if _, err := os.Stat(ProjectPath(r)); err == nil {
			return Load(r, requireProject)
		}
	}
	return Load(roots[0], requireProject)
}

// mergeFile ghép tệp cấu hình path vào cfg; over[path] (nếu có) là nội dung thay cho tệp trên đĩa
// (kiểm tra bản sửa trước khi ghi, xem ValidateWith).
func mergeFile(cfg *Config, path string, over map[string][]byte) (bool, error) {
	data, ok := over[path]
	if !ok {
		var err error
		data, err = os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	before := snapshotExtras(cfg)
	if err := Decode(bytes.NewReader(data), cfg); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	before.restore(cfg)
	return true, nil
}

// extras là các map role tuỳ biến (khoá yaml inline) của một cấu hình. yaml.v3 đặt lại map inline về nil mỗi khi giải
// mã lại khối chứa nó, nên lớp sau có `roles:` hay `models:` sẽ làm mất role tuỳ biến của lớp trước; mergeFile chụp và
// phục hồi để các lớp ghép theo từng khoá như mọi trường khác.
type extras struct {
	roles  map[string]string
	models [4]map[string]string // claude, codex, antigravity, omp
	// efforts: như models, cho khối efforts của từng harness.
	efforts [4]map[string]string
}

func snapshotExtras(c *Config) extras {
	h := &c.Harnesses
	return extras{roles: maps.Clone(c.Roles.Extra), models: [4]map[string]string{
		maps.Clone(h.Claude.Models.Extra), maps.Clone(h.Codex.Models.Extra),
		maps.Clone(h.Antigravity.Models.Extra), maps.Clone(h.Omp.Models.Extra)},
		efforts: [4]map[string]string{
			maps.Clone(h.Claude.Efforts.Extra), maps.Clone(h.Codex.Efforts.Extra),
			maps.Clone(h.Antigravity.Efforts.Extra), maps.Clone(h.Omp.Efforts.Extra)}}
}

func (e extras) restore(c *Config) {
	c.Roles.Extra = keepExtra(e.roles, c.Roles.Extra)
	c.Harnesses.Claude.Models.Extra = keepExtra(e.models[0], c.Harnesses.Claude.Models.Extra)
	c.Harnesses.Codex.Models.Extra = keepExtra(e.models[1], c.Harnesses.Codex.Models.Extra)
	c.Harnesses.Antigravity.Models.Extra = keepExtra(e.models[2], c.Harnesses.Antigravity.Models.Extra)
	c.Harnesses.Omp.Models.Extra = keepExtra(e.models[3], c.Harnesses.Omp.Models.Extra)
	c.Harnesses.Claude.Efforts.Extra = keepExtra(e.efforts[0], c.Harnesses.Claude.Efforts.Extra)
	c.Harnesses.Codex.Efforts.Extra = keepExtra(e.efforts[1], c.Harnesses.Codex.Efforts.Extra)
	c.Harnesses.Antigravity.Efforts.Extra = keepExtra(e.efforts[2], c.Harnesses.Antigravity.Efforts.Extra)
	c.Harnesses.Omp.Efforts.Extra = keepExtra(e.efforts[3], c.Harnesses.Omp.Efforts.Extra)
}

// keepExtra ghép old (lớp trước) với cur (lớp vừa giải mã): khoá có ở cur thắng; không có khoá nào thì giữ nil.
func keepExtra(old, cur map[string]string) map[string]string {
	if len(old) == 0 {
		return cur
	}
	out := maps.Clone(old)
	maps.Copy(out, cur)
	return out
}

// extraRoleProblem kiểm tên role tuỳ biến (khoá Extra của roles và models); "" nếu hợp lệ.
func extraRoleProblem(role string) string {
	switch {
	case !flow.ValidRole(role):
		return fmt.Sprintf("tên role %q không hợp lệ (chữ thường, số, gạch ngang; tối đa 40 ký tự)", role)
	case slices.Contains(RoleNames, role):
		return fmt.Sprintf("role %q trùng role cố định của Bint", role)
	case role == MCPRoleInteractive:
		return fmt.Sprintf("role %q dành riêng cho phiên tương tác (mcp.grants)", role)
	}
	return ""
}

// Decode giải mã YAML vào cfg (chỉ ghi đè các trường có mặt), từ chối trường lạ
// để bắt lỗi gõ sai tên khoá.
func Decode(r io.Reader, cfg *Config) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// runnerNameRe và envNameRe: tên runner (khớp quy tắc của bgraph: chữ thường, số, -, _) và tên biến môi trường của runner_env.
var (
	runnerNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	envNameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// validRunnerProject: thư mục project trong khoá runner_args `<runner>@<project>`: tương đối gốc repo, gạch xuôi, không ra ngoài repo.
func validRunnerProject(p string) bool {
	if p == "" || strings.ContainsAny(p, `\:`) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// Validate kiểm tra các ràng buộc của schema v1 và trả về mọi vấn đề cùng lúc.
func (c Config) Validate() error {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	if c.Version != SchemaVersion {
		add("version: cần %d, nhận %d", SchemaVersion, c.Version)
	}
	if c.State.Dir == "" {
		add(`state.dir: không được rỗng (dùng "auto" hoặc đường dẫn tuyệt đối)`)
	} else if c.State.Dir != "auto" && !filepath.IsAbs(c.State.Dir) {
		add(`state.dir: phải là "auto" hoặc đường dẫn tuyệt đối, nhận %q`, c.State.Dir)
	}
	if len(c.Harnesses.Enabled) == 0 {
		add("harnesses.enabled: cần ít nhất một harness")
	}
	for _, h := range c.Harnesses.Enabled {
		if !slices.Contains(KnownHarnesses, h) {
			add("harnesses.enabled: harness không hỗ trợ %q (hỗ trợ: %s)", h, strings.Join(KnownHarnesses, ", "))
		}
	}
	if c.Harnesses.Default != "" && !slices.Contains(c.Harnesses.Enabled, c.Harnesses.Default) {
		add("harnesses.default: %q không nằm trong harnesses.enabled", c.Harnesses.Default)
	}
	roles := []struct{ name, v string }{
		{"planner", c.Roles.Planner}, {"implementer", c.Roles.Implementer},
		{"reviewer", c.Roles.Reviewer}, {"evolver", c.Roles.Evolver}, {"reflector", c.Roles.Reflector},
	}
	for _, r := range roles {
		if r.v != "" && !slices.Contains(KnownHarnesses, r.v) {
			add("roles.%s: harness không hỗ trợ %q", r.name, r.v)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(c.Roles.Extra)) {
		if why := extraRoleProblem(role); why != "" {
			add("roles.%s: %s", role, why)
		} else if v := c.Roles.Extra[role]; v != "" && !slices.Contains(KnownHarnesses, v) {
			add("roles.%s: harness không hỗ trợ %q", role, v)
		}
	}
	for _, h := range KnownHarnesses {
		m := c.Harnesses.Models(h)
		for _, role := range RoleNames {
			if v := m.For(role); v != strings.TrimSpace(v) || strings.ContainsAny(v, " \t\n") {
				add("harnesses.%s.models.%s: tên model không được chứa khoảng trắng (%q)", h, role, v)
			}
		}
		for _, role := range slices.Sorted(maps.Keys(m.Extra)) {
			if why := extraRoleProblem(role); why != "" {
				add("harnesses.%s.models.%s: %s", h, role, why)
			} else if v := m.Extra[role]; v != strings.TrimSpace(v) || strings.ContainsAny(v, " \t\n") {
				add("harnesses.%s.models.%s: tên model không được chứa khoảng trắng (%q)", h, role, v)
			}
		}
		e := c.Harnesses.Efforts(h)
		check := func(role, v string) {
			// Harness chưa hỗ trợ effort (omp): không lỗi, bint doctor cảnh báo "bỏ qua".
			if v != "" && EffortSupported(h) && !slices.Contains(EffortLevels[h], v) {
				add("harnesses.%s.efforts.%s: mức %q không hợp lệ (chọn: %s; để trống = harness tự quyết)", h, role, v,
					strings.Join(EffortLevels[h], " | "))
			}
		}
		for _, role := range RoleNames {
			check(role, e.For(role))
		}
		for _, role := range slices.Sorted(maps.Keys(e.Extra)) {
			if why := extraRoleProblem(role); why != "" {
				add("harnesses.%s.efforts.%s: %s", h, role, why)
			} else {
				check(role, e.Extra[role])
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(c.Harnesses.Claude.Pricing)) {
		p := c.Harnesses.Claude.Pricing[id]
		if id == "" || id != strings.TrimSpace(id) || strings.ContainsAny(id, " \t\n") {
			add("harnesses.claude.pricing: id model không được rỗng hay chứa khoảng trắng (%q)", id)
		}
		for _, f := range []struct {
			name string
			v    float64
		}{{"input_usd_per_mtok", p.InputUSDPerMTok}, {"output_usd_per_mtok", p.OutputUSDPerMTok},
			{"cache_write_usd_per_mtok", p.CacheWriteUSDPerMTok}, {"cache_read_usd_per_mtok", p.CacheReadUSDPerMTok}} {
			if f.v < 0 || math.IsNaN(f.v) || math.IsInf(f.v, 0) {
				add("harnesses.claude.pricing.%s.%s: phải là số không âm", id, f.name)
			}
		}
		if p.InputUSDPerMTok == 0 && p.OutputUSDPerMTok == 0 {
			add("harnesses.claude.pricing.%s: cần input_usd_per_mtok và output_usd_per_mtok", id)
		}
	}
	if c.Context.MaxTokens <= 0 {
		add("context.max_tokens: phải > 0")
	}
	if c.Context.PathMaxItems < MinPathMaxItems || c.Context.PathMaxItems > MaxPathMaxItems {
		add("context.path_max_items: phải trong khoảng %d..%d", MinPathMaxItems, MaxPathMaxItems)
	}
	if c.Context.PathHookTimeoutMS < 100 || c.Context.PathHookTimeoutMS > 10000 {
		add("context.path_hook_timeout_ms: phải trong khoảng 100..10000")
	}
	if c.Context.Lessons.GlobalK < 0 || c.Context.Lessons.GlobalK > MaxLessonsGlobalK {
		add("context.lessons.global_k: phải trong khoảng 0..%d", MaxLessonsGlobalK)
	}
	if c.Context.Lessons.MaxTokens < 0 {
		add("context.lessons.max_tokens: không được âm")
	}
	if c.Context.History.MaxRuns < 1 || c.Context.History.MaxRuns > MaxHistoryRuns {
		add("context.history.max_runs: phải trong khoảng 1..%d", MaxHistoryRuns)
	}
	if c.Knowledge.StaleDeprecateDays < 1 {
		add("knowledge.stale_deprecate_days: phải >= 1")
	}
	if !slices.Contains([]string{"symbol", "hunk", "file"}, c.Context.Freshness.Fingerprint) {
		add("context.freshness.fingerprint: phải là symbol | hunk | file")
	}
	for _, k := range c.Knowledge.RequireHumanApprovalFor {
		if !slices.Contains(knowledgeKinds, k) {
			add("knowledge.require_human_approval_for: loại tri thức không hợp lệ %q", k)
		}
	}
	if !slices.Contains(c.Knowledge.RequireHumanApprovalFor, "rule") {
		// Mục 15.5: chỉ người mới nâng được quy tắc bắt buộc; không cho tắt bằng cấu hình.
		add(`knowledge.require_human_approval_for: bắt buộc chứa "rule"`)
	}
	if c.Knowledge.AgentsMDMaxItems < 1 || c.Knowledge.AgentsMDMaxItems > 50 {
		add("knowledge.agents_md_max_items: phải trong khoảng 1..50 (AGENTS.md cần ngắn)")
	}
	if c.Memory.Scope != "project" {
		add(`memory.scope: v1 chỉ hỗ trợ "project"`)
	}
	if c.Memory.RetentionDays < 0 {
		add("memory.retention_days: không được âm")
	}
	if c.Eval.Repeats < 1 {
		add("eval.repeats: phải >= 1")
	}
	for _, a := range c.Eval.Arms {
		if !slices.Contains([]string{"none", "minimal", "bint", "ideal"}, a) {
			add("eval.arms: nhánh không hợp lệ %q", a)
		}
	}
	if !slices.Contains([]string{"strict", "economy"}, c.Eval.LeakageMode) {
		add("eval.leakage_mode: phải là strict | economy")
	}
	if c.Eval.BudgetUSD != nil && *c.Eval.BudgetUSD < 0 {
		add("eval.budget_usd: không được âm")
	}
	if c.Eval.BaseCacheMaxMB < 0 || c.Eval.BaseDepth < 0 || c.Eval.MinFreeMB < 0 {
		add("eval.base_cache_max_mb, eval.base_depth, eval.min_free_mb: không được âm")
	}
	if c.Eval.PriorRunUSD < 0 {
		add("eval.prior_run_usd: không được âm")
	}
	if !slices.Contains(KnownHarnesses, c.Eval.Harness) {
		add("eval.harness: harness không hỗ trợ %q (hỗ trợ: %s; --agent-command cho tác nhân tuỳ chỉnh)", c.Eval.Harness, strings.Join(KnownHarnesses, ", "))
	}
	if c.Eval.TimeoutMinutes < 1 {
		add("eval.timeout_minutes: phải >= 1")
	}
	if c.Eval.MinimalContext == "" || filepath.IsAbs(c.Eval.MinimalContext) || strings.HasPrefix(filepath.ToSlash(filepath.Clean(c.Eval.MinimalContext)), "../") {
		add("eval.minimal_context: phải là đường dẫn tương đối trong repository")
	}
	if !slices.Contains([]string{"knowledge", "file"}, c.Eval.MinimalSource) {
		add("eval.minimal_source: phải là knowledge | file")
	}
	if !slices.Contains([]string{"acceptEdits", "auto", "dontAsk", "bypassPermissions"}, c.Eval.Agent.PermissionMode) {
		add("eval.agent.permission_mode: phải là acceptEdits | auto | dontAsk | bypassPermissions")
	}
	m := c.Eval.Mine
	if m.MaxCommits < 1 || m.MaxFiles < 1 || m.MinSourceLines < 1 || m.MaxSourceLines < m.MinSourceLines || m.MinMessageChars < 0 {
		add("eval.mine: cần max_commits, max_files, min_source_lines >= 1 và max_source_lines >= min_source_lines")
	}
	if c.Limits.PerRun.MaxCostUSD != nil && *c.Limits.PerRun.MaxCostUSD <= 0 {
		add("limits.per_run.max_cost_usd: phải > 0")
	}
	if c.Limits.PerRun.MaxTurns != nil && *c.Limits.PerRun.MaxTurns < 1 {
		add("limits.per_run.max_turns: phải >= 1")
	}
	for name, w := range c.Limits.Workflows {
		// Khoá là workflow gốc, tên flow tuỳ biến hoặc id một bước của flow: ở đây chỉ kiểm cú pháp (Validate không có
		// gốc repository để biết flow có tồn tại không); bint doctor cảnh báo khoá không trỏ tới đâu.
		if !slices.Contains(WorkflowNames, name) && !flow.ValidID(name) {
			add("limits.workflows: khoá %q không phải workflow gốc (%s) hay tên flow/bước hợp lệ (chữ thường, số, gạch ngang)", name, strings.Join(WorkflowNames, ", "))
		}
		if w.MaxCostUSD != nil && *w.MaxCostUSD <= 0 {
			add("limits.workflows.%s.max_cost_usd: phải > 0", name)
		}
		if w.MaxTurns != nil && *w.MaxTurns < 1 {
			add("limits.workflows.%s.max_turns: phải >= 1", name)
		}
	}
	if !slices.Contains(LedgerModes, c.Tasks.Ledger) {
		add("tasks.ledger: phải là " + strings.Join(LedgerModes, " | "))
	}
	if c.Workflow.SmallPlanMaxFiles < 0 {
		add("workflow.small_plan_max_files: phải >= 0")
	}
	if c.Workflow.MaxReviewRounds < 0 || c.Workflow.MaxReviewRounds > 10 {
		add("workflow.max_review_rounds: phải trong khoảng 0..10")
	}
	if c.Workflow.IdleTimeoutMinutes < -1 {
		add("workflow.idle_timeout_minutes: phải >= -1 (0 = %d phút, -1 = tắt)", DefaultIdleTimeoutMinutes)
	}
	for _, role := range slices.Sorted(maps.Keys(c.Workflow.IdleTimeoutRoleMinutes)) {
		switch m := c.Workflow.IdleTimeoutRoleMinutes[role]; {
		case !flow.ValidRole(role):
			add("workflow.idle_timeout_role_minutes.%s: tên role không hợp lệ (chữ thường, số, gạch ngang; tối đa 40 ký tự)", role)
		case slices.Contains(idleTimeoutNoRoles, role):
			add("workflow.idle_timeout_role_minutes.%s: role này không chạy bước workflow nên không dùng trần im lặng (chỉ áp cho bước workflow)", role)
		case m < -1:
			add("workflow.idle_timeout_role_minutes.%s: phải >= -1 (0 = dùng idle_timeout_minutes, -1 = tắt)", role)
		}
	}
	for i, s := range c.Workflow.ExternalRetry {
		if d, err := time.ParseDuration(strings.TrimSpace(s)); err != nil || d <= 0 {
			add("workflow.external_retry[%d]: %q phải là thời lượng dương như 30s hoặc 2m (danh sách rỗng = tắt)", i, s)
		}
	}
	if c.Workflow.TimeoutMinutes < 1 || c.Workflow.VerifyTimeoutMinutes < 1 {
		add("workflow.timeout_minutes, workflow.verify_timeout_minutes: phải >= 1")
	}
	if c.Workflow.SliceTimeoutMinutes < 0 {
		add("workflow.slice_timeout_minutes: phải >= 0 (0 = tắt lát mỏng)")
	}
	if !slices.Contains(GateModes, c.Workflow.Slicing) {
		add("workflow.slicing: phải là %s", strings.Join(GateModes, " | "))
	}
	if !slices.Contains(Variants, c.Workflow.Variant) {
		add("workflow.variant: phải là %s", strings.Join(Variants, " | "))
	}
	if p := c.Workflow.ProbeCatalog; p != "" && (filepath.IsAbs(p) || p == ".." || strings.HasPrefix(filepath.ToSlash(p), "../")) {
		add("workflow.probe_catalog: phải là đường dẫn tương đối trong repository")
	}
	if c.Workflow.BudgetMinutes < 0 {
		add("workflow.budget_minutes: phải >= 0 (0 = tắt)")
	}
	if c.Workflow.ReviewReserveMinutes < 0 {
		add("workflow.review_reserve_minutes: phải >= 0")
	}
	if reserve := cmp.Or(c.Workflow.ReviewReserveMinutes, DefaultReviewReserveMinutes); c.Workflow.BudgetMinutes > 0 && reserve >= c.Workflow.BudgetMinutes {
		add("workflow.review_reserve_minutes: phần giữ cho review (%d phút; 0 = %d) phải nhỏ hơn workflow.budget_minutes", reserve, DefaultReviewReserveMinutes)
	}
	if !slices.Contains(GateModes, c.Workflow.GoalCheck) {
		add("workflow.goal_check: phải là %s", strings.Join(GateModes, " | "))
	}
	if c.Workflow.MaxDiffLines < 0 {
		add("workflow.max_diff_lines: phải >= 0 (0 = tắt ngân sách diff)")
	}
	switch c.Workflow.Verify.Dynamic {
	case "", VerifyDynamicAuto, VerifyDynamicOn, VerifyDynamicOff:
	default:
		add("workflow.verify.dynamic: phải là auto, on hoặc off (đang %q)", c.Workflow.Verify.Dynamic)
	}
	switch c.Workflow.Verify.DynamicRecord {
	case "", VerifyDynamicAuto, VerifyDynamicOff:
	default:
		add("workflow.verify.dynamic_record: phải là auto hoặc off (đang %q)", c.Workflow.Verify.DynamicRecord)
	}
	for _, tbl := range []struct {
		name string
		m    map[string][]string
		env  bool
	}{{"runner_args", c.Workflow.Verify.RunnerArgs, false}, {"runner_env", c.Workflow.Verify.RunnerEnv, true}} {
		for r, args := range tbl.m {
			runner, proj, scoped := strings.Cut(r, "@")
			switch {
			case !runnerNameRe.MatchString(runner):
				add("workflow.verify.%s: tên runner %q không hợp lệ (chữ thường, số, - hoặc _, vd. go, pytest, node-test)", tbl.name, r)
			case scoped && !validRunnerProject(proj):
				add("workflow.verify.%s: khoá %q: thư mục project phải là đường dẫn tương đối gốc repo, gạch xuôi, không có .. (vd. go@services/api)", tbl.name, r)
			}
			for _, a := range args {
				if a == "" || strings.ContainsAny(a, "\n\r") {
					add("workflow.verify.%s.%s: tham số rỗng hoặc có xuống dòng", tbl.name, r)
					break
				}
				if k, _, ok := strings.Cut(a, "="); tbl.env && (!ok || !envNameRe.MatchString(k)) {
					add("workflow.verify.runner_env.%s: %q phải có dạng KEY=VALUE", r, a)
					break
				}
			}
		}
	}
	if c.Workflow.Perf.MaxSlowdown < 1 {
		add("workflow.perf.max_slowdown: phải >= 1 (tỷ lệ chậm tối đa so với mốc)")
	}
	{
		up := c.Workflow.UIPreview
		if !slices.Contains([]string{UIPreviewAuto, UIPreviewOff}, up.Mode) {
			add("workflow.ui_preview.mode: phải là %s | %s", UIPreviewAuto, UIPreviewOff)
		}
		if up.URL != "" && !strings.HasPrefix(up.URL, "http://") && !strings.HasPrefix(up.URL, "https://") {
			add("workflow.ui_preview.url: phải bắt đầu bằng http:// hoặc https:// (đang %q)", up.URL)
		}
		if strings.TrimSpace(up.Command) != "" && up.URL == "" {
			add("workflow.ui_preview.command: cần url để biết chờ và chụp ở đâu")
		}
		for _, r := range up.Routes {
			if !strings.HasPrefix(r, "/") {
				add("workflow.ui_preview.routes: %q phải bắt đầu bằng /", r)
			}
		}
		if len(up.Widths) == 0 || len(up.Widths) > 6 {
			add("workflow.ui_preview.widths: cần 1–6 độ rộng (px)")
		}
		for _, w := range up.Widths {
			if w < 240 || w > 3840 {
				add("workflow.ui_preview.widths: %d nằm ngoài 240–3840 px", w)
			}
		}
	}
	if !slices.Contains([]string{"", PreexistingAsk, PreexistingAccept}, c.Workflow.PreexistingRed) {
		add("workflow.preexisting_red: phải là %s | %s", PreexistingAsk, PreexistingAccept)
	}
	if !slices.Contains(IsolationModes, c.Workflow.Isolation) {
		add("workflow.isolation: phải là %s", strings.Join(IsolationModes, " | "))
	}
	if !slices.Contains(DriverModes, c.Workflow.Driver) {
		add("workflow.driver: phải là %s", strings.Join(DriverModes, " | "))
	}
	if !slices.Contains(CommitModes, c.Workflow.Commit) {
		add("workflow.commit: phải là %s", strings.Join(CommitModes, " | "))
	}
	for i, g := range c.Workflow.Worktree.Copy {
		if !relGlob(g) {
			add("workflow.worktree.copy[%d]: mẫu %q phải là đường dẫn tương đối trong repository (không tuyệt đối, không '..')", i, g)
		}
	}
	for i, rg := range c.Workflow.Worktree.Regenerate {
		if len(rg.Paths) == 0 {
			add("workflow.worktree.regenerate[%d].paths: cần ít nhất một glob của tệp sinh", i)
		}
		for j, g := range rg.Paths {
			if !relGlob(g) {
				add("workflow.worktree.regenerate[%d].paths[%d]: mẫu %q phải là đường dẫn tương đối trong repository (không tuyệt đối, không '..')", i, j, g)
			}
		}
		if strings.TrimSpace(rg.Command) == "" {
			add("workflow.worktree.regenerate[%d].command: cần lệnh sinh lại tệp", i)
		}
	}
	if !slices.Contains([]string{"acceptEdits", "auto", "dontAsk", "bypassPermissions"}, c.Workflow.Agent.PermissionMode) {
		add("workflow.agent.permission_mode: phải là acceptEdits | auto | dontAsk | bypassPermissions")
	}
	if !slices.Contains([]string{"propose", "auto"}, c.Evolution.Mode) {
		add("evolution.mode: phải là propose | auto")
	}
	if !slices.Contains([]string{"manual", "deferred"}, c.Evolution.Execution) {
		add("evolution.execution: phải là manual | deferred (managed chưa hỗ trợ)")
	}
	if c.Evolution.Deferred.MaxPerRun < 1 {
		add("evolution.deferred.max_per_run: phải >= 1")
	}
	if b := c.Evolution.Deferred.BudgetUSD; b != nil && *b <= 0 {
		add("evolution.deferred.budget_usd: phải > 0 hoặc null")
	}
	{
		ev := c.Evolution.Evaluation
		if ev.MaxCandidates < 1 {
			add("evolution.evaluation.max_candidates: phải >= 1")
		}
		if !slices.Contains([]string{"pass_rate", "cost_usd", "turns"}, ev.Metric) {
			add("evolution.evaluation.metric: phải là pass_rate | cost_usd | turns")
		}
		if ev.MinEffect <= 0 || ev.MinEffect >= 1 {
			add("evolution.evaluation.min_effect: phải trong khoảng (0, 1)")
		}
		if ev.NonInferiorityMargin < 0 || ev.NonInferiorityMargin >= 1 {
			add("evolution.evaluation.non_inferiority_margin: phải trong khoảng [0, 1)")
		}
		if ev.Repeats < 0 {
			add("evolution.evaluation.repeats: phải >= 0")
		}
		if ev.MaxRepeats < 1 {
			add("evolution.evaluation.max_repeats: phải >= 1")
		}
		if ev.EffectSD <= 0 || ev.EffectSD >= 1 {
			add("evolution.evaluation.effect_sd: phải trong khoảng (0, 1)")
		}
		if ev.BudgetUSD != nil && *ev.BudgetUSD <= 0 {
			add("evolution.evaluation.budget_usd: phải > 0 hoặc null")
		}
		if !slices.Contains([]string{"bint", "minimal"}, ev.Delivery) {
			add("evolution.evaluation.delivery: phải là bint | minimal")
		}
		if !slices.Contains([]string{"strict", "economy"}, ev.LeakageMode) {
			add("evolution.evaluation.leakage_mode: phải là strict | economy")
		}
	}
	if !slices.Contains(UILanguages, c.UI.Language) {
		add("ui.language: phải là %s, nhận %q", strings.Join(UILanguages, " | "), c.UI.Language)
	}
	for _, k := range slices.Sorted(maps.Keys(c.UI.Layout)) {
		switch v := c.UI.Layout[k]; {
		case !slices.Contains(UILayoutScreens, k):
			add("ui.layout.%s: màn lạ, chỉ nhận %s", k, strings.Join(UILayoutScreens, ", "))
		case v < UILayoutMin || v > UILayoutMax:
			add("ui.layout.%s: phải trong %d–%d (phần trăm), nhận %d", k, UILayoutMin, UILayoutMax, v)
		}
	}
	errs = append(errs, validateMCP(c.MCP)...)
	errs = append(errs, validateIso(c.Iso)...)
	for _, h := range []struct{ name, profile string }{
		{"claude", c.Harnesses.Claude.Profile}, {"codex", c.Harnesses.Codex.Profile}, {"antigravity", c.Harnesses.Antigravity.Profile},
		{"omp", c.Harnesses.Omp.Profile},
	} {
		switch {
		case h.profile == "":
		case h.name == "antigravity" || h.name == "omp":
			add("harnesses.%s.profile: chưa hỗ trợ profile cho %s, để rỗng (nhận %q)", h.name, h.name, h.profile)
		case !ValidProfileName(h.profile):
			add("harnesses.%s.profile: tên profile không hợp lệ %q (chỉ chữ, số, '.', '_', '-', 1–64 ký tự, không phải . hay ..)", h.name, h.profile)
		}
	}
	if len(errs) > 0 {
		slices.Sort(errs)
		return &ValidationError{Problems: errs}
	}
	return nil
}

// validateIso kiểm tra khối iso.
func validateIso(v Iso) []string {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	switch {
	case v.Home == "":
		add(`iso.home: không được rỗng (dùng "auto" hoặc đường dẫn tuyệt đối)`)
	case v.Home != "auto" && !filepath.IsAbs(v.Home):
		add(`iso.home: phải là "auto" hoặc đường dẫn tuyệt đối, nhận %q`, v.Home)
	}
	if !slices.Contains(IsoCacheModes, v.Cache) {
		add("iso.cache: phải là %s, nhận %q", strings.Join(IsoCacheModes, " | "), v.Cache)
	}
	seen := map[string]bool{}
	for _, s := range v.Share {
		switch {
		case !slices.Contains(IsoShareNames, s):
			add("iso.share: mục không hỗ trợ %q (hỗ trợ: %s)", s, strings.Join(IsoShareNames, ", "))
		case seen[s]:
			add("iso.share: trùng mục %q", s)
		}
		seen[s] = true
	}
	for _, d := range []struct{ name, v string }{
		{"cache_ttl", v.CacheTTL}, {"sessions_ttl", v.SessionsTTL}, {"gc_interval", v.GCInterval}, {"tmp_ttl", v.TmpTTL},
	} {
		if dur, err := time.ParseDuration(d.v); err != nil || dur < 0 {
			add("iso.%s: %q không phải khoảng thời gian không âm (vd 720h)", d.name, d.v)
		}
	}
	for _, e := range v.PassEnv {
		if e == "" || strings.ContainsAny(e, "= \t\n") {
			add("iso.pass_env: tên biến không hợp lệ %q", e)
		} else if strings.HasPrefix(strings.ToUpper(e), "BINT_ISO_") ||
			slices.ContainsFunc(IsoManagedEnv, func(m string) bool { return strings.EqualFold(m, e) }) {
			add("iso.pass_env: %q do bint iso tự đặt, không giữ lại được", e)
		}
	}
	for _, e := range v.DropEnv {
		if e == "" || strings.ContainsAny(e, "= \t\n") {
			add("iso.drop_env: tên biến không hợp lệ %q", e)
		}
	}
	return errs
}

// ValidationError liệt kê mọi vấn đề của cấu hình.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "cấu hình không hợp lệ:\n  - " + strings.Join(e.Problems, "\n  - ")
}

// relGlob: g là mẫu đường dẫn tương đối nằm trong repository (không rỗng, không tuyệt đối, không '..').
func relGlob(g string) bool {
	g = strings.ReplaceAll(g, `\`, "/")
	return strings.TrimSpace(g) != "" && !filepath.IsAbs(g) && !strings.HasPrefix(g, "/") && !strings.HasPrefix(g, "../") &&
		g != ".." && !strings.Contains(g, "/../") && !strings.HasSuffix(g, "/..")
}
