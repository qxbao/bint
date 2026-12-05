package app

import (
	"context"
	"errors"
	"os"
	"testing"

	"bint/internal/config"
	"bint/internal/eval"
	"bint/internal/flow"
	"bint/internal/task"
	"bint/internal/workflow"
)

func TestAgentChoicesResumeKeepsSavedHarnessAndModel(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	cfg.Harnesses.Codex.Model = ptrString("new-default")
	prior := map[string]task.AgentChoice{
		"planner":     {Harness: "codex", Model: "gpt-saved"},
		"implementer": {Harness: "codex", Model: "gpt-saved"},
		"reviewer":    {Harness: "codex", Model: "gpt-saved"},
	}
	got, err := agentChoices(cfg, prior, "", nil, "", "b-do")
	if err != nil {
		t.Fatal(err)
	}
	for role, choice := range got {
		if choice.Harness != "codex" || choice.Model != "gpt-saved" {
			t.Errorf("%s changed on resume: %+v", role, choice)
		}
	}
}

// Role goal (b-goal) tách khỏi planner sau khi phiếu đã chụp lựa chọn: resume theo lựa chọn đã chụp của planner,
// trừ khi cấu hình harness riêng cho goal (roles.goal) hoặc model riêng (models.goal) trên harness đó.
func TestAgentChoicesGoalInheritsSavedPlanner(t *testing.T) {
	prior := map[string]task.AgentChoice{"planner": {Harness: "codex", Model: "gpt-saved"}}
	base := config.Default()
	base.Harnesses.Enabled = append(base.Harnesses.Enabled, "codex")

	got, err := agentChoices(base, prior, "", nil, "", "b-do")
	if err != nil || got["goal"] != (task.AgentChoice{Harness: "codex", Model: "gpt-saved"}) {
		t.Fatalf("goal phải theo planner đã chụp: %+v %v", got["goal"], err)
	}

	withModel := base
	withModel.Harnesses.Codex.Models.Extra = map[string]string{"goal": "gpt-goal"}
	if got, err := agentChoices(withModel, prior, "", nil, "", "b-do"); err != nil || got["goal"] != (task.AgentChoice{Harness: "codex", Model: "gpt-goal"}) {
		t.Fatalf("models.goal phải thắng model của planner: %+v %v", got["goal"], err)
	}

	withRole := base
	withRole.Roles.Extra = map[string]string{"goal": "claude"}
	if got, err := agentChoices(withRole, prior, "", nil, "", "b-do"); err != nil || got["goal"].Harness != "claude" {
		t.Fatalf("roles.goal phải thắng lựa chọn đã chụp của planner: %+v %v", got["goal"], err)
	}
}

// Role goal chỉ được tính khi b-goal còn chạy được: phiếu đã lập kế hoạch mà requirement.md có mục kiểm tra mục tiêu
// (và có lệnh kiểm chứng) thì có; thiếu mục, thiếu lệnh, đã đóng băng hay đường nhanh thì không.
func TestRolesForRunGoalOnlyWhenGoalCanRun(t *testing.T) {
	fd, _ := flow.GetBuiltin(workflow.StepDo)
	mk := func(req string, edit func(*task.Task)) *task.Task {
		tk := &task.Task{Dir: t.TempDir(), State: task.State{Status: task.StatusPlanned, Workflow: workflow.StepDo}}
		tk.Ticket.Verify.Command = "go test ./..."
		if err := os.WriteFile(tk.ArtifactPath("requirement"), []byte(req), 0o644); err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(tk)
		}
		return tk
	}
	withGoal := "# Yêu cầu\n\n## Kiểm tra mục tiêu\n\nChạy go test ./... thấy v2.\n"
	for _, c := range []struct {
		name string
		tk   *task.Task
		want bool
	}{
		{"có mục kiểm tra", mk(withGoal, nil), true},
		{"thiếu mục kiểm tra", mk("# Yêu cầu\n", nil), false},
		{"thiếu lệnh kiểm chứng", mk(withGoal, func(tk *task.Task) { tk.Ticket.Verify.Command = "" }), false},
		{"đã đóng băng", mk(withGoal, func(tk *task.Task) { tk.State.GoalTest = &task.GoalTest{} }), false},
		{"đường nhanh", mk(withGoal, func(tk *task.Task) { tk.State.Classification = &task.Classification{Fast: true} }), false},
		{"B′ không cần mục", mk("# Yêu cầu\n", func(tk *task.Task) {
			tk.State.Classification = &task.Classification{Variant: task.VariantBPrime}
		}), true},
		{"bước plan sẽ chạy", mk("", func(tk *task.Task) { tk.State.Status = task.StatusCreated; tk.Ticket.Verify.Command = "" }), true},
	} {
		if got := rolesForRun(fd, c.tk, false)["goal"]; got != c.want {
			t.Errorf("%s: goal active = %v, muốn %v", c.name, got, c.want)
		}
	}
}

