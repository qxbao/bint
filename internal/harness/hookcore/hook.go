// Package hookcore là phần dùng chung của hook ghi nhận cho mọi harness (mục 13):
// ghi sự kiện vòng đời phiên, tệp được sửa, lệnh kiểm thử, lần dùng công cụ MCP
// của Bint vào spool; chèn ngữ cảnh theo đường dẫn trước khi agent đọc/sửa tệp; hỏi
// người khi sửa đường dẫn được bảo vệ. Mỗi harness mô tả khác biệt của nó (tên
// công cụ, cách lấy đường dẫn, định dạng đầu ra) bằng một Dialect; dữ liệu đầu vào
// được chuẩn hoá về Input trước khi xử lý.
//
// Hook không gọi mô hình, không mở SQLite, và không bao giờ chặn agent vì lỗi của
// chính nó. Sự kiện harness không cung cấp thì không được tự tổng hợp giả (mục 13.2).
package hookcore

import (
	"bint/internal/skills"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/ctxengine"
	"bint/internal/detect"
	"bint/internal/gitrepo"
	"bint/internal/hcomp"
	"bint/internal/knowledge"
	"bint/internal/pathglob"
	"bint/internal/pathutil"
	"bint/internal/spool"
	"bint/internal/state"
)

// Loại sự kiện đã chuẩn hoá.
const (
	EvSessionStart    = "session_start"
	EvSessionEnd      = "session_end"
	EvPreTool         = "pre_tool"
	EvPostTool        = "post_tool"
	EvPostToolFailure = "post_tool_failure"
	// EvPrompt: người dùng gửi yêu cầu (UserPromptSubmit); hook chèn ngữ cảnh theo đề bài.
	EvPrompt = "prompt"
	// EvStop: agent định kết thúc lượt trả lời (Stop của Claude Code). Chỉ harness có sự kiện
	// này mới có; harness khác không được giả lập bằng sự kiện khác (mục 13.2).
	EvStop = "stop"
	// EvSubagentStop: subagent kết thúc (SubagentStop của Claude Code); mang agent_id và đường dẫn transcript của nó.
	EvSubagentStop = "subagent_stop"
)

// SourceCompact là nguồn SessionStart sau khi harness nén ngữ cảnh của phiên đang chạy.
const SourceCompact = "compact"

// Input là dữ liệu hook đã chuẩn hoá.
type Input struct {
	SessionID string
	Cwd       string
	// Event là loại đã chuẩn hoá (Ev*); RawEvent là tên gốc của harness (dùng làm
	// một phần event_id để giữ ổn định với dữ liệu cũ).
	Event        string
	RawEvent     string
	Source       string
	Reason       string
	Model        string
	ToolName     string
	ToolInput    map[string]any
	ToolUseID    string
	ToolResponse string
	AgentType    string
	// AgentID: định danh subagent đang gọi công cụ (rỗng ở phiên chính). AgentTranscriptPath: transcript của subagent
	// (EvSubagentStop). Dùng để ghép sự kiện của subagent vào lượt chạy (mục 6.5) và tính chi phí (mục 6.6).
	AgentID             string
	AgentTranscriptPath string
	// Prompt: nội dung yêu cầu (EvPrompt).
	Prompt string
	// TranscriptPath: tệp transcript của phiên (nếu harness cung cấp ở SessionEnd).
	TranscriptPath string
	// StopHookActive: phiên đang tiếp tục do một hook stop trước đó (EvStop).
	StopHookActive bool
}

// ToolKind phân loại một lần gọi công cụ.
type ToolKind int

const (
	ToolOther ToolKind = iota
	ToolRead
	ToolEdit
	ToolShell
	ToolMCP
	ToolSkill
)

// ToolInfo mô tả một lần gọi công cụ theo cách hiểu của Bint.
type ToolInfo struct {
	Skill string // ToolSkill: tên skill được kích hoạt
	Kind  ToolKind
	// Paths: tệp được đọc/sửa (tương đối theo cwd hoặc tuyệt đối).
	Paths []string
	// Command: lệnh shell (ToolShell).
	Command string
	// Background: lệnh shell chạy nền (Monitor của Claude Code): PreToolUse áp guardrail như lệnh thường nhưng không chụp
	// working tree, vì lúc PostToolUse lệnh mới bắt đầu.
	Background bool
	// MCPTool: tên công cụ MCP của Bint, không có tiền tố (ToolMCP).
	MCPTool string
}

// Dialect mô tả khác biệt của một harness.
type Dialect struct {
	Harness string
	// Classify phân loại lần gọi công cụ.
	Classify func(tool string, input map[string]any) ToolInfo
	// InjectRead / InjectEdit: harness nhận ngữ cảnh chèn trước công cụ đọc / sửa tệp.
	InjectRead, InjectEdit bool
	// PreToolOutput dựng đầu ra cho sự kiện trước công cụ: text là ngữ cảnh chèn
	// (rỗng nếu không có), ask là lý do cần người duyệt (rỗng nếu không cần).
	PreToolOutput func(text, ask string) string
	// ProtectedPathHelp bổ sung cách tiếp tục riêng của harness khi cần duyệt.
	ProtectedPathHelp func(paths []string) string
	// ProtectedPathDeny cho biết ask đường dẫn bảo vệ được harness chuyển thành deny.
	ProtectedPathDeny bool
	// PostToolOutcome xác minh kết quả riêng của harness. nil giữ nguyên hợp
	// đồng Claude; known=false ghi test command nhưng không tạo tín hiệu pass/fail.
	PostToolOutcome func(Input, ToolInfo) (success, known bool)
	IsTestCommand   func(string, ...string) bool
	// PromptOutput dựng đầu ra chèn ngữ cảnh cho sự kiện yêu cầu (EvPrompt); nil = harness
	// không hỗ trợ chèn lúc nhận yêu cầu.
	PromptOutput func(text string) string
	// Usage đọc token của phiên từ transcript (nil nếu harness không hỗ trợ). Giá trị nil
	// nghĩa là không biết, không phải 0 (mục 9.2).
	Usage func(transcriptPath string) (in, out *int64)
	// UsageModels đọc token của phiên tách theo model và bậc giá (nil nếu harness không hỗ trợ; kết quả rỗng = không biết). Hook chỉ
	// ghi số này vào session.ended; quy USD làm ở bước nạp (runlog), không ở hook.
	UsageModels func(transcriptPath string) []ModelUsage
	// Khả năng thực thi guardrail (H1). Khác biệt giữa harness nằm ở đây, không rẽ nhánh theo
	// tên harness: PreToolDecisions là các quyết định quyền PreToolUse hiểu được ("deny",
	// "ask"); RemindPreTool: PreToolUse chèn được ngữ cảnh nhắc nhở; PreToolDecide dựng đầu ra
	// với quyết định tường minh (nil = chỉ có PreToolOutput); StopOutput dựng đầu ra chặn kết
	// thúc phiên (nil = harness không có sự kiện Stop). Guardrail đòi mức cao hơn khả năng thì
	// bị hạ xuống mức gần nhất được hỗ trợ (hcomp.Caps.Degrade).
	PreToolDecisions []string
	RemindPreTool    bool
	// SubagentReadonly: harness gửi agent_type cho công cụ của subagent và áp quyết định deny của PreToolUse cho cả
	// subagent, nên guardrail chỉ đọc dựng sẵn (readonly.go) có hiệu lực. Harness không có agent_type thì để false.
	SubagentReadonly bool
	PreToolDecide    func(text, decision, reason string) string
	StopOutput       func(reason string) string
	// SubagentPrompt trả prompt đầu tiên của subagent đang gọi công cụ (message user đầu transcript của nó). Cách tìm và đọc
	// nó là khác biệt theo harness; nil = harness không hỗ trợ và guardrail đường dẫn worktree (worktree_guard.go) không áp,
	// kể cả chính sách fail-closed. Không đọc được thì trả ok=false (hook không lỗi, không chờ).
	SubagentPrompt func(Input) (prompt string, ok bool)
	// SessionStartOutput dựng đầu ra chèn ngữ cảnh cho sự kiện SessionStart; nil = harness không hỗ trợ (không giả lập).
	SessionStartOutput func(text string) string
}

