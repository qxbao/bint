package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// OmpAgent chạy omp (oh-my-pi) ở chế độ không tương tác: `omp -p --mode json`, đề bài qua stdin (omp tự đọc stdin
// không phải TTY làm đề bài). Đã đo trên omp 19.2.1:
//   - Luồng JSONL: dòng `session` (id phiên), `message_end` của assistant mang usage.cost.total và token theo từng
//     message, `tool_execution_start` (công cụ + đối số), `agent_end` khi lượt xong.
//   - `--max-cost` dừng gửi yêu cầu khi chi tiêu chạm trần; tiến trình thoát mã 3.
//   - `--resume <id>` nối tiếp phiên ở chế độ -p; luồng chỉ phát message mới nên chi phí là phần của lần nối tiếp.
//
// Bước chỉ đọc và NoSubagents dùng lớp cấu hình tạm (--config) đặt tools.approval.<công cụ>: deny — không dùng --tools
// vì giới hạn tên công cụ làm omp không khởi động MCP. Bash vẫn chạy được (lệnh bint của skill cần), Bint kiểm tra cây làm
// việc sau bước.
type OmpAgent struct {
	Binary     string
	Model      string
	ExtraArgs  []string
	MaxCostUSD *float64
	// NoSubagents: chặn công cụ task (agent con) của omp ở bước workflow.
	NoSubagents bool
}

func (a *OmpAgent) Name() string           { return "omp" }
func (a *OmpAgent) RequestedModel() string { return a.Model }
func (a *OmpAgent) ReportsCost() bool      { return true }
func (a *OmpAgent) EnforcesTurns() bool    { return false }
func (a *OmpAgent) ReadOnlyMode() string {
	return "tools.approval deny edit/write + Bint kiểm tra cây làm việc"
}
func (a *OmpAgent) Version(ctx context.Context) string { return binaryVersion(ctx, a.bin()) }

func (a *OmpAgent) bin() string {
	if a.Binary != "" {
		return a.Binary
	}
	return "omp"
}

// ArmUnavailable: omp không nhận cấu hình MCP cho một lượt (chỉ đọc .omp/mcp.json của dự án), nên nhánh bint của bint eval
// (MCP riêng của lượt) không đo được.
func (a *OmpAgent) ArmUnavailable(arm string) string {
	if arm == "bint" {
		return "omp: không cấu hình được MCP cho một lượt (chỉ có .omp/mcp.json của dự án)"
	}
	return ""
}

// ompWriteTools là công cụ sửa tệp dựng sẵn của omp (bị chặn ở bước chỉ đọc).
var ompWriteTools = []string{"edit", "write", "ast_edit", "notebook"}

// OmpOverlay là nội dung lớp cấu hình tạm của một lượt ("" = không cần lớp nào).
func OmpOverlay(readOnly, noSubagents bool) string {
	var deny []string
	if readOnly {
		deny = append(deny, ompWriteTools...)
	}
	if noSubagents {
		deny = append(deny, "task")
	}
	if len(deny) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("tools:\n  approval:\n")
	for _, t := range deny {
		fmt.Fprintf(&b, "    %s: deny\n", t)
	}
	return b.String()
}

// ArgsFor dựng đối số dòng lệnh; overlay là đường dẫn lớp cấu hình tạm ("" = không có).
func (a *OmpAgent) ArgsFor(req AgentRequest, overlay string) []string {
	args := []string{"-p", "--mode", "json", "--approval-mode", "yolo", "--no-title"}
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	if a.MaxCostUSD != nil {
		args = append(args, "--max-cost", strconv.FormatFloat(*a.MaxCostUSD, 'f', -1, 64))
	}
	if req.ResumeSessionID != "" {
		args = append(args, "--resume", req.ResumeSessionID)
	}
	if overlay != "" {
		args = append(args, "--config", overlay)
	}
	for _, d := range req.WritableDirs {
		args = append(args, "--add-dir", d)
	}
	return append(args, a.ExtraArgs...)
}

// ompResumeMissingRe khớp thông báo của `omp --resume <id>` khi không tìm thấy phiên (đo trên 19.2.1: `Error: Session "<id>" not found.`, thoát 1).
var ompResumeMissingRe = regexp.MustCompile(`(?i)session "[^"]*" not found`)

