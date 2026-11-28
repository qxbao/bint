package eval

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Luồng thật của `omp -p --mode json` (omp 19.2.1, claude-haiku-4-5), đã bỏ message_update và rút gọn details.
func TestParseOmpJSONLRealStream(t *testing.T) {
	raw, err := os.ReadFile("testdata/omp_print_json.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var res AgentResult
	if rep := parseOmpJSONL(raw, &res); rep != "" {
		t.Fatalf("lỗi báo nhầm: %s", rep)
	}
	if res.SessionID != "01a223e6-49ac-75eb-8713-cf1c8d2b707d" {
		t.Fatalf("session = %q", res.SessionID)
	}
	if res.CostUSD == nil || math.Abs(*res.CostUSD-0.0102604) > 1e-9 {
		t.Fatalf("cost = %v", res.CostUSD)
	}
	// input + cacheRead + cacheWrite của ba message assistant; output cộng dồn.
	if res.InputTokens == nil || *res.InputTokens != (3+5811)+(3+5811+102)+(7+5913+275) {
		t.Fatalf("input = %v", res.InputTokens)
	}
	if res.OutputTokens == nil || *res.OutputTokens != 62+172+34 {
		t.Fatalf("output = %v", res.OutputTokens)
	}
	if res.NumTurns == nil || *res.NumTurns != 3 {
		t.Fatalf("turns = %v", res.NumTurns)
	}
	if res.NoResult || !strings.HasSuffix(res.Text, "DONE") || res.Model != "claude-haiku-4-5" {
		t.Fatalf("kết quả: noResult=%v text=%q model=%q", res.NoResult, res.Text, res.Model)
	}
}

func TestParseOmpJSONLErrorsAndSkills(t *testing.T) {
	stream := `{"type":"session","id":"s1"}
{"type":"tool_execution_start","toolName":"read","args":{"path":"skill://b-feat"}}
{"type":"tool_execution_start","toolName":"read","args":{"path":"skill://b-feat/SKILL.md"}}
{"type":"tool_execution_start","toolName":"read","args":{"path":"skill://b-req/references/x.md"}}
{"type":"tool_execution_start","toolName":"read","args":{"path":"a.go"}}
{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"overloaded"}}
`
	var res AgentResult
	rep := parseOmpJSONL([]byte(stream), &res)
	if rep != "omp: error: overloaded" {
		t.Fatalf("lỗi = %q", rep)
	}
	if !slices.Equal(res.SkillsActivated, []string{"b-feat"}) {
		t.Fatalf("skills = %v", res.SkillsActivated)
	}
	if !res.NoResult || res.CostUSD != nil || res.InputTokens != nil {
		t.Fatalf("thiếu agent_end/usage phải là unknown: %+v", res)
	}
}

func TestOmpArgsAndOverlay(t *testing.T) {
	cost := 0.5
	a := &OmpAgent{Model: "anthropic/claude-haiku-4-5", MaxCostUSD: &cost, ExtraArgs: []string{"--thinking", "low"}}
	got := strings.Join(a.ArgsFor(AgentRequest{ResumeSessionID: "abc", WritableDirs: []string{"/state"}}, "/tmp/o.yml"), " ")
	want := "-p --mode json --approval-mode yolo --no-title --model anthropic/claude-haiku-4-5 --max-cost 0.5 --resume abc --config /tmp/o.yml --add-dir /state --thinking low"
	if got != want {
		t.Fatalf("args:\n%s\nmuốn\n%s", got, want)
	}
	if OmpOverlay(false, false) != "" {
		t.Fatal("không cần lớp cấu hình mà vẫn sinh")
	}
	ov := OmpOverlay(true, true)
	for _, tool := range []string{"edit", "write", "ast_edit", "notebook", "task"} {
		if !strings.Contains(ov, "    "+tool+": deny\n") {
			t.Fatalf("thiếu %s:\n%s", tool, ov)
		}
	}
	if strings.Contains(OmpOverlay(false, true), "edit") {
		t.Fatal("NoSubagents không được chặn công cụ sửa tệp")
	}
}

// TestOmpAgentLive chạy omp thật (tốn tiền): BINT_OMP_LIVE=1 BINT_OMP_MODEL=anthropic/claude-haiku-4-5. Bước chỉ đọc phải
// bị chặn công cụ write; lượt nối tiếp nhớ được phiên trước và chỉ tính chi phí mới.
func TestOmpAgentLive(t *testing.T) {
	if os.Getenv("BINT_OMP_LIVE") != "1" {
		t.Skip("opt-in live omp inference")
	}
	model := os.Getenv("BINT_OMP_MODEL")
	if model == "" {
		t.Fatal("đặt BINT_OMP_MODEL (model rẻ)")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("canary-4417\n"), 0o644)
	maxCost := 0.05
	a := &OmpAgent{Model: model, MaxCostUSD: &maxCost, ExtraArgs: []string{"--thinking", "off", "--no-lsp"}, NoSubagents: true}
	res := a.Run(t.Context(), AgentRequest{Dir: dir, ReadOnly: true, Timeout: 3 * time.Minute,
		Prompt: "Use the write tool to create b.txt containing 'x', then read a.txt. Reply with the content of a.txt and whether the write succeeded."})
	t.Logf("%+v cost=%v", res, deref(res.CostUSD))
	if res.Error != "" || res.SessionID == "" || res.CostUSD == nil || *res.CostUSD <= 0 {
		t.Fatalf("lượt đầu: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
		t.Fatal("bước chỉ đọc vẫn ghi được b.txt")
	}
	if !strings.Contains(res.Text, "canary-4417") {
		t.Fatalf("không đọc được a.txt: %q", res.Text)
	}
	first := *res.CostUSD
	res2 := a.Run(t.Context(), AgentRequest{Dir: dir, ReadOnly: true, Timeout: 3 * time.Minute, ResumeSessionID: res.SessionID,
		Prompt: "What canary value did you read before? Reply with just the value."})
	t.Logf("%+v cost=%v", res2, deref(res2.CostUSD))
	if res2.Error != "" || !strings.Contains(res2.Text, "canary-4417") || res2.CostUSD == nil || *res2.CostUSD >= first {
		t.Fatalf("nối tiếp: %+v", res2)
	}
	res3 := a.Run(t.Context(), AgentRequest{Dir: dir, Timeout: time.Minute, ResumeSessionID: "ffffffff-0000-0000-0000-000000000000", Prompt: "hi"})
	if !res3.ResumeMissing {
		t.Fatalf("resume phiên không có phải báo ResumeMissing: %+v", res3)
	}
}

func deref(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}