// Env cho phép kiểm thử thay thế đồng hồ và thư mục hiện tại.
type Env struct {
	BintVersion string
	// Build thay dấu build của binary đang chạy (kiểm thử: test binary không có thông tin VCS); nil = skills.CurrentBuild.
	Build func() skills.BuildStamp
	Now   func() time.Time
	Getwd func() (string, error)
}

// Result mô tả việc hook đã làm (để kiểm thử và chẩn đoán).
type Result struct {
	Written   bool
	SpoolFile string
	Skipped   string // lý do bỏ qua, nếu có
	// Output là dữ liệu in ra stdout cho harness (chèn ngữ cảnh / hỏi người), rỗng nếu không có.
	Output string
}

// EnvRunID: lượt chạy do `bint run` cấp cho tiến trình agent; hook gắn sự kiện vào đó.
const EnvRunID = "BINT_RUN_ID"

// EnvApprovedPaths: tệp được bảo vệ mà người đã duyệt cho tác vụ đang điều phối
// (mỗi dòng một đường dẫn tương đối); hook không hỏi lại các tệp này.
const EnvApprovedPaths = "BINT_APPROVED_PATHS"

var knowledgeRefRe = regexp.MustCompile(`\[k:([0-9A-HJKMNP-TV-Z]{26})\]`)
var itemIDRe = regexp.MustCompile(`item_id: ([0-9A-HJKMNP-TV-Z]{26})`)

