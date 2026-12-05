package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/detect"
	"bint/internal/dynrec"
	"bint/internal/flow"
	"bint/internal/fsafe"
	"bint/internal/gitrepo"
	"bint/internal/harness"
	"bint/internal/harness/codex"
	"bint/internal/knowledge"
	"bint/internal/runlog"
	"bint/internal/skills"
	"bint/internal/spool"
	"bint/internal/state"
	"bint/internal/store"
	"bint/internal/task"
	"bint/internal/workflow"
)

// Level là mức của một kết quả kiểm tra.
type Level string

const (
	LevelOK   Level = "ok"
	LevelInfo Level = "info"
	LevelWarn Level = "warn"
	LevelFail Level = "fail"
)

// CheckConfigTemplate là tên kiểm tra "cấu hình theo mẫu cũ" của doctor (TUI nhận diện để dẫn tới hộp nâng cấu hình).
const CheckConfigTemplate = "mẫu cấu hình"

// Check là một kết quả của `bint doctor`.
type Check struct {
	Name   string
	Level  Level
	Detail string
	// Fix là cách sửa có cấu trúc khi kiểm tra có lệnh dọn/sửa rõ ràng (nil nếu chỉ để xem). TUI ánh xạ loại sửa sang
	// hành động thay vì phân tích Detail.
	Fix *DoctorFix `json:"fix,omitempty"`
}

// DoctorFixKind là loại sửa của một kết quả doctor.
type DoctorFixKind string

const (
	FixWorktree       DoctorFixKind = "worktree"        // gỡ worktree mồ côi và nhánh của tác vụ (FixDoctor)
	FixSpool          DoctorFixKind = "spool"           // nạp spool vào cơ sở dữ liệu (FixDoctor)
	FixConfigTemplate DoctorFixKind = "config_template" // nâng mẫu cấu hình (luồng xem trước init --update)
	FixSync           DoctorFixKind = "sync"            // xuất bản lại skill/subagent (luồng xem trước sync)
	FixDynamicRecord  DoctorFixKind = "dynamic_record"  // ghi lại bản ghi dynamic của bgraph cũ/thiếu (FixDoctor, bint test record --if-stale)
)

// DoctorFix mô tả việc sửa. Path và TaskID chỉ có với FixWorktree.
type DoctorFix struct {
	Kind   DoctorFixKind `json:"kind"`
	Path   string        `json:"path,omitempty"`
	TaskID string        `json:"task_id,omitempty"`
}

// DoctorReport tổng hợp các kiểm tra.
type DoctorReport struct{ Checks []Check }

func (r *DoctorReport) add(name string, l Level, format string, a ...any) {
	r.Checks = append(r.Checks, Check{Name: name, Level: l, Detail: fmt.Sprintf(format, a...)})
}

// addFix như add, kèm cách sửa.
func (r *DoctorReport) addFix(fix DoctorFix, name string, l Level, format string, a ...any) {
	r.add(name, l, format, a...)
	r.Checks[len(r.Checks)-1].Fix = &fix
}

// Failed cho biết có kiểm tra nào thất bại.
func (r *DoctorReport) Failed() bool {
	for _, c := range r.Checks {
		if c.Level == LevelFail {
			return true
		}
	}
	return false
}

