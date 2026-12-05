package eval

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/iso"
)

// AgentRequest là một lần giao tác vụ cho agent.
type AgentRequest struct {
	Dir     string
	Prompt  string
	Timeout time.Duration
	LogPath string
	CaseID  string
	Arm     string
	// Env là biến môi trường bổ sung cho tiến trình agent.
	Env []string
	// MCPConfig / Settings: tệp cấu hình MCP và settings bổ sung (nhánh bint).
	MCPConfig string
	Settings  string
	// MCPTools là tên tool (tên tới agent, không có tiền tố mcp__bint__) của service ngoài mà bước được cấp qua cửa vào
	// `bint mcp serve` (cg_explore, ...). Claude thêm vào --allowedTools, Codex đặt approval_mode approve. Rỗng (lượt
	// đánh giá, bước không có service) thì đối số không đổi so với trước.
	MCPTools []string
	// ExclusiveMCP: chỉ server trong MCPConfig được bật. Claude luôn có --strict-mcp-config nên bỏ qua;
	// Codex tắt các mcp_servers khác trong config của người dùng/dự án (-c mcp_servers.X.enabled=false).
	ExclusiveMCP bool
	// ReadOnly: bước không được sửa cây làm việc (b-req, b-review); harness áp ở mức
	// nó hỗ trợ, Bint kiểm tra lại sau bước.
	ReadOnly bool
	// WritableDirs: thư mục ngoài repository mà agent cần ghi (thư mục trạng thái
	// Bint, cho lệnh `bint task ...`) — dùng cho harness có sandbox.
	WritableDirs []string
	// HasSkills: thư mục làm việc có tập skill cấp dự án (.claude/skills). Khi đó harness
	// Claude được cấp công cụ Skill và đầu ra được phân tích để biết skill nào được gọi.
	HasSkills bool
	// Trace: ghi vết công cụ của lượt (stream-json kèm --verbose) vào LogPath, để bản tóm
	// tắt thất bại (bint experience digest) đọc được chuỗi lệnh và tệp đã đọc/sửa. Log
	// kiểu cũ (một đối tượng JSON) vẫn được đọc chi phí như trước; chỉ thiếu vết.
	Trace bool
	// SessionID khác rỗng: Bint cấp UUID phiên (bước workflow, để nối tiếp sau này). Claude chạy với --session-id và giữ
	// phiên trên đĩa (bỏ --no-session-persistence); rỗng (lượt đánh giá) thì đối số không đổi.
	SessionID string
	// ResumeSessionID khác rỗng: lần chạy NỐI TIẾP phiên harness đó (docs/step-continuation-plan.md giai đoạn 3); Prompt là lời
	// nhắn nối tiếp. Claude chạy `--resume <id>` thay `--session-id` (giữ mọi cờ quyền/MCP/model của bước gốc); Codex chạy
	// `exec … resume <id> -`. Loại trừ SessionID (nối tiếp không cấp UUID mới). `bint eval` không đặt trường này.
	ResumeSessionID string
	// Profile khác nil: chạy harness trong profile `bint iso` này (ghi đè profile mặc định của agent). Env dựng bằng
	// iso.Begin: HOME/CODEX_HOME hoặc CLAUDE_CONFIG_DIR của profile, BINT_STATE_DIR/BINT_CONFIG_HOME thật.
	Profile *iso.Profile
	// IdleTimeout > 0: dừng lượt khi harness không ghi gì ra trong khoảng này (treo); kết quả có Infra (lỗi ngoại cảnh, nối tiếp được). Claude chạy
	// stream-json để có đầu ra liên tục; Codex vốn ghi luồng sự kiện. Harness khác bỏ qua trường này.
	IdleTimeout time.Duration
}

// idleInfra là AgentResult.Infra khi lượt bị dừng vì treo.
func idleInfra(d time.Duration) string {
	return "harness không có đầu ra trong " + d.String() + " (treo): dừng sớm thay vì chờ hết trần thời gian"
}