func (a *OmpAgent) Run(ctx context.Context, req AgentRequest) AgentResult {
	senv, err := agentEnv(ctx, req, nil)
	if err != nil {
		return profileFailure(err)
	}
	defer senv.End()
	overlay := ""
	if body := OmpOverlay(req.ReadOnly, a.NoSubagents); body != "" {
		dir, err := os.MkdirTemp("", "bint-omp-")
		if err != nil {
			return AgentResult{ExitCode: -1, Error: err.Error()}
		}
		defer os.RemoveAll(dir)
		overlay = filepath.Join(dir, "config.yml")
		if err := os.WriteFile(overlay, []byte(body), 0o600); err != nil {
			return AgentResult{ExitCode: -1, Error: err.Error()}
		}
	}
	var stdout bytes.Buffer
	r := runProcessIdle(ctx, req.Dir, a.bin(), a.ArgsFor(req, overlay), req.Timeout, req.IdleTimeout, req.LogPath, senv.Env,
		strings.NewReader(req.Prompt), &stdout)
	res := AgentResult{ExitCode: r.ExitCode, Duration: r.Duration, TimedOut: r.TimedOut, Model: a.Model, SessionID: req.ResumeSessionID}
	if r.Err != nil {
		res.Error = r.Err.Error()
	}
	reported := parseOmpJSONL(stdout.Bytes(), &res)
	if res.Error == "" {
		res.Error = reported
	}
	if r.Idle {
		res.Idle, res.Infra = true, idleInfra(req.IdleTimeout)
	}
	if res.Error == "" && r.ExitCode == 3 {
		res.Error = "omp dừng vì chạm trần chi phí max_cost_usd"
	}
	if res.Error == "" && r.ExitCode != 0 && !r.TimedOut {
		res.Error = "omp thoát với mã " + strconv.Itoa(r.ExitCode) + ": " + truncate(strings.TrimSpace(r.Tail), 300)
	}
	if res.Error == "" && res.NoResult && !r.TimedOut {
		res.Error = "omp không phát agent_end (luồng JSON không đầy đủ)"
	}
	res.ResumeMissing = req.ResumeSessionID != "" && r.ExitCode != 0 && ompResumeMissingRe.MatchString(r.Tail)
	return res
}

type ompMessage struct {
	Role    string `json:"role"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Model        string `json:"model"`
	StopReason   string `json:"stopReason"`
	ErrorMessage string `json:"errorMessage"`
	Usage        *struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Cost       *struct {
			Total *float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

// parseOmpJSONL đọc luồng `omp --mode json`: phiên, câu trả lời cuối, chi phí/token cộng dồn theo message của assistant,
// số lượt (turn_end), skill đọc qua skill://. Trả lỗi mà omp tự báo (stopReason error/aborted). res.NoResult khi thiếu agent_end.
func parseOmpJSONL(out []byte, res *AgentResult) (reported string) {
	var (
		cost        float64
		costKnown   bool
		in, outTok  int64
		usageSeen   bool
		turns       int64
		ended       bool
		seenSkill   = map[string]bool{}
		lastText    string
		lastMessage ompMessage
	)
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev struct {
			Type     string          `json:"type"`
			ID       string          `json:"id"`
			ToolName string          `json:"toolName"`
			Args     json.RawMessage `json:"args"`
			Message  json.RawMessage `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "session":
			if ev.ID != "" {
				res.SessionID = ev.ID
			}
		case "turn_end":
			turns++
		case "agent_end":
			ended = true
		case "tool_execution_start":
			if ev.ToolName != "read" {
				continue
			}
			var args struct {
				Path string `json:"path"`
			}
			json.Unmarshal(ev.Args, &args)
			if name, ok := ompSkillName(args.Path); ok && !seenSkill[name] {
				seenSkill[name] = true
				res.SkillsActivated = append(res.SkillsActivated, name)
			}
		case "message_end":
			var m ompMessage
			if json.Unmarshal(ev.Message, &m) != nil || m.Role != "assistant" {
				continue
			}
			lastMessage = m
			if m.Model != "" {
				res.Model = m.Model
			}
			if u := m.Usage; u != nil {
				usageSeen = true
				in += u.Input + u.CacheRead + u.CacheWrite
				outTok += u.Output
				if u.Cost != nil && u.Cost.Total != nil {
					cost += *u.Cost.Total
					costKnown = true
				}
			}
			var parts []string
			for _, c := range m.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
					parts = append(parts, c.Text)
				}
			}
			if len(parts) > 0 {
				lastText = strings.Join(parts, "\n")
			}
		}
	}
	res.Text = lastText
	if costKnown {
		res.CostUSD = &cost
	}
	if usageSeen {
		res.InputTokens, res.OutputTokens = &in, &outTok
	}
	if turns > 0 {
		res.NumTurns = &turns
	}
	res.NoResult = !ended
	switch lastMessage.StopReason {
	case "error", "aborted":
		reported = "omp: " + lastMessage.StopReason
		if lastMessage.ErrorMessage != "" {
			reported += ": " + truncate(lastMessage.ErrorMessage, 300)
		}
	}
	return reported
}

// ompSkillName: tên skill của đường dẫn skill://<tên>[/SKILL.md] (bản chép của omp.skillName; eval không import harness).
func ompSkillName(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "skill://")
	if !ok {
		return "", false
	}
	name, sub, _ := strings.Cut(rest, "/")
	if name == "" || (sub != "" && sub != "SKILL.md") {
		return "", false
	}
	return name, true
}
