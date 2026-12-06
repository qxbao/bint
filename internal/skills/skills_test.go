package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/flow"
	"bint/internal/fsafe"
	"bint/internal/task"
)

func TestCoreSkills(t *testing.T) {
	s, ok := Get("b-bootstrap")
	if !ok {
		t.Fatal("thiếu b-bootstrap")
	}
	if !strings.HasPrefix(string(s.Content), "---\nname: b-bootstrap\n") || strings.Contains(s.Body(), "name: b-bootstrap") ||
		!strings.Contains(s.Body(), "bint knowledge add") {
		t.Fatalf("skill không đúng định dạng:\n%s", s.Body()[:200])
	}
}

func TestInstallNeverOverwritesEdits(t *testing.T) {
	root := t.TempDir()
	m, _ := fsafe.LoadManifest(filepath.Join(t.TempDir(), "m.json"))
	opts := InstallOptions{Root: root, Targets: []Target{ClaudeTarget}, BintVersion: "v1", BackupDir: t.TempDir(), Manifest: m, Now: time.Now()}
	// boot trả kết quả của b-bootstrap trong một lần Install (không giả định vị trí trong danh sách).
	boot := func(outs []Outcome) Outcome {
		for _, o := range outs {
			if o.Skill == "b-bootstrap" {
				return o
			}
		}
		t.Fatalf("thiếu kết quả b-bootstrap: %+v", outs)
		return Outcome{}
	}
	outs, err := Install(opts)
	if err != nil || len(outs) == 0 || boot(outs).Result != fsafe.Created {
		t.Fatalf("%v %+v", err, outs)
	}
	p := filepath.Join(root, ".claude", "skills", "b-bootstrap", "SKILL.md")
	if outs, _ := Install(opts); boot(outs).Result != fsafe.Unchanged {
		t.Fatalf("lần hai: %+v", outs)
	}

	// Sửa tay → xung đột, nội dung người dùng giữ nguyên.
	os.WriteFile(p, []byte("sửa tay\n"), 0o644)
	if outs, _ := Install(opts); boot(outs).Result != fsafe.Conflict {
		t.Fatalf("phải báo xung đột: %+v", outs)
	}
	if b, _ := os.ReadFile(p); string(b) != "sửa tay\n" {
		t.Fatal("không được ghi đè")
	}
	opts.Force = true
	if outs, _ := Install(opts); boot(outs).Result != fsafe.Updated || boot(outs).Backup == "" {
		t.Fatalf("--force phải ghi đè có sao lưu: %+v", outs)
	}

	// Máy khác (manifest trống) với tệp khớp core.lock đã commit: coi là nguyên bản.
	opts.Force = false
	lock, _ := ReadLock(root)
	old := []byte("phiên bản skill cũ do Bint ghi\n")
	os.WriteFile(p, old, 0o644)
	lock.Skills["b-bootstrap"] = LockEntry{SHA256: Skill{Content: old}.Hash()}
	writeLock(root, lock)
	opts.Manifest, _ = fsafe.LoadManifest(filepath.Join(t.TempDir(), "m2.json"))
	if outs, _ := Install(opts); boot(outs).Result != fsafe.Updated {
		t.Fatalf("bản khớp core.lock phải được nâng cấp: %+v", outs)
	}
}

