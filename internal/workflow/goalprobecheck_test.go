package workflow

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bint/internal/affected"
	"bint/internal/config"
	"bint/internal/task"
)

// probeOwnErrors tách lỗi của chính tệp test (trả b-goal sửa) khỏi đỏ vì chức năng chưa có (đóng băng như cũ).
func TestProbeOwnErrors(t *testing.T) {
	probe := []string{"web/src/moneyUi.probe.test.tsx", "internal/life/occupation_probe_test.go", "src/lib.rs", "tests/test_probe.py"}
	cases := []struct {
		name string
		log  string
		want []string
	}{
		{"tsc không màu, đường dẫn tương đối theo web/",
			"tsc -b\nsrc/moneyUi.probe.test.tsx(95,7): error TS2741: Property '$typeName' is missing in type '{ id: string; }' but required in type 'Offer'.\n" +
				"src/moneyUi.probe.test.tsx(109,3): error TS2322: Type 'string | undefined' is not assignable to type 'string'.\n" +
				"src/other.ts(3,1): error TS2322: Type 'number' is not assignable to type 'string'.\nmake: *** [check] Error 2\n",
			[]string{"web/src/moneyUi.probe.test.tsx:95: TS2741: Property '$typeName' is missing in type '{ id: string; }' but required in type 'Offer'.",
				"web/src/moneyUi.probe.test.tsx:109: TS2322: Type 'string | undefined' is not assignable to type 'string'."}},
		{"tsc pretty có màu ANSI",
			"\x1b[96msrc/moneyUi.probe.test.tsx\x1b[0m:\x1b[93m307\x1b[0m:\x1b[93m12\x1b[0m - \x1b[91merror\x1b[0m\x1b[90m TS2352: \x1b[0mConversion of type 'X' to type 'Api' may be a mistake.\n",
			[]string{"web/src/moneyUi.probe.test.tsx:307: TS2352: Conversion of type 'X' to type 'Api' may be a mistake."}},
		{"tsc: thuộc tính/ký hiệu sản phẩm chưa có là đỏ vì chức năng",
			"src/moneyUi.probe.test.tsx(20,10): error TS2305: Module '\"./money\"' has no exported member 'formatPrice'.\n" +
				"src/moneyUi.probe.test.tsx(30,5): error TS2339: Property 'Offers' does not exist on type 'Life'.\n", nil},
		{"vitest: assertion và stack trace trỏ vào tệp thăm dò không phải lỗi của test",
			" FAIL  src/moneyUi.probe.test.tsx > giá > hai loại tiền\nAssertionError: expected '1 €' to contain '$'\n ❯ src/moneyUi.probe.test.tsx:95:10\n" +
				"    at Object.<anonymous> (src/moneyUi.probe.test.tsx:96:3)\n", nil},
		{"go: lỗi biên dịch của test và vet",
			"# cestlavie/internal/life [cestlavie/internal/life.test]\n./occupation_probe_test.go:12:2: declared and not used: x\n" +
				"internal/life/occupation_probe_test.go:40:14: cannot use n (variable of type int) as string value in argument to f\nFAIL\tcestlavie/internal/life [build failed]\n",
			[]string{"internal/life/occupation_probe_test.go:12: declared and not used: x",
				"internal/life/occupation_probe_test.go:40: cannot use n (variable of type int) as string value in argument to f"}},
		{"go: ký hiệu sản phẩm chưa có và test thất bại thụt lề",
			"./occupation_probe_test.go:12:9: undefined: life.JobOffers\n./occupation_probe_test.go:20:5: l.Offers undefined (type *Life has no field or method Offers)\n" +
				"--- FAIL: TestOccupation (0.00s)\n    occupation_probe_test.go:42: error: got 0 offers\n", nil},
		{"eslint stylish",
			"/repo/web/src/moneyUi.probe.test.tsx\n  12:7  error  'x' is assigned a value but never used  no-unused-vars\n  13:1  warning  Unexpected console  no-console\n\n" +
				"/repo/web/src/app.tsx\n  1:1  error  bad  rule\n",
			[]string{"web/src/moneyUi.probe.test.tsx:12: 'x' is assigned a value but never used  no-unused-vars"}},
		{"rust",
			"error[E0308]: mismatched types\n  --> src/lib.rs:10:5\n   |\nerror[E0425]: cannot find value `offers` in this scope\n  --> src/lib.rs:20:5\n",
			[]string{"src/lib.rs:10: E0308 mismatched types"}},
		{"python: SyntaxError trong tệp thăm dò",
			"ERROR collecting tests/test_probe.py\n  File \"/repo/tests/test_probe.py\", line 7\n    def f(:\nE   SyntaxError: invalid syntax\n",
			[]string{"tests/test_probe.py:7: SyntaxError: invalid syntax"}},
		{"dạng chung: mypy", "tests/test_probe.py:3: error: Incompatible types in assignment\n",
			[]string{"tests/test_probe.py:3: Incompatible types in assignment"}},
		{"đường dẫn Windows", "D:\\repo\\web\\src\\moneyUi.probe.test.tsx(5,1): error TS1005: ';' expected.\n",
			[]string{"web/src/moneyUi.probe.test.tsx:5: TS1005: ';' expected."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := probeOwnErrors(c.log, probe); !slices.Equal(got, c.want) {
				t.Errorf("probeOwnErrors:\n got  %q\n want %q", got, c.want)
			}
		})
	}
}

