package workflow

import (
	"context"
	"path/filepath"
	"strings"

	"bint/internal/affected"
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

// refreshDynamicRecords tách lượt làm mới bản ghi dynamic ngầm (dynrec.MaybeRefresh) khi lớp dynamic đang bật mà có thể thiếu bản ghi: dynamic=on
// (mọi hệ sinh thái), hoặc bgraph báo `dynamic_skipped: <eco>: no records` (bgraph.toml bật, chưa có bản ghi của <eco>). HEAD của cây chính đổi
// (commit, land) thì làm mới sớm thay vì chờ hết cooldown, để bản ghi theo kịp mã vừa sửa. Ghi ở cây chính của repo
// chứ không ở cây của tác vụ: root có thể là worktree tạm. Không chạy khi dynamic=off hoặc dynamic_record=off.
func refreshDynamicRecords(ctx context.Context, root, stateDir string, o SelectOpts, sel affected.Selection) {
	if o.Dynamic == "off" || o.DynamicRecord == "off" {
		return
	}
	var ecos []string
	if o.Dynamic != "on" {
		for _, w := range sel.Warnings {
			if w.Reason != "dynamic_skipped" {
				continue
			}
			if eco, why, ok := strings.Cut(w.Detail, ": "); ok && strings.HasPrefix(why, "no records") {
				ecos = append(ecos, eco)
			}
		}
		if len(ecos) == 0 {
			return
		}
	}
	if main := mainCheckout(ctx, root); main != "" {
		head, _ := gitrepo.Run(ctx, main, "rev-parse", "HEAD")
		dynrec.MaybeRefresh(main, stateDir, ecos, strings.TrimSpace(head))
	}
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