// Overlay cũ gắn vào anchor; sửa khuôn b-req không được làm mất chúng.
func TestCoreSkillBReqKeepsAnchorsAndContract(t *testing.T) {
	s, ok := Get("b-req")
	if !ok {
		t.Fatal("thiếu b-req")
	}
	for _, want := range []string{
		"<!-- bint:anchor project-rules -->", "<!-- bint:anchor-end project-rules -->",
		"<!-- bint:anchor plan-template -->", "<!-- bint:anchor-end plan-template -->",
		"AC-1:", "TSK-1 [AC-1]", "xong khi:", "--clear-criteria", "bint task lint",
	} {
		if !strings.Contains(s.Body(), want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
}

// Một skill b-req cho cả hai mức; b-do chuyển giao độ sâu và giữ anchor routing.
func TestCoreSkillsDepthGuidance(t *testing.T) {
	req, _ := Get("b-req")
	for _, want := range []string{"## Độ sâu phân tích", "standard", "deep", "Assumptions and contradictions", "Options and rationale",
		"Impact area", "Risk and rollback", "Test strategy", "Consistency checklist", "classification.depth"} {
		if !strings.Contains(req.Body(), want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
	do, _ := Get("b-do")
	for _, want := range []string{"<!-- bint:anchor routing -->", "<!-- bint:anchor-end routing -->", "classification.depth", "--depth deep"} {
		if !strings.Contains(do.Body(), want) {
			t.Errorf("b-do thiếu %q", want)
		}
	}
	for _, n := range []string{"b-req", "b-do"} {
		if _, ok := Get(n + "-deep"); ok {
			t.Errorf("không được thêm skill %s-deep", n)
		}
	}
}

// Benchmark lần 2: người dùng mơ hồ → kế hoạch phải liệt kê mọi bề mặt, nêu giả định thay người dùng và không
// thu hẹp phạm vi tới mức không đạt mục đích. Một skill cho cả standard lẫn deep.
func TestCoreSkillBReqSurfacesAndAssumptions(t *testing.T) {
	s, _ := Get("b-req")
	body := s.Body()
	flat := strings.Join(strings.Fields(body), " ") // gộp xuống dòng để cụm từ không phụ thuộc cách ngắt dòng
	for _, want := range []string{
		"## Bề mặt bị ảnh hưởng", "## Giả định thay người dùng",
		"every place the data or behavior passes through", "merge by group", "the reason it is out of scope", "cached, copied and exported", "lifecycle",
		"smallest version that still meets it", "never silently leave a part for later", "consequence the user will see",
		"≤ 5 `AC`", "≤ 5 `TSK`", "## Đề xuất tách giai đoạn",
		"irreversible or changes existing behavior/data", "reversible, least invasive option", "`--dry-run`", "warn instead of refuse",
		"at most 2–3 questions", "desired outcome", "## Câu hỏi mở",
		"non-technical user", "all analysis depths",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
	// Cả hai mức đều bị ràng buộc: mục nằm trước phần tách standard/deep và cả hai gạch đầu dòng nhắc lại.
	i := strings.Index(body, "## Bề mặt bị ảnh hưởng")
	j := strings.Index(body, "## Độ sâu phân tích")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("mục bề mặt phải đứng trước phần độ sâu (%d, %d)", i, j)
	}
	depth := body[j:]
	if !strings.Contains(depth, "- **standard**") || !strings.Contains(depth, "`## Bề mặt bị ảnh hưởng`") {
		t.Error("mức standard phải nhắc mục Bề mặt bị ảnh hưởng")
	}
	if !strings.Contains(body[strings.Index(body, "<!-- bint:anchor plan-template -->"):], "Bề mặt bị ảnh hưởng") {
		t.Error("khuôn plan.md (anchor plan-template) phải nhắc mục Bề mặt bị ảnh hưởng")
	}
}

// b-review đối chiếu yêu cầu gốc, tiêu chí và bề mặt của plan.md để tìm chỗ bị bỏ sót ngoài diff.
func TestCoreSkillBReviewFindsOmissions(t *testing.T) {
	s, _ := Get("b-review")
	body := strings.Join(strings.Fields(s.Body()), " ") // gộp xuống dòng để cụm từ không phụ thuộc cách ngắt dòng
	for _, want := range []string{
		"original request", "Bề mặt bị ảnh hưởng", "omission", "outside the diff", "`criterion`", "file outside the diff",
		// GĐ2 nhóm 2: chấm theo MỤC TIÊU người dùng; high cho chỗ sót có bằng chứng kể cả ngoài kế hoạch, low chỉ cho ngoài mục tiêu/suy đoán;
		// high cũng dành cho AC chưa đạt/hồi quy/lỗi đúng đắn; có điều kiện dừng.
		"the user's GOAL", "## Kiểm tra mục tiêu", "even when it is outside the plan", "Keep `low`/a note only", "guess",
		"final verification **did not pass**", "not loosened", "an unmet user goal or AC, regressions", "KHÔNG HỘI TỤ", "has **not decreased**", "Bint stops the fix rounds itself",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("b-review thiếu %q", want)
		}
	}
	// Luật cũ (benchmark lần 3) hạ chỗ sót ngoài kế hoạch thành low dù kiểm tra mục tiêu bắt được: đã bỏ.
	for _, not := range []string{"ngoài kế hoạch hoặc ngoài mọi AC", "chỉ là `low`/ghi chú, không `high`",
		"outside the plan or outside every AC", "only `low`/a note, never `high`"} {
		if strings.Contains(body, not) {
			t.Errorf("b-review còn luật cũ %q", not)
		}
	}
}

// GĐ2 nhóm 2: b-req sinh kiểm tra mục tiêu, không tự cắt phạm vi, mỗi giai đoạn một dòng G-N.
func TestCoreSkillBReqGoalCheckAndNoScopeCut(t *testing.T) {
	s, _ := Get("b-req")
	flat := strings.Join(strings.Fields(s.Body()), " ")
	for _, want := range []string{
		"## Kiểm tra mục tiêu", "one runnable check", "every group", "Chuẩn bị", "Hành động", "Quét/đo", "Điều kiện đạt", "Tên test",
		"X is gone everywhere", "one sample per type", "reduce/clean Y", "measure before and after", "exactly one AC", "goal_check_missing",
		"suite that `verify.command` runs",
		"Never cut scope on your own", "splitting phases merely because of the AC/TSK budget is forbidden", "total", "`- G-N:", "`G-1` is this ticket", "mới xong 1/N giai đoạn",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
	// Mục kiểm tra mục tiêu đứng trước phần độ sâu (áp mọi mức) và có trong khuôn requirement.md.
	body := s.Body()
	if i, j := strings.Index(body, "## Kiểm tra mục tiêu — goal check (all analysis depths)"), strings.Index(body, "## Độ sâu phân tích"); i < 0 || j < 0 || i > j {
		t.Errorf("mục kiểm tra mục tiêu phải đứng trước phần độ sâu (%d, %d)", i, j)
	}
	if !strings.Contains(body[strings.Index(body, "bint task write <id> requirement"):], "## Kiểm tra mục tiêu") {
		t.Error("khuôn requirement.md phải có mục ## Kiểm tra mục tiêu")
	}
}

// GĐ2 nhóm 2: b-feat viết kiểm tra mục tiêu thành test tự động trước khi sửa (khi chưa có bản b-goal đóng băng; có thì không viết lại)
// và không kết thúc khi còn đỏ.
func TestCoreSkillBFeatRunsGoalCheckUntilGreen(t *testing.T) {
	s, _ := Get("b-feat")
	flat := strings.Join(strings.Fields(s.Body()), " ")
	for _, want := range []string{
		"No frozen goal check yet", "A frozen goal check is never rewritten", "ĐÃ ĐƯỢC VIẾT độc lập", "never write, edit, delete or rename", "`## Kiểm tra mục tiêu`", "automated test", "suite that the ticket's `verify.command` runs", "before editing",
		"after each group of edits", "Never loosen", "Never finish while the goal check is red", "`unmet`", "test output", "workflow.max_review_rounds",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-feat thiếu %q", want)
		}
	}
}

// b-do không còn dặn lập phiếu không cờ để Bint tự chọn đường nhanh (người dùng chọn bằng /b-do-fast); vẫn báo "mới xong 1/N giai đoạn"
// nguyên văn và dặn tóm tắt kế hoạch lớn cho người dùng, chỉ resume khi họ đồng ý.
func TestCoreSkillBDoFastPathAndPhaseReport(t *testing.T) {
	s, _ := Get("b-do")
	flat := strings.Join(strings.Fields(s.Body()), " ")
	for _, want := range []string{
		"/b-do-fast", "mới xong 1/N giai đoạn", "verbatim", "Step 1c", "final verification failed",
		"`reason_code: large_plan`", "summarize the plan for the user", "Only when they agree", "workflow.small_plan_max_files",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-do thiếu %q", want)
		}
	}
	for _, gone := range []string{"**Exception — short, ambiguous, low-risk request**", "**without** `--plan`/`--no-plan`/`--depth`", "classification.fast: true"} {
		if strings.Contains(flat, gone) {
			t.Errorf("b-do còn dặn tự chọn đường nhanh: %q", gone)
		}
	}
}

// b-do-fast là skill mỏng gọi `--fast`; b-req dặn ghi mục `## Cỡ kế hoạch`.
func TestCoreSkillBDoFastAndPlanSize(t *testing.T) {
	s, ok := Get("b-do-fast")
	if !ok {
		t.Fatal("thiếu skill b-do-fast")
	}
	if !strings.Contains(string(s.Content), "disable-model-invocation: true") {
		t.Error("b-do-fast chỉ do người gọi")
	}
	flat := strings.Join(strings.Fields(s.Body()), " ")
	for _, want := range []string{"bint task new", "--workflow b-do --fast", "bint run b-do --task <id> --fast", "classification.fast", "/b-do", "no b-req"} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-do-fast thiếu %q", want)
		}
	}
	req, _ := Get("b-req")
	rflat := strings.Join(strings.Fields(req.Body()), " ")
	for _, want := range []string{"## Cỡ kế hoạch", "Kết luận: nhỏ", "Kết luận: lớn", "workflow.small_plan_max_files", "Never use `nhỏ` to cut scope", "G-N"} {
		if !strings.Contains(rflat, want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
}

// b-feat hỏi bằng --question (tác vụ dừng chờ người); b-do chuyển câu hỏi và ba lựa chọn tới người, không tự chấp nhận.
func TestCoreSkillsQuestionAndChoices(t *testing.T) {
	feat, _ := Get("b-feat")
	for _, want := range []string{"--question", "bint run resume <id> --answer", "without changing any file"} {
		if !strings.Contains(strings.Join(strings.Fields(feat.Body()), " "), want) {
			t.Errorf("b-feat thiếu %q", want)
		}
	}
	do, _ := Get("b-do")
	body := strings.Join(strings.Fields(do.Body()), " ")
	for _, want := range []string{"--answer", "bint run next <id> --resume --answer", "--accept", "--fix-round", "bint task cancel <id>",
		"Never run `--accept` or `--fix-round` yourself", "choices", "workflow.max_review_rounds",
		// Step 3 đưa cả lệnh CLI lẫn cách làm trong TUI (trường tui của choices, tui_hints cho lệnh nhắc trong reason).
		"`tui`", "`tui_hints`", "`bint tui`", "never infer keys yourself"} {
		if !strings.Contains(body, want) {
			t.Errorf("b-do thiếu %q", want)
		}
	}
}

// b-knowledge giao việc nhập liệu cho agent nhưng không bao giờ thay người duyệt.
func TestCoreSkillBKnowledgeContract(t *testing.T) {
	s, ok := Get("b-knowledge")
	if !ok {
		t.Fatal("thiếu b-knowledge")
	}
	if !strings.Contains(string(s.Content), "disable-model-invocation: true") {
		t.Error("b-knowledge chỉ do người gọi")
	}
	for _, want := range []string{
		"bint knowledge add", "--tags nguon:", "--evidence", "--third-party", "bint knowledge verify",
		"**never** run `bint knowledge approve`",
		"<!-- bint:anchor ingest-focus -->", "<!-- bint:anchor-end ingest-focus -->",
	} {
		if !strings.Contains(s.Body(), want) {
			t.Errorf("b-knowledge thiếu %q", want)
		}
	}
}

// b-review dùng `bint task diff <id>` làm phạm vi mặc định (không lẫn thay đổi của tác vụ khác).
func TestCoreSkillBReviewUsesTaskDiff(t *testing.T) {
	sk, ok := Get("b-review")
	if !ok {
		t.Fatal("thiếu skill b-review")
	}
	body := sk.Body()
	for _, want := range []string{"bint task diff <id>", "--stat", "--name-only"} {
		if !strings.Contains(body, want) {
			t.Errorf("b-review thiếu %q", want)
		}
	}
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "git diff <base>") {
			t.Errorf("b-review không được chỉ dẫn chạy git diff <base> (lẫn thay đổi của tác vụ khác): %q", l)
		}
	}
}