// Luồng B′ (thăm dò kiểm sau khi lõi xong): trường/phương thức đoán sai trên kiểu ĐÃ CÓ là lỗi của tệp thăm dò (đợt callbot A7), ký hiệu mới
// hoàn toàn vẫn là đỏ vì chức năng. Luồng thường giữ cách phân loại cũ.
func TestProbeOwnErrorsShapeStrict(t *testing.T) {
	probe := []string{"test/contract/flow_probe_test.go"}
	log := "# x/test/contract\n" +
		"test/contract/flow_probe_test.go:10:20: unknown field DID in struct literal of type domain.Trigger\n" +
		"test/contract/flow_probe_test.go:14:9: req.Tools undefined (type ports.LLMRequest has no field or method Tools)\n" +
		"test/contract/flow_probe_test.go:20:9: undefined: domain.NodeEnd\n"
	if got := probeOwnErrorsMode(log, probe, false); len(got) != 0 {
		t.Fatalf("luồng thường: thiếu trường/ký hiệu là đỏ vì chức năng, got %q", got)
	}
	want := []string{
		"test/contract/flow_probe_test.go:10: unknown field DID in struct literal of type domain.Trigger",
		"test/contract/flow_probe_test.go:14: req.Tools undefined (type ports.LLMRequest has no field or method Tools)",
	}
	if got := probeOwnErrorsMode(log, probe, true); !slices.Equal(got, want) {
		t.Fatalf("B′:\n got  %q\n want %q", got, want)
	}
}