func TestAgentChoicesResumeHonorsExplicitOverrides(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	prior := map[string]task.AgentChoice{
		"planner":     {Harness: "codex", Model: "saved"},
		"implementer": {Harness: "codex", Model: "saved"},
		"reviewer":    {Harness: "codex", Model: "saved"},
	}
	got, err := agentChoices(cfg, prior, "", []string{"implementer=claude"}, "explicit", "b-do")
	if err != nil {
		t.Fatal(err)
	}
	if got["planner"].Harness != "codex" || got["planner"].Model != "explicit" {
		t.Fatalf("global model override: %+v", got["planner"])
	}
	if got["implementer"].Harness != "claude" || got["implementer"].Model != "explicit" {
		t.Fatalf("role override: %+v", got["implementer"])
	}
}

func TestAgentChoicesClaudeSnapshotsWorkflowModel(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.Agent.Model = ptrString("workflow-model")
	cfg.Eval.Agent.Model = ptrString("eval-model")
	cfg.Harnesses.Claude.Models = config.RoleModels{}

	got, err := agentChoices(cfg, nil, "", nil, "", "b-feat")
	if err != nil {
		t.Fatal(err)
	}
	if got["implementer"].Model != "workflow-model" {
		t.Fatalf("implementer model = %q, want workflow model", got["implementer"].Model)
	}
}

func TestAgentChoicesSingleWorkflowIgnoresUnusedDisabledRole(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = []string{"claude"}
	cfg.Roles.Reviewer = "codex"

	got, err := agentChoices(cfg, nil, "", nil, "", "b-feat")
	if err != nil {
		t.Fatal(err)
	}
	if got["implementer"].Harness != "claude" {
		t.Fatalf("implementer harness = %q, want claude", got["implementer"].Harness)
	}
}

func ptrString(s string) *string { return &s }

func TestAgentChoicesUnstartedRolesUseConfiguredModel(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	cfg.Roles.Implementer = "codex"
	cfg.Harnesses.Codex.Models.Implementer = "configured-implementer"
	prior, err := agentChoices(cfg, nil, "", nil, "", "b-req")
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []bool{false, true} {
		if legacy {
			// Snapshots written before this fix contain empty, unselected roles.
			prior["implementer"] = task.AgentChoice{}
		}
		got, err := agentChoices(cfg, prior, "", nil, "", "b-do")
		if err != nil {
			t.Fatal(err)
		}
		if got["implementer"].Model != "configured-implementer" {
			t.Fatalf("legacy=%v: unstarted role = %+v", legacy, got["implementer"])
		}
	}
}