// AgentResult là những gì đo được từ một lần chạy agent. Con trỏ nil = harness
// không báo (không thay bằng 0).
type AgentResult struct {
	ExitCode int
	Duration time.Duration
	TimedOut bool
	// Idle: lượt bị dừng vì harness không có đầu ra trong AgentRequest.IdleTimeout (treo); TimedOut cũng true, Infra nêu lý do.
	Idle         bool
	Error        string
	NumTurns     *int64
	InputTokens  *int64
	OutputTokens *int64
	CostUSD      *float64
	// CostEstimated: CostUSD do Bint quy từ token theo bảng giá (transcript subagent, Codex qua OpenRouter, bước nối tiếp trừ mốc) chứ
	// không phải số harness báo; ghi vào runs.cost_source = estimated.
	CostEstimated bool
	Model         string
	// Text là câu trả lời cuối của agent (trường result), nếu harness báo.
	Text string
	// SkillsActivated: tên skill agent đã gọi qua công cụ Skill (không trùng, theo thứ tự
	// xuất hiện). Chỉ harness báo tool_use mới điền; nil = không đo được, không phải 0.
	SkillsActivated []string
	// Infra khác rỗng: lượt hỏng vì hạ tầng (hết hạn mức, API lỗi) chứ không phải vì
	// agent làm sai; không được chấm như một lượt trượt. Giá trị là lý do ngắn.
	Infra string
	// QuotaHit: hết hạn mức sử dụng/rate limit; các lượt sau cũng sẽ hỏng nên đợt phải dừng.
	QuotaHit bool
	// SessionID là handle phiên harness (Claude: session_id trong kết quả JSON; Codex: thread_id của thread.started).
	SessionID string
	// NoResult: harness thoát mà không có kết quả đọc được (Claude không có đối tượng result, Codex thiếu turn.completed
	// hoặc luồng hỏng). Khác với agent tự báo lỗi kèm kết quả.
	NoResult bool
	// ResumeMissing: lần chạy nối tiếp (AgentRequest.ResumeSessionID) bị harness từ chối vì không còn phiên/thread đó. Không phải
	// lỗi hạ tầng và không phải lỗi của agent: người gọi chạy lại bằng đề bài đầy đủ.
	ResumeMissing bool
}

// NewSessionUUID sinh UUID v4 làm định danh phiên cho harness nhận --session-id.
func NewSessionUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Agent chạy một tác vụ trong thư mục làm việc (adapter cấp 3: thực thi theo chương trình).
type Agent interface {
	Name() string
	Version(ctx context.Context) string
	Run(ctx context.Context, req AgentRequest) AgentResult
	// ReportsCost cho biết harness có báo chi phí không (để áp ngân sách).
	ReportsCost() bool
}

// ClaudeAgent chạy Claude Code ở chế độ không tương tác (`claude -p`).
type ClaudeAgent struct {
	Binary     string
	Cfg        config.EvalAgent
	Model      string   // ghi đè cfg.Model
	MaxCostUSD *float64 // limits.per_run.max_cost_usd
	// Effort: mức suy luận (`--effort`, harnesses.claude.efforts); rỗng = không truyền, Claude Code tự quyết. Đứng trước extra_args nên extra_args ghi đè được.
	Effort string
	Bare   bool // --bare: không nạp CLAUDE.md/bộ nhớ cấp người dùng (cần ANTHROPIC_API_KEY)
	// NoTools: tắt MỌI công cụ bằng cờ tường minh (--tools ""), không dựa vào mặc định quyền của
	// Claude Code (Read/Glob/Grep có thể chạy không cần duyệt). Dùng cho agent chỉ suy luận trên
	// đầu vào đã lọc (reflector): không có công cụ nghĩa là không đọc được tệp nào khác.
	NoTools bool
	// Profile là profile `bint iso` mặc định của agent (harnesses.claude.profile); nil = tài khoản thật.
	Profile *iso.Profile
}

// EffortNamer là agent cho biết mức suy luận Bint truyền cho lượt chạy ("" = không truyền, harness tự quyết).
type EffortNamer interface {
	RequestedEffort() string
}

// ModelNamer là agent cho biết model được yêu cầu cho lượt chạy ("" = mặc định của harness).
type ModelNamer interface {
	RequestedModel() string
}

func (a *ClaudeAgent) Name() string { return "claude" }

// RequestedModel: Model ghi đè, không có thì cfg.Model.
func (a *ClaudeAgent) RequestedModel() string {
	if a.Model == "" && a.Cfg.Model != nil {
		return *a.Cfg.Model
	}
	return a.Model
}

// RequestedEffort: mức effort Bint truyền qua --effort.
func (a *ClaudeAgent) RequestedEffort() string { return a.Effort }
func (a *ClaudeAgent) ReportsCost() bool       { return true }
func (a *ClaudeAgent) ReadOnlyMode() string {
	return "--disallowedTools Edit,Write,… + Bint kiểm tra cây làm việc"
}

func (a *ClaudeAgent) bin() string {
	if a.Binary != "" {
		return a.Binary
	}
	return "claude"
}