// Kịch bản phase 3 (mục 4): thăm dò qua test runner nhưng verify.command đầy đủ (typecheck) đỏ vì chính nó. Bint không đóng băng, trả b-goal sửa
// kèm lỗi; bản sửa qua typecheck thì mới đóng băng. Luôn hỏng thì sau goalProbeFixMax lần trả vẫn đóng băng kèm ghi chú (không lặp vô hạn).
func TestProbeSelfCheckSendsBackBrokenProbe(t *testing.T) {
	noEarlyStop(t)
	ctx := context.Background()
	const (
		broken = "# Loại đầu vào: tiền tệ\n# BROKEN\ntest -f done.txt\n"
		fixed  = bpProbeBody
		diag   = "goal/probe.sh(2,3): error TS2322: Type 'string | undefined' is not assignable to type 'string'."
	)
	// "Typecheck" giả: báo lỗi định vị trong tệp thăm dò khi tệp còn dấu BROKEN. Đường dẫn script viết bằng / (sh nuốt dấu \ trên Windows).
	tc := filepath.Join(t.TempDir(), "tc.sh")
	if err := os.WriteFile(tc, []byte("if grep -q BROKEN goal/probe.sh 2>/dev/null; then echo \""+diag+"\"; exit 2; fi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verify := "sh " + filepath.ToSlash(tc) + " && test -f done.txt"
	run := func(t *testing.T, bodies ...string) (*harness, *Result) {
		t.Helper()
		n := 0
		h := bpHarness(t, bpOpts{variant: config.VariantBPrime, cfg: func(h *harness) { h.cfg.Eval.TestCommand = &verify },
			goal: func(ctx context.Context, e *Env, id string) error {
				b := bodies[min(n, len(bodies)-1)]
				n++
				return bpWriteProbe(b)(ctx, e, id)
			}})
		res, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, Request: vagueGoalReq})
		if err != nil {
			t.Fatal(err)
		}
		return h, res
	}

	t.Run("sửa được ở lượt trả thứ nhất", func(t *testing.T) {
		h, res := run(t, broken, fixed)
		tk := loadTask(t, h, res.TaskID)
		if n := bpCount(h.calls, StepGoal); n != 2 {
			t.Fatalf("b-goal được gọi %d lần, muốn 2 (thăm dò + 1 lượt sửa): calls=%v notes=%v", n, h.calls, res.Notes)
		}
		p, _, _ := bpReq(t, h, StepGoal, 1)
		if !strings.Contains(p, "goal/probe.sh:2: TS2322: Type 'string | undefined'") || !strings.Contains(p, "CHƯA đóng băng") {
			t.Errorf("đề bài b-goal lượt sửa thiếu lỗi của tệp test:\n%s", p)
		}
		p0, _, _ := bpReq(t, h, StepGoal, 0)
		if strings.Contains(p0, "CHƯA đóng băng") {
			t.Errorf("đề bài b-goal lần đầu không được có khối trả lại")
		}
		gt := tk.State.GoalTest
		if gt == nil || !slices.Equal(gt.Paths(), []string{bpProbeRel}) {
			t.Fatalf("muốn đóng băng %s sau khi sửa, có %+v (notes=%v)", bpProbeRel, gt, res.Notes)
		}
		if sum, _ := fileSHA256(h.root, bpProbeRel); sum != gt.Files[0].SHA256 {
			t.Errorf("băm đóng băng không khớp bản đã sửa")
		}
		if data, _ := os.ReadFile(filepath.Join(h.root, bpProbeRel)); strings.Contains(string(data), "BROKEN") {
			t.Errorf("tệp đóng băng vẫn là bản hỏng")
		}
		if tk.State.GoalProbeFixes != 1 || len(tk.State.GoalProbeIssues) != 0 {
			t.Errorf("GoalProbeFixes=%d GoalProbeIssues=%v, muốn 1 và rỗng", tk.State.GoalProbeFixes, tk.State.GoalProbeIssues)
		}
		if !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "CHƯA đóng băng") && strings.Contains(n, "1/2") }) {
			t.Errorf("thiếu ghi chú trả b-goal: %v", res.Notes)
		}
	})

	t.Run("hỏng mãi: đóng băng sau goalProbeFixMax lần trả", func(t *testing.T) {
		h, res := run(t, broken)
		tk := loadTask(t, h, res.TaskID)
		if n := bpCount(h.calls, StepGoal); n != 1+goalProbeFixMax {
			t.Fatalf("b-goal được gọi %d lần, muốn %d: calls=%v", n, 1+goalProbeFixMax, h.calls)
		}
		if tk.State.GoalTest == nil {
			t.Fatalf("hết lượt trả thì phải đóng băng bản hiện tại (notes=%v)", res.Notes)
		}
		if !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "đóng băng bản hiện tại") }) {
			t.Errorf("thiếu ghi chú hết lượt trả: %v", res.Notes)
		}
	})

	t.Run("đỏ vì chức năng: đóng băng ngay", func(t *testing.T) {
		h, res := run(t, fixed)
		if n := bpCount(h.calls, StepGoal); n != 1 {
			t.Errorf("b-goal được gọi %d lần, muốn 1", n)
		}
		if loadTask(t, h, res.TaskID).State.GoalTest == nil {
			t.Errorf("thăm dò hợp lệ phải được đóng băng (notes=%v)", res.Notes)
		}
	})
}

