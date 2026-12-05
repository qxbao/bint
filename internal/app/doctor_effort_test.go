package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/eval"
	"bint/internal/task"
)

// omp chưa truyền được effort: đặt thì doctor cảnh báo bỏ qua; harness hỗ trợ hoặc không đặt thì im lặng.
func TestEffortChecksWarnUnsupportedHarness(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "high"}
	r := &DoctorReport{}
	effortChecks(r, cfg)
	if len(r.Checks) != 0 {
		t.Fatalf("không được cảnh báo: %+v", r.Checks)
	}
	cfg.Harnesses.Omp.Efforts = config.RoleEfforts{Reviewer: "high", Extra: map[string]string{"goal": "low"}}
	effortChecks(r, cfg)
	if len(r.Checks) != 1 || r.Checks[0].Level != LevelWarn || !strings.Contains(r.Checks[0].Detail, "omp") ||
		!strings.Contains(r.Checks[0].Detail, "goal, reviewer") || !strings.Contains(r.Checks[0].Detail, "bỏ qua") {
		t.Fatalf("cảnh báo omp: %+v", r.Checks)
	}
}

// workflow.driver: session thì bước claude chạy bằng subagent: efforts của claude không áp, doctor báo.
func TestEffortChecksWarnSessionDriverClaude(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Claude.Efforts = config.RoleEfforts{Planner: "high", Extra: map[string]string{"goal": "low"}}
	r := &DoctorReport{}
	effortChecks(r, cfg)
	if len(r.Checks) != 0 {
		t.Fatalf("driver process không được cảnh báo: %+v", r.Checks)
	}
	cfg.Workflow.Driver = config.DriverSession
	effortChecks(r, cfg)
	if len(r.Checks) != 1 || !strings.Contains(r.Checks[0].Detail, "không áp cho subagent của driver session") ||
		!strings.Contains(r.Checks[0].Detail, "goal, planner") {
		t.Fatalf("cảnh báo session: %+v", r.Checks)
	}
	cfg.Harnesses.Claude.Efforts = config.RoleEfforts{}
	r = &DoctorReport{}
	effortChecks(r, cfg)
	if len(r.Checks) != 0 || len(claudeEffortRoles(cfg)) != 0 {
		t.Fatalf("không đặt efforts thì im lặng: %+v", r.Checks)
	}
}

// Sai tên role dưới efforts.<role> (yaml inline không bắt khoá lạ) được doctor bắt như models.<role>.
func TestDoctorFlagsUnknownEffortRole(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".bint", "flows"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Harnesses.Codex.Efforts.Extra = map[string]string{"goal": "medium", "gaol": "low"}
	r := &DoctorReport{}
	flowChecks(r, root, cfg)
	var got []string
	for _, c := range r.Checks {
		got = append(got, c.Detail)
	}
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "harnesses.codex.efforts.gaol") || strings.Contains(joined, "efforts.goal ") {
		t.Fatalf("doctor phải bắt efforts.gaol và bỏ qua efforts.goal:\n%s", joined)
	}
}

// Skill test và evolve không mang effort theo role (giữ số đo): agent dựng từ cấu hình có efforts vẫn không có effort.
func TestSkillTestAgentCarriesNoEffort(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex-fake")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Harnesses.Enabled = []string{"codex"}
	cfg.Roles.Planner = "codex"
	cfg.Harnesses.Codex.Binary = bin
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "high", Extra: map[string]string{config.RoleSkillTester: "low"}}
	ag, _, _, err := SkillTestOptions{}.buildAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := ag.(eval.EffortNamer).RequestedEffort(); got != "" {
		t.Fatalf("skill test không được mang effort, nhận %q", got)
	}
	ev, err := NewEvalAgent(cfg, "", "codex", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := ev.(eval.EffortNamer).RequestedEffort(); got != "" {
		t.Fatalf("eval không được mang effort, nhận %q", got)
	}
}

// Driver session: role claude chạy subagent (không nhận effort) nên bản chụp không ghi effort; role codex (chạy bằng
// tiến trình Bint dựng) vẫn ghi. Driver process ghi cả hai.
func TestAgentChoicesSessionDropsClaudeEffort(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	cfg.Roles = config.Roles{Planner: "claude", Implementer: "claude", Reviewer: "claude", Evolver: "claude", Reflector: "claude",
		Extra: map[string]string{"goal": "codex"}}
	cfg.Harnesses.Claude.Efforts = config.RoleEfforts{Planner: "high"}
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Extra: map[string]string{"goal": "medium"}}
	active := map[string]bool{"planner": true, "goal": true}
	bases := map[string]string{"goal": "planner"}

	got, err := agentChoicesForDriver(cfg, nil, "", nil, "", active, bases, true)
	if err != nil {
		t.Fatal(err)
	}
	if got["planner"].Harness != "claude" || got["planner"].Effort != "" {
		t.Errorf("session: planner claude không được ghi effort: %+v", got["planner"])
	}
	if got["goal"].Harness != "codex" || got["goal"].Effort != "medium" {
		t.Errorf("session: goal codex (tiến trình) phải giữ effort: %+v", got["goal"])
	}
	got, err = agentChoicesForDriver(cfg, nil, "", nil, "", active, bases, false)
	if err != nil || got["planner"].Effort != "high" {
		t.Errorf("driver process: planner phải có effort: %+v %v", got["planner"], err)
	}
	if !sessionDriver(&task.Task{State: task.State{Classification: &task.Classification{Driver: task.DriverSession}}}) || sessionDriver(&task.Task{}) {
		t.Error("sessionDriver")
	}
}
