package workflow

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/eval"
	"bint/internal/harness/claude"
	"bint/internal/task"
)

// Mọi bước chạy agent đều được quy chi phí và ghi token: thăm dò B′ (không đi qua runStep), flow tuỳ biến và bước tiến trình
// của tác vụ driver session.

const (
	probeThread = "01a23eff-038e-7b50-8ccd-9f2fb5f29bd1"
	// twoCallCost: 10k·2 + 90k·0,1 + 1k·10 = 0,039 và (≥272K) 10k·4 + 290k·0,2 + 1k·15 = 0,113 USD mỗi triệu token.
	twoCallCost = 0.152
)

func twoCallRollout(t *testing.T, thread string) {
	t.Helper()
	writeRolloutLines(t, thread, tokenLine(100_000, 90_000, 1_000, 100_000), tokenLine(400_000, 380_000, 2_000, 300_000))
}

func stepOf(t *testing.T, res *Result, step string) StepResult {
	t.Helper()
	for _, s := range res.Steps {
		if s.Step == step {
			return s
		}
	}
	t.Fatalf("không có bước %s: %+v (notes %v)", step, res.Steps, res.Notes)
	return StepResult{}
}

// probeHarness: B′ với b-goal chạy bằng harness probe, các bước khác là agent giả báo 0,25 USD.
func probeHarness(t *testing.T, probe string, feat func(context.Context, *harness, *Env, string) error) *harness {
	t.Helper()
	procSetup(t)
	h := bpHarness(t, bpOpts{variant: config.VariantBPrime, goal: func(_ context.Context, e *Env, _ string) error { return roWriteProbe(e) }, feat: feat})
	pricingServer(t)
	h.agentNameFor = func(step string) string {
		if step == StepGoal {
			return probe
		}
		return ""
	}
	cost := 0.25
	h.costFor = func(step string) *float64 {
		if step == StepGoal {
			return nil // Codex không báo USD; Claude bị giết không in kết quả
		}
		return &cost
	}
	return h
}

// checkProbeCost: bước b-goal có chi phí và token, và tổng của lượt (nguồn của limits) gồm cả nó.
func checkProbeCost(t *testing.T, h *harness, res *Result, cost float64, in, out int) {
	t.Helper()
	probe := stepOf(t, res, StepGoal)
	if probe.CostUSD == nil || math.Abs(*probe.CostUSD-cost) > 1e-9 {
		t.Fatalf("chi phí b-goal = %v, muốn %v (notes %v)", probe.CostUSD, cost, res.Notes)
	}
	ev := h.lastFinished(t, probe.RunID)
	if ev["input_tokens"] != float64(in) || ev["output_tokens"] != float64(out) || ev["cost_usd"] == nil || ev["session_id"] == nil {
		t.Fatalf("workflow.finished của b-goal: %v", ev)
	}
	sum := 0.0
	for _, s := range res.Steps {
		if s.CostUSD == nil {
			t.Fatalf("bước %s không có chi phí: %+v", s.Step, s)
		}
		sum += *s.CostUSD
	}
	if res.CostUSD == nil || math.Abs(*res.CostUSD-sum) > 1e-9 {
		t.Fatalf("tổng của lượt = %v (một phần %v), muốn %v", res.CostUSD, res.CostPartialUSD, sum)
	}
}

func okFeat(_ context.Context, h *harness, _ *Env, _ string) error {
	h.write("app.txt", "v2\n")
	h.write("done.txt", "ok\n")
	return nil
}

func TestBPrimeProbeCodexCost(t *testing.T) {
	h := probeHarness(t, "codex", okFeat)
	h.mutateReq = func(_ eval.AgentRequest, step string, res *eval.AgentResult) {
		if step == StepGoal {
			res.SessionID = probeThread
			twoCallRollout(t, probeThread)
		}
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq})
	if err != nil || res.Status != task.StatusDone {
		t.Fatalf("run: %+v %v", res, err)
	}
	checkProbeCost(t, h, res, twoCallCost, 400_000, 2_000)
}

// b-feat lõi hỏng: thăm dò bị bỏ không gộp nhưng phần đã tiêu vẫn được tính.
func TestBPrimeProbeCostWhenCoreFails(t *testing.T) {
	h := probeHarness(t, "codex", func(context.Context, *harness, *Env, string) error { return errors.New("lõi hỏng") })
	h.mutateReq = func(_ eval.AgentRequest, step string, res *eval.AgentResult) {
		if step == StepGoal {
			res.SessionID = probeThread
			twoCallRollout(t, probeThread)
		}
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq})
	if err != nil || res.Status != task.StatusFailed {
		t.Fatalf("run: %+v %v", res, err)
	}
	checkProbeCost(t, h, res, twoCallCost, 400_000, 2_000)
}