// G2 (docs/isolation-subagent-plan.md 5.5): b-do chọn chế độ cô lập, báo nơi chạy, xử lý xung đột khi đưa về và
// `task land` trước `done` khi chạy từng bước; b-review và b-feat nhắc cwd là worktree của tác vụ.
func TestCoreSkillsMentionWorktreeIsolation(t *testing.T) {
	want := map[string][]string{
		"b-do": {"isolation_reason", "concurrent_task", "--worktree", "--shared", "bint task land <id>", "xung đột khi đưa về",
			"--3way", "only a human", "bint task cancel <id>", "landed", "isolated tree"},
		"b-review": {"own worktree", "bint task diff <id>", "no `bint task land`"},
		"b-feat":   {"own worktree", "bint/<id>", "bint run b-do|b-feat --task <id>"},
	}
	for name, subs := range want {
		sk, ok := Get(name)
		if !ok {
			t.Fatalf("thiếu skill %s", name)
		}
		for _, s := range subs {
			if !strings.Contains(sk.Body(), s) {
				t.Errorf("%s thiếu %q", name, s)
			}
		}
	}
	// Orchestrator không được tự chạy --3way / --discard (chỉ người).
	b, _ := Get("b-do")
	for _, l := range strings.Split(b.Body(), "\n") {
		if tl := strings.TrimSpace(l); strings.HasPrefix(tl, "bint task land <id> --3way") || strings.HasPrefix(tl, "bint task cancel <id> --discard") {
			t.Fatalf("b-do chỉ dẫn lệnh chỉ-người như việc của orchestrator: %q", l)
		}
	}
}

