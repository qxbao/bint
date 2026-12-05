package workflow

import (
	"context"
	"testing"

	"bint/internal/config"
	"bint/internal/eval"
	adapters "bint/internal/harness"
	"bint/internal/spool"
)

// effortAgent là fakeAgent báo thêm mức suy luận Bint truyền (eval.EffortNamer) như agent harness thật.
type effortAgent struct {
	*fakeAgent
	effort string
}

func (a *effortAgent) RequestedEffort() string { return a.effort }

// Bước chạy bằng agent có effort: StepResult.Effort và payload workflow.started của lượt con mang effort (để đo A/B);
// agent không báo effort thì không có khoá.
func TestStepRecordsRequestedEffort(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	base := r.Agent
	r.Agent = func(spec StepSpec, mc *float64, mt *int) (eval.Agent, error) {
		ag, err := base(spec, mc, mt)
		if err != nil {
			return nil, err
		}
		if spec.ID == StepFeat {
			return &effortAgent{fakeAgent: ag.(*fakeAgent), effort: "medium"}, nil
		}
		return ag, nil
	}
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Update app.txt", Plan: ptr(false), NoReview: true})
	if err != nil {
		t.Fatal(err)
	}
	var feat *StepResult
	for i := range res.Steps {
		if res.Steps[i].Step == StepFeat {
			feat = &res.Steps[i]
		}
	}
	if feat == nil || feat.Effort != "medium" {
		t.Fatalf("StepResult.Effort: %+v", res.Steps)
	}
	files, err := spool.Pending(h.spool)
	if err != nil {
		t.Fatal(err)
	}
	var withEffort, without int
	for _, f := range files {
		es, err := spool.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if e.Type != spool.WorkflowStarted || e.Payload["parent_run_id"] == nil {
				continue
			}
			if e.Payload["workflow"] == StepFeat && e.Payload["effort"] == "medium" && e.RunID == feat.RunID {
				withEffort++
			} else if _, has := e.Payload["effort"]; has {
				t.Errorf("effort lạc vào %v", e.Payload)
			} else {
				without++
			}
		}
	}
	if withEffort != 1 {
		t.Fatalf("workflow.started của b-feat phải mang effort đúng 1 lần, được %d (lượt không effort: %d)", withEffort, without)
	}
}

// Driver session: role gán harness khác Claude (vd. goal → codex) chạy bằng tiến trình Bint dựng (action process), nên
// effort của harness đó vẫn áp; role claude chạy subagent (action agent).
func TestSessionNonClaudeRoleRunsAsProcess(t *testing.T) {
	h := newHarness(t)
	h.cfg.Harnesses.Enabled = []string{"claude", "codex"}
	h.cfg.Roles = config.Roles{Planner: "codex", Implementer: "claude", Reviewer: "claude", Evolver: "claude", Reflector: "claude"}
	h.cfg.Harnesses.Codex.Efforts = config.RoleEfforts{Planner: "low"}
	r := h.runner()
	tk := h.newSession(r, NewTaskOptions{})
	a, err := r.Next(context.Background(), NextOptions{TaskRef: tk.State.ID})
	if err != nil {
		t.Fatal(err)
	}
	if a.Action != ActionProcess || a.Step != StepReq || a.Subagent != "" {
		t.Fatalf("role planner=codex phải chạy kiểu tiến trình: %+v", a)
	}
	// Tiến trình đó dựng agent theo cấu hình: effort của codex đi theo, không bị session bỏ.
	if got := adapters.RoleEffortFor(h.cfg, "codex", "planner", "planner"); got != "low" {
		t.Fatalf("effort codex cho planner = %q", got)
	}
	// Role goal (b-goal, B′) gán codex cũng chạy kiểu tiến trình, effort efforts.goal áp như planner.
	h.cfg.Roles.Extra = map[string]string{"goal": "codex"}
	h.cfg.Harnesses.Codex.Efforts.Extra = map[string]string{"goal": "medium"}
	r = h.runner()
	if hn, _, err := r.sessionChoice(tk, StepSpec{ID: StepGoal, Role: "goal", Base: "planner"}); err != nil || hn != "codex" {
		t.Fatalf("goal=codex: harness %q, %v", hn, err)
	}
	if got := adapters.RoleEffortFor(h.cfg, "codex", "goal", "planner"); got != "medium" {
		t.Fatalf("effort codex cho goal = %q", got)
	}
}

// Thăm dò nền của B′ (bprime_probe.go) tự dựng agent: StepResult.Effort và workflow.started của lượt b-goal cũng mang effort.
func TestProbeRecordsRequestedEffort(t *testing.T) {
	h := bpHarness(t, bpOpts{variant: config.VariantBPrime, goal: func(_ context.Context, e *Env, _ string) error { return roWriteProbe(e) }})
	r := h.runner()
	base := r.Agent
	r.Agent = func(spec StepSpec, mc *float64, mt *int) (eval.Agent, error) {
		ag, err := base(spec, mc, mt)
		if err != nil {
			return nil, err
		}
		if fa, ok := ag.(*fakeAgent); ok && spec.ID == StepGoal {
			return &effortAgent{fakeAgent: fa, effort: "high"}, nil
		}
		return ag, nil
	}
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq})
	if err != nil {
		t.Fatal(err)
	}
	var goal *StepResult
	for i := range res.Steps {
		if res.Steps[i].Step == StepGoal {
			goal = &res.Steps[i]
		}
	}
	if goal == nil || goal.Effort != "high" {
		t.Fatalf("StepResult.Effort của b-goal: %+v", res.Steps)
	}
	files, err := spool.Pending(h.spool)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		es, err := spool.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if e.Type == spool.WorkflowStarted && e.Payload["workflow"] == StepGoal && e.RunID == goal.RunID && e.Payload["effort"] == "high" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("workflow.started của b-goal thiếu effort %q", "high")
	}
}
