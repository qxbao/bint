package workflow

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"bint/internal/affected"
	"bint/internal/config"
	"bint/internal/dynrec"
	"bint/internal/gitrepo"
	"bint/internal/task"
	"bint/internal/testsel"
)

// ReasonNoBase: không có commit/ref gốc để so (nới ra full).
const ReasonNoBase = affected.ReasonNoBase

// SelectOpts là tuỳ chọn của SelectAffected.
type SelectOpts struct {
	// Head: commit đích; rỗng thì so với cây làm việc ở root.
	Head string
	// BintConfigFull: workflow.verify.bint_config_full. false thì thay đổi chỉ trong .bint/** không ảnh hưởng test.
	BintConfigFull bool
	// TasksDir: thư mục tác vụ của Bint (<state>/runtime/tasks) để đặt chỉ mục bền của bgraph cạnh state; rỗng thì bgraph dùng cache của người dùng.
	TasksDir string
	// Only: chỉ giữ đơn vị test chứa các tệp này (affected.Input.Only).
	Only []string
	// PreviouslyFailed: test đỏ ở lần trước, luôn chạy lại.
	PreviouslyFailed []string
	// Dynamic: workflow.verify.dynamic (lớp dynamic của bgraph: auto/rỗng, on, off).
	Dynamic string
	// DynamicRecord: workflow.verify.dynamic_record (auto/rỗng: tự làm mới bản ghi dynamic ngầm; off: không).
	DynamicRecord string
	// Runners: workflow.verify.runner_args/runner_env, chuyển cho bgraph cùng cờ go test suy từ VerifyCommand (bgraphRunners), để lớp dynamic
	// chỉ dùng bản ghi làm với đúng tham số mà lệnh hẹp sẽ chạy.
	Runners Runners
	// VerifyCommand: lệnh kiểm chứng của phiếu (hoặc eval.test_command) mà lệnh hẹp chép cờ go test từ đó.
	VerifyCommand string
}

// SelectAffected chọn test bị ảnh hưởng bởi thay đổi của cây làm việc ở root (hoặc commit o.Head) so với base, bằng bgraph. Sổ phiếu
// (.bint/tasks) không bao giờ là thay đổi. Không tính được thì nới ra full kèm lý do, không bao giờ thu hẹp.
func SelectAffected(ctx context.Context, root, base string, o SelectOpts) affected.Selection {
	ex := []string{task.LedgerDir + "/**"}
	if !o.BintConfigFull {
		ex = append(ex, ".bint/**")
	}
	in := testsel.Input{Root: root, Base: base, Head: o.Head, Exclude: ex, Only: o.Only, PreviouslyFailed: o.PreviouslyFailed,
		Dynamic: o.Dynamic, RunnerEnv: o.Runners.Env}
	multi := false
	if in.RunnerArgs, multi = bgraphRunners(o.Runners, o.VerifyCommand, root); multi && in.Dynamic != "off" {
		in.Dynamic, in.DynamicNote = "off", "go: lệnh kiểm chứng chạy go test với nhiều bộ cờ khác nhau, một bộ bản ghi dynamic không đúng cho mọi bản dựng"
	}
	if o.TasksDir != "" {
		in.StateDir = bgraphDirFor(o.TasksDir)
	}
	sel := testsel.Select(ctx, in)
	if in.StateDir != "" {
		refreshDynamicRecords(ctx, root, in.StateDir, o, sel)
	}
	return sel
}

// BgraphDir là thư mục chỉ mục và bản ghi dynamic của bgraph ứng với thư mục tác vụ tasksDir; rỗng khi tasksDir rỗng.
func BgraphDir(tasksDir string) string {
	if tasksDir == "" {
		return ""
	}
	return bgraphDirFor(tasksDir)
}

// refreshDynamicRecords tách lượt làm mới bản ghi dynamic ngầm (dynrec.MaybeRefresh) khi lớp dynamic đang bật mà bản ghi có thể thiếu hoặc cũ
// (hệ sinh thái xét: refreshEcos). HEAD của cây chính đổi (commit, land) thì làm mới sớm thay vì chờ hết cooldown, để bản ghi theo kịp mã vừa
// sửa. Ghi ở cây chính của repo chứ không ở cây của tác vụ: root có thể là worktree tạm. Không chạy khi dynamic=off hoặc dynamic_record=off,
// và không tách khi cây chính bẩn (dynrec.MaybeRefresh).
func refreshDynamicRecords(ctx context.Context, root, stateDir string, o SelectOpts, sel affected.Selection) {
	if o.Dynamic == "off" || o.DynamicRecord == "off" {
		return
	}
	ecos, ok := refreshEcos(o.Dynamic, noRecordEcos(sel), dynrec.RecordedEcos(stateDir))
	if !ok {
		return
	}
	if main := mainCheckout(ctx, root); main != "" {
		head, _ := gitrepo.Run(ctx, main, "rev-parse", "HEAD")
		dynrec.MaybeRefresh(ctx, main, stateDir, ecos, strings.TrimSpace(head))
	}
}

