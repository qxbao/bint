// Package omp là adapter cho omp (oh-my-pi coding agent). Đối chiếu với omp 19.2.1 (tài liệu nhúng `omp read omp://…`
// và lượt chạy thật `omp -p --mode json`):
//
//   - Skill: omp đọc <repo>/.claude/skills (provider claude) và <repo>/.agents/skills (provider agents), cấp dự án bật sẵn;
//     frontmatter disable-model-invocation ẩn skill khỏi danh mục của model (đã thử). Bint xuất bản vào .claude/skills.
//   - Hook: omp không chạy hook dạng lệnh; hook là module TS/JS nạp như extension từ <repo>/.omp/hooks/pre/*.ts hoặc
//     <agentDir>/hooks/pre/*.ts. Bint sinh shim.ts (tệp bint.ts) gọi `bint hook omp` với payload kiểu Claude Code và áp
//     đầu ra: tool_call {block, reason} / {additionalContext}, before_agent_start {message}, session_stop
//     {decision:"block", reason}. omp không hỏi trust trước khi nạp đầu vào của dự án.
//   - MCP: <repo>/.omp/mcp.json (khoá mcpServers, cùng dạng .mcp.json); công cụ có tên mcp__<server>_<tool>.
//   - Thực thi: `omp -p --mode json`, đề bài qua stdin; báo chi phí theo message (usage.cost.total), --max-cost dừng cứng
//     (thoát 3); không có giới hạn số lượt.
//   - Lệnh do bash của omp chạy mang PI_SESSION_ID/PI_SESSION_FILE (dùng để nhận ra phiên agent).
package omp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bint/internal/detect"
	"bint/internal/fsafe"
	"bint/internal/harness/claude"
	"bint/internal/harness/hookcore"
)

// HarnessName là tên harness trong cấu hình và cơ sở dữ liệu.
const HarnessName = "omp"

// MCPPrefix: omp đặt tên công cụ MCP là mcp__<server>_<tool> (tài liệu mcp-server-tool-authoring.md); chấp nhận cả
// dạng mcp__bint__<tool>.
const MCPPrefix = "mcp__bint_"

// SkillScheme: omp đọc skill bằng công cụ read với URL skill://<tên>[/<đường dẫn>].
const SkillScheme = "skill://"

var (
	editTools = map[string]bool{"edit": true, "write": true, "ast_edit": true, "notebook": true}
	readTools = map[string]bool{"read": true}
	// sectionRe: tiêu đề tệp trong payload của công cụ edit (hashline `[path#TAG]`/`# path`, apply_patch, sloppy).
	sectionRe = regexp.MustCompile(`(?m)^(?:\[([^\]#\r\n]+)#[^\]\r\n]*\]|\*\*\* (?:Add|Update|Delete|Edit) File: (.+?)|\*\*\* Move to: (.+?))\s*$`)
)

// Classify phân loại công cụ của omp.
func Classify(tool string, input map[string]any) hookcore.ToolInfo {
	switch {
	case readTools[tool]:
		p, _ := input["path"].(string)
		if name, ok := skillName(p); ok {
			return hookcore.ToolInfo{Kind: hookcore.ToolSkill, Skill: name}
		}
		return hookcore.ToolInfo{Kind: hookcore.ToolRead, Paths: nonEmpty(p)}
	case editTools[tool]:
		return hookcore.ToolInfo{Kind: hookcore.ToolEdit, Paths: editPaths(input)}
	case tool == "bash":
		c, _ := input["command"].(string)
		return hookcore.ToolInfo{Kind: hookcore.ToolShell, Command: c}
	case strings.HasPrefix(tool, MCPPrefix):
		return hookcore.ToolInfo{Kind: hookcore.ToolMCP, MCPTool: strings.TrimPrefix(strings.TrimPrefix(tool, MCPPrefix), "_")}
	}
	return hookcore.ToolInfo{}
}

// skillName trả tên skill của skill://<tên>[/SKILL.md]; đọc tệp phụ khác trong skill không tính là kích hoạt.
func skillName(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, SkillScheme)
	if !ok {
		return "", false
	}
	name, sub, _ := strings.Cut(rest, "/")
	if name == "" || (sub != "" && sub != "SKILL.md") {
		return "", false
	}
	return name, true
}

// editPaths: omp thêm path/paths suy ra vào input của tool_call để kiểm chính sách; thiếu thì đọc tiêu đề trong payload.
func editPaths(input map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, k := range []string{"path", "file_path"} {
		if s, ok := input[k].(string); ok {
			add(s)
		}
	}
	if ps, ok := input["paths"].([]any); ok {
		for _, p := range ps {
			if s, ok := p.(string); ok {
				add(s)
			}
		}
	}
	if len(out) == 0 {
		payload, _ := input["input"].(string)
		for _, m := range sectionRe.FindAllStringSubmatch(payload, -1) {
			add(m[1] + m[2] + m[3])
		}
		for _, line := range strings.Split(payload, "\n") {
			if h, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "# "); ok && !strings.ContainsAny(h, " \t") && strings.ContainsAny(h, "./\\") {
				add(h)
			}
		}
	}
	return out
}

func nonEmpty(p string) []string {
	if p == "" {
		return nil
	}
	return []string{p}
}

