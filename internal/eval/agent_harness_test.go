package eval

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"bint/internal/config"
)

// Mẫu đầu ra thật của `codex exec --json` (codex-cli 0.167), rút gọn.
const codexSample = `{"type":"thread.started","thread_id":"01a1c35f-6ec6-78e1-9ff0-14c28dcf01a5"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"error","message":"Codex is ignoring 6 unrecognized configuration settings."}}
{"type":"item.completed","item":{"id":"item_5","type":"agent_message","text":"I'll add c.txt."}}
{"type":"item.started","item":{"id":"item_9","type":"file_change","changes":[{"path":"/r/c.txt","kind":"add"}],"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_11","type":"agent_message","text":"Created c.txt."}}
{"type":"turn.completed","usage":{"input_tokens":62713,"cached_input_tokens":29568,"cache_write_input_tokens":0,"output_tokens":509,"reasoning_output_tokens":195}}
`

func TestRealCodexJSONL(t *testing.T) {
	b, err := os.ReadFile("testdata/codex-0.167/citation-approved.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, []byte("{\"type\":\"future.event\",\"extra\":true}\n{\"type\":\"item.completed\"}\n")...)
	var r AgentResult
	parseCodexJSONL(b, &r)
	if r.Error != "" || r.InputTokens == nil || *r.InputTokens != 60266 || r.OutputTokens == nil || *r.OutputTokens != 247 || !strings.Contains(r.Text, "citation succeeded") {
		t.Fatalf("JSONL thật: %+v", r)
	}
	if r.CostUSD != nil || r.NumTurns != nil {
		t.Fatal("không được mô phỏng cost/turn từ token hoặc turn.started")
	}
}

// Mẫu đầu ra thật của `agy --output-format json` (agy 1.5.3).
const agySample = `{"conversation_id":"e15c9026","status":"SUCCESS","response":"Done.\n","duration_seconds":3.8,"num_turns":1,"usage":{"input_tokens":10046,"output_tokens":114,"thinking_tokens":0,"cache_read_tokens":5608,"total_tokens":10160}}`
const agyQuota = `{"conversation_id":"4a1b","status":"ERROR","response":"","error":"Individual quota reached.","duration_seconds":0,"num_turns":1,"usage":{"input_tokens":0,"output_tokens":0},"finished_reason":"error"}`

func TestParseCodexAndAgy(t *testing.T) {
	var r AgentResult
	parseCodexJSONL([]byte(codexSample), &r)
	if r.Text != "Created c.txt." || r.InputTokens == nil || *r.InputTokens != 62713 || *r.OutputTokens != 509 || r.Error != "" || r.CostUSD != nil {
		t.Fatalf("codex: %+v", r)
	}
	r = AgentResult{}
	parseCodexJSONL([]byte(`{"type":"turn.failed","error":{"message":"rate limited"}}`), &r)
	if !strings.Contains(r.Error, "rate limited") {
		t.Fatalf("codex lỗi: %+v", r)
	}
	r = AgentResult{}
	parseAgyJSON([]byte(agySample), &r)
	if r.Text != "Done.\n" || *r.NumTurns != 1 || *r.InputTokens != 10046 || *r.OutputTokens != 114 || r.Error != "" {
		t.Fatalf("agy: %+v", r)
	}
	r = AgentResult{}
	parseAgyJSON([]byte("log line\n"+agyQuota), &r)
	if !strings.Contains(r.Error, "quota") {
		t.Fatalf("agy lỗi: %+v", r)
	}
}