// Version trả về phiên bản Claude Code, hoặc "" nếu không xác định được.
func (a *ClaudeAgent) Version(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, a.bin(), "--version").Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// BintMCPTools là các công cụ MCP của Bint được cho phép ở nhánh bint.
var BintMCPTools = []string{"mcp__bint__context_for_task", "mcp__bint__context_for_paths", "mcp__bint__knowledge_search",
	"mcp__bint__knowledge_get", "mcp__bint__cite_knowledge", "mcp__bint__report_observation"}

// Args dựng đối số dòng lệnh (tách riêng để kiểm thử).
func (a *ClaudeAgent) Args() []string { return a.ArgsFor(AgentRequest{}) }

// ArgsFor dựng đối số cho một yêu cầu cụ thể (thêm MCP/settings ở nhánh bint).
func (a *ClaudeAgent) ArgsFor(req AgentRequest) []string {
	args := []string{"-p", "--output-format", "json", "--no-session-persistence", "--strict-mcp-config",
		"--permission-mode", a.Cfg.PermissionMode}
	if req.SessionID != "" || req.ResumeSessionID != "" {
		// Phiên phải được lưu để `claude --resume <id>` nối tiếp được: bỏ --no-session-persistence (vị trí 3).
		args = slices.Delete(args, 3, 4)
		if req.ResumeSessionID != "" {
			// Nối tiếp phiên cũ: cùng session ID (không --fork-session), mọi cờ còn lại giữ nguyên như bước gốc.
			args = append(args, "--resume", req.ResumeSessionID)
		} else {
			args = append(args, "--session-id", req.SessionID)
		}
	}
	tools := append([]string{}, a.Cfg.AllowedTools...)
	if req.HasSkills || req.Trace || req.IdleTimeout > 0 {
		// Cần tool_use để biết skill có được gọi không (và để bản tóm tắt thất bại đọc được
		// vết): stream-json (kèm --verbose) vẫn kết thúc bằng dòng type=result cùng trường với
		// json nên phần đọc chi phí không đổi.
		args[2] = "stream-json"
		args = append(args, "--verbose")
	}
	if req.HasSkills && !slices.Contains(tools, "Skill") {
		tools = append(tools, "Skill")
	}
	if req.MCPConfig != "" && !a.NoTools {
		args = append(args, "--mcp-config", req.MCPConfig)
		tools = append(tools, BintMCPTools...)
		for _, t := range req.MCPTools {
			if name := "mcp__bint__" + t; !slices.Contains(tools, name) {
				tools = append(tools, name)
			}
		}
	}
	if req.Settings != "" {
		args = append(args, "--settings", req.Settings)
	}
	if a.NoTools {
		args = append(args, "--tools", "")
	} else if len(tools) > 0 {
		args = append(args, "--allowedTools", strings.Join(tools, ","))
	}
	if a.Cfg.SettingSources != "" {
		args = append(args, "--setting-sources", a.Cfg.SettingSources)
	}
	model := a.Model
	if model == "" && a.Cfg.Model != nil {
		model = *a.Cfg.Model
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if a.Effort != "" {
		args = append(args, "--effort", a.Effort)
	}
	if a.MaxCostUSD != nil {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(*a.MaxCostUSD, 'f', -1, 64))
	}
	if a.Bare {
		args = append(args, "--bare")
	}
	return append(args, a.Cfg.ExtraArgs...)
}

// Run giao đề bài qua stdin và đọc kết quả JSON.
func (a *ClaudeAgent) Run(ctx context.Context, req AgentRequest) AgentResult {
	senv, err := agentEnv(ctx, req, a.Profile)
	if err != nil {
		return profileFailure(err)
	}
	defer senv.End()
	var stdout bytes.Buffer
	r := runProcessIdle(ctx, req.Dir, a.bin(), a.ArgsFor(req), req.Timeout, req.IdleTimeout, req.LogPath, senv.Env, strings.NewReader(req.Prompt), &stdout)
	res := AgentResult{ExitCode: r.ExitCode, Duration: r.Duration, TimedOut: r.TimedOut, SessionID: cmp.Or(req.SessionID, req.ResumeSessionID)}
	if r.Err != nil {
		res.Error = r.Err.Error()
	}
	parseClaudeJSON(stdout.Bytes(), &res)
	if r.Idle {
		res.Idle, res.Infra = true, idleInfra(req.IdleTimeout)
	}
	res.ResumeMissing = req.ResumeSessionID != "" && res.NoResult && r.ExitCode != 0 && claudeResumeMissingRe.MatchString(r.Tail)
	if req.HasSkills {
		res.SkillsActivated = parseClaudeSkills(stdout.Bytes())
	}
	if res.Error == "" && r.ExitCode != 0 && !r.TimedOut {
		res.Error = "agent thoát với mã " + strconv.Itoa(r.ExitCode) + ": " + truncate(strings.TrimSpace(r.Tail), 300)
	}
	return res
}