// Doctor kiểm tra môi trường. Chỉ đọc, ngoại trừ việc áp migration còn thiếu khi
// mở cơ sở dữ liệu.
func Doctor(ctx context.Context, dir string) *DoctorReport {
	r := &DoctorReport{}

	gv, err := gitrepo.Version(ctx)
	if err != nil {
		r.add("git", LevelFail, "không chạy được git: %v", err)
		return r
	}
	if !gitAtLeast(gv, 2, 31) {
		r.add("git", LevelFail, "phiên bản %s; cần >= 2.31 (rev-parse --path-format)", gv)
		return r
	}
	r.add("git", LevelOK, "%s", gv)

	repo, err := gitrepo.Discover(ctx, dir)
	if err != nil {
		r.add("repository", LevelFail, "%v", err)
		return r
	}
	kind := "worktree chính"
	if repo.IsLinkedWorktree() {
		kind = "worktree phụ"
	}
	r.add("repository", LevelOK, "%s (%s)", repo.Toplevel, kind)

	if err := store.CheckFTS5(ctx); err != nil {
		r.add("sqlite fts5", LevelFail, "%v", err)
	} else {
		r.add("sqlite fts5", LevelOK, "khả dụng (modernc.org/sqlite, không cần CGO)")
	}

	cfg, src, err := config.LoadFirst(repo.ConfigRoots(), true)
	switch {
	case errors.Is(err, config.ErrNoProjectConfig):
		r.add("cấu hình", LevelFail, "%v", err)
		return r
	case err != nil:
		r.add("cấu hình", LevelFail, "%v", err)
		return r
	}
	layers := []string{src.Project}
	if src.Global != "" {
		layers = append([]string{src.Global}, layers...)
	}
	if src.Local != "" {
		layers = append(layers, src.Local)
	}
	r.add("cấu hình", LevelOK, "hợp lệ, schema v%d (%s)", cfg.Version, strings.Join(layers, " → "))
	if up, err := readUpgrade(filepath.Dir(filepath.Dir(src.Project))); err == nil && up.Changed() {
		var parts []string
		if len(up.Added) > 0 {
			parts = append(parts, "thiếu: "+config.SummarizeAdded(up.Added))
		}
		if len(up.Migrated) > 0 {
			parts = append(parts, "giá trị theo mẫu cũ sẽ được nâng: "+strings.Join(up.Migrated, ", "))
		}
		if up.Fixed > 0 {
			parts = append(parts, fmt.Sprintf("%d dòng chú thích hỏng", up.Fixed))
		}
		keep := "giữ nguyên giá trị đang có"
		if len(up.Migrated) > 0 {
			keep = "giá trị khác giữ nguyên; có sao lưu"
		}
		r.addFix(DoctorFix{Kind: FixConfigTemplate}, CheckConfigTemplate, LevelWarn, "theo mẫu cũ, %s — chạy `bint init --update` (%s)", strings.Join(parts, "; "), keep)
	} else if err == nil && len(up.Notes) > 0 {
		// Không có gì tự nâng được nhưng có việc phải sửa tay (vd. readonly_tools mẫu cũ với bố cục không tự sửa được).
		r.add(CheckConfigTemplate, LevelWarn, "cần sửa tay: %s", strings.Join(up.Notes, "; "))
	}
	if src.StrategyProblem != "" {
		r.add("strategy", LevelWarn, "strategy.yml (verified) bị bỏ qua ở phiên thật: %s", src.StrategyProblem)
	}

	paths, err := state.Resolve(repo, cfg)
	if err != nil {
		r.add("thư mục trạng thái", LevelFail, "%v", err)
		return r
	}
	if !paths.Initialized() {
		r.add("thư mục trạng thái", LevelFail, "%s chưa được tạo trên máy này (chạy `bint init`)", paths.Root)
		return r
	}
	if info, err := paths.ReadRepoInfo(); err != nil {
		r.add("thư mục trạng thái", LevelFail, "repo.json: %v", err)
	} else if state.NormalizePath(info.CommonDir) != state.NormalizePath(repo.CommonDir) {
		r.add("thư mục trạng thái", LevelFail, "thuộc repository khác: %s", info.CommonDir)
	} else if err := checkWritable(paths.Spool); err != nil {
		hint := ""
		if agent, _ := InAgentSession(); agent {
			hint = "; đang trong phiên agent: sandbox của agent có thể chỉ cho ghi repository — thêm " + paths.Root +
				" vào vùng ghi được (Codex: writable_roots trong [sandbox_workspace_write] của ~/.codex/config.toml) rồi mở lại phiên, hoặc chạy lệnh này ngoài sandbox"
		}
		r.add("thư mục trạng thái", LevelFail, "spool không ghi được: %v%s", err, hint)
	} else {
		r.add("thư mục trạng thái", LevelOK, "%s (dùng chung cho mọi worktree)", paths.Root)
	}

	s, err := store.Open(ctx, paths.DB)
	if err != nil {
		r.add("cơ sở dữ liệu", LevelFail, "%v", err)
	} else {
		v, _ := s.Version(ctx)
		mode, _ := s.JournalMode(ctx)
		lvl := LevelOK
		if mode != "wal" {
			lvl = LevelWarn
		}
		r.add("cơ sở dữ liệu", lvl, "schema v%d/%d, journal=%s", v, store.LatestVersion(), mode)
		stuck := 0
		s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE status = 'running' AND COALESCE(last_event_at, started_at) < ?`,
			store.FormatTime(time.Now().Add(-runlog.DefaultStaleAfter))).Scan(&stuck)
		if stuck > 0 {
			r.add("lượt chạy treo", LevelInfo, "%d lượt chạy sẽ được đánh dấu interrupted ở lần nạp tới", stuck)
		}
		s.Close()
	}

	worktreeChecks(ctx, r, repo.Toplevel, paths)

	pending, _ := spool.Pending(paths.Spool)
	switch {
	case len(pending) > 200:
		r.addFix(DoctorFix{Kind: FixSpool}, "spool", LevelWarn, "%d tệp chờ nạp; chạy `bint events ingest`", len(pending))
	default:
		r.add("spool", LevelOK, "%d tệp chờ nạp", len(pending))
	}
	if n := spool.RejectedCount(paths.Spool); n > 0 {
		r.add("spool hỏng", LevelWarn, "%d tệp trong %s", n, filepath.Join(paths.Spool, "rejected"))
	}
	if fi, err := os.Stat(filepath.Join(paths.Root, HookErrorLog)); err == nil && fi.Size() > 0 {
		r.add("lỗi hook", LevelWarn, "xem %s", filepath.Join(paths.Root, HookErrorLog))
	}

	detected := map[string]detect.Harness{}
	for _, h := range detect.Harnesses() {
		detected[h.Name] = h
	}
	for _, h := range cfg.Harnesses.Enabled {
		d := detected[h]
		if !d.Present {
			r.add("harness "+h, LevelWarn, "không tìm thấy trên máy này")
			continue
		}
		where := d.Binary
		if where == "" {
			where = d.Home
		}
		ad, ok := harness.Get(h)
		if !ok {
			r.add("harness "+h, LevelOK, "%s", where)
			continue
		}
		info := harness.Describe(ad, cfg, nil)
		r.add("harness "+h, LevelOK, "%s — cấp %d (%s), xem `bint harness show %s`", where, info.Level, info.LevelTitle, h)
		rt := runtimeOf(ctx, ad, cfg, repo.Toplevel)
		if rt.Hook != nil {
			r.add("hook "+h, rt.Hook.Level, "%s", rt.Hook.Detail)
		}
		if rt.MCP != nil {
			if rt.MCP.Registered {
				r.add("MCP "+h, LevelOK, "đã đăng ký")
				if rt.MCP.CitationUnverified {
					r.add("MCP codex citation", LevelWarn, "chưa xác minh cite_knowledge được phép chạy với approval policy never; chạy bint init --mcp hoặc đặt [mcp_servers.bint.tools.cite_knowledge] approval_mode = \"approve\" trong .codex/config.toml")
				}
			} else {
				r.add("MCP "+h, LevelInfo, "chưa đăng ký MCP server của Bint (bint init --mcp)")
			}
		}
		if rt.CodexUntrusted {
			r.add("codex trust", LevelInfo, "repository chưa được Codex tin cậy: .codex/config.toml và .codex/hooks.json cấp dự án chưa có hiệu lực")
		}
		if h == codex.HarnessName && !codex.SandboxAllowsWrite(repo.Toplevel, paths.Root) {
			dir := paths.Root
			if cfg.State.Dir == "auto" {
				if base, err := state.BaseDir(); err == nil {
					dir = base
				}
			}
			r.add("codex sandbox", LevelWarn, "phiên Codex tương tác (sandbox workspace-write) không ghi được %s nên lệnh `bint` do agent chạy "+
				"(task, knowledge, events ingest...) báo Access denied/readonly database; thêm vào ~/.codex/config.toml (gộp vào bảng sẵn có nếu đã có):\n%s",
				paths.Root, codex.SandboxSnippet(dir))
		}
	}

	doctorMCP(r, repo.Toplevel, cfg)
	doctorIso(r)

	gitIgnoreCheck(ctx, r, repo.Toplevel, paths)

	if cfg.Eval.TestCommand == nil {
		hint := ""
		if cfg.Eval.SuggestedTestCommand != nil {
			hint = fmt.Sprintf(" (đề xuất: %q)", *cfg.Eval.SuggestedTestCommand)
		}
		r.add("lệnh kiểm thử", LevelInfo, "eval.test_command chưa được xác nhận%s", hint)
	} else {
		r.add("lệnh kiểm thử", LevelOK, "%s", *cfg.Eval.TestCommand)
		// Lệnh chọn lọc của bgraph chỉ là `<runner> <test>…`: tùy chọn nằm trong script (npm test, make test, pytest -n auto…) không đi theo.
		// Riêng `go test …` thuần thì Bint tự chép cờ; lệnh khác cần workflow.verify.runner_args.
		if tc := strings.TrimSpace(*cfg.Eval.TestCommand); !strings.HasPrefix(tc, "go test") && len(cfg.Workflow.Verify.RunnerArgs) == 0 {
			r.add("tham số runner", LevelInfo, "lệnh chọn lọc của bgraph không mang tùy chọn của %q; test cần cờ riêng (timeout, chạy tuần tự, cấu hình…) thì đặt workflow.verify.runner_args", tc)
		}
		goFlagsCheck(ctx, r, repo.Toplevel, strings.TrimSpace(*cfg.Eval.TestCommand), cfg.Workflow.Verify.RunnerArgs)
	}
	dynamicChecks(ctx, r, repo.Toplevel, paths, cfg)
	effortChecks(r, cfg)
	setupChecks(r, repo.Toplevel, paths, cfg)
	flowChecks(r, filepath.Dir(filepath.Dir(src.Project)), cfg)
	knowledgeChecks(r, filepath.Dir(filepath.Dir(src.Project)), cfg)
	return r
}

// flowChecks cảnh báo cấu hình trỏ tới flow tuỳ biến không có: Validate chỉ kiểm cú pháp (không có gốc repository), nên
// khoá gõ sai dưới limits.workflows, roles hay harnesses.<h>.models (yaml inline không bắt khoá lạ) chỉ lộ ra ở đây.
func flowChecks(r *DoctorReport, root string, cfg config.Config) {
	files, err := flow.Load(root)
	if err != nil {
		r.add("flow", LevelWarn, "không đọc được %s: %v", flow.Rel, err)
		return
	}
	known := map[string]bool{}                                 // tên workflow gốc, flow tuỳ biến và id bước của chúng
	usedRoles := map[string]bool{config.RoleSkillTester: true} // role của `bint skill test`, không thuộc bước flow nào
	for _, d := range flow.Builtin() {
		known[d.Name] = true
		for _, s := range d.Steps {
			known[s.ID] = true
			usedRoles[s.EffectiveRole()] = true // role "goal" của b-goal nằm trong Extra như role tuỳ biến
		}
	}
	for _, f := range files {
		known[f.Name] = true
		for _, s := range f.Def.Steps {
			known[s.ID] = true
			usedRoles[s.EffectiveRole()] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Limits.Workflows)) {
		if !known[name] {
			r.add("limits.workflows", LevelWarn, "khoá %q không phải workflow gốc, flow tuỳ biến (%s) hay id bước của flow nào", name, flow.Rel)
		}
	}
	extra := map[string]string{}
	for role := range cfg.Roles.Extra {
		extra[role] = "roles." + role
	}
	for _, h := range config.KnownHarnesses {
		for role := range cfg.Harnesses.Models(h).Extra {
			if _, ok := extra[role]; !ok {
				extra[role] = "harnesses." + h + ".models." + role
			}
		}
		for role := range cfg.Harnesses.Efforts(h).Extra {
			if _, ok := extra[role]; !ok {
				extra[role] = "harnesses." + h + ".efforts." + role
			}
		}
	}
	for _, role := range slices.Sorted(maps.Keys(extra)) {
		if !usedRoles[role] {
			r.add("role tuỳ biến", LevelWarn, "%s không thuộc bước nào của flow trong %s (gõ sai tên role, hoặc flow chưa có)", extra[role], flow.Rel)
		}
	}
}

// setupChecks báo workflow.worktree.setup_command: lệnh, băm và các tác vụ worktree còn chờ người xác nhận
// (bint task approve). Lệnh được xác nhận theo từng tác vụ nên doctor chỉ liệt kê tác vụ đang chờ.
func setupChecks(r *DoctorReport, root string, paths state.Paths, cfg config.Config) {
	cmd := strings.TrimSpace(cfg.Workflow.Worktree.SetupCommand)
	if cmd == "" {
		return
	}
	sum := task.CommandSHA256(cmd)
	if !cfg.Security.RequireApprovalForCommands {
		r.add("lệnh setup worktree", LevelWarn, "%s (sha256 %s…) — chạy KHÔNG cần người xác nhận (security.require_approval_for_commands tắt)", cmd, sum[:12])
		return
	}
	r.add("lệnh setup worktree", LevelInfo, "%s (sha256 %s…) — cần người xác nhận cho từng tác vụ worktree: bint task approve <id> --setup-sha %s", cmd, sum[:12], sum[:12])
	env := &workflow.Env{Root: root, Cfg: cfg, Tasks: task.NewStore(paths.Runtime)}
	tasks, err := env.Tasks.List()
	if err != nil {
		return
	}
	var waiting []string
	for _, t := range tasks {
		if env.SetupStatus(t).Pending() {
			waiting = append(waiting, t.State.ID)
		}
	}
	if len(waiting) > 0 {
		r.add("lệnh setup chờ xác nhận", LevelWarn, "%d tác vụ worktree chưa được xác nhận lệnh setup: %s (bint task approve <id> rồi bint run resume <id>)",
			len(waiting), strings.Join(waiting, ", "))
	}
}

// worktreeChecks báo worktree riêng của tác vụ bị bỏ lại (docs/isolation-subagent-plan.md mục 5.4): thư mục trong
// <state>/worktrees không ứng với tác vụ chưa kết thúc, hoặc mục `prunable` của git worktree list. Chỉ in lệnh dọn,
// không tự xoá (worktree có thể còn thay đổi chưa đưa về).
func worktreeChecks(ctx context.Context, r *DoctorReport, root string, paths state.Paths) {
	env := &workflow.Env{Root: root, Tasks: task.NewStore(paths.Runtime)}
	orphans, err := env.OrphanWorktrees(ctx)
	if err != nil {
		r.add("worktree tác vụ", LevelWarn, "không liệt kê được: %v", err)
		return
	}
	for _, o := range orphans {
		why := o.Reason
		if o.Prunable {
			why += " (git báo prunable)"
		}
		blocked := orphanFixBlocker(ctx, env, o)
		verb := "dọn"
		cmds := env.CleanupCommands(o)
		if blocked != nil {
			verb = "xem" // không gợi ý xoá: thay đổi hoặc tác vụ còn dùng worktree
			if !o.Unlanded && !o.AwaitingMerge {
				why += "; " + blocked.Error()
				cmds = []string{"git -C " + o.Path + " status", "git -C " + o.Path + " diff HEAD"}
			}
		}
		detail := fmt.Sprintf("%s — %s; %s: %s", o.Path, why, verb, strings.Join(cmds, " && "))
		if blocked != nil {
			r.add("worktree mồ côi", LevelWarn, "%s", detail)
		} else {
			r.addFix(DoctorFix{Kind: FixWorktree, Path: o.Path, TaskID: o.TaskID}, "worktree mồ côi", LevelWarn, "%s", detail)
		}
	}
}

// knowledgeChecks kiểm tra tệp tri thức đọc được và skill gốc đã xuất bản còn
// nguyên bản (mục 6.6). Kiểm tra bằng chứng đầy đủ: `bint knowledge verify`.
func knowledgeChecks(r *DoctorReport, root string, cfg config.Config) {
	items, bad, err := knowledge.NewStore(root).List()
	switch {
	case err != nil:
		r.add("tri thức", LevelFail, "%v", err)
	case len(bad) > 0:
		r.add("tri thức", LevelFail, "%d tệp không đọc được, ví dụ %s", len(bad), bad[0].Error())
	default:
		counts := map[string]int{}
		for _, it := range items {
			counts[it.Status]++
		}
		lvl := LevelOK
		detail := fmt.Sprintf("%d mục: %d verified, %d candidate, %d stale", len(items), counts[knowledge.StatusVerified], counts[knowledge.StatusCandidate], counts[knowledge.StatusStale])
		if counts[knowledge.StatusCandidate]+counts[knowledge.StatusStale] > 0 {
			lvl, detail = LevelInfo, detail+" — duyệt: `bint knowledge review`"
		}
		r.add("tri thức", lvl, "%s", detail)
	}
	evolvedChecks(r, root)
	targets := harness.SkillTargets(cfg.Harnesses.Enabled)
	lock, _ := skills.ReadLock(root) // lỗi đọc core.lock: không phân biệt được binary cũ, giữ thông báo "khác bản"
	versionCheck(r, lock)
	for _, core := range skills.Core() {
		sk, _, cerr := skills.Composed(root, core)
		if cerr != nil {
			r.add("skill "+core.Name, LevelWarn, "%v", cerr)
			continue
		}
		lines := newSkillTargetLines(r, "skill "+sk.Name)
		for _, t := range targets {
			who := strings.Join(harness.HarnessesForTarget(cfg.Harnesses.Enabled, t.Dir), ", ")
			rel := filepath.ToSlash(filepath.Join(t.Dir, sk.Name, "SKILL.md"))
			st, err := skills.PublishedState(root, t, sk, core, lock.Skills[core.Name])
			switch {
			case err != nil:
				r.add("skill "+sk.Name, LevelWarn, "%v", err)
			case st == skills.StateMissing:
				lines.missing = append(lines.missing, who)
			case st == skills.StateOtherVersion:
				dir := skills.CompareBuild(lock, skills.CurrentBuild())
				advice := staleBinaryAdvice(dir)
				r.add("skill "+sk.Name, LevelWarn, "%s do bản Bint khác ghi (core.lock bint_version %s, bint đang chạy %s), chưa ai sửa tay: %s",
					rel, lock.BintVersion, cmp.Or(runningVersion(), "không rõ"), advice)
				// Chỉ gợi ý sửa khi bint đang chạy không cũ hơn bản đã ghi: nếu cũ hơn, sync sẽ hạ cấp skill.
				if dir == skills.DirBinNewer {
					r.Checks[len(r.Checks)-1].Fix = &DoctorFix{Kind: FixSync}
				}
			case st == skills.StateDiffers:
				r.addFix(DoctorFix{Kind: FixSync}, "skill "+sk.Name, LevelWarn, "%s khác bản của Bint (bị sửa tay, lớp phủ đổi hoặc Bint đã nâng cấp): chạy `bint sync`", rel)
			default:
				lines.ok = append(lines.ok, t.Dir)
			}
		}
		lines.flush("chưa xuất bản cho %s (bint sync)")
	}
	customSkillChecks(r, root, cfg, targets)
	for _, a := range harness.SubagentFiles(cfg) {
		st, err := skills.AgentStatus(root, a)
		switch {
		case err != nil:
			r.add("subagent "+a.Name, LevelWarn, "%v", err)
		case st == "missing":
			r.addFix(DoctorFix{Kind: FixSync}, "subagent "+a.Name, LevelInfo, "chưa xuất bản (bint sync)")
		case st == "differs":
			r.addFix(DoctorFix{Kind: FixSync}, "subagent "+a.Name, LevelWarn, "%s khác bản của Bint (bị sửa tay, cấu hình model/max_turns đổi hoặc Bint đã nâng cấp): chạy `bint sync`", a.Rel)
		default:
			r.add("subagent "+a.Name, LevelOK, "%s", a.Rel)
		}
	}
}

// customSkillChecks báo skill tuỳ biến (.bint/skills/<tên>/) lỗi lint (không được xuất bản) hoặc khác bản đã xuất bản.
func customSkillChecks(r *DoctorReport, root string, cfg config.Config, targets []skills.Target) {
	list, err := skills.LoadCustom(root)
	if err != nil {
		r.add("skill tuỳ biến", LevelFail, "%v", err)
		return
	}
	for _, cs := range list {
		name := "skill " + cs.Name
		if errs, _ := skills.CheckCustom(root, cs); len(errs) > 0 {
			r.add(name, LevelWarn, "skill tuỳ biến không qua lint, không được xuất bản: %s (chạy `bint skill lint %s`)", strings.Join(errs, "; "), cs.Name)
			continue
		}
		lines := newSkillTargetLines(r, name)
		for _, t := range targets {
			who := strings.Join(harness.HarnessesForTarget(cfg.Harnesses.Enabled, t.Dir), ", ")
			st, err := skills.Status(root, t, cs.AsSkill())
			if st == "current" {
				st, err = skills.CustomFilesStatus(root, t, cs)
			}
			switch {
			case err != nil:
				r.add(name, LevelWarn, "%v", err)
			case st == "missing":
				lines.missing = append(lines.missing, who)
			case st == "differs":
				r.addFix(DoctorFix{Kind: FixSync}, name, LevelWarn, "%s/ khác nguồn %s/ (nguồn đổi hoặc bản xuất bản bị sửa tay): chạy `bint sync`", filepath.ToSlash(filepath.Join(t.Dir, cs.Name)), skills.CustomPath(cs.Name))
			default:
				lines.ok = append(lines.ok, t.Dir)
			}
		}
		lines.flush("skill tuỳ biến chưa xuất bản cho %s (bint sync)")
	}
}

// skillTargetLines gom kết quả kiểm một skill trên mọi thư mục đích (mỗi nhóm harness một thư mục: .claude/skills,
// .agents/skills…) để doctor không in mỗi skill một dòng cho từng đích. Các đích khớp gộp thành một dòng OK, chỉ in
// khi skill không có vấn đề nào. Các đích chưa xuất bản gộp thành một dòng. Vấn đề khác (khác bản, lỗi đọc) vẫn in
// mỗi đích một dòng, ngay khi gặp.
type skillTargetLines struct {
	r           *DoctorReport
	name        string
	start       int // số dòng của báo cáo trước khi kiểm skill này
	ok, missing []string
}

func newSkillTargetLines(r *DoctorReport, name string) *skillTargetLines {
	return &skillTargetLines{r: r, name: name, start: len(r.Checks)}
}

// flush ghi dòng gộp; missingFormat nhận danh sách harness chưa có bản xuất bản.
func (s *skillTargetLines) flush(missingFormat string) {
	problems := len(s.r.Checks) > s.start
	if len(s.missing) > 0 {
		s.r.addFix(DoctorFix{Kind: FixSync}, s.name, LevelInfo, missingFormat, strings.Join(s.missing, ", "))
		problems = true
	}
	if !problems && len(s.ok) > 0 {
		s.r.add(s.name, LevelOK, "%s", strings.Join(s.ok, ", "))
	}
}

// evolvedChecks kiểm tra toàn vẹn skill tiến hoá (P7): xung đột merge giữa hai thay đổi cùng
// sửa một skill phải do người xử lý (mục 8.7).
func evolvedChecks(r *DoctorReport, root string) {
	list, bad, err := skills.LoadEvolved(root)
	if err != nil {
		r.add("skill tiến hoá", LevelFail, "%v", err)
		return
	}
	probs := skills.CheckEvolved(root)
	active := 0
	for _, e := range list {
		if e.Active() {
			active++
		}
	}
	if len(list) == 0 && len(bad) == 0 && len(probs) == 0 {
		return
	}
	for _, p := range probs {
		lvl := LevelWarn
		if p.Conflict {
			lvl = LevelFail
		}
		r.add("skill tiến hoá "+p.Skill, lvl, "%s", p.Detail)
	}
	if len(probs) == 0 {
		r.add("skill tiến hoá", LevelOK, "%d skill (%d đang hoạt động)", len(list), active)
	}
}

func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func gitAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}

// HookErrorLog là tệp (trong thư mục trạng thái) ghi lỗi của hook; hook không
// bao giờ làm gián đoạn agent nên lỗi chỉ được ghi lại ở đây.
const HookErrorLog = "hook-errors.log"

// goFlagsCheck cảnh báo khi Bint không đọc được cờ go test của lệnh kiểm thử (recipe Makefile gọi script, `env … go test`, lệnh là biến…)
// mà runner_args không có khoá `go`: mọi phần chọn có test Go khi đó bị nới ra chạy cả lệnh kiểm thử (go_flags_unknown), kiểm hẹp mất tác
// dụng mà không có tín hiệu nào khác. Chỉ xét các module Go của repo (go.mod ở bất kỳ thư mục nào) chưa có khoá `go@<thư mục module>`.
func goFlagsCheck(ctx context.Context, r *DoctorReport, root, tc string, runnerArgs map[string][]string) {
	if _, set := runnerArgs["go"]; set || tc == "" {
		return
	}
	out, err := gitrepo.Run(ctx, root, "-c", "core.quotepath=off", "ls-files", "--", "go.mod", ":(glob)**/go.mod")
	if err != nil {
		return
	}
	uncovered := false
	for _, f := range strings.Split(out, "\n") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		if _, set := workflow.RunnerArgsFor(runnerArgs, "go", path.Dir(f)); !set {
			uncovered = true
			break
		}
	}
	if !uncovered {
		return
	}
	why := workflow.GoFlagsUnreadable(tc, root)
	if why == "" {
		return
	}
	r.add("cờ go test", LevelWarn, "không đọc được cờ go test của %q (%s): mọi lần chọn hẹp có test Go sẽ bị nới ra chạy cả lệnh này; "+
		"đặt workflow.verify.runner_args.go (vd. [\"-count=1\"]), hoặc go@<thư mục module> cho từng module của monorepo", tc, why)
}

// dynamicStatusTimeout chặn lần mở chỉ mục bgraph của dynamicChecks: doctor chạy ở nền của TUI nên không được treo lâu.
var dynamicStatusTimeout = 20 * time.Second // biến để kiểm thử nới trên máy CI chậm

// dynamicChecks cảnh báo bản ghi lớp dynamic của bgraph cũ hoặc thiếu. workflow.verify.dynamic có thể bật mà bản ghi không dùng được thì lớp này không thu
// hẹp gì (kiểm hẹp và cổng mục tiêu chạy cả gói) và không có tín hiệu nào khác báo điều đó. Chỉ xét khi đã có lệnh kiểm thử xác nhận (khi đó Bint mới
// chọn test bằng bgraph) và dynamic khác off; lỗi hạ tầng (không mở được chỉ mục) bỏ qua lặng lẽ, doctor không nên đỏ vì phần phụ này.
func dynamicChecks(ctx context.Context, r *DoctorReport, root string, paths state.Paths, cfg config.Config) {
	mode := cfg.Workflow.Verify.Dynamic
	if mode == "off" || cfg.Eval.TestCommand == nil || !paths.Initialized() {
		return
	}
	stateDir := workflow.BgraphDir(filepath.Join(paths.Runtime, "tasks"))
	cctx, cancel := context.WithTimeout(ctx, dynamicStatusTimeout)
	defer cancel()
	sts, err := dynrec.Status(cctx, root, stateDir, nil, workflow.DynamicRunners(cfg, strings.TrimSpace(*cfg.Eval.TestCommand), root))
	if err != nil && len(sts) == 0 {
		return
	}
	for _, st := range dynrec.Relevant(mode, sts) {
		name := "dynamic " + st.Eco
		if !st.Stale && st.Records > 0 && st.EnvError == "" {
			r.add(name, LevelOK, "%s", st.Describe())
			continue
		}
		detail := st.Describe() + ": kiểm hẹp và cổng mục tiêu chạy cả gói thay vì thu hẹp theo hàm test; làm mới: bint test record (thêm --allow-dirty cho hệ không phải Go khi cây đang sửa; Go tự ghi ở worktree tạm)"
		if at, res := dynrec.NextRefresh(stateDir); !at.IsZero() {
			detail += refreshNote(at, res)
		}
		r.addFix(DoctorFix{Kind: FixDynamicRecord}, name, LevelWarn, "%s", detail)
	}
}

// gitIgnoreCheck kiểm khối của Bint ở đúng nơi chế độ --git đã chọn ghi: track ⇒ .gitignore; local ⇒ .git/info/exclude (bint init
// ở chế độ local không đụng .gitignore vì tệp đó thường được commit, nên đòi khối ở .gitignore là sai và `bint init` không sửa được).
func gitIgnoreCheck(ctx context.Context, r *DoctorReport, root string, paths state.Paths) {
	name, path := ".gitignore", filepath.Join(root, ".gitignore")
	if LoadGitMode(paths) == GitLocal {
		name = excludeRel
		ex, err := excludePath(ctx, root)
		if err != nil {
			r.add(name, LevelWarn, "không tìm được %s: %v", excludeRel, err)
			return
		}
		path = ex
	}
	if block, err := fsafe.ReadBlock(path, fsafe.HashMarkers); err != nil {
		r.add(name, LevelWarn, "%v", err)
	} else if block == nil {
		r.add(name, LevelWarn, "thiếu khối bint (chạy lại `bint init`)")
	} else {
		r.add(name, LevelOK, "có khối bint")
	}
}

// effortChecks cảnh báo khoá harnesses.<h>.efforts mà Bint không truyền được cho harness đó (chưa có cờ/khoá đã kiểm chứng):
// giá trị bị bỏ qua, harness tự quyết. Giá trị ngoài tập cho phép của harness hỗ trợ là lỗi ở config.Validate.
func effortChecks(r *DoctorReport, cfg config.Config) {
	if roles := claudeEffortRoles(cfg); len(roles) > 0 && cfg.Workflow.Driver == config.DriverSession {
		r.add("effort", LevelWarn, "harnesses.claude.efforts (%s): workflow.driver là session nên bước claude chạy bằng subagent, efforts không áp cho subagent của driver session (chỉ role gán harness khác Claude nhận efforts)", strings.Join(roles, ", "))
	}
	for _, h := range config.KnownHarnesses {
		if config.EffortSupported(h) {
			continue
		}
		e := cfg.Harnesses.Efforts(h)
		var set []string
		for _, role := range config.RoleNames {
			if e.For(role) != "" {
				set = append(set, role)
			}
		}
		for role, v := range e.Extra {
			if v != "" {
				set = append(set, role)
			}
		}
		if len(set) > 0 {
			slices.Sort(set)
			r.add("effort", LevelWarn, "harnesses.%s.efforts (%s): harness %s không hỗ trợ effort, bỏ qua (dùng harnesses.%s.extra_args nếu CLI có cờ riêng)",
				h, strings.Join(set, ", "), h, h)
		}
	}
}

// refreshNote là câu về lượt tự làm mới nền kế tiếp (không trước at) và kết cục lượt trước (res, xem dynrec.NextRefresh) của dòng dynamic
// của doctor. Lượt trước lỗi vì test tự ghi tệp vào worktree tạm (dynrec.ErrIsolatedChanged) thì nói rõ nguyên nhân và cách gỡ.
func refreshNote(at time.Time, res string) string {
	s := fmt.Sprintf("; lượt tự làm mới nền (cây đang sửa thì hệ Go ghi ở worktree tạm) kế tiếp không trước %s (lượt trước: %s)", at.Local().Format("15:04 02/01"), res)
	if strings.Contains(res, dynrec.ErrIsolatedChanged.Error()) {
		s += "; lượt trước lỗi vì test của dự án tự ghi tệp vào cây làm việc nên không ghi được ở worktree tạm: sửa test để không ghi vào cây (hoặc ignore tệp sinh ra), hoặc ghi tay trên cây đang sửa"
	}
	return s
}
