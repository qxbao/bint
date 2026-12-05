package workflow

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"bint/internal/config"
	"bint/internal/eval"
	adapters "bint/internal/harness"
)

// Mỗi bước nhận model của role mình trên harness được chọn; --model ghi đè mọi bước;
// role không đặt model thì rơi về model chung của harness.
func TestHarnessAgentsModelPerRole(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	generic := "gpt-generic"
	cfg := config.Default()
	cfg.Harnesses.Enabled = []string{"claude", "codex"}
	cfg.Roles = config.Roles{Planner: "codex", Implementer: "codex", Reviewer: "codex", Evolver: "codex"}
	cfg.Harnesses.Codex.Binary = bin
	cfg.Harnesses.Codex.Model = &generic
	cfg.Harnesses.Codex.Models = config.RoleModels{Planner: "big", Implementer: "small"}

	model := func(f AgentFactory, step string) string {
		t.Helper()
		a, err := f(sp(step), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return a.(eval.ModelNamer).RequestedModel()
	}
	f := HarnessAgents(cfg, "", "", adapters.Selection{})
	for step, want := range map[string]string{StepReq: "big", StepFeat: "small", StepReview: "gpt-generic"} {
		if got := model(f, step); got != want {
			t.Errorf("%s: model %q, muốn %q", step, got, want)
		}
	}
	f = HarnessAgents(cfg, "", "cli", adapters.Selection{})
	if got := model(f, StepReq); got != "cli" {
		t.Errorf("--model phải ghi đè models.<role>: %q", got)
	}
}

func TestReadOnlyRole(t *testing.T) {
	for role, want := range map[string]bool{"planner": true, "reviewer": true, "implementer": false, "interactive": false, "": false, "khac": false} {
		if got := ReadOnlyRole(role); got != want {
			t.Errorf("ReadOnlyRole(%q) = %v, muốn %v", role, got, want)
		}
	}
}

func TestHarnessAgentsWithSavedChoicesUsesSavedCodexModel(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Harnesses.Codex.Binary = bin
	cfg.Harnesses.Codex.Model = ptrStringAgent("new-config-model")
	f := HarnessAgentsWithChoices(cfg, "", adapters.Selection{Roles: map[string]string{"implementer": "codex"}},
		map[string]string{"implementer": "saved-model"})
	ag, err := f(sp(StepFeat), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	namer, ok := ag.(eval.ModelNamer)
	if !ok || namer.RequestedModel() != "saved-model" {
		t.Fatalf("resume model = %v, want saved-model", ag)
	}
}

func TestHarnessAgentsWithSavedEmptyModelDoesNotPickUpNewConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Harnesses.Codex.Binary = bin
	newDefault := "new-config-model"
	cfg.Harnesses.Codex.Model = &newDefault
	f := HarnessAgentsWithChoices(cfg, "", adapters.Selection{Roles: map[string]string{"implementer": "codex"}},
		map[string]string{"implementer": ""})
	ag, err := f(sp(StepFeat), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := ag.(eval.ModelNamer).RequestedModel(); got != "" {
		t.Fatalf("empty snapshot was replaced by config model %q", got)
	}
}

func ptrStringAgent(s string) *string { return &s }

func TestHarnessAgentsSavedEmptyClaudeModel(t *testing.T) {
	cfg := config.Default()
	binDir := t.TempDir()
	writeFakeHarness(t, binDir, "claude")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg.Workflow.Agent.Model = ptrStringAgent("new-config-model")
	f := HarnessAgentsWithChoices(cfg, "", adapters.Selection{Roles: map[string]string{"implementer": "claude"}},
		map[string]string{"implementer": ""})
	ag, err := f(sp(StepFeat), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ca := ag.(*eval.ClaudeAgent)
	if got := ca.RequestedModel(); got != "" {
		t.Fatalf("empty snapshot was replaced by config model %q; args %q", got, ca.ArgsFor(eval.AgentRequest{}))
	}
}

// writeFakeHarness đặt một chương trình giả tên name trong dir để adapter tìm thấy qua PATH. Windows chỉ tìm tệp có đuôi
// trong PATHEXT nên tệp giả mang đuôi .exe (nội dung không chạy; adapter chỉ cần tìm thấy).
func writeFakeHarness(t *testing.T, dir, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Effort theo role: efforts.<role> → efforts.<role gốc>; bản chụp (kể cả rỗng) thắng cấu hình mới; harness chưa hỗ trợ bỏ qua.
func TestHarnessAgentsEffortPerRole(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Harnesses.Enabled = []string{"claude", "codex"}
	cfg.Roles = config.Roles{Planner: "codex", Implementer: "codex", Reviewer: "codex", Evolver: "codex"}
	cfg.Harnesses.Codex.Binary = bin
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "high", Implementer: "low", Extra: map[string]string{"goal": "medium"}}

	effort := func(f AgentFactory, spec StepSpec) string {
		t.Helper()
		ag, err := f(spec, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return ag.(eval.EffortNamer).RequestedEffort()
	}
	f := HarnessAgents(cfg, "", "", adapters.Selection{})
	if got := effort(f, sp(StepReq)); got != "high" {
		t.Errorf("planner = %q", got)
	}
	if got := effort(f, sp(StepFeat)); got != "low" {
		t.Errorf("implementer = %q", got)
	}
	if got := effort(f, sp(StepReview)); got != "" {
		t.Errorf("reviewer chưa đặt phải rỗng, nhận %q", got)
	}
	goal := StepSpec{ID: StepGoal, Role: "goal", Base: "planner"}
	if got := effort(f, goal); got != "medium" {
		t.Errorf("goal = %q, muốn medium (riêng, không đi theo planner)", got)
	}
	cfg.Harnesses.Codex.Efforts.Extra = nil
	if got := effort(HarnessAgents(cfg, "", "", adapters.Selection{}), goal); got != "high" {
		t.Errorf("goal chưa đặt phải theo planner, nhận %q", got)
	}

	// Bản chụp thắng cấu hình hiện hành, kể cả chụp rỗng.
	snap := HarnessAgentsWithEfforts(cfg, "", adapters.Selection{}, nil, map[string]string{"planner": "low", "implementer": ""})
	if got := effort(snap, sp(StepReq)); got != "low" {
		t.Errorf("planner chụp = %q", got)
	}
	if got := effort(snap, sp(StepFeat)); got != "" {
		t.Errorf("implementer chụp rỗng phải giữ rỗng, nhận %q", got)
	}
	// omp chưa hỗ trợ effort: không truyền dù cấu hình có.
	if got := adapters.RoleEffortFor(config.Config{Harnesses: config.Harnesses{Omp: config.HarnessAgent{Efforts: config.RoleEfforts{Planner: "high"}}}}, "omp", "planner", "planner"); got != "" {
		t.Errorf("omp effort = %q", got)
	}
}