// Handle xử lý một sự kiện hook đã chuẩn hoá và ghi tối đa một sự kiện vào spool.
// Bỏ qua yên lặng khi repository chưa được khởi tạo Bint hoặc sự kiện không thuộc
// phạm vi ghi nhận.
func Handle(ctx context.Context, hi Input, d Dialect, env Env) (Result, error) {
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.Getwd == nil {
		env.Getwd = os.Getwd
	}
	if hi.SessionID == "" || hi.Event == "" {
		return Result{Skipped: "thiếu mã phiên hoặc loại sự kiện"}, nil
	}
	cwd := hi.Cwd
	if cwd == "" {
		var err error
		if cwd, err = env.Getwd(); err != nil {
			return Result{}, err
		}
	}
	if p := os.Getenv(ctxengine.EvalEnv); p != "" {
		return handleEval(hi, d, cwd, p)
	}
	repo, err := gitrepo.Discover(ctx, cwd)
	if errors.Is(err, gitrepo.ErrNotRepo) {
		return Result{Skipped: "không phải repository Git"}, nil
	}
	if err != nil {
		return readonlyFailClosed(hi, d), err
	}
	cfg, cfgSrc, err := config.LoadFirst(repo.ConfigRoots(), false)
	if err != nil {
		return readonlyFailClosed(hi, d), err
	}
	paths, err := state.Resolve(repo, cfg)
	if err != nil {
		return Result{}, err
	}
	if !paths.Initialized() {
		return Result{Skipped: "repository chưa chạy bint init"}, nil
	}

	now := env.Now().UTC()
	h := d.Harness
	ev := spool.Event{
		SchemaVersion: spool.SchemaVersion,
		Source:        "hook:" + h,
		Timestamp:     now,
		Harness:       h,
		SessionID:     hi.SessionID,
		Worktree:      repo.Toplevel,
		Payload:       map[string]any{},
	}
	if hi.AgentType != "" {
		ev.Payload["agent_type"] = hi.AgentType
	}
	if hi.AgentID != "" {
		ev.Payload["agent_id"] = hi.AgentID
	}
	// Lượt chạy do `bint run` điều phối: sự kiện thuộc về lượt đó (mục 9.2).
	if id := strings.TrimSpace(os.Getenv(EnvRunID)); id != "" {
		ev.RunID = id
	}
	toolKey := func() string {
		if hi.ToolUseID != "" {
			return hi.ToolUseID
		}
		return now.Format(time.RFC3339Nano)
	}

	// Thành phần quy trình (H1): chỉ thành phần verified của repository có hiệu lực.
	var hset hcomp.Set
	hloaded := false
	harnessSet := func() hcomp.Set {
		if !hloaded {
			hloaded = true
			if cfgSrc.Project != "" {
				hset = hcomp.Load(filepath.Dir(filepath.Dir(cfgSrc.Project))).Select(hcomp.ModeOn).Files()
			}
		}
		return hset
	}
	isTestCmd := func(cmd string) bool {
		if detect.IsBintInvocation(cmd) {
			return false
		}
		var known []string
		for _, c := range []*string{cfg.Eval.TestCommand, cfg.Eval.SuggestedTestCommand} {
			if c != nil {
				known = append(known, *c)
			}
		}
		isTest := detect.IsTestCommand
		if d.IsTestCommand != nil {
			isTest = d.IsTestCommand
		}
		return isTest(cmd, known...)
	}
	newSessionGuard := func() *guard {
		note := func(kind string, dec hcomp.Decision, on string) {
			if kind == NoteEligible {
				return
			}
			ge := ev
			ge.Type = spool.GuardrailTriggered
			ge.Payload = map[string]any{"guardrail": dec.ID, "outcome": kind, "on": on, "action": dec.Action,
				"requested": dec.Requested, "blocked": dec.Block}
			ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", dec.ID, kind, on)
			spool.Write(paths.Spool, ge)
		}
		return newGuard(harnessSet(), hcomp.SessionPath(paths.Runtime, h, hi.SessionID), d, isTestCmd, note)
	}

	switch hi.Event {
	case EvStop:
		if d.StopOutput == nil {
			return Result{Skipped: "harness không có sự kiện Stop"}, nil
		}
		g := newSessionGuard()
		if g == nil {
			return Result{Skipped: "không có guardrail"}, nil
		}
		if reason := g.stop(hi.StopHookActive); reason != "" {
			return Result{Output: d.StopOutput(reason)}, nil
		}
		return Result{Skipped: "guardrail không chặn kết thúc"}, nil
	case EvPrompt:
		if d.PromptOutput == nil || !cfg.Context.Interfaces.PathHooks || cfgSrc.Project == "" || strings.TrimSpace(hi.Prompt) == "" {
			return Result{Skipped: "không chèn ngữ cảnh theo đề bài"}, nil
		}
		kroot := filepath.Dir(filepath.Dir(cfgSrc.Project))
		mem := ctxengine.NewSessionMemory(paths.Runtime, h, hi.SessionID)
		pack, ok := injectPaths(time.Duration(cfg.Context.PathHookTimeoutMS)*time.Millisecond, func() (ctxengine.Pack, error) {
			items, _, err := knowledge.NewStore(kroot).List()
			if err != nil {
				return ctxengine.Pack{}, err
			}
			e := &ctxengine.Engine{Items: items, Src: &knowledge.WorktreeSource{Root: kroot},
				MaxTokens: cfg.Context.MaxTokens, PathMaxItems: cfg.Context.PathMaxItems,
				LessonGlobalK: cfg.Context.Lessons.GlobalK, LessonMaxTokens: cfg.Context.Lessons.MaxTokens}
			return e.ForTask(ctx, hi.Prompt, nil)
		})
		if !ok || len(pack.Entries) == 0 && len(pack.Lessons) == 0 {
			return Result{Skipped: "không có tri thức khớp đề bài"}, nil
		}
		mem.Add(pack.IDs())
		cev := ctxengine.ContextEvent(h, hi.SessionID, repo.Toplevel, ctxengine.ChannelHookTask, toolKey(), pack, now)
		cev.Source = "hook:" + h
		cev.RunID = ev.RunID
		f, err := spool.Write(paths.Spool, cev)
		if err != nil {
			return Result{}, err
		}
		return Result{Written: true, SpoolFile: f, Output: d.PromptOutput(pack.Render())}, nil
	case EvSubagentStop:
		// Subagent kết thúc: ghi agent_id + đường dẫn transcript (nguồn token của driver session, mục 6.6). Harness không
		// gửi agent_id thì không có gì để ghi (không giả lập).
		if hi.AgentID == "" {
			return Result{Skipped: "SubagentStop không có agent_id"}, nil
		}
		ev.Type = spool.SubagentStopped
		if hi.AgentTranscriptPath != "" {
			ev.Payload["agent_transcript_path"] = hi.AgentTranscriptPath
		}
		ev.EventID = EventID(h, hi.SessionID, hi.RawEvent, hi.AgentID)
		// Lỗi ghi tệp runtime bị bỏ qua: sự kiện trong spool vẫn là bản ghi chính (workflow có đường dự phòng).
		_ = WriteSubagentRecord(paths.Runtime, SubagentRecord{AgentID: hi.AgentID, AgentType: hi.AgentType,
			TranscriptPath: hi.AgentTranscriptPath, At: now.Format(time.RFC3339)})
	case EvPreTool:
		info := d.Classify(hi.ToolName, hi.ToolInput)
		// Guardrail chỉ đọc dựng sẵn cho subagent planner/reviewer (mục 6.4a): chạy trước mọi việc khác của nhánh này.
		if d.SubagentReadonly && d.PreToolDecide != nil {
			if deny, reason := readonlyDecision(hi.AgentType, hi.ToolName, info, cfg.Workflow.Agent.ReadonlyTools); deny {
				on := hcomp.OnPreBash
				if info.Kind == ToolEdit {
					on = hcomp.OnPreEdit
				}
				ge := ev
				ge.Type = spool.GuardrailTriggered
				ge.Payload = map[string]any{"guardrail": GuardrailReadonly, "outcome": "fired", "on": on, "action": hcomp.ActDeny,
					"requested": hcomp.ActDeny, "blocked": true, "agent_type": hi.AgentType, "tool": hi.ToolName}
				if hi.AgentID != "" {
					ge.Payload["agent_id"] = hi.AgentID
				}
				if info.Kind == ToolShell {
					ge.Payload["command"] = detect.Redact(info.Command, 300)
				}
				ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", GuardrailReadonly, "fired", on)
				f, _ := spool.Write(paths.Spool, ge) // lỗi ghi spool không được làm mất quyết định deny
				return Result{Written: f != "", SpoolFile: f, Output: d.PreToolDecide("", hcomp.ActDeny, reason)}, nil
			}
		}
		// Rào đọc của bước b-goal (deny_read.go): chỉ khi Runner đặt BINT_DENY_READ cho tiến trình này; plan.md/tasks.md nằm ngoài
		// repository nên phải chặn trước bộ lọc "tệp ngoài repository" bên dưới.
		if env := denyReadEnv(d, hi, paths.Runtime); env != "" && d.PreToolDecide != nil && containsDecision(d.PreToolDecisions, "deny") {
			if hit, deny := denyReadDecision(env, hi.ToolInput); deny {
				ge := ev
				ge.Type = spool.GuardrailTriggered
				ge.Payload = map[string]any{"guardrail": GuardrailDenyRead, "outcome": "fired", "on": hcomp.OnPreBash, "action": hcomp.ActDeny,
					"requested": hcomp.ActDeny, "blocked": true, "agent_type": hi.AgentType, "tool": hi.ToolName}
				if info.Kind == ToolShell {
					ge.Payload["command"] = detect.Redact(info.Command, 300)
				}
				ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", GuardrailDenyRead, "fired")
				f, _ := spool.Write(paths.Spool, ge) // lỗi ghi spool không được làm mất quyết định deny
				return Result{Written: f != "", SpoolFile: f, Output: d.PreToolDecide("", hcomp.ActDeny, denyReadReason(hit))}, nil
			}
		}
		// Guardrail đường dẫn worktree cho bint-implementer của driver session (mục 7): trước bộ lọc "tệp ngoài repository"
		// vì worktree của tác vụ nằm ngoài cây gốc.
		if d.SubagentPrompt != nil && d.PreToolDecide != nil && hi.AgentType == SubagentImplementer &&
			(info.Kind == ToolEdit || info.Kind == ToolShell) && HasSessionSteps(paths.Runtime) {
			chk := worktreeCheck{AgentType: hi.AgentType, Tool: hi.ToolName, Info: info, Cwd: cwd}
			if prompt, ok := d.SubagentPrompt(hi); ok {
				if tid, _, run, ok := PromptTaskHeader(prompt); ok {
					if rec, ok := ReadSessionStep(paths.Runtime, run); ok && rec.TaskID == tid {
						chk.Step = &rec
					}
				}
			}
			if chk.Step == nil {
				chk.Live = LiveIsolatedSteps(paths.Runtime, now)
			}
			if v := worktreeDecision(chk); v.Deny {
				on := hcomp.OnPreBash
				if info.Kind == ToolEdit {
					on = hcomp.OnPreEdit
				}
				ge := ev
				ge.Type = spool.GuardrailTriggered
				ge.Payload = map[string]any{"guardrail": GuardrailWorktree, "outcome": v.Outcome, "on": on, "action": hcomp.ActDeny,
					"requested": hcomp.ActDeny, "blocked": true, "agent_type": hi.AgentType, "tool": hi.ToolName}
				if hi.AgentID != "" {
					ge.Payload["agent_id"] = hi.AgentID
				}
				if info.Kind == ToolShell {
					ge.Payload["command"] = detect.Redact(info.Command, 300)
				} else if len(info.Paths) > 0 {
					ge.Payload["paths"] = info.Paths
				}
				if chk.Step != nil {
					ge.Payload["task_id"], ge.Payload["run_id"], ge.Payload["worktree"] = chk.Step.TaskID, chk.Step.RunID, chk.Step.Worktree
				}
				ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", GuardrailWorktree, v.Outcome, on)
				f, _ := spool.Write(paths.Spool, ge) // lỗi ghi spool không được làm mất quyết định deny
				return Result{Written: f != "", SpoolFile: f, Output: d.PreToolDecide("", hcomp.ActDeny, v.Reason)}, nil
			}
		}
		if info.Kind == ToolShell {
			// Ảnh chụp working tree trước lệnh shell, để phát hiện tệp lệnh đó sửa (PostTool). Lệnh nền (Monitor) không có
			// PostTool ứng với lúc chạy xong nên không chụp.
			if !info.Background {
				sctx, cancel := context.WithTimeout(ctx, snapTimeout(cfg.Context.PathHookTimeoutMS))
				defer cancel()
				if snap, ok := takeSnapshot(sctx, repo.Toplevel, nil); ok {
					saveSnapshot(paths.Runtime, h, hi.SessionID, hi.ToolUseID, snap)
				}
			}
			if why := wideTestDenial(paths.Runtime, info.Command); why != "" && d.PreToolDecide != nil && containsDecision(d.PreToolDecisions, "deny") {
				ge := ev
				ge.Type = spool.GuardrailTriggered
				ge.Payload = map[string]any{"guardrail": GuardrailWideTest, "outcome": "fired", "on": hcomp.OnPreBash, "action": hcomp.ActDeny,
					"requested": hcomp.ActDeny, "blocked": true, "tool": hi.ToolName, "command": detect.Redact(info.Command, 300)}
				ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", GuardrailWideTest, "fired", hcomp.OnPreBash)
				f, _ := spool.Write(paths.Spool, ge)
				return Result{Written: f != "", SpoolFile: f, Output: d.PreToolDecide("", hcomp.ActDeny, why)}, nil
			}
			if g := newSessionGuard(); g != nil {
				gout := g.pre(hcomp.OnPreBash, nil, info.Command)
				if out := gout.merge(d, "", ""); out != "" {
					if gout.Deny != "" && d.PreToolDecide != nil && containsDecision(d.PreToolDecisions, "deny") {
						recordDenied(paths.Spool, ev, h, hi, toolKey(), nil, nil, gout.Deny)
					}
					return Result{Output: out}, nil
				}
			}
			if d.RemindPreTool && d.PreToolOutput != nil && wideTestNudge(hcomp.SessionPath(paths.Runtime, h, hi.SessionID), hi.AgentType, info.Command) {
				ge := ev
				ge.Type = spool.GuardrailTriggered
				ge.Payload = map[string]any{"guardrail": GuardrailWideTestNudge, "outcome": "fired", "on": hcomp.OnPreBash, "action": hcomp.ActRemind,
					"requested": hcomp.ActRemind, "blocked": false, "tool": hi.ToolName, "command": detect.Redact(info.Command, 300)}
				ge.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "guardrail", GuardrailWideTestNudge, "fired", hcomp.OnPreBash)
				f, _ := spool.Write(paths.Spool, ge)
				return Result{Written: f != "", SpoolFile: f, Output: d.PreToolOutput(WideTestNudge, "")}, nil
			}
			return Result{Skipped: "ảnh chụp trước lệnh shell"}, nil
		}
		if info.Kind != ToolRead && info.Kind != ToolEdit {
			return Result{Skipped: "công cụ không đọc/sửa tệp"}, nil
		}
		var rels []string
		if info.Kind == ToolEdit {
			rels = editRels(repo.Toplevel, cwd, info.Paths)
		} else {
			for _, p := range info.Paths {
				if rel, inside := RelPath(repo.Toplevel, cwd, p); inside {
					rels = append(rels, rel)
				}
			}
		}
		if len(rels) == 0 {
			return Result{Skipped: "tệp nằm ngoài repository"}, nil
		}
		// Tệp được đọc (P6, mục 10.2): dữ liệu cho phát hiện khám phá lặp lại. Ghi trước
		// mọi nhánh bên dưới; lỗi ghi không chặn agent.
		if info.Kind == ToolRead {
			rev := ev
			rev.Type = spool.FileRead
			rev.Payload = map[string]any{"paths": rels, "tool": hi.ToolName}
			rev.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), "read")
			spool.Write(paths.Spool, rev)
		}
		// Giới hạn vận hành (mục 5): sửa đường dẫn được bảo vệ cần người duyệt. Hook chỉ
		// yêu cầu harness hỏi người dùng, không tự quyết.
		ask := ""
		var protectedHits []string
		if info.Kind == ToolEdit && cfgSrc.Project != "" {
			for _, rel := range rels {
				if pathglob.MatchAny(cfg.Limits.ProtectedPaths, rel) && !approvedPath(rel) {
					protectedHits = append(protectedHits, rel)
				}
			}
			if len(protectedHits) > 0 {
				ask = fmt.Sprintf("Bint: %s thuộc đường dẫn được bảo vệ (limits.protected_paths trong .bint/config.yml); thay đổi cần người dùng duyệt.", strings.Join(protectedHits, ", "))
				if d.ProtectedPathHelp != nil {
					ask += d.ProtectedPathHelp(protectedHits)
				}
			}
		}
		// Guardrail pre_edit (H1): nhắc/hỏi/chặn trước khi sửa; gộp với yêu cầu hỏi ở trên.
		var gout guardOut
		if info.Kind == ToolEdit {
			if g := newSessionGuard(); g != nil {
				gout = g.pre(hcomp.OnPreEdit, rels, "")
			}
		}
		denyProtected := len(protectedHits) > 0 && d.ProtectedPathDeny
		denyGuardrail := gout.Deny != "" && d.PreToolDecide != nil && containsDecision(d.PreToolDecisions, "deny")
		recordDenial := func(output string) {
			if output != "" && (denyProtected || denyGuardrail) {
				reason := strings.TrimSpace(strings.Join([]string{gout.Deny, ask}, " "))
				recordDenied(paths.Spool, ev, h, hi, toolKey(), rels, protectedHits, reason)
			}
		}
		inject := (info.Kind == ToolRead && d.InjectRead) || (info.Kind == ToolEdit && d.InjectEdit)
		if !inject || !cfg.Context.Interfaces.PathHooks || cfgSrc.Project == "" {
			if out := gout.merge(d, "", ask); out != "" {
				recordDenial(out)
				return Result{Output: out}, nil
			}
			if !inject {
				return Result{Skipped: "harness không nhận ngữ cảnh chèn cho công cụ này"}, nil
			}
			return Result{Skipped: "context.interfaces.path_hooks tắt"}, nil
		}
		kroot := filepath.Dir(filepath.Dir(cfgSrc.Project))
		mem := ctxengine.NewSessionMemory(paths.Runtime, h, hi.SessionID)
		// Chỉ dẫn riêng (guidance domain:<glob>) khớp tệp: chèn một lần mỗi phiên.
		domText := domainGuidanceText(harnessSet(), hcomp.SessionPath(paths.Runtime, h, hi.SessionID), rels,
			hcomp.RenderOpts{MCP: cfg.Context.Interfaces.MCP})
		pack, ok := injectPaths(time.Duration(cfg.Context.PathHookTimeoutMS)*time.Millisecond, func() (ctxengine.Pack, error) {
			items, _, err := knowledge.NewStore(kroot).List()
			if err != nil {
				return ctxengine.Pack{}, err
			}
			e := &ctxengine.Engine{Items: items, Src: &knowledge.WorktreeSource{Root: kroot},
				MaxTokens: cfg.Context.MaxTokens, PathMaxItems: cfg.Context.PathMaxItems,
				LessonGlobalK: cfg.Context.Lessons.GlobalK, LessonMaxTokens: cfg.Context.Lessons.MaxTokens}
			return e.ForPaths(rels, mem.Seen()), nil
		})
		if !ok || len(pack.Entries) == 0 && len(pack.Lessons) == 0 {
			if out := gout.merge(d, domText, ask); out != "" {
				recordDenial(out)
				return Result{Output: out}, nil
			}
			if !ok {
				return Result{Skipped: "quá hạn hoặc lỗi khi truy xuất theo đường dẫn"}, nil
			}
			return Result{Skipped: "không có tri thức khớp " + strings.Join(rels, ", ")}, nil
		}
		mem.Add(pack.IDs())
		cev := ctxengine.ContextEvent(h, hi.SessionID, repo.Toplevel, ctxengine.ChannelHookPath, toolKey(), pack, now)
		cev.Source = "hook:" + h
		cev.RunID = ev.RunID
		f, err := spool.Write(paths.Spool, cev)
		if err != nil {
			return Result{}, err
		}
		out := gout.merge(d, joinText(pack.Render(), domText), ask)
		recordDenial(out)
		return Result{Written: true, SpoolFile: f, Output: out}, nil
	case EvSessionStart:
		ev.Type = spool.SessionStarted
		ev.Payload["source"] = hi.Source
		// Ngữ cảnh vừa bị nén: tri thức đã chèn trước đó không còn trong tầm nhìn của agent, nên
		// quên bộ nhớ "đã chèn" của phiên để lần đọc sau chèn lại. Lỗi xoá bị bỏ qua (hook không
		// chặn agent); resume/startup giữ nguyên vì ngữ cảnh không mất.
		if hi.Source == SourceCompact && hi.SessionID != "" {
			_ = ctxengine.NewSessionMemory(paths.Runtime, h, hi.SessionID).Reset()
		}
		ev.Payload["bint_version"] = env.BintVersion
		if hi.Model != "" {
			ev.Payload["model"] = hi.Model
		}
		if g := gitrepo.HeadCommit(ctx, repo.Toplevel); g != "" {
			ev.Payload["git_head"] = g
		}
		if b := gitrepo.Branch(ctx, repo.Toplevel); b != "" {
			ev.Payload["git_branch"] = b
		}
		ev.Payload["linked_worktree"] = repo.IsLinkedWorktree()
		// Hai lần gọi trùng (hook cài ở hai phạm vi) rơi vào cùng một giây.
		ev.EventID = EventID(h, hi.SessionID, hi.RawEvent, hi.Source, now.Truncate(time.Second).Format(time.RFC3339))
	case EvSessionEnd:
		ev.Type = spool.SessionEnded
		ev.Payload["reason"] = hi.Reason
		if d.Usage != nil && hi.TranscriptPath != "" {
			var models []ModelUsage
			if d.UsageModels != nil {
				models = d.UsageModels(hi.TranscriptPath)
			}
			if len(models) > 0 {
				// Một lần đọc transcript cho cả tổng token lẫn usage theo model. Không tính cost_usd ở hook (nhanh, không mở
				// SQLite, không đọc bảng giá) và không ghi đường dẫn transcript: bước nạp (runlog.IngestWith) quy USD từ usage_models,
				// đánh dấu cost_source = estimated.
				var in, out int64
				for _, m := range models {
					in += m.Input + m.CacheWrite + m.CacheRead
					out += m.Output
				}
				ev.Payload["input_tokens"], ev.Payload["output_tokens"] = in, out
				ev.Payload["usage_models"] = models
			} else {
				in, out := d.Usage(hi.TranscriptPath)
				if in != nil {
					ev.Payload["input_tokens"] = *in
				}
				if out != nil {
					ev.Payload["output_tokens"] = *out
				}
			}
		}
		ev.EventID = EventID(h, hi.SessionID, hi.RawEvent, hi.Reason, now.Truncate(time.Second).Format(time.RFC3339))
	case EvPostTool, EvPostToolFailure:
		ok := hi.Event == EvPostTool
		known := true
		info := d.Classify(hi.ToolName, hi.ToolInput)
		if d.PostToolOutcome != nil {
			ok, known = d.PostToolOutcome(hi, info)
		}
		if known {
			ev.Payload["ok"] = ok
		}
		ev.Payload["tool"] = hi.ToolName
		ev.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey())
		// Trạng thái phiên cho guardrail (H1): tệp đã sửa và lệnh đã chạy. Ghi trước các nhánh
		// bên dưới vì chúng có thể trả về sớm.
		if info.Kind == ToolEdit || info.Kind == ToolShell {
			if g := newSessionGuard(); g != nil {
				var edits []string
				if info.Kind == ToolEdit && ok {
					edits = editRels(repo.Toplevel, cwd, info.Paths)
				}
				g.post(edits, info.Command, info.Kind == ToolShell)
			}
		}
		switch info.Kind {
		case ToolMCP:
			if !ok {
				return Result{Skipped: "công cụ MCP của Bint lỗi"}, nil
			}
			if skip := mcpEvent(&ev, info.MCPTool, hi); skip != "" {
				return Result{Skipped: skip}, nil
			}
		case ToolSkill:
			if !ok || info.Skill == "" {
				return Result{Skipped: "lần gọi skill không thành công"}, nil
			}
			ev.Type = spool.SkillActivated
			ev.Payload["skill"] = info.Skill
			ev.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), info.Skill)
		case ToolEdit:
			rels := editRels(repo.Toplevel, cwd, info.Paths)
			if len(rels) == 0 {
				return Result{Skipped: "tệp nằm ngoài repository"}, nil
			}
			ev.Type = spool.FileModified
			if len(rels) == 1 {
				ev.Payload["path"] = rels[0]
				break
			}
			// Một lần gọi sửa nhiều tệp (apply_patch): mỗi tệp một sự kiện.
			res := Result{Written: true}
			for _, rel := range rels {
				e := ev
				e.Payload = map[string]any{"path": rel}
				for k, v := range ev.Payload {
					e.Payload[k] = v
				}
				e.Payload["path"] = rel
				e.EventID = EventID(h, hi.SessionID, hi.RawEvent, toolKey(), rel)
				f, err := spool.Write(paths.Spool, e)
				if err != nil {
					return Result{}, err
				}
				res.SpoolFile = f
			}
			return res, nil
		case ToolShell:
			shellModified(ctx, ev, paths.Spool, paths.Runtime, repo.Toplevel, hi.ToolUseID, snapTimeout(cfg.Context.PathHookTimeoutMS))
			if detect.IsBintInvocation(info.Command) {
				return Result{Skipped: "lệnh gọi CLI của Bint, không phải kiểm thử"}, nil
			}
			if !isTestCmd(info.Command) {
				return Result{Skipped: "lệnh shell không phải kiểm thử"}, nil
			}
			ev.Type = spool.TestCompleted
			ev.Payload["command"] = detect.Redact(info.Command, 300)
			// Lệnh đã được người xác nhận (eval.test_command) cho tín hiệu kết quả mạnh (mục 9.6).
			if isConfirmedTest(cfg.Eval.TestCommand, info.Command) {
				ev.Payload["confirmed"] = true
			}
		default:
			return Result{Skipped: "công cụ không thuộc phạm vi ghi nhận"}, nil
		}
	default:
		return Result{Skipped: "sự kiện không thuộc phạm vi ghi nhận: " + hi.RawEvent}, nil
	}

	f, err := spool.Write(paths.Spool, ev)
	if err != nil {
		return Result{}, err
	}
	res := Result{Written: true, SpoolFile: f}
	if hi.Event == EvSessionStart && d.SessionStartOutput != nil && cfgSrc.Project != "" {
		res.Output = staleBinaryReminder(d, filepath.Dir(filepath.Dir(cfgSrc.Project)), env)
	}
	return res, nil
}