// G3b (docs/isolation-subagent-plan.md 6.7): b-do có nhánh driver session — vòng next → Agent → complete --agent-id, action
// process chạy nền, blocked kèm lệnh complete, không có công cụ Agent thì dùng driver process; ranh giới tin cậy giữ nguyên.
func TestBDoDriverSessionBranch(t *testing.T) {
	b, ok := Get("b-do")
	if !ok {
		t.Fatal("thiếu b-do")
	}
	body := b.Body()
	for _, want := range []string{"--driver session", "bint run next <id> --json --no-wait", "bint run complete <id> --run <run_id> --agent-id <agentId> --json",
		"--failed", "action: \"process\"", "action: \"blocked\"", "driver process", "bint run abort <id>", "subagent_type", "the Agent tool",
		"**never do**", "never fix code yourself, never `bint task approve`"} {
		if !strings.Contains(body, want) {
			t.Errorf("b-do thiếu %q", want)
		}
	}
	// G4: chạy song song bằng subagent, rào chắn đường dẫn worktree bằng hook (không còn câu "chưa có").
	for _, want := range []string{"Run several jobs in parallel with subagents", "`--worktree`", "run_in_background: true", "one ticket per job",
		"only that task", "`blocked`", "bint-implementer", "cd <worktree> &&"} {
		if !strings.Contains(body, want) {
			t.Errorf("b-do thiếu hướng dẫn chạy song song %q", want)
		}
	}
	if strings.Contains(body, "Rào chắn đường dẫn bằng hook chưa có") {
		t.Error("b-do còn câu cũ 'Rào chắn đường dẫn bằng hook chưa có'")
	}
	if !strings.Contains(string(b.Content), "dùng subagent") {
		t.Error("description phải nhắc kích hoạt bằng 'dùng subagent'")
	}
	// Mọi bản xuất bản (Claude và .agents) mang cùng nhánh.
	for _, tg := range []Target{ClaudeTarget, AgentsTarget} {
		if !strings.Contains(ForTarget(b, tg).Body(), "Step 2b") {
			t.Errorf("%s thiếu Step 2b", tg.Dir)
		}
	}
}

