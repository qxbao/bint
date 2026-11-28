package workflow

import (
	"strings"
	"testing"

	"bint/internal/eval"
)

// Mục 14 (phase 3 cestlavie): b-feat chạy bằng Codex trong sandbox workspace-write không có mạng (npm registry) và trình duyệt; đề bài phải nêu
// giới hạn đó và cách báo thay vì thử lại. Harness khác, hoặc Codex đã tắt sandbox qua extra_args, không nhận khối này.
func TestCodexSandboxBlock(t *testing.T) {
	block := codexSandboxBlock(&eval.CodexAgent{})
	for _, want := range []string{"sandbox", "mạng", "npm", "trình duyệt", "--question", "báo cáo"} {
		if !strings.Contains(block, want) {
			t.Errorf("khối sandbox Codex thiếu %q:\n%s", want, block)
		}
	}
	cases := []struct {
		name  string
		agent eval.Agent
	}{
		{"claude", &eval.ClaudeAgent{}},
		{"lệnh tuỳ biến", &eval.CommandAgent{Command: "x"}},
		{"codex bỏ sandbox", &eval.CodexAgent{ExtraArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}}},
		{"codex full access", &eval.CodexAgent{ExtraArgs: []string{"--sandbox", "danger-full-access"}}},
		{"nil", nil},
	}
	for _, c := range cases {
		if got := codexSandboxBlock(c.agent); got != "" {
			t.Errorf("%s: không được nêu giới hạn sandbox Codex: %q", c.name, got)
		}
	}
	if codexSandboxBlock(&eval.CodexAgent{ExtraArgs: []string{"--sandbox", "workspace-write"}}) == "" {
		t.Error("extra_args giữ sandbox thì vẫn nêu giới hạn")
	}
}