func containsDecision(decisions []string, want string) bool {
	for _, decision := range decisions {
		if decision == want {
			return true
		}
	}
	return false
}

func recordDenied(dir string, base spool.Event, harness string, hi Input, toolKey string, paths, protectedPaths []string, reason string) {
	if dir == "" || base.RunID == "" {
		return
	}
	ev := base
	ev.Type = spool.ToolDenied
	ev.EventID = EventID(harness, hi.SessionID, hi.RawEvent, toolKey, "deny")
	ev.Payload = map[string]any{"paths": paths, "protected_paths": protectedPaths, "tool": hi.ToolName,
		"tool_use_id": hi.ToolUseID, "reason": reason}
	// A recording failure must not change the hook's fail-open behavior.
	_ = spool.WriteDenial(dir, ev)
}

// mcpEvent điền sự kiện cho lần gọi công cụ MCP của Bint (mục 9.7): truy xuất,
// trích dẫn, quan sát. ID được lấy từ đầu ra của server (đã kiểm tra tồn tại).
func mcpEvent(ev *spool.Event, tool string, hi Input) string {
	resp := hi.ToolResponse
	refs := func() []any {
		seen := map[string]bool{}
		var out []any
		for _, m := range knowledgeRefRe.FindAllStringSubmatch(resp, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
		return out
	}
	switch tool {
	case "context_for_task", "context_for_paths":
		ids := refs()
		if len(ids) == 0 {
			return "truy xuất MCP không trả mục nào"
		}
		ev.Type = spool.ContextRetrieved
		ev.Payload["channel"] = map[string]string{"context_for_task": ctxengine.ChannelMCPTask, "context_for_paths": ctxengine.ChannelMCPPaths}[tool]
		ev.Payload["ids"] = ids
		if t, _ := hi.ToolInput["task"].(string); t != "" {
			ev.Payload["query"] = detect.Redact(t, 300)
		}
	case "cite_knowledge":
		ids := refs()
		if len(ids) == 0 {
			return "trích dẫn không hợp lệ"
		}
		ev.Type = spool.KnowledgeCited
		ev.Payload["ids"] = ids
		if n, _ := hi.ToolInput["note"].(string); n != "" {
			ev.Payload["note"] = detect.Redact(n, 300)
		}
	case "report_observation":
		ev.Type = spool.ObservationReported
		for _, k := range []string{"kind", "title", "body"} {
			if v, _ := hi.ToolInput[k].(string); v != "" {
				ev.Payload[k] = detect.Redact(v, 2000)
			}
		}
		if ps, ok := hi.ToolInput["paths"].([]any); ok {
			ev.Payload["paths"] = ps
		}
		if m := itemIDRe.FindStringSubmatch(resp); m != nil {
			ev.Payload["item_id"] = m[1]
		}
	default:
		return "công cụ MCP chỉ đọc, không ghi nhận"
	}
	return ""
}

func approvedPath(rel string) bool {
	for _, l := range strings.Split(os.Getenv(EnvApprovedPaths), "\n") {
		if strings.TrimSpace(l) == rel {
			return true
		}
	}
	return false
}

// injectPaths chạy truy xuất theo đường dẫn trong giới hạn thời gian; quá hạn thì
// bỏ qua để không chặn agent (mục 13.1).
func injectPaths(d time.Duration, f func() (ctxengine.Pack, error)) (ctxengine.Pack, bool) {
	if d <= 0 {
		d = 1500 * time.Millisecond
	}
	type res struct {
		p   ctxengine.Pack
		err error
	}
	ch := make(chan res, 1)
	go func() {
		p, err := f()
		ch <- res{p, err}
	}()
	select {
	case r := <-ch:
		return r.p, r.err == nil
	case <-time.After(d):
		return ctxengine.Pack{}, false
	}
}

// handleEval phục vụ lượt đánh giá nhánh bint: chèn theo đường dẫn và thực thi guardrail của
// bản dựng thành phần quy trình (H2); ghi nhật ký vào tệp của lượt (không có thư mục trạng thái).
func handleEval(hi Input, d Dialect, cwd, cfgPath string) (Result, error) {
	if hi.Event == EvPrompt {
		return handleEvalPrompt(hi, d, cfgPath)
	}
	switch hi.Event {
	case EvPreTool, EvPostTool, EvPostToolFailure, EvStop:
	default:
		return Result{Skipped: "chế độ đánh giá: chỉ chèn theo đề bài, đường dẫn và guardrail"}, nil
	}
	ec, err := ctxengine.LoadEvalConfig(cfgPath)
	if err != nil {
		return Result{}, err
	}
	logDir := filepath.Dir(ec.Log)
	var hset hcomp.Set
	var g *guard
	if ec.HarnessDir != "" {
		hset = hcomp.LoadDir(ec.HarnessDir).Select(hcomp.ModeAll)
		isTest := func(cmd string) bool {
			if detect.IsBintInvocation(cmd) {
				return false
			}
			f := detect.IsTestCommand
			if d.IsTestCommand != nil {
				f = d.IsTestCommand
			}
			return f(cmd, ec.TestCommands...)
		}
		note := func(kind string, dec hcomp.Decision, on string) {
			ctxengine.AppendLog(ec.Log, ctxengine.LogLine{Channel: ctxengine.ChannelGuardrail, Guardrail: dec.ID, Outcome: kind,
				On: on, Action: dec.Action, Blocked: dec.Block || dec.Action == hcomp.ActAsk || dec.Action == hcomp.ActDeny})
		}
		g = newGuard(hset, hcomp.SessionPath(logDir, d.Harness, hi.SessionID), d, isTest, note)
	}
	rels := func(info ToolInfo) []string {
		var out []string
		for _, p := range info.Paths {
			if rel, inside := RelPath(ec.Root, cwd, p); inside {
				out = append(out, rel)
			}
		}
		return out
	}

	switch hi.Event {
	case EvStop:
		if g == nil || d.StopOutput == nil {
			return Result{Skipped: "không có guardrail ở Stop"}, nil
		}
		if reason := g.stop(hi.StopHookActive); reason != "" {
			return Result{Output: d.StopOutput(reason)}, nil
		}
		return Result{Skipped: "guardrail không chặn kết thúc"}, nil
	case EvPostTool, EvPostToolFailure:
		if g == nil {
			return Result{Skipped: "không có guardrail"}, nil
		}
		info := d.Classify(hi.ToolName, hi.ToolInput)
		var edits []string
		if info.Kind == ToolEdit && hi.Event == EvPostTool {
			edits = rels(info)
		}
		if info.Kind == ToolEdit || info.Kind == ToolShell {
			g.post(edits, info.Command, info.Kind == ToolShell)
		}
		return Result{Skipped: "đã ghi trạng thái guardrail"}, nil
	}

	info := d.Classify(hi.ToolName, hi.ToolInput)
	if info.Kind == ToolShell {
		if g != nil {
			if out := g.pre(hcomp.OnPreBash, nil, info.Command).merge(d, "", ""); out != "" {
				return Result{Output: out}, nil
			}
		}
		return Result{Skipped: "lệnh shell"}, nil
	}
	inject := (info.Kind == ToolRead && d.InjectRead) || (info.Kind == ToolEdit && d.InjectEdit)
	if !inject {
		return Result{Skipped: "công cụ không đọc/sửa tệp"}, nil
	}
	rs := rels(info)
	if len(rs) == 0 {
		return Result{Skipped: "tệp nằm ngoài thư mục làm việc"}, nil
	}
	var gout guardOut
	if g != nil && info.Kind == ToolEdit {
		gout = g.pre(hcomp.OnPreEdit, rs, "")
	}
	domText := ""
	if g != nil || len(hset.Guidance()) > 0 {
		domText = domainGuidanceText(hset, hcomp.SessionPath(logDir, d.Harness, hi.SessionID), rs, hcomp.RenderOpts{MCP: !ec.NoMCP})
	}
	if ec.NoPathHook {
		// Kênh đường dẫn đã tắt (path=off hoặc strategy): hook chỉ còn chạy vì guardrail, không
		// chèn tri thức theo đường dẫn và không ghi ChannelHookPath (nếu không, số đo bị nhiễm kênh).
		if out := gout.merge(d, domText, ""); out != "" {
			return Result{Output: out}, nil
		}
		return Result{Skipped: "kênh đường dẫn đã tắt"}, nil
	}
	mem := ctxengine.NewSessionMemory(logDir, d.Harness, hi.SessionID)
	pack, ok := injectPaths(3*time.Second, func() (ctxengine.Pack, error) {
		items, _, err := knowledge.Store{Dir: ec.ItemsDir}.List()
		if err != nil {
			return ctxengine.Pack{}, err
		}
		e := &ctxengine.Engine{Items: items, Src: &knowledge.WorktreeSource{Root: ec.Root}, MaxTokens: ec.MaxTokens,
			PathMaxItems: ec.PathMaxItems, ExcludeEvalCase: ec.ExcludeEvalCase, PathIncludeCandidates: ec.IncludeCandidates,
			LessonGlobalK: ec.LessonGlobalK, LessonMaxTokens: ec.LessonMaxTokens}
		return e.ForPaths(rs, mem.Seen()), nil
	})
	if !ok || len(pack.Entries) == 0 && len(pack.Lessons) == 0 {
		if out := gout.merge(d, domText, ""); out != "" {
			return Result{Output: out}, nil
		}
		return Result{Skipped: "không có tri thức khớp"}, nil
	}
	mem.Add(pack.IDs())
	ctxengine.AppendLog(ec.Log, ctxengine.PackLog(ctxengine.ChannelHookPath, pack))
	return Result{Output: gout.merge(d, joinText(pack.Render(), domText), "")}, nil
}

// handleEvalPrompt chèn gói ngữ cảnh theo đề bài khi agent nhận yêu cầu (nhánh bint):
// agent không phải tự gọi context_for_task mới nhận được tri thức.
func handleEvalPrompt(hi Input, d Dialect, cfgPath string) (Result, error) {
	if d.PromptOutput == nil || strings.TrimSpace(hi.Prompt) == "" {
		return Result{Skipped: "không chèn ngữ cảnh theo đề bài"}, nil
	}
	ec, err := ctxengine.LoadEvalConfig(cfgPath)
	if err != nil {
		return Result{}, err
	}
	mem := ctxengine.NewSessionMemory(filepath.Dir(ec.Log), d.Harness, hi.SessionID)
	pack, ok := injectPaths(5*time.Second, func() (ctxengine.Pack, error) {
		// Cùng engine với MCP server của lượt (context_for_task), để hai kênh trả cùng kết quả.
		e, closeFn, err := ec.Engine(context.Background())
		if err != nil {
			return ctxengine.Pack{}, err
		}
		defer closeFn()
		return e.ForTask(context.Background(), hi.Prompt, nil)
	})
	if !ok || len(pack.Entries) == 0 && len(pack.Lessons) == 0 {
		return Result{Skipped: "không có tri thức khớp đề bài"}, nil
	}
	mem.Add(pack.IDs())
	ctxengine.AppendLog(ec.Log, ctxengine.PackLog(ctxengine.ChannelHookTask, pack))
	return Result{Output: d.PromptOutput(pack.Render())}, nil
}

// ClaudeStylePromptOutput dựng JSON hookSpecificOutput cho UserPromptSubmit.
func ClaudeStylePromptOutput(text string) string { return claudeStyleContext("UserPromptSubmit", text) }

func claudeStyleContext(event, text string) string {
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": event, "additionalContext": text}})
	return string(b)
}

// EventID dựng event_id ổn định từ tên harness và các phần định danh.
func EventID(harness string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(harness))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return "ev_" + hex.EncodeToString(h.Sum(nil))[:32]
}