func TestCodexJSONLRequiresCompletedTurn(t *testing.T) {
	message := `{"type":"item.completed","item":{"type":"agent_message","text":"Done."}}` + "\n"
	for _, tc := range []struct {
		name, stream string
	}{
		{"empty", ""},
		{"answer without terminal", message},
		{"truncated terminal", message + `{"type":"turn.completed"`},
		{"malformed after answer", message + "{broken}\n"},
		{"next turn interrupted", codexSample + "{\"type\":\"turn.started\"}\n" + message},
		{"failed without details", message + `{"type":"turn.failed","error":{}}`},
		{"error without details", codexSample + `{"type":"error"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res AgentResult
			parseCodexJSONL([]byte(tc.stream), &res)
			if res.Error == "" {
				t.Fatalf("incomplete/failed stream reported success: %+v", res)
			}
		})
	}
	var res AgentResult
	parseCodexJSONL([]byte(codexSample+codexSample), &res)
	if res.Error != "" || res.InputTokens == nil || *res.InputTokens != 125426 || *res.OutputTokens != 1018 {
		t.Fatalf("completed turns and config warning must remain valid: %+v", res)
	}
	res = AgentResult{}
	parseCodexJSONL([]byte("{log line}\n"+`{"type":"error","error":"schema drift"}`+"\n"+codexSample), &res)
	if !strings.Contains(res.Error, "schema drift") {
		t.Fatalf("string error field must be reported: %+v", res)
	}
	res = AgentResult{}
	parseCodexJSONL([]byte("{log line}\n"+`{"type":"future","error":"x"}`+"\n"+codexSample), &res)
	if res.Error != "" {
		t.Fatalf("malformed/unknown lines before a completed turn must not fail the run: %+v", res)
	}
	// Codex tự kết nối lại rồi lượt vẫn xong (đợt 7: lượt b-feat bị đánh failed oan): không phải lỗi. Thử lại mà lượt không xong thì vẫn là lỗi.
	retry := `{"type":"error","message":"Reconnecting... 2/5 (stream disconnected before completion: websocket closed by server before response.completed)"}` + "\n"
	res = AgentResult{}
	parseCodexJSONL([]byte(retry+codexSample), &res)
	if res.Error != "" || res.NoResult {
		t.Fatalf("reconnect followed by a completed turn must not fail the run: %+v", res)
	}
	res = AgentResult{}
	parseCodexJSONL([]byte(codexSample+"{\"type\":\"turn.started\"}\n"+retry), &res)
	if !strings.Contains(res.Error, "Reconnecting") {
		t.Fatalf("reconnect without a later completed turn must be reported: %+v", res)
	}
	res = AgentResult{Error: "process cancelled"}
	parseCodexJSONL([]byte(`{"type":"turn.failed","error":{"message":"secondary error"}}`), &res)
	if res.Error != "process cancelled" {
		t.Fatalf("lost process failure: %+v", res)
	}
}

func TestCodexJSONLReadsFailureAfterLargeItem(t *testing.T) {
	// stdout is already buffered by Run. A large tool result must not hide the
	// terminal error behind Scanner's former 64 MiB token limit.
	stream := codexSample + `{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"` +
		strings.Repeat("x", 64<<20) + "\"}}\n" + `{"type":"turn.failed","error":{"message":"late failure"}}`
	var res AgentResult
	parseCodexJSONL([]byte(stream), &res)
	if !strings.Contains(res.Error, "late failure") {
		t.Fatalf("large item hid terminal failure: %+v", res)
	}
}

func BenchmarkParseCodexJSONL(b *testing.B) {
	stream := []byte(codexSample)
	b.ReportAllocs()
	b.SetBytes(int64(len(stream)))
	for b.Loop() {
		var res AgentResult
		parseCodexJSONL(stream, &res)
	}
}

func TestCodexAndAgyArgs(t *testing.T) {
	mcp := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(mcp, []byte(`{"mcpServers":{"bint":{"command":"/x/bint","args":["mcp","serve","--eval-config","/l/c.json"]}}}`), 0o644)
	c := &CodexAgent{Model: "gpt-x", ExtraArgs: []string{"-c", "k=v"}}
	args, err := c.ArgsFor(AgentRequest{Dir: "/repo", WritableDirs: []string{"/state"}, MCPConfig: mcp, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(args, " ")
	for _, want := range []string{"exec --json", "--sandbox workspace-write", "--cd /repo", "--add-dir /state", "--model gpt-x",
		`mcp_servers.bint.command="/x/bint"`, `mcp_servers.bint.args=["mcp", "serve", "--eval-config", "/l/c.json"]`, "-c k=v"} {
		if !strings.Contains(s, want) {
			t.Errorf("codex thiếu %q: %s", want, s)
		}
	}
	if args[len(args)-1] != "-" || strings.Contains(s, "dangerously") {
		t.Fatalf("codex: %s", s)
	}
	a := &AgyAgent{Model: "gemini-x"}
	args, err = a.ArgsFor(AgentRequest{Prompt: "-p lạ", ReadOnly: true, WritableDirs: []string{"/state"}, Timeout: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	s = strings.Join(args, " ")
	for _, want := range []string{"--output-format json", "--mode plan", "--add-dir /state", "--model gemini-x", "--print-timeout 90s"} {
		if !strings.Contains(s, want) {
			t.Errorf("agy thiếu %q: %s", want, s)
		}
	}
	if args[len(args)-1] != "--print=-p lạ" || strings.Contains(s, "dangerously") {
		t.Fatalf("agy: %s", s)
	}
	args, _ = a.ArgsFor(AgentRequest{Prompt: "x"})
	if !strings.Contains(strings.Join(args, " "), "--mode accept-edits") {
		t.Fatal("bước ghi phải accept-edits")
	}
	if _, err := a.ArgsFor(AgentRequest{Prompt: strings.Repeat("x", MaxPromptBytes+1)}); err == nil {
		t.Fatal("đề bài quá dài phải lỗi")
	}
	if a.ArmUnavailable("bint") == "" || a.ArmUnavailable("minimal") != "" || c.ArmUnavailable("bint") != "" {
		t.Fatal("ArmUnavailable")
	}
}

func TestCodexEvalCitationApproval(t *testing.T) {
	mcp := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(mcp, []byte(`{"mcpServers":{"bint":{"command":"bint","args":["mcp","serve"]}}}`), 0o644)
	args, err := (&CodexAgent{}).ArgsFor(AgentRequest{MCPConfig: mcp})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), `mcp_servers.bint.tools.cite_knowledge.approval_mode="approve"`) {
		t.Fatalf("eval không cấu hình quyền citation: %v", args)
	}
	plain, _ := (&CodexAgent{}).ArgsFor(AgentRequest{})
	if strings.Contains(strings.Join(plain, " "), "approval_mode") {
		t.Fatal("không cấu hình MCP khi không được yêu cầu")
	}
}

func TestCodexEvalPathHook(t *testing.T) {
	// F2 đã bắt được tool_name=apply_patch, tool_input.command trên Codex thật.
	mcp := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(mcp, []byte(`{"mcpServers":{"bint":{"command":"/path with spaces/bint","args":["mcp","serve"]}}}`), 0o644)
	a := &CodexAgent{}
	args, err := a.ArgsFor(AgentRequest{MCPConfig: mcp, Settings: "settings.json"})
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Join(args, " ")
	if !strings.Contains(s, `hooks.PreToolUse=[{matcher="apply_patch"`) || !strings.Contains(s, `hook codex`) {
		t.Fatalf("nhánh bint thiếu path hook Codex: %v", args)
	}
	if strings.Contains(s, "hook claude") || strings.Contains(s, "bypass-hook-trust") {
		t.Fatal("không mượn hook Claude hoặc tự bỏ duyệt trust")
	}
	plain, _ := a.ArgsFor(AgentRequest{MCPConfig: mcp})
	if strings.Contains(strings.Join(plain, " "), "hooks.PreToolUse") {
		t.Fatal("không thêm hook khi nhánh không yêu cầu")
	}
}

func TestCodexEvalHookQuotesExecutableLiterally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("kiểm chứng POSIX shell")
	}
	for _, name := range []string{"literal$(printf expanded)", "single'and\"double", `back\slash$HOME`} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, name, "bint")
			os.MkdirAll(filepath.Dir(bin), 0o755)
			os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s %s' \"$1\" \"$2\"\n"), 0o755)
			mcp := filepath.Join(root, "mcp.json")
			b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"bint": map[string]any{"command": bin}}})
			os.WriteFile(mcp, b, 0o644)
			args, err := (&CodexAgent{}).ArgsFor(AgentRequest{MCPConfig: mcp, Settings: "settings.json"})
			if err != nil {
				t.Fatal(err)
			}
			var command string
			for _, arg := range args {
				if !strings.HasPrefix(arg, "hooks.PreToolUse=") {
					continue
				}
				i := strings.Index(arg, "command=")
				if i < 0 {
					t.Fatal("thiếu command")
				}
				if err := json.NewDecoder(strings.NewReader(arg[i+len("command="):])).Decode(&command); err != nil {
					t.Fatal(err)
				}
			}
			out, err := exec.Command("sh", "-c", command).CombinedOutput()
			if err != nil || string(out) != "hook codex" {
				t.Fatalf("đường dẫn bị shell diễn giải: %s %v", out, err)
			}
		})
	}
}