// RefreshDynamicAfterCommit làm mới bản ghi dynamic ngầm ngay sau một commit của Bint ở root (cây tác vụ hay cây chính): cùng điều kiện và cùng
// tiến trình nền `bint test record --if-stale` như sau mỗi lần chọn test, nhưng không chờ dynrec.CooldownMoved khi HEAD của cây chính khác HEAD
// mà lượt trước đã xét (dynrec.RefreshAfterCommit). Bất đồng bộ, không chờ, không lỗi; trả true khi đã tách tiến trình. tasksDir là thư mục tác vụ
// (<state>/runtime/tasks, như SelectOpts.TasksDir). Không làm gì khi dynamic=off, dynamic_record=off, tasksDir rỗng, cây chính bẩn, đang có lượt
// chạy (lượt đó tự đuổi theo HEAD mới, dynrec.RecordFollowing) hay đặt BINT_DYNAMIC_RECORD_OFF.
//
// Hệ sinh thái xét: dynamic=on thì rỗng (tiến trình con tự xét mọi hệ); auto thì các hệ đã có bản ghi, và không có hệ nào thì không làm gì: bản
// ghi đầu tiên do lần chọn test (bgraph báo "no records" khi bgraph.toml bật) tách, vì ở đây không đọc được bgraph.toml.
func RefreshDynamicAfterCommit(ctx context.Context, cfg *config.Config, tasksDir, root string) bool {
	p, ok := afterCommitPlan(ctx, cfg, tasksDir, root)
	if !ok {
		return false
	}
	return dynrec.RefreshAfterCommit(ctx, p.main, p.stateDir, p.ecos, p.head)
}

// afterCommitRefresh là những gì RefreshDynamicAfterCommit giao cho dynrec.RefreshAfterCommit.
type afterCommitRefresh struct {
	main, stateDir string
	ecos           []string // rỗng: tiến trình con tự xét mọi hệ sinh thái (dynamic=on)
	head           string
}

// afterCommitPlan quyết định có làm mới sau commit không và với tham số nào (tách khỏi việc tách tiến trình để kiểm thử được).
func afterCommitPlan(ctx context.Context, cfg *config.Config, tasksDir, root string) (p afterCommitRefresh, ok bool) {
	if cfg == nil || tasksDir == "" || root == "" {
		return p, false
	}
	v := cfg.Workflow.Verify
	if v.Dynamic == "off" || v.DynamicRecord == "off" {
		return p, false
	}
	p.stateDir = bgraphDirFor(tasksDir)
	if p.ecos, ok = refreshEcos(v.Dynamic, nil, dynrec.RecordedEcos(p.stateDir)); !ok {
		return p, false
	}
	if p.main = mainCheckout(ctx, root); p.main == "" {
		return p, false
	}
	head, _ := gitrepo.Run(ctx, p.main, "rev-parse", "HEAD")
	p.head = strings.TrimSpace(head)
	return p, true
}

// noRecordEcos là các hệ sinh thái mà bgraph báo `dynamic_skipped: <eco>: no records` (bgraph.toml bật, tệp bản ghi chưa có hoặc rỗng).
func noRecordEcos(sel affected.Selection) []string {
	var out []string
	for _, w := range sel.Warnings {
		if w.Reason != "dynamic_skipped" {
			continue
		}
		if eco, why, ok := strings.Cut(w.Detail, ": "); ok && strings.HasPrefix(why, "no records") {
			out = append(out, eco)
		}
	}
	return out
}

// refreshEcos chọn hệ sinh thái cho lượt làm mới nền theo workflow.verify.dynamic (đã loại off). on: rỗng với ok=true, tiến trình con tự xét mọi
// hệ sinh thái. auto: hợp của noRecords (bgraph báo chưa có bản ghi) và recorded (đã có tệp bản ghi không rỗng, nên không bao giờ có cảnh báo
// "no records" nữa); không có hệ nào thì ok=false (lớp dynamic không được biết là bật). Giữ thứ tự, bỏ trùng.
func refreshEcos(mode string, noRecords, recorded []string) (ecos []string, ok bool) {
	if mode == "on" {
		return nil, true
	}
	for _, e := range slices.Concat(noRecords, recorded) {
		if !slices.Contains(ecos, e) {
			ecos = append(ecos, e)
		}
	}
	return ecos, len(ecos) > 0
}

// mainCheckout trả thư mục làm việc chính của repo chứa root (nơi .git là thư mục), rỗng nếu không xác định được.
func mainCheckout(ctx context.Context, root string) string {
	out, err := gitrepo.Run(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	gd := filepath.Clean(strings.TrimSpace(out))
	if filepath.Base(gd) != ".git" {
		return ""
	}
	return filepath.Dir(gd)
}

// bgraphDirFor là thư mục chỉ mục bền của bgraph (<state>/bgraph) ứng với thư mục tác vụ tasksDir (<state>/runtime/tasks). Nằm ngoài cây
// DataWatch theo dõi nên cập nhật chỉ mục không kích hoạt nạp lại TUI.
func bgraphDirFor(tasksDir string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(tasksDir)), "bgraph")
}