// Luồng classic: b-goal chạy trước b-feat nên verify đỏ vì chức năng chưa có (mốc đỏ bình thường); chỉ lỗi định vị trong tệp test mới trả b-goal.
func TestProbeSelfCheckClassic(t *testing.T) {
	ctx := context.Background()
	const diag = frozenRel + ":1:1: error: unexpected token"
	tc := filepath.Join(t.TempDir(), "tc.sh")
	if err := os.WriteFile(tc, []byte("if grep -q BROKEN "+frozenRel+" 2>/dev/null; then echo \""+diag+"\"; exit 2; fi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verify := "sh " + filepath.ToSlash(tc) + " && test -f done.txt"
	h := goalBox(t, true, nil)
	h.cfg.Eval.TestCommand = &verify
	n := 0
	h.goal = func(_ context.Context, e *Env, _ string) error {
		body := "# BROKEN\n" + frozenBody
		if n++; n > 1 {
			body = frozenBody
		}
		p := filepath.Join(e.Root, filepath.FromSlash(frozenRel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(body), 0o644)
	}
	res, err := h.runner().Run(ctx, RunOptions{Workflow: StepDo, Request: vagueReq, Plan: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	tk := loadTask(t, h, res.TaskID)
	if got := strings.Join(h.calls, ","); got != "b-req,b-goal,b-goal,b-feat,b-review" {
		t.Errorf("b-goal phải chạy lại đúng một lần trước b-feat: %s (notes=%v)", got, res.Notes)
	}
	if gt := tk.State.GoalTest; gt == nil || gt.Files[0].SHA256 != goalSHA(frozenBody) || tk.State.GoalProbeFixes != 1 {
		t.Errorf("muốn đóng băng bản đã sửa sau 1 lần trả: GoalTest=%+v fixes=%d", gt, tk.State.GoalProbeFixes)
	}
	if tk.State.Status != task.StatusDone {
		t.Errorf("status=%s, muốn done (notes=%v)", tk.State.Status, res.Notes)
	}
}

// probeSelfCheck dựng lệnh theo đúng các tệp thăm dò sắp đóng băng (State.GoalTest còn nil) nên trùng lệnh cổng mốc sau khi đóng băng: goalPre dùng lại được,
// không chạy cả tập gói bị ảnh hưởng rồi chạy thêm lệnh khác (đo ở VOIP: 5 gói ~51 s rồi 1-2 gói).
func TestProbeSelfCheckCommandMatchesGoalGate(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a và c", "").TaskID
	r := h.runner()
	h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	h.write("c/c.go", "package c\n\nfunc C() int { return 2 }\n")
	h.write("a/probe_test.go", "package a\n\nimport \"testing\"\n\nfunc TestProbeA(t *testing.T) {}\n")
	paths := []string{"a/probe_test.go"}
	tk := h.load(id)

	pre, preNarrow := r.goalCommandFor(tk, h.root, paths)
	if preNarrow == nil || !strings.Contains(pre, "./a") || strings.Contains(pre, "./c") || !strings.Contains(pre, `-run "^(TestProbeA)$"`) {
		t.Fatalf("lệnh trước khi đóng băng phải thu hẹp theo tệp thăm dò (gói a, có -run): %q narrow=%v", pre, preNarrow)
	}
	tk.State.GoalTest = &task.GoalTest{Files: []task.GoalFile{{Path: paths[0]}}}
	if post, _ := r.goalCommand(tk, h.root); post != pre {
		t.Errorf("lệnh cổng mốc %q khác lệnh kiểm trước đóng băng %q: goalPre không dùng lại được", post, pre)
	}
}

// goalRunOnce dùng lại kết quả của probeSelfCheck khi lệnh và cây trùng; không chạy lệnh nào.
func TestGoalRunOnceReusesProbeCheck(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	r := h.runner()
	ctx := context.Background()
	h.write("a/probe_test.go", "package a\n\nimport \"testing\"\n\nfunc TestProbeA(t *testing.T) {}\n")
	tk := h.load(id)
	tk.State.GoalTest = &task.GoalTest{Files: []task.GoalFile{{Path: "a/probe_test.go"}}}
	cmd, narrow := r.goalCommand(tk, h.root)
	rs := &runState{t: tk, res: &Result{}}
	rs.goalPre = &task.Verification{Command: cmd, Passed: false, ExitCode: 1, Log: "pre.log", Worktree: task.WorktreeFingerprint(ctx, h.root)}
	h.clearRan()
	if _, ok := r.goalRunOnce(ctx, rs, h.root, cmd, narrow, goalReasonBaseline); !ok {
		t.Fatal("goalRunOnce dừng")
	}
	if got := h.ran(); got != "" {
		t.Errorf("lệnh được chạy lại (%q) dù đã có kết quả trước đóng băng cho cùng lệnh và cây", got)
	}
	if g := rs.t.State.LastGoalCheck(); g == nil || g.Log != "pre.log" || g.Reason != goalReasonBaseline {
		t.Errorf("muốn dùng lại kết quả trước đóng băng: %+v", g)
	}
}

// Kết quả kiểm tệp test trước khi đóng băng xanh nhưng lệnh thu hẹp báo `[no test files]` cho gói có test chỉ build với tag của lệnh gốc (coverGap):
// goalRunOnce không dùng lại kết quả đó mà chạy thẳng lệnh gốc. Không có khoảng hở thì dùng lại như thường (TestGoalRunOnceReusesProbeCheck).
func TestGoalRunOnceCoverGapRunsOriginal(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	r := h.runner()
	ctx := context.Background()
	h.write("a/probe_test.go", "package a\n\nimport \"testing\"\n\nfunc TestProbeA(t *testing.T) {}\n")
	h.write("tools/sim/sim.go", "package sim\n")
	h.write("tools/sim/sim_test.go", "//go:build slow\n\npackage sim\n")
	tk := h.load(id)
	tk.State.GoalTest = &task.GoalTest{Files: []task.GoalFile{{Path: "a/probe_test.go"}}}
	// Lệnh gốc là script không đọc được cờ go test: tag nào cũng có thể là của nó, nên gói tag slow bị coi là không được phủ.
	tk.Ticket.Verify.Command = `sh -c "echo FULL > ` + filepath.ToSlash(os.Getenv("GO_MARK")) + `"`
	vcmd := tk.Ticket.Verify.Command
	narrowCmd := "go test ./a"
	narrow := &affected.Selection{Scope: affected.TierGraph, Commands: []affected.Command{{Runner: "go", Argv: []string{"go", "test", "./a"}}}}
	log := filepath.Join(t.TempDir(), "probe.log")
	if err := os.WriteFile(log, []byte("ok  \texample.com/m/a\t0.1s\n?   \texample.com/m/tools/sim\t[no test files]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := &runState{t: tk, res: &Result{}}
	rs.goalPre = &task.Verification{Command: narrowCmd, Passed: true, Log: log, Worktree: task.WorktreeFingerprint(ctx, h.root)}
	h.clearRan()
	if _, ok := r.goalRunOnce(ctx, rs, h.root, narrowCmd, narrow, goalReasonBaseline); !ok {
		t.Fatal("goalRunOnce dừng")
	}
	g := rs.t.State.LastGoalCheck()
	if g == nil || g.Log == log || g.Command != vcmd || !g.Passed {
		t.Fatalf("muốn chạy lại bằng lệnh gốc %q (log mới): %+v", vcmd, g)
	}
	if got := h.ran(); got != "FULL" {
		t.Errorf("lệnh gốc không chạy: ran = %q", got)
	}
	if narrow.Scope != affected.TierFull {
		t.Errorf("phần chọn phải được nới ra full, có %s", narrow.Scope)
	}
}

// goalRunOnce bỏ kết quả kiểm trước khi đóng băng khi cây đã đổi (Worktree khác): chạy lệnh cổng thật, log goal-N.log mới.
func TestGoalRunOnceDropsPreWhenTreeChanged(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	r := h.runner()
	ctx := context.Background()
	h.write("a/probe_test.go", "package a\n\nimport \"testing\"\n\nfunc TestProbeA(t *testing.T) {}\n")
	tk := h.load(id)
	tk.State.GoalTest = &task.GoalTest{Files: []task.GoalFile{{Path: "a/probe_test.go"}}}
	cmd, narrow := r.goalCommand(tk, h.root)
	rs := &runState{t: tk, res: &Result{}}
	rs.goalPre = &task.Verification{Command: cmd, Passed: false, ExitCode: 1, Log: "pre.log", Worktree: "cay-cu-khong-khop"}
	if _, ok := r.goalRunOnce(ctx, rs, h.root, cmd, narrow, goalReasonBaseline); !ok {
		t.Fatal("goalRunOnce dừng")
	}
	g := rs.t.State.LastGoalCheck()
	if g == nil || g.Log == "pre.log" || !strings.HasSuffix(filepath.ToSlash(g.Log), "goal-1.log") || !g.Passed {
		t.Fatalf("muốn chạy lệnh cổng thật (goal-1.log, xanh), có %+v", g)
	}
}
