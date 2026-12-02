package app

import (
	"strings"
	"testing"

	"bint/internal/skills"
)

// Skill b-ypass gỡ đúng các biến InAgentSession đọc: thêm biến vào agentEnvVars mà quên skill thì orchestrator ở chế độ bypass vẫn bị chặn.
// b-ypass và b-ypass-max chỉ người gọi được (agent không tự bật bypass); b-config thì agent gọi được.
func TestBypassSkillsMatchAgentEnvVars(t *testing.T) {
	by, ok := skills.Get("b-ypass")
	if !ok {
		t.Fatal("thiếu skill b-ypass")
	}
	body := by.Body()
	envLine := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "env -u ") {
			envLine = l
		}
	}
	for _, v := range AgentEnvVars() {
		if !strings.Contains(envLine, "-u "+v+" ") {
			t.Errorf("dòng env -u của b-ypass thiếu %s: %q", v, envLine)
		}
		if !strings.Contains(body, "'"+v+"'") {
			t.Errorf("lệnh PowerShell của b-ypass thiếu %s", v)
		}
	}
	for _, name := range []string{"b-ypass", "b-ypass-max"} {
		s, ok := skills.Get(name)
		if !ok || !strings.Contains(string(s.Content), "disable-model-invocation: true") {
			t.Errorf("%s phải chỉ cho người gọi (disable-model-invocation: true)", name)
		}
	}
	if s, ok := skills.Get("b-config"); !ok || strings.Contains(string(s.Content), "disable-model-invocation") {
		t.Error("b-config phải có và agent gọi được")
	}
	max, _ := skills.Get("b-ypass-max")
	if !strings.Contains(max.Body(), "../b-ypass/SKILL.md") {
		t.Error("b-ypass-max phải trỏ tới b-ypass")
	}
}