// ModelName chấp nhận model dạng chuỗi hoặc đối tượng {id, display_name}.
func ModelName(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	}
	if json.Unmarshal(raw, &o) == nil {
		if o.ID != "" {
			return o.ID
		}
		return o.DisplayName
	}
	return ""
}

// RawText trả về chuỗi JSON thô; nếu raw là một chuỗi JSON thì trả nội dung chuỗi.
func RawText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// RelPath trả về đường dẫn tương đối (dấu '/') của p so với root; p tương đối
// được hiểu theo cwd. inside=false nếu p nằm ngoài root.
func RelPath(root, cwd, p string) (string, bool) {
	rel, _, inside := relPathNames(root, cwd, p)
	return rel, inside
}

// relPathNames keeps both the caller's name and the canonical target so policy
// checks cannot be bypassed by a symlink in either direction. When the
// filesystem cannot resolve a path, it falls back to the lexical path rather
// than reporting it outside the repository: a resolution error must not skip
// protected-path checks.
func relPathNames(root, cwd, p string) (string, string, bool) {
	if p == "" {
		return "", "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	// Missing files must resolve through the same ancestors as the repository;
	// on macOS Git commonly reports /private/var while hooks use /var.
	rootReal := pathutil.BestEffort(root)
	resolved := pathutil.BestEffort(p)
	rootKey := state.NormalizePath(rootReal)
	rel, err := filepath.Rel(rootKey, state.NormalizePath(resolved))
	if err != nil || outside(rel) {
		return "", "", false
	}
	// NormalizePath hạ chữ thường trên Windows/macOS; lấy lại cách viết gốc nếu được.
	if r2, err := filepath.Rel(rootReal, resolved); err == nil && !outside(r2) {
		rel = r2
	}
	target := filepath.ToSlash(rel)
	// Containment uses the resolved target, but policy globs need the original
	// repository-relative name. Common case: p is spelled under root itself, and
	// no ancestor of root can resolve back to root, so the lexical name is it.
	if r, err := filepath.Rel(filepath.Clean(root), p); err == nil && !outside(r) {
		return filepath.ToSlash(r), target, true
	}
	// Otherwise resolve only the repository prefix, keeping symlinks below it
	// (e.g. migrations/001.sql -> ../src/a.go) in the result. Walk all ancestors
	// so a nested link back to root cannot erase its name.
	for prefix := filepath.Dir(p); ; prefix = filepath.Dir(prefix) {
		if state.NormalizePath(prefix) == rootKey {
			if original, err := filepath.Rel(prefix, p); err == nil && !outside(original) {
				rel = original
			}
		}
		if filepath.Dir(prefix) == prefix {
			break
		}
	}
	return filepath.ToSlash(rel), target, true
}

// editRels lists the repository-relative names an edit touches: the name the
// tool used and, when a symlink redirects it, the file actually written.
// Pre- and post-tool hooks must agree, so guardrails and scope checks keyed on
// the target see the same paths the approval prompt did.
func editRels(root, cwd string, paths []string) []string {
	var rels []string
	seen := map[string]bool{}
	add := func(r string) {
		if !seen[r] {
			seen[r] = true
			rels = append(rels, r)
		}
	}
	for _, p := range paths {
		if rel, target, inside := relPathNames(root, cwd, p); inside {
			add(rel)
			add(target)
		}
	}
	return rels
}

func outside(rel string) bool {
	r := filepath.ToSlash(rel)
	return r == ".." || strings.HasPrefix(r, "../") || filepath.IsAbs(rel) || filepath.VolumeName(rel) != ""
}

// ClaudeStyleInput là payload hook kiểu Claude Code (Codex dùng cùng khuôn).
type ClaudeStyleInput struct {
	SessionID      string          `json:"session_id"`
	Cwd            string          `json:"cwd"`
	HookEventName  string          `json:"hook_event_name"`
	Prompt         string          `json:"prompt"`
	Source         string          `json:"source"`
	Reason         string          `json:"reason"`
	Model          json.RawMessage `json:"model"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolUseID      string          `json:"tool_use_id"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	AgentID        string          `json:"agent_id"`
	AgentType      string          `json:"agent_type"`
	TranscriptPath string          `json:"transcript_path"`
	// AgentTranscriptPath: transcript của subagent (SubagentStop).
	AgentTranscriptPath string `json:"agent_transcript_path"`
	StopHookActive      bool   `json:"stop_hook_active"`
}

// claudeEvents ánh xạ hook_event_name kiểu Claude Code sang loại chuẩn hoá.
var claudeEvents = map[string]string{
	"SessionStart": EvSessionStart, "SessionEnd": EvSessionEnd, "PreToolUse": EvPreTool,
	"PostToolUse": EvPostTool, "PostToolUseFailure": EvPostToolFailure,
	"UserPromptSubmit": EvPrompt, "Stop": EvStop, "SubagentStop": EvSubagentStop,
}

// NormalizeClaudeStyle chuyển payload kiểu Claude Code về Input.
func NormalizeClaudeStyle(raw []byte) (Input, error) {
	var ci ClaudeStyleInput
	if err := json.Unmarshal(raw, &ci); err != nil {
		return Input{}, fmt.Errorf("đọc dữ liệu hook: %w", err)
	}
	in := Input{SessionID: ci.SessionID, Cwd: ci.Cwd, RawEvent: ci.HookEventName, Event: claudeEvents[ci.HookEventName],
		Source: ci.Source, Reason: ci.Reason, Model: ModelName(ci.Model), ToolName: ci.ToolName, ToolUseID: ci.ToolUseID,
		ToolResponse: RawText(ci.ToolResponse), AgentType: ci.AgentType, AgentID: ci.AgentID, AgentTranscriptPath: ci.AgentTranscriptPath,
		TranscriptPath: ci.TranscriptPath, Prompt: ci.Prompt, StopHookActive: ci.StopHookActive}
	if ci.HookEventName != "" && in.Event == "" {
		in.Event = "other"
	}
	if len(ci.ToolInput) > 0 {
		// tool_input thường là object; một số bản ghi nó thành chuỗi JSON.
		if json.Unmarshal(ci.ToolInput, &in.ToolInput) != nil {
			var s string
			if json.Unmarshal(ci.ToolInput, &s) == nil {
				json.Unmarshal([]byte(s), &in.ToolInput)
			}
		}
	}
	return in, nil
}

// ClaudeStylePreToolOutput dựng JSON hookSpecificOutput (Claude Code, Codex):
// additionalContext để chèn ngữ cảnh, permissionDecision để hỏi/chặn.
func ClaudeStylePreToolOutput(decision string) func(text, ask string) string {
	return func(text, ask string) string {
		out := map[string]any{"hookEventName": "PreToolUse"}
		if text != "" {
			out["additionalContext"] = text
		}
		if ask != "" {
			out["permissionDecision"] = decision
			out["permissionDecisionReason"] = ask
		}
		b, _ := json.Marshal(map[string]any{"hookSpecificOutput": out})
		return string(b)
	}
}

// isConfirmedTest cho biết lệnh shell chạy đúng eval.test_command (coi là mẫu:
// {test_files} khớp các đối số đường dẫn, phần cố định khớp theo token).
func isConfirmedTest(tc *string, command string) bool {
	if tc == nil || strings.TrimSpace(*tc) == "" {
		return false
	}
	return detect.MatchesTemplate(command, *tc)
}

// readonlyFailClosed: hook lỗi trước khi nạp được cấu hình (config sai khoá, git lỗi/hết giờ) thì harness coi "không có
// đầu ra" là cho phép. Với subagent chỉ đọc, guardrail dựng sẵn vẫn phải có hiệu lực: quyết định theo readonly_tools
// mặc định và trả deny nếu lệnh/công cụ không thuộc bước chỉ đọc. Các trường hợp khác giữ hành vi cũ (Result rỗng).
func readonlyFailClosed(hi Input, d Dialect) Result {
	// Rào đọc của b-goal (deny_read.go) chỉ cần biến môi trường, không cần cấu hình: lỗi nạp cấu hình không được làm nó tắt im lặng.
	// Chỉ chặn lời gọi thực sự nhắc tới đường dẫn bị cấm nên không ảnh hưởng lệnh khác (an toàn, ít rủi ro hơn chặn toàn bộ).
	if env := os.Getenv(EnvDenyRead); env != "" && hi.Event == EvPreTool && d.PreToolDecide != nil && containsDecision(d.PreToolDecisions, "deny") {
		if hit, deny := denyReadDecision(env, hi.ToolInput); deny {
			return Result{Output: d.PreToolDecide("", hcomp.ActDeny, denyReadReason(hit))}
		}
	}
	if hi.Event != EvPreTool || !d.SubagentReadonly || d.PreToolDecide == nil || d.Classify == nil {
		return Result{}
	}
	info := d.Classify(hi.ToolName, hi.ToolInput)
	if deny, reason := readonlyDecision(hi.AgentType, hi.ToolName, info, config.Default().Workflow.Agent.ReadonlyTools); deny {
		return Result{Output: d.PreToolDecide("", hcomp.ActDeny, reason)}
	}
	return Result{}
}

// ModelUsage là token của một model (một bậc giá) trong transcript của phiên; hook ghi danh sách này vào payload session.ended
// (usage_models) để bước nạp quy USD. Input không gồm cache (khác input_tokens của payload là tổng gồm cache).
type ModelUsage struct {
	Model string `json:"model"`
	// Long: prompt của các lượt gọi này vượt ngưỡng của bậc giá dài.
	Long       bool  `json:"long,omitempty"`
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
}
