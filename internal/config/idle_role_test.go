package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// workflow.idle_timeout_role_minutes: khoá role đặt tay thắng trần chung; không có khoá thì goal có mặc định riêng chỉ khi idle_timeout_minutes
// còn mặc định; 0 = dùng trần chung; -1 = tắt cho role đó.
func TestIdleTimeoutFor(t *testing.T) {
	d := Default().Workflow
	if len(d.IdleTimeoutRoleMinutes) != 0 {
		t.Errorf("map mặc định phải rỗng: %v", d.IdleTimeoutRoleMinutes)
	}
	if got := d.IdleTimeoutFor("goal"); got != DefaultGoalIdleTimeoutMinutes*time.Minute || DefaultGoalIdleTimeoutMinutes != 20 {
		t.Errorf("goal mặc định = %v, muốn 20 phút", got)
	}
	if got := d.IdleTimeoutFor("implementer"); got != DefaultIdleTimeoutMinutes*time.Minute {
		t.Errorf("implementer (không có khoá) = %v, muốn trần chung", got)
	}
	cases := []struct {
		name    string
		general int
		roles   map[string]int
		role    string
		want    time.Duration
	}{
		{"role thắng chung", 30, map[string]int{"goal": 7}, "goal", 7 * time.Minute},
		{"role khác dùng chung", 30, map[string]int{"goal": 7}, "reviewer", 30 * time.Minute},
		{"0 = dùng chung (mặc định 30)", 0, map[string]int{"goal": 0}, "goal", DefaultIdleTimeoutMinutes * time.Minute},
		{"0 = dùng chung đã chỉnh", 20, map[string]int{"goal": 0}, "goal", 20 * time.Minute},
		{"-1 tắt riêng role", 30, map[string]int{"goal": -1}, "goal", 0},
		{"chung -1, goal không khoá: theo chung (tắt)", -1, nil, "goal", 0},
		{"chung 60, goal không khoá: theo chung", 60, nil, "goal", 60 * time.Minute},
		{"chung 60, map rỗng: theo chung", 60, map[string]int{}, "goal", 60 * time.Minute},
		{"chung -1 không tắt role có trần riêng", -1, map[string]int{"goal": 9}, "goal", 9 * time.Minute},
		{"chung -1 tắt role không khoá", -1, map[string]int{"goal": 9}, "planner", 0},
		{"role tuỳ biến", 30, map[string]int{"my-goal": 4}, "my-goal", 4 * time.Minute},
		{"map nil, chung 12", 12, nil, "goal", 12 * time.Minute},
	}
	for _, c := range cases {
		w := Workflow{IdleTimeoutMinutes: c.general, IdleTimeoutRoleMinutes: c.roles}
		if got := w.IdleTimeoutFor(c.role); got != c.want {
			t.Errorf("%s: IdleTimeoutFor(%q) = %v, muốn %v", c.name, c.role, got, c.want)
		}
	}
}

// IdleTimeoutSource nêu đúng khoá đã quyết định trần (thông báo dừng vì im lặng dùng chuỗi này).
func TestIdleTimeoutSource(t *testing.T) {
	for _, c := range []struct {
		w    Workflow
		role string
		want string
	}{
		{Workflow{}, "goal", "mặc định 20 phút của role goal"},
		{Workflow{}, "implementer", "workflow.idle_timeout_minutes mặc định 30 phút"},
		{Workflow{IdleTimeoutMinutes: 60}, "goal", "workflow.idle_timeout_minutes = 60"},
		{Workflow{IdleTimeoutRoleMinutes: map[string]int{"goal": 8}}, "goal", "workflow.idle_timeout_role_minutes.goal = 8"},
	} {
		if _, got := c.w.IdleTimeoutSource(c.role); !strings.Contains(got, c.want) {
			t.Errorf("%+v %s: nguồn %q, muốn chứa %q", c.w, c.role, got, c.want)
		}
	}
}

func TestIdleTimeoutRoleValidate(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatalf("mặc định phải hợp lệ: %v", err)
	}
	// Mọi tên role hợp lệ về cú pháp, kể cả role chỉ khai báo ở `role:` của bước flow tuỳ biến.
	c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"goal": -1, "reviewer": 5, "planner": 0, "mine-goal": 3}
	if err := c.Validate(); err != nil {
		t.Errorf("role hợp lệ, -1/0/dương: %v", err)
	}
	c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"evolver": 5, "reflector": 5, "skill-tester": 5, "interactive": 5}
	err := c.Validate()
	if err == nil {
		t.Fatal("role không chạy bước workflow phải bị từ chối")
	}
	for _, r := range []string{"evolver", "reflector", "skill-tester", "interactive"} {
		if !strings.Contains(err.Error(), "idle_timeout_role_minutes."+r) || !strings.Contains(err.Error(), "chỉ áp cho bước workflow") {
			t.Errorf("thiếu lỗi rõ cho %s: %v", r, err)
		}
	}
	c.Workflow.IdleTimeoutRoleMinutes = map[string]int{"Goal X": 5, "planner": -2}
	err = c.Validate()
	if err == nil {
		t.Fatal("tên role sai cú pháp và phút < -1 phải bị từ chối")
	}
	for _, s := range []string{"idle_timeout_role_minutes.Goal X", "idle_timeout_role_minutes.planner"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("thiếu lỗi %q trong %v", s, err)
		}
	}
}

// Lớp người dùng ghép theo từng khoá; chỉnh idle_timeout_minutes mà không đặt khoá role thì goal theo trần chung.
func TestIdleTimeoutRoleMergeLayers(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.yml")
	if err := os.WriteFile(a, []byte("workflow:\n  idle_timeout_minutes: 40\n  idle_timeout_role_minutes:\n    reviewer: 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	if _, err := mergeFile(&cfg, a, nil); err != nil {
		t.Fatal(err)
	}
	w := cfg.Workflow
	if got := w.IdleTimeoutFor("goal"); got != 40*time.Minute {
		t.Errorf("goal = %v, muốn trần chung 40 phút (người dùng đã chỉnh idle_timeout_minutes)", got)
	}
	if got := w.IdleTimeoutFor("reviewer"); got != 20*time.Minute {
		t.Errorf("reviewer = %v, muốn 20 phút", got)
	}
	if err := cfg.Validate(); err != nil {
		t.Error(err)
	}
	b := filepath.Join(dir, "b.yml")
	if err := os.WriteFile(b, []byte("workflow:\n  idle_timeout_role_minutes:\n    goal: 12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mergeFile(&cfg, b, nil); err != nil {
		t.Fatal(err)
	}
	if got := cfg.Workflow.IdleTimeoutFor("reviewer"); got != 20*time.Minute {
		t.Errorf("reviewer sau lớp thứ hai = %v, muốn giữ 20 phút", got)
	}
	if got := cfg.Workflow.IdleTimeoutFor("goal"); got != 12*time.Minute {
		t.Errorf("goal = %v, muốn 12 phút", got)
	}
}