// Dialect mô tả omp cho hookcore. Shim chuyển deny thành block; ask chỉ hỏi được khi phiên có UI (ctx.ui.confirm), ở
// chế độ -p thì shim chặn kèm lý do — vì vậy ask đường dẫn bảo vệ coi như deny.
var Dialect = hookcore.Dialect{
	Harness: HarnessName, Classify: Classify, InjectRead: true, InjectEdit: true,
	PreToolOutput:      hookcore.ClaudeStylePreToolOutput("ask"),
	PromptOutput:       hookcore.ClaudeStylePromptOutput,
	SessionStartOutput: hookcore.ClaudeStyleSessionStartOutput,
	IsTestCommand:      detect.IsExecutedTestCommand,
	PreToolDecisions:   []string{"deny", "ask"}, RemindPreTool: true,
	PreToolDecide: hookcore.ClaudeStylePreToolDecide, StopOutput: hookcore.ClaudeStyleStopOutput,
}

// HandleHook đọc dữ liệu hook do shim gửi (kiểu Claude Code) và xử lý.
func HandleHook(ctx context.Context, in io.Reader, env hookcore.Env) (hookcore.Result, error) {
	raw, err := io.ReadAll(io.LimitReader(in, 8<<20))
	if err != nil {
		return hookcore.Result{}, err
	}
	hi, err := hookcore.NormalizeClaudeStyle(raw)
	if err != nil {
		return hookcore.Result{}, err
	}
	return hookcore.Handle(ctx, hi, Dialect, env)
}

// AgentDir là thư mục agent của omp: $PI_CODING_AGENT_DIR, hoặc ~/.omp/agent.
func AgentDir() (string, error) {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".omp", "agent"), nil
}

// HookFile là tên tệp shim trong thư mục hooks/pre.
const HookFile = "bint.ts"

// HooksPath trả về tệp shim theo phạm vi: user → <agentDir>/hooks/pre/bint.ts, còn lại → <repo>/.omp/hooks/pre/bint.ts
// (local: tệp được thêm vào .gitignore).
func HooksPath(scope claude.Scope, repoRoot string) (string, error) {
	if scope == claude.ScopeUser {
		d, err := AgentDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(d, "hooks", "pre", HookFile), nil
	}
	return filepath.Join(repoRoot, ".omp", "hooks", "pre", HookFile), nil
}

//go:embed shim.ts
var shimTemplate string

// shimMarker đánh dấu tệp do Bint sinh: chỉ ghi đè/xoá tệp mang dấu này.
const shimMarker = "bint-omp-hook"

// ShimSource dựng nội dung shim với đường dẫn bint (bint = tìm trong PATH).
func ShimSource(bintPath string) string {
	if bintPath == "" {
		bintPath = "bint"
	}
	q, _ := json.Marshal(filepath.ToSlash(bintPath))
	return strings.Replace(shimTemplate, "__BINT_PATH__", string(q), 1)
}

// ErrForeignHook: tệp ở đường dẫn shim không do Bint sinh.
var ErrForeignHook = errors.New("tệp không do Bint sinh (thiếu dấu " + shimMarker + "); đổi tên hoặc xoá rồi chạy lại")

// InstallHooks ghi shim (có sao lưu nội dung cũ); chạy lại không đổi thì không ghi.
func InstallHooks(path, bintPath, backupDir string, now time.Time) (claude.InstallResult, error) {
	return writeShim(path, ShimSource(bintPath), backupDir, now)
}

// UninstallHooks xoá shim do Bint sinh (có sao lưu).
func UninstallHooks(path, backupDir string, now time.Time) (claude.InstallResult, error) {
	return writeShim(path, "", backupDir, now)
}

func writeShim(path, want, backupDir string, now time.Time) (claude.InstallResult, error) {
	res := claude.InstallResult{Path: path}
	raw, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	if existed && !bytes.Contains(raw, []byte(shimMarker)) {
		return res, fmt.Errorf("%s: %w", path, ErrForeignHook)
	}
	if (!existed && want == "") || (existed && string(raw) == want) {
		return res, nil
	}
	if existed {
		if res.BackupPath, err = fsafe.Backup(path, backupDir, "omp/hooks/pre/"+HookFile, now); err != nil {
			return res, err
		}
		res.Prev = fsafe.Hash(string(raw))
	}
	res.Changed = true
	if want == "" {
		return res, os.Remove(path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return res, err
	}
	if err := fsafe.WriteAtomic(path, []byte(want), 0o644); err != nil {
		res.Changed = false
		return res, err
	}
	res.SHA256 = fsafe.Hash(want)
	return res, nil
}

// HooksInstalled cho biết đường dẫn có shim do Bint sinh.
func HooksInstalled(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bytes.Contains(raw, []byte(shimMarker)), nil
}

// HooksCurrent cho biết shim trùng bản mà binary này sinh (khác dòng BINT, tức đường dẫn bint, vẫn tính là hiện hành).
func HooksCurrent(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	strip := func(s string) string {
		var keep []string
		for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
			if !strings.HasPrefix(l, "const BINT: string = ") {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	}
	return strip(string(raw)) == strip(shimTemplate), nil
}

// MCPConfigPath là cấu hình MCP cấp dự án của omp.
func MCPConfigPath(root string) string { return filepath.Join(root, ".omp", "mcp.json") }

// InstallMCP đăng ký (install) hoặc gỡ mục bint trong .omp/mcp.json.
func InstallMCP(root, bintPath, backupDir string, install bool, now time.Time) (claude.InstallResult, error) {
	p := MCPConfigPath(root)
	if install {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return claude.InstallResult{Path: p}, err
		}
	}
	return claude.InstallMCPAt(p, bintPath, backupDir, "omp/mcp.json", install, now)
}

// MCPInstalled cho biết .omp/mcp.json có mục bint.
func MCPInstalled(root string) bool { return claude.MCPInstalled(MCPConfigPath(root)) }