// claudeResumeMissingRe khớp thông báo của `claude --resume <id>` khi phiên không còn (đo trên claude 2.x: "No conversation found
// with session ID: <uuid>", thoát mã 1, không in JSON). Chỉ xét khi lần chạy là nối tiếp và không có đối tượng result.
var claudeResumeMissingRe = regexp.MustCompile(`(?i)no conversation found with session id`)

// parseClaudeJSON đọc kết quả `--output-format json` của Claude Code. Chấp nhận
// cả đầu ra có dòng log phía trước: lấy đối tượng JSON cuối cùng có type=result.
func parseClaudeJSON(out []byte, res *AgentResult) {
	type usage struct {
		InputTokens              *int64 `json:"input_tokens"`
		CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
		OutputTokens             *int64 `json:"output_tokens"`
	}
	type modelUse struct {
		CostUSD float64 `json:"costUSD"`
	}
	var r struct {
		Type         string              `json:"type"`
		Subtype      string              `json:"subtype"`
		IsError      bool                `json:"is_error"`
		NumTurns     *int64              `json:"num_turns"`
		TotalCostUSD *float64            `json:"total_cost_usd"`
		Usage        *usage              `json:"usage"`
		ModelUsage   map[string]modelUse `json:"modelUsage"`
		Result       string              `json:"result"`
		APIStatus    int                 `json:"api_error_status"`
		Terminal     string              `json:"terminal_reason"`
		SessionID    string              `json:"session_id"`
	}
	found := false
	for _, cand := range jsonCandidates(out) {
		if json.Unmarshal(cand, &r) == nil && (r.Type == "result" || r.TotalCostUSD != nil || r.NumTurns != nil) {
			found = true
			break
		}
	}
	if !found {
		res.NoResult = true
		return
	}
	if r.SessionID != "" {
		res.SessionID = r.SessionID
	}
	res.NumTurns = r.NumTurns
	res.CostUSD = r.TotalCostUSD
	res.Text = r.Result
	if u := r.Usage; u != nil {
		if u.InputTokens != nil {
			total := *u.InputTokens
			for _, p := range []*int64{u.CacheCreationInputTokens, u.CacheReadInputTokens} {
				if p != nil {
					total += *p
				}
			}
			res.InputTokens = &total
		}
		res.OutputTokens = u.OutputTokens
	}
	if len(r.ModelUsage) > 0 {
		names := make([]string, 0, len(r.ModelUsage))
		for k := range r.ModelUsage {
			names = append(names, k)
		}
		// Mô hình chính = mô hình tốn nhiều nhất; các mô hình phụ ghi sau.
		sort.Slice(names, func(i, j int) bool {
			ci, cj := r.ModelUsage[names[i]].CostUSD, r.ModelUsage[names[j]].CostUSD
			if ci != cj {
				return ci > cj
			}
			return names[i] < names[j]
		})
		res.Model = strings.Join(names, ",")
	}
	if r.IsError && res.Error == "" {
		res.Error = "agent báo lỗi: " + r.Subtype + " " + truncate(r.Result, 200)
	}
	if r.IsError {
		res.Infra, res.QuotaHit = classifyInfra(r.APIStatus, r.Terminal, r.Result)
	}
}

// quotaRe khớp thông báo hết hạn mức của Claude Code ("You've hit your 5-hour limit", "usage limit reached", "Rate limit
// exceeded", "rate_limit_error", "quota exceeded", ...). Chỉ nhận cụm báo hạn mức thật: văn bản tự do của subagent
// ("chưa xong rate limiter", "test đỏ ở internal/quota") không được coi là lỗi hạ tầng.
var quotaRe = regexp.MustCompile(`(?i)\b(?:hit|reached|exceeded) your .{0,40}limits?\b|\bexceed(?:s|ed)? .{0,40}rate limits?\b|\b(?:usage|rate|weekly|monthly|\d+-hour) limit(?:ed| reached| exceeded| hit)\b|rate_limit_error|quota exceeded|exceeded .{0,30}quota|insufficient_quota`)