// Tác vụ 01M7826Q… (nghiệm thu 12.16): trước khi chạy driver session b-do kiểm hook SubagentStop (thiếu thì chi phí subagent
// không đo được), thiếu thì đề nghị người dùng chạy `bint init --hooks` chứ không tự chạy; notes của `bint run next` là lưới an toàn.
func TestBDoChecksSubagentStopHook(t *testing.T) {
	b, ok := Get("b-do")
	if !ok {
		t.Fatal("thiếu b-do")
	}
	for _, tg := range []Target{ClaudeTarget, AgentsTarget} {
		body := ForTarget(b, tg).Body()
		for _, want := range []string{"Check the `SubagentStop` hook", "bint doctor --json", "hook claude", "bint init --hooks",
			"unmeasured", "Never run `bint init` yourself", "notes", "chưa cài hook SubagentStop"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: b-do thiếu chỉ dẫn kiểm hook %q", tg.Dir, want)
			}
		}
		// Việc kiểm nằm trước lệnh lập phiếu --driver session.
		if i, j := strings.Index(body, "Check the `SubagentStop` hook"), strings.Index(body, "1. Write the ticket as in Step 1 but add `--driver session`"); i < 0 || j < 0 || i > j {
			t.Errorf("%s: kiểm hook phải đứng trước bước lập phiếu driver session", tg.Dir)
		}
		// Orchestrator không được tự chạy bint init.
		for _, l := range strings.Split(body, "\n") {
			if tl := strings.TrimSpace(l); strings.HasPrefix(tl, "bint init") {
				t.Errorf("%s: b-do chỉ dẫn orchestrator tự chạy %q", tg.Dir, tl)
			}
		}
	}
}