func TestRunWorkflowSkipsDisabledRolesThatWillNotRun(t *testing.T) {
	for _, mode := range []string{"existing-no-plan", "new-no-plan", "new-classified-no-plan", "planned", "resume"} {
		t.Run(mode, func(t *testing.T) {
			ws, root, id := taskRepo(t)
			ws.K.Config.Roles.Planner = "codex"
			ws.K.Config.Roles.Reviewer = "codex"
			ws.K.Config.Harnesses.Enabled = []string{"claude"}
			current, err := ws.Tasks.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			current.State.Classification = &task.Classification{Plan: false}
			if mode == "planned" || mode == "resume" {
				current.State.Status = task.StatusPlanned
				current.State.Classification.Plan = true
			}
			if mode == "resume" {
				current.State.Workflow = workflow.StepDo
				current.State.Status = task.StatusBlocked
				current.State.ResumeFrom = task.StatusPlanned
			}
			if _, err := ws.Tasks.Update(id, ws.Now(), func(tt *task.Task) error {
				tt.State = current.State
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			cb := RunCallbacks{Agent: func(workflow.StepSpec, *float64, *int) (eval.Agent, error) {
				return fakeStepAgent{root}, nil
			}}
			if mode == "resume" {
				_, err = ResumeWorkflow(context.Background(), ws, RunResumeOptions{Ref: id, NoReview: true, RunCallbacks: cb})
			} else {
				o := RunWorkflowOptions{Workflow: workflow.StepDo, Task: id, NoReview: true, RunCallbacks: cb}
				if mode == "new-no-plan" {
					o.Task, o.Request, o.NoPlan = "", "Sửa hàm A", true
				}
				if mode == "new-classified-no-plan" {
					o.Task, o.Request = "", "Sửa chính tả trong a.go"
				}
				_, err = RunWorkflow(context.Background(), ws, o)
			}
			if err != nil {
				t.Fatalf("unused disabled roles must not prevent the implementer from running: %v", err)
			}
		})
	}
}

func TestRunWorkflowSnapshotsPlannerAfterPlanningOverrides(t *testing.T) {
	for _, mode := range []string{"explicit-depth", "protected-no-plan", "new-protected-no-plan"} {
		t.Run(mode, func(t *testing.T) {
			ws, _, id := taskRepo(t)
			ws.K.Config.Harnesses.Enabled = append(ws.K.Config.Harnesses.Enabled, "codex")
			ws.K.Config.Roles.Planner = "codex"
			ws.K.Config.Harnesses.Codex.Models.Planner = "configured-planner"
			_, err := ws.Tasks.Update(id, ws.Now(), func(tt *task.Task) error {
				tt.State.Classification = &task.Classification{Plan: false}
				if mode == "protected-no-plan" {
					tt.Ticket.Scope.Allow = []string{".github/workflows/check.yml"}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			o := RunWorkflowOptions{Workflow: workflow.StepDo, Task: id, Depth: task.DepthDeep,
				RunCallbacks: RunCallbacks{Agent: func(spec workflow.StepSpec, _ *float64, _ *int) (eval.Agent, error) {
					if step := spec.ID; step != workflow.StepReq {
						t.Errorf("first step = %s, want b-req", step)
					}
					return nil, errors.New("stop before executing planner")
				}}}
			if mode == "protected-no-plan" || mode == "new-protected-no-plan" {
				ws.Human = false
				o.Depth, o.NoPlan = "", true
				if mode == "new-protected-no-plan" {
					o.Allow = []string{".github/workflows/check.yml"}
				}
			}
			_, err = RunWorkflow(context.Background(), ws, o)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := ws.Tasks.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			if got := ticket.State.AgentChoices["planner"]; got.Harness != "codex" || got.Model != "configured-planner" {
				t.Fatalf("planner was selected before planning overrides: %+v", got)
			}
		})
	}
}

func TestRunWorkflowAgentCommandIgnoresUnusedHarness(t *testing.T) {
	ws, root, id := taskRepo(t)
	ws.K.Config.Roles.Implementer = "codex"
	ws.K.Config.Harnesses.Enabled = []string{"claude"}
	_, err := RunWorkflow(context.Background(), ws, RunWorkflowOptions{Workflow: workflow.StepFeat, Task: id, AgentCommand: "true", RunCallbacks: RunCallbacks{Agent: func(workflow.StepSpec, *float64, *int) (eval.Agent, error) { return fakeStepAgent{root}, nil }}})
	if err != nil {
		t.Fatalf("custom command must not resolve unused disabled harness: %v", err)
	}
}

func TestRunWorkflowNewProtectedScopeRequiresEnabledPlanner(t *testing.T) {
	ws, _, id := taskRepo(t)
	ws.Human = false
	ws.K.Config.Roles.Planner = "codex"
	ws.K.Config.Harnesses.Enabled = []string{"claude"}
	called := false
	_, err := RunWorkflow(context.Background(), ws, RunWorkflowOptions{Workflow: workflow.StepDo, Task: id, NoPlan: true, Allow: []string{".github/workflows/check.yml"}, RunCallbacks: RunCallbacks{Agent: func(workflow.StepSpec, *float64, *int) (eval.Agent, error) { called = true; return nil, nil }}})
	if err == nil || called {
		t.Fatalf("disabled required planner: err=%v agent called=%v", err, called)
	}
}

// Effort được chụp cạnh harness/model; goal có efforts riêng thắng planner đã chụp; resume giữ nguyên bản chụp.
func TestAgentChoicesSnapshotEffort(t *testing.T) {
	cfg := config.Default()
	cfg.Harnesses.Enabled = append(cfg.Harnesses.Enabled, "codex")
	cfg.Roles = config.Roles{Planner: "codex", Implementer: "codex", Reviewer: "codex", Evolver: "codex", Reflector: "codex"}
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "high", Implementer: "low", Extra: map[string]string{"goal": "medium"}}

	got, err := agentChoices(cfg, nil, "", nil, "", "b-do")
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"planner": "high", "implementer": "low", "reviewer": "", "goal": "medium"} {
		if got[role].Effort != want {
			t.Errorf("%s effort = %q, muốn %q (%+v)", role, got[role].Effort, want, got[role])
		}
	}
	// --model không đổi effort.
	if got, _ := agentChoices(cfg, nil, "", nil, "gpt-cli", "b-do"); got["planner"].Effort != "high" || got["planner"].Model != "gpt-cli" {
		t.Errorf("--model làm mất effort: %+v", got["planner"])
	}

	// Resume: cấu hình đổi nhưng bản chụp (kể cả effort) giữ nguyên.
	cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "low", Implementer: "high"}
	again, err := agentChoices(cfg, got, "", nil, "", "b-do")
	if err != nil {
		t.Fatal(err)
	}
	if again["planner"].Effort != "high" || again["implementer"].Effort != "low" || again["goal"].Effort != "medium" {
		t.Errorf("resume đổi effort: %+v", again)
	}

	// Goal kế thừa bản chụp planner (phiếu cũ chưa có role goal); efforts.goal riêng thắng effort planner.
	prior := map[string]task.AgentChoice{"planner": {Harness: "codex", Model: "m", Effort: "high"}}
	base := config.Default()
	base.Harnesses.Enabled = append(base.Harnesses.Enabled, "codex")
	if got, err := agentChoices(base, prior, "", nil, "", "b-do"); err != nil || got["goal"] != (task.AgentChoice{Harness: "codex", Model: "m", Effort: "high"}) {
		t.Fatalf("goal phải theo planner đã chụp kể cả effort: %+v %v", got["goal"], err)
	}
	base.Harnesses.Codex.Efforts.Extra = map[string]string{"goal": "medium"}
	if got, err := agentChoices(base, prior, "", nil, "", "b-do"); err != nil || got["goal"].Effort != "medium" || got["goal"].Model != "m" {
		t.Fatalf("efforts.goal phải thắng effort của planner: %+v %v", got["goal"], err)
	}
}