// Khoá hành vi: lỗi Codex 429/5xx/quá tải là lượt hạ tầng (Infra khác rỗng → không chấm);
// riêng 429 còn đặt QuotaHit (dừng cả đợt). Đồng nhất với Claude. Chạy qua CodexAgent.Run với tiến trình giả
// là chính binary kiểm thử (TestMain thấy biến môi trường thì phát luồng turn.failed rồi thoát mã 1), nên chạy được
// cả Windows và kiểm cả nối dây res.Error/res.Infra/res.QuotaHit.
func TestCodexRunClassifiesInfraFromTurnFailed(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, msg string
		infra     bool
		quota     bool
	}{
		{"503", "unexpected status 503 Service Unavailable: upstream", true, false},
		{"429", "unexpected status 429 Too Many Requests", true, true},
		{"overloaded", "Overloaded", true, false},
		{"plain_error", "patch failed", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := (&CodexAgent{Binary: bin}).Run(context.Background(), AgentRequest{
				Dir: t.TempDir(), Prompt: "x", Timeout: 30 * time.Second,
				Env: []string{codexFixtureEnv + "=" + tc.msg}})
			if res.ExitCode != 1 {
				t.Fatalf("ExitCode = %d, muốn 1 (Error=%q)", res.ExitCode, res.Error)
			}
			if res.Error != "codex báo lỗi: "+tc.msg {
				t.Fatalf("Error = %q", res.Error)
			}
			if (res.Infra != "") != tc.infra || res.QuotaHit != tc.quota {
				t.Errorf("Infra=%q QuotaHit=%v, muốn infra=%v quota=%v", res.Infra, res.QuotaHit, tc.infra, tc.quota)
			}
		})
	}
}