// hasUseWhenPrefix: lint chấp nhận cả "Use when" (skill tiếng Anh) lẫn "Dùng khi" (skill tiếng Việt), xem custom.go.
func hasUseWhenPrefix(desc string) bool {
	return strings.HasPrefix(desc, "Use when") || strings.HasPrefix(desc, "Dùng khi")
}

func TestCoreSkillBAddSkillContract(t *testing.T) {
	s, ok := Get("b-add-skill")
	if !ok {
		t.Fatal("thiếu skill gốc b-add-skill")
	}
	d, err := ParseDoc(s.Content)
	if err != nil || d.Name != "b-add-skill" || !hasUseWhenPrefix(d.Description) {
		t.Fatalf("frontmatter: %v %+v", err, d)
	}
	if len(d.Extra) != 1 || d.Extra[0] != "disable-model-invocation" || !strings.Contains(string(s.Content), "disable-model-invocation: true") {
		t.Fatalf("phải có disable-model-invocation: true, khoá thừa: %v", d.Extra)
	}
	as, err := s.Anchors()
	if err != nil || len(as) != 1 || as[0].Name != "project-rules" {
		t.Fatalf("điểm neo: %v %+v", err, as)
	}
	// description chỉ nêu điều kiện kích hoạt, không tóm tắt cách làm.
	for _, w := range []string{"bint skill", "RED", "bint sync"} {
		if strings.Contains(d.Description, w) {
			t.Fatalf("description không được tóm tắt cách làm (%q): %s", w, d.Description)
		}
	}
	for _, want := range []string{"bint skill new", "bint skill lint", "bint sync", "RED", "GREEN", "REFACTOR", "subagent",
		"bint knowledge add", "bint skill overlay", "Never `git commit` on your own", "bint knowledge approve", "bint task approve", "tests/",
		"bint skill test <name> --arm without", "bint skill test <name>\n", "--yes", ".bint/skills/<name>/tests/", "not published",
		"runtime/skill-tests/", "ask the user to agree to the cost", "expect:", "pressures:",
		"Quy ước dự án", "context_for_paths", "cite_knowledge"} {
		if !strings.Contains(s.Body(), want) {
			t.Errorf("b-add-skill thiếu %q", want)
		}
	}
	if n := strings.Count(s.Body(), "\n"); n > MaxBodyLines {
		t.Fatalf("thân %d dòng", n)
	}
}

func TestCoreSkillBAddFlowContract(t *testing.T) {
	s, ok := Get("b-add-flow")
	if !ok {
		t.Fatal("thiếu skill gốc b-add-flow")
	}
	d, err := ParseDoc(s.Content)
	if err != nil || d.Name != "b-add-flow" || !hasUseWhenPrefix(d.Description) {
		t.Fatalf("frontmatter: %v %+v", err, d)
	}
	if len(d.Extra) != 1 || d.Extra[0] != "disable-model-invocation" || !strings.Contains(string(s.Content), "disable-model-invocation: true") {
		t.Fatalf("phải có disable-model-invocation: true, khoá thừa: %v", d.Extra)
	}
	as, err := s.Anchors()
	if err != nil || len(as) != 1 || as[0].Name != "project-rules" {
		t.Fatalf("điểm neo: %v %+v", err, as)
	}
	// description chỉ nêu điều kiện kích hoạt, không tóm tắt cách làm.
	for _, w := range []string{"bint flow", "bint sync", "lint"} {
		if strings.Contains(d.Description, w) {
			t.Fatalf("description không được tóm tắt cách làm (%q): %s", w, d.Description)
		}
	}
	for _, want := range []string{"kind", "skill", "role", "optional", "verify", "fix", "plan → implement → review",
		"bint task write", "contract v1", "bint task review", "bint flow lint", "bint flow list", "bint sync", "/b-add-skill",
		"bint task new", "--workflow <name>", "bint run <name> --task", "small ticket",
		"Never `git commit` on your own", "bint knowledge approve", "bint task approve", ".bint/flows/<name>.yml", "Quy ước dự án"} {
		if !strings.Contains(s.Body(), want) {
			t.Errorf("b-add-flow thiếu %q", want)
		}
	}
	if n := strings.Count(s.Body(), "\n"); n > MaxBodyLines {
		t.Fatalf("thân %d dòng", n)
	}
	// Ví dụ flow trong skill phải qua kiểm của Bint (kể cả skill viet-kiem-thu-do giả định có).
	i := strings.Index(s.Body(), "```yaml\n")
	j := strings.Index(s.Body()[i+8:], "```")
	def, err := flow.Decode([]byte(s.Body()[i+8 : i+8+j]))
	if err != nil {
		t.Fatalf("ví dụ flow: %v", err)
	}
	if errs := flow.Validate(def, "testfirst", func(n string) bool { _, ok := Get(n); return ok || n == "viet-kiem-thu-do" }); len(errs) != 0 {
		t.Fatalf("ví dụ flow không qua lint: %v", errs)
	}
}