// Claude chết trước khi in kết quả: chi phí quy từ transcript trong thư mục dự án của worktree tạm (đã xoá lúc quy).
func TestBPrimeProbeClaudeCostFromTranscript(t *testing.T) {
	h := probeHarness(t, "claude", okFeat)
	h.mutateReq = func(req eval.AgentRequest, step string, res *eval.AgentResult) {
		if step != StepGoal || countCalls(h, StepGoal) > 1 {
			return
		}
		p := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", claude.ProjectSlug(req.Dir), req.SessionID+".jsonl")
		os.MkdirAll(filepath.Dir(p), 0o755)
		line := `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"input_tokens":1000,"output_tokens":100}}}`
		if err := os.WriteFile(p, []byte(line+"\n"), 0o644); err != nil {
			t.Error(err)
		}
		res.ExitCode, res.Error, res.NoResult = 1, "agent bị giết", true
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: vagueGoalReq})
	if err != nil {
		t.Fatal(err)
	}
	checkProbeCost(t, h, res, (1000*2.0+100*10.0)/1e6, 1000, 100)
}

func TestCustomFlowCodexStepsCost(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	pricingServer(t)
	h.agentName = "codex"
	h.writeFlow("testfirst", tddFlow)
	h.behave = h.tddBehave(0)
	n := 0
	h.mutateReq = func(req eval.AgentRequest, _ string, res *eval.AgentResult) {
		first := tokenLine(100_000, 90_000, 1_000, 100_000)
		if id := req.ResumeSessionID; id != "" { // nối tiếp (b-feat đầu nhận phiên b-req): bộ đếm cộng dồn, chỉ phần mới được tính
			res.SessionID = id
			writeRolloutLines(t, id, first, tokenLine(200_000, 180_000, 2_000, 100_000))
			return
		}
		n++
		res.SessionID = fmt.Sprintf("01a23100-0000-7000-8000-%012d", n)
		writeRolloutLines(t, res.SessionID, first)
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: "testfirst", Request: "Thêm tính năng phiên bản v2 cho app.txt", Plan: ptr(true)})
	if err != nil || res.Status != task.StatusDone || len(res.Steps) != 4 {
		t.Fatalf("run testfirst: %+v %v", res, err)
	}
	for _, s := range res.Steps {
		if s.CostUSD == nil || math.Abs(*s.CostUSD-0.039) > 1e-9 {
			t.Fatalf("chi phí bước %s = %v (notes %v)", s.Step, s.CostUSD, res.Notes)
		}
		if ev := h.lastFinished(t, s.RunID); ev["input_tokens"] != float64(100_000) || ev["output_tokens"] != float64(1_000) {
			t.Fatalf("token bước %s: %v", s.Step, ev)
		}
	}
	if res.CostUSD == nil || math.Abs(*res.CostUSD-4*0.039) > 1e-9 {
		t.Fatalf("tổng của lượt = %v", res.CostUSD)
	}
}

// Driver session: bước của role gán harness khác chạy bằng `bint run … --task` vẫn cộng vào ngân sách của lượt cha.
func TestSessionProcessStepCountsIntoSessionSpend(t *testing.T) {
	h := newHarness(t)
	h.cfg.Harnesses.Enabled = append(h.cfg.Harnesses.Enabled, "codex")
	h.cfg.Roles.Implementer = "codex"
	h.cfg.Roles.Reviewer = "codex"
	h.behave = featWrites(h, nil)
	cost, turns := 0.5, int64(3)
	h.cost, h.turns = &cost, &turns
	r := h.runner()
	tk := h.newSession(r, NewTaskOptions{Plan: ptr(false)})
	ctx := context.Background()
	if a, err := r.Next(ctx, NextOptions{TaskRef: tk.State.ID}); err != nil || a.Action != ActionProcess {
		t.Fatalf("next: %+v %v", a, err)
	}
	run := loadTask(t, h, tk.State.ID).State.SessionRun
	if _, err := h.runner().Run(ctx, RunOptions{Workflow: StepFeat, TaskRef: tk.State.ID}); err != nil {
		t.Fatal(err)
	}
	sp := loadTask(t, h, tk.State.ID).State.SessionSpend
	if sp == nil || sp.RunID != run || sp.Cost != 0.5 || sp.Turns != 3 || sp.CostUnknown {
		t.Fatalf("SessionSpend sau b-feat tiến trình: %+v (lượt cha %s)", sp, run)
	}
}

// Canh đường mới: hàm nào trong gói dựng eval.AgentRequest để gọi harness phải nằm trong danh sách đã quy chi phí
// (settleProcessUsage + chargeStep). Thêm đường chạy agent thì nối nó vào hai hàm đó rồi mới thêm tên vào đây.
func TestAgentRunPathsAreAccounted(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok || len(lit.Elts) == 0 {
					return true
				}
				if sel, ok := lit.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "AgentRequest" && !slices.Contains(got, fn.Name.Name) {
					got = append(got, fn.Name.Name)
				}
				return true
			})
		}
	}
	slices.Sort(got)
	if want := []string{"runStep", "startProbe"}; !slices.Equal(got, want) {
		t.Fatalf("hàm gọi harness = %v, muốn %v: đường mới phải đi qua settleProcessUsage và chargeStep", got, want)
	}
}