// classifyInfra phân loại lỗi agent báo: hạn mức (429 hoặc thông báo hết hạn mức) và lỗi
// API phía máy chủ là lỗi hạ tầng. Trả về lý do rỗng nếu là lỗi bình thường của agent.
func classifyInfra(apiStatus int, terminal, result string) (string, bool) {
	switch {
	case apiStatus == 429 || quotaRe.MatchString(result):
		return "hết hạn mức sử dụng: " + truncate(strings.TrimSpace(result), 160), true
	case apiStatus >= 500 || terminal == "api_error":
		return fmt.Sprintf("lỗi API (mã %d): %s", apiStatus, truncate(strings.TrimSpace(result), 160)), false
	}
	return "", false
}

// parseClaudeSkills đọc đầu ra `--output-format stream-json`: mỗi dòng type=assistant có
// thể chứa khối tool_use tên Skill, đầu vào {"skill": "<tên>"}. Trả về slice không nil
// (rỗng = đã đo, không skill nào được gọi) để phân biệt với "không đo được".
func parseClaudeSkills(out []byte) []string {
	names := []string{}
	for _, line := range bytes.Split(out, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string `json:"type"`
					Name  string `json:"name"`
					Input struct {
						Skill string `json:"skill"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "assistant" {
			continue
		}
		for _, c := range ev.Message.Content {
			if c.Type == "tool_use" && c.Name == "Skill" && c.Input.Skill != "" && !slices.Contains(names, c.Input.Skill) {
				names = append(names, c.Input.Skill)
			}
		}
	}
	return names
}

func jsonCandidates(out []byte) [][]byte {
	t := bytes.TrimSpace(out)
	cands := [][]byte{t}
	lines := bytes.Split(t, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		l := bytes.TrimSpace(lines[i])
		if len(l) > 0 && l[0] == '{' {
			cands = append(cands, l)
		}
	}
	return cands
}

// CommandAgent chạy một lệnh tuỳ chỉnh làm agent (ví dụ harness khác, hoặc bộ
// giả lập trong kiểm thử). Đề bài được truyền qua stdin, biến BINT_EVAL_PROMPT_FILE,
// BINT_EVAL_CASE và BINT_EVAL_ARM. Nếu stdout là JSON cùng định dạng Claude Code
// thì số liệu được đọc từ đó.
type CommandAgent struct {
	Command string
}

func (a *CommandAgent) Name() string                   { return "command" }
func (a *CommandAgent) Version(context.Context) string { return "" }
func (a *CommandAgent) ReportsCost() bool              { return false }

func (a *CommandAgent) Run(ctx context.Context, req AgentRequest) AgentResult {
	promptFile := filepath.Join(filepath.Dir(req.LogPath), "prompt.txt")
	os.MkdirAll(filepath.Dir(promptFile), 0o700)
	if err := os.WriteFile(promptFile, []byte(req.Prompt), 0o600); err != nil {
		return AgentResult{ExitCode: -1, Error: err.Error()}
	}
	extra := []string{"BINT_EVAL_PROMPT_FILE=" + promptFile, "BINT_EVAL_CASE=" + req.CaseID, "BINT_EVAL_ARM=" + req.Arm}
	if req.MCPConfig != "" {
		extra = append(extra, "BINT_EVAL_MCP_CONFIG="+req.MCPConfig)
	}
	env := cleanEnv(append(append(slices.Clone(agentGitEnv), extra...), req.Env...)...)
	prog, args := shellCommand(a.Command)
	var stdout bytes.Buffer
	r := runProcess(ctx, req.Dir, prog, args, req.Timeout, req.LogPath, env, strings.NewReader(req.Prompt), &stdout)
	res := AgentResult{ExitCode: r.ExitCode, Duration: r.Duration, TimedOut: r.TimedOut}
	if r.Err != nil {
		res.Error = r.Err.Error()
	}
	parseClaudeJSON(stdout.Bytes(), &res)
	if res.Error == "" && r.ExitCode != 0 && !r.TimedOut {
		res.Error = "agent thoát với mã " + strconv.Itoa(r.ExitCode)
	}
	return res
}

// ClassifyInfraMessage phân loại một thông báo lỗi dạng văn bản (không có mã trạng thái riêng, ví dụ lý do subagent báo qua
// `bint run complete --failed`): hạn mức/429, API 5xx, quá tải là lỗi hạ tầng. Trả lý do rỗng nếu là lỗi bình thường của
// agent; quota=true khi là hạn mức (dừng cả đợt ở eval).
func ClassifyInfraMessage(msg string) (reason string, quota bool) { return codexInfra(msg) }