// selectFor chọn test của tác vụ t so với base (rỗng: mốc tác vụ) trên cây làm việc root, theo cấu hình của Env.
func (e *Env) selectFor(ctx context.Context, t *task.Task, root, base string, only []string) affected.Selection {
	if base == "" {
		base = t.State.Base
	}
	return SelectAffected(ctx, root, base, SelectOpts{BintConfigFull: e.Cfg.Workflow.Verify.BintConfigFull, TasksDir: e.Tasks.Dir, Only: only,
		Dynamic: e.Cfg.Workflow.Verify.Dynamic, DynamicRecord: e.Cfg.Workflow.Verify.DynamicRecord, Runners: RunnersOf(e.Cfg),
		VerifyCommand: t.Ticket.Verify.Command})
}

// testRun là lệnh chạy cho một phần chọn: script của bgraph (kèm cờ go test của verify.command và workflow.verify.runner_args, xem
// withRunnerArgs), verify.command của phiếu khi scope full, hoặc không chạy gì khi none. root là cây chạy lệnh (đọc Makefile). Phần chọn có
// lệnh go mà không đọc được cờ go test của verify.command (inferGoFlags) thì sel bị nới ra full (lý do ReasonGoFlagsUnknown) và chạy đúng
// lệnh gốc: lệnh thu hẹp có thể thiếu -tags/-race… của lệnh gốc.
func testRun(sel *affected.Selection, cmd, root string, rs Runners) (ran string, run bool) {
	switch sel.Scope {
	case affected.TierNone:
		return "", false
	case affected.TierFull:
		return cmd, true
	}
	var goSets [][]string
	if goInferNeeded(*sel, rs.Args) {
		gi := inferGoFlags(cmd, root)
		if !gi.ok {
			widenFull(sel, affected.ReasonGoFlagsUnknown, gi.why)
			return cmd, true
		}
		goSets = gi.sets
	}
	if s := withRunnerArgs(*sel, goSets, rs).Script(); s != "" {
		return s, true
	}
	return cmd, true
}

// TestRun là testRun cho người gọi ngoài luồng tác vụ (`bint test affected`): cùng cách chép cờ go test của cmd và runner_args, cùng
// cách nới ra full khi không đọc được cờ, để lệnh in ra/chạy khớp với lệnh kiểm chứng của tác vụ.
func TestRun(sel *affected.Selection, cmd, root string, rs Runners) (ran string, run bool) {
	return testRun(sel, cmd, root, rs)
}

// GoFlagsUnreadable trả lý do Bint không đọc được cờ go test của lệnh kiểm thử cmd (rỗng khi đọc được). Khác rỗng và runner_args không có
// khoá go thì mọi phần chọn có test Go bị nới ra chạy cả lệnh cmd (ReasonGoFlagsUnknown): doctor cảnh báo điều đó.
func GoFlagsUnreadable(cmd, root string) string {
	if gi := inferGoFlags(cmd, root); !gi.ok {
		return gi.why
	}
	return ""
}

// widenFull nới phần chọn ra full (chạy verify.command của phiếu) kèm lý do.
func widenFull(sel *affected.Selection, reason, detail string) {
	sel.Scope = affected.TierFull
	sel.Commands = nil
	sel.Widening = append(sel.Widening, affected.Widening{Tier: affected.TierFull, Reason: reason, Detail: detail})
}

// fullReason mô tả vì sao bgraph đòi chạy cả bộ (rỗng khi không phải full).
func fullReason(sel affected.Selection) string {
	if sel.Scope != affected.TierFull {
		return ""
	}
	var parts []string
	for _, w := range sel.Widening {
		if w.Tier != affected.TierFull {
			continue
		}
		s := w.Reason
		if w.Path != "" {
			s += " " + w.Path
		}
		if w.Detail != "" {
			s += " (" + w.Detail + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

// greenCommit trả commit (con của mốc tác vụ) chứa cây tree, giữ bằng ref refs/bint/green/<id> để git gc không xoá: dùng làm mốc của kiểm hẹp
// "kể từ lần kiểm xanh trước". Lỗi (sandbox chặn ghi .git) thì trả rỗng và người gọi so với mốc tác vụ.
func greenCommit(ctx context.Context, root string, t *task.Task, tree string) string {
	if tree == "" || strings.TrimSpace(t.State.Base) == "" {
		return ""
	}
	c, err := commitTree(ctx, root, tree, "bint: kiểm hẹp xanh")
	if err != nil {
		return ""
	}
	if _, err := gitrepo.Run(ctx, root, "update-ref", "refs/bint/green/"+t.State.ID, c); err != nil {
		return ""
	}
	return c
}