// Benchmark lần 3: b-feat dặn không sinh agent con; b-do biết dừng vòng sửa khi review báo không hội tụ.
func TestCoreSkillsNoSubagentsAndNonConvergence(t *testing.T) {
	feat, _ := Get("b-feat")
	if !strings.Contains(feat.Body(), "never spawn subagents") {
		t.Error("b-feat phải dặn không sinh agent con")
	}
	do, _ := Get("b-do")
	if !strings.Contains(do.Body(), "KHÔNG HỘI TỤ") {
		t.Error("b-do phải nêu điều kiện dừng khi review báo KHÔNG HỘI TỤ")
	}
	for _, want := range []string{"last_green", "open_findings", "bint task restore-green", "for the user only"} {
		if !strings.Contains(strings.Join(strings.Fields(do.Body()), " "), want) {
			t.Errorf("b-do thiếu %q (điểm verify xanh)", want)
		}
	}
}

// Benchmark đợt 6: kiểm tra mục tiêu đo theo ma trận loại × nơi, không hẹp hơn bộ mẫu sẵn có; b-req giữ phạm vi theo lời người
// dùng (phần mở rộng tách G-N hoặc lát cuối) và đọc cấu hình đã hợp nhất.
func TestCoreSkillsGoalMatrixScopeAndMergedConfig(t *testing.T) {
	flat := func(name string) string {
		s, _ := Get(name)
		return strings.Join(strings.Fields(s.Body()), " ")
	}
	req := flat("b-req")
	for _, want := range []string{
		"**Type × place matrix**", "`Loại:`", "`Nơi:`", "**every pair**", "**must not be narrower** than the kinds the user named, the project's existing rule set/catalog",
		"common real-world variants", "**Keep scope to the user's words**", "**Extensions**", "stay out of `AC`: write one `G-N` line",
		"the **last** surface group, marked `(mở rộng)`", "**Cấu hình hiệu lực**", "never infer from one `.bint/*.yml` file alone",
		"`.bint/local.yml` wins over `.bint/config.yml`",
	} {
		if !strings.Contains(req, want) {
			t.Errorf("b-req thiếu %q", want)
		}
	}
	goal := flat("b-goal")
	for _, want := range []string{
		"**Cover the type × place matrix**", "subtest `<type>/<place>`", "**Never narrower than the existing pattern set**", "the `Loại:` line of requirement.md",
		"is still added to the test", "**real-world shape**", "the list of types × places covered",
		// Đợt cestlavie phase 3: không ràng buộc chi tiết cài đặt (mục 7); typecheck chỉ gói chứa tệp test, cấm chạy cả repo (Bint tự chạy verify.command trước khi đóng băng).
		"**Go only through a public entry point or a seam the requirement names**", "**Never constrain what the requirement does not state**", "do not count files by name pattern",
		"do not guess and try several names in turn", "string formats, keys, internal IDs", "**only the package that contains it**", "**Never run the whole repo/module's tests yourself**",
		// Ràng buộc của phiếu và ngưỡng số có nguồn (hai đợt chạy thật: test đặt trần thời gian không có trong yêu cầu, test trái constraints).
		"**Never contradict the ticket's `constraints`**", "when a constraint says otherwise than the spec, follow the constraint", "**Numeric thresholds need a source**",
		"is not a threshold", "with a source comment right next to the constant", "set no hard ceiling or floor", "the acceptance criteria and the ticket's `constraints`",
	} {
		if !strings.Contains(goal, want) {
			t.Errorf("b-goal thiếu %q", want)
		}
	}
}