// Chạy chương trình giả thay cho codex/agy: kiểm tra đề bài tới đúng kênh (stdin /
// đối số) và kết quả được đọc lại.
func TestCodexAndAgyRunWithFakeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("kịch bản sh")
	}
	dir := t.TempDir()
	codexBin := filepath.Join(dir, "codex")
	os.WriteFile(codexBin, []byte(`#!/bin/sh
p=$(cat)
printf '%s\n' '{"type":"thread.started","thread_id":"t1"}'
printf '{"type":"item.completed","item":{"type":"agent_message","text":"got:%s"}}\n' "$p"
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":2}}'
`), 0o755)
	r := (&CodexAgent{Binary: codexBin}).Run(context.Background(), AgentRequest{Dir: dir, Prompt: "hello", Timeout: 10 * time.Second,
		LogPath: filepath.Join(dir, "log", "codex.log")})
	if r.Error != "" || r.Text != "got:hello" || *r.InputTokens != 5 {
		t.Fatalf("codex run: %+v", r)
	}
	agyBin := filepath.Join(dir, "agy")
	os.WriteFile(agyBin, []byte(`#!/bin/sh
for a in "$@"; do case "$a" in --print=*) p="${a#--print=}";; esac; done
printf '{"status":"SUCCESS","response":"got:%s","num_turns":2,"usage":{"input_tokens":7,"output_tokens":1}}\n' "$p"
`), 0o755)
	r = (&AgyAgent{Binary: agyBin}).Run(context.Background(), AgentRequest{Dir: dir, Prompt: "hi", Timeout: 10 * time.Second})
	if r.Error != "" || r.Text != "got:hi" || *r.NumTurns != 2 {
		t.Fatalf("agy run: %+v", r)
	}
	// Chương trình không tồn tại: lỗi rõ ràng, không treo.
	r = (&CodexAgent{Binary: filepath.Join(dir, "missing")}).Run(context.Background(), AgentRequest{Dir: dir, Prompt: "x", Timeout: 5 * time.Second})
	if r.Error == "" || r.ExitCode == 0 {
		t.Fatalf("missing: %+v", r)
	}
	// Codex tự báo lỗi rồi thoát mã khác 0: giữ thông điệp cụ thể, không thay bằng mã thoát.
	quota := filepath.Join(dir, "codex-quota")
	os.WriteFile(quota, []byte(`#!/bin/sh
cat >/dev/null
printf '%s\n' '{"type":"turn.failed","error":{"message":"usage limit reached"}}'
exit 1
`), 0o755)
	r = (&CodexAgent{Binary: quota}).Run(context.Background(), AgentRequest{Dir: dir, Prompt: "x", Timeout: 5 * time.Second})
	if r.Error != "codex báo lỗi: usage limit reached" || r.ExitCode != 1 {
		t.Fatalf("codex turn.failed + exit 1: %+v", r)
	}
	// Thoát lỗi: thông điệp gồm phần cuối đầu ra.
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("#!/bin/sh\necho 'not logged in' >&2\nexit 3\n"), 0o755)
	r = (&AgyAgent{Binary: bad}).Run(context.Background(), AgentRequest{Dir: dir, Prompt: "x", Timeout: 5 * time.Second})
	if !strings.Contains(r.Error, "not logged in") || r.ExitCode != 3 {
		t.Fatalf("bad: %+v", r)
	}
}