// b-do theo dõi phiếu bằng `bint run wait` đúng chỗ: chỉ phiếu do tiến trình khác chạy, đọc `outcome`, không vòng sleep/grep, driver session
// không dùng wait, harness không chạy nền đặt --timeout.
func TestCoreSkillBDoWaitGuidance(t *testing.T) {
	s, _ := Get("b-do")
	flat := strings.Join(strings.Fields(s.Body()), " ")
	for _, want := range []string{
		"`bint run wait <id> --json`", "only for a ticket run by another process", "`run_in_background`", "`--since <RFC3339 just before the resume>`",
		"set `--timeout` below the harness's command limit", "call again when `outcome` is `timeout`", "Read **`outcome`**",
		"`blocked` (10", "`idle` (11", "The driver session (`bint run next`) does not use `wait`", "Never write your own `sleep`/`grep` loop",
		"exactly one `sleep`", "`bint run status <id>`",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("b-do thiếu %q", want)
		}
	}
}

// Skill điều phối nhận diện loại blocker bằng `reason_code` (mã ổn định), không khớp câu chữ của `reason` (sẽ đổi ngôn ngữ).
func TestCoreSkillsMatchReasonCodeNotReasonText(t *testing.T) {
	flatOf := func(name string) string {
		s, ok := Get(name)
		if !ok {
			t.Fatalf("thiếu skill %s", name)
		}
		return strings.Join(strings.Fields(s.Body()), " ")
	}
	codes := map[string][]string{
		"b-do": {"reason_code", "land_conflict", "large_plan", "feat_question", "feat_no_changes", "goal_frozen_modified", "land_conflict_unresolved", "review_rounds_exhausted",
			"review_not_converging", "final_verify_failed", "slice_paused", "planning_issues", "open_questions", "verify_command_missing",
			"verify_command_unconfirmed", "protected_paths", "approval_required", "budget_exhausted"},
		"b-ypass": {"large_plan", "open_questions", "feat_question", "review_rounds_exhausted", "final_verify_failed", "slice_paused", "land_conflict",
			"verify_command_missing", "protected_paths", "approval_required", "goal_frozen_modified", "land_conflict_unresolved", "budget_exhausted"},
		"b-do-fast": {"final_verify_failed", "review_rounds_exhausted"},
	}
	for name, want := range codes {
		flat := flatOf(name)
		for _, c := range want {
			if !strings.Contains(flat, c) {
				t.Errorf("%s thiếu mã %q", name, c)
			}
			if c != "reason_code" && !task.ValidReasonCode(c) {
				t.Errorf("%s nêu mã %q không có trong task.ReasonCodes", name, c)
			}
		}
	}
	// Đường lui cho phiếu cũ không có reason_code: b-do liệt kê tiền tố `reason` cũ; goal_suspect đã bỏ (không phân biệt được).
	do := flatOf("b-do")
	for _, s := range []string{"`reason_code` absent or empty", "`kế hoạch lớn:`", "`b-feat hỏi người dùng:`", "`lát N/M dừng chờ bạn`", "`xung đột khi đưa về:`", "`vòng review`"} {
		if !strings.Contains(do, s) {
			t.Errorf("b-do thiếu đường lui cho phiếu cũ: %q", s)
		}
	}
	for _, name := range []string{"b-do", "b-ypass"} {
		if strings.Contains(flatOf(name), "goal_suspect") {
			t.Errorf("%s còn nhắc mã goal_suspect đã bỏ", name)
		}
	}
	if !strings.Contains(flatOf("b-ypass"), "`choices` has `--accept`") {
		t.Error("b-ypass phải chỉ dùng --accept/--fix-round khi choices có các lệnh đó")
	}
	// Không còn khớp câu chữ của reason để nhận diện loại blocker.
	for _, name := range []string{"b-do", "b-ypass", "b-debug", "b-do-fast"} {
		flat := flatOf(name)
		for _, gone := range []string{"`reason` bắt đầu", "`reason` có `", "bắt đầu `review không hội tụ`", "| `kế hoạch lớn:` |", "| `xung đột khi đưa về:` |",
			"`reason` starts with", "`reason` has `", "starts with `review không hội tụ`"} {
			if strings.Contains(flat, gone) {
				t.Errorf("%s còn nhận diện blocker bằng câu chữ của reason: %q", name, gone)
			}
		}
	}
}