// Bước workflow của Codex tắt agent con bằng -c features.multi_agent_v2.disable_native_tools=true (đo trên 0.169); cờ đứng
// ở cấp exec, trước extra_args của người dùng (để họ ghi đè) và trước `resume`; mặc định (eval) không thêm.
func TestCodexNoSubagentsArgs(t *testing.T) {
	plain, err := (&CodexAgent{ExtraArgs: []string{"-c", "k=v"}}).ArgsFor(AgentRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(plain, " "), "disable_native_tools") {
		t.Fatalf("mặc định không được thêm cờ: %v", plain)
	}
	a := &CodexAgent{NoSubagents: true, ExtraArgs: []string{"-c", "k=v"}}
	for _, req := range []AgentRequest{{}, {ResumeSessionID: "tid"}} {
		args, err := a.ArgsFor(req)
		if err != nil {
			t.Fatal(err)
		}
		at, user, resume := -1, -1, -1
		for i, x := range args {
			switch {
			case x == CodexNoSubagentsConfig && i > 0 && args[i-1] == "-c":
				at = i
			case x == "k=v":
				user = i
			case x == "resume":
				resume = i
			}
		}
		if at < 0 || user < at || (req.ResumeSessionID != "" && resume < user) {
			t.Fatalf("thứ tự cờ sai (cờ=%d user=%d resume=%d): %v", at, user, resume, args)
		}
	}
	if CodexNoSubagentsConfig != "features.multi_agent_v2.disable_native_tools=true" {
		t.Fatal("khoá cấu hình đã đo trên codex-cli 0.169")
	}
}

// Effort đi qua cờ riêng của từng harness, đứng trước extra_args (người dùng ghi đè được) và không thêm khi rỗng.
func TestEffortArgs(t *testing.T) {
	has := func(args []string, flag, val string) int {
		n := 0
		for i := 0; i+1 < len(args); i++ {
			if args[i] == flag && args[i+1] == val {
				n++
			}
		}
		return n
	}
	c := &CodexAgent{Model: "gpt-x", Effort: "medium", ExtraArgs: []string{"-c", "model_reasoning_effort=\"high\""}}
	args, err := c.ArgsFor(AgentRequest{})
	if err != nil {
		t.Fatal(err)
	}
	mine := slices.Index(args, `model_reasoning_effort="medium"`)
	user := slices.Index(args, `model_reasoning_effort="high"`)
	if mine < 1 || args[mine-1] != "-c" || user < mine {
		t.Fatalf("codex phải truyền -c model_reasoning_effort trước extra_args: %v", args)
	}
	if got := c.RequestedEffort(); got != "medium" {
		t.Errorf("RequestedEffort = %q", got)
	}
	args, _ = c.ArgsFor(AgentRequest{ResumeSessionID: "t1"})
	if args[len(args)-3] != "resume" || slices.Index(args, `model_reasoning_effort="medium"`) > slices.Index(args, "resume") {
		t.Errorf("-c effort phải đứng trước resume: %v", args)
	}
	args, _ = (&CodexAgent{Model: "gpt-x"}).ArgsFor(AgentRequest{})
	if strings.Contains(strings.Join(args, " "), "model_reasoning_effort") {
		t.Errorf("effort rỗng thì không truyền gì: %v", args)
	}

	a := &AgyAgent{Model: "g", Effort: "low"}
	args, _ = a.ArgsFor(AgentRequest{Prompt: "x"})
	if has(args, "--effort", "low") != 1 {
		t.Errorf("agy thiếu --effort low: %v", args)
	}
	args, _ = (&AgyAgent{}).ArgsFor(AgentRequest{Prompt: "x"})
	if slices.Contains(args, "--effort") {
		t.Errorf("agy effort rỗng: %v", args)
	}

	cl := &ClaudeAgent{Cfg: config.Default().Eval.Agent, Effort: "xhigh"}
	if has(cl.Args(), "--effort", "xhigh") != 1 || cl.RequestedEffort() != "xhigh" {
		t.Errorf("claude thiếu --effort xhigh: %v", cl.Args())
	}
	if slices.Contains((&ClaudeAgent{Cfg: config.Default().Eval.Agent}).Args(), "--effort") {
		t.Error("claude effort rỗng không được truyền --effort")
	}
}
