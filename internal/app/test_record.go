package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qxbao/bgraph"

	"bint/internal/dynrec"
	"bint/internal/gitrepo"
	"bint/internal/workflow"
)

// TestRecordOptions: `bint test record`.
type TestRecordOptions struct {
	// Eco: hệ sinh thái cần ghi (rỗng: theo bgraph.toml [dynamic_layer] ecosystems, không có thì mọi hệ sinh thái có đơn vị test).
	Eco []string
	// Units: glob đơn vị test.
	Units string
	// Jobs: số đơn vị chạy song song (<= 0: mặc định của bgraph; với IfStale: một phần tư số CPU để lượt nền không chiếm máy).
	Jobs int
	// Timeout cho mỗi đơn vị (<= 0: mặc định của bgraph).
	Timeout time.Duration
	// AllowDirty ghi cả khi cây làm việc khác HEAD (phụ thuộc khoá theo nội dung trên đĩa).
	AllowDirty bool
	// IfStale chỉ ghi các hệ sinh thái có bản ghi thiếu/cũ; mọi thứ còn dùng được thì không làm gì.
	IfStale bool
	// StateDir ghi đè thư mục state của bgraph (rỗng: <state>/bgraph của dự án).
	StateDir string
	// Out nhận tiến độ từng đơn vị (nil: không in).
	Out io.Writer
}

// TestRecord ghi bản ghi của lớp dynamic bgraph vào thư mục state của dự án, đúng chỗ các lần chọn test của Bint đọc. Đây là việc `bgraph record`
// phải làm tay; cùng đường ghi với lượt làm mới nền (workflow.verify.dynamic_record).
func TestRecord(ctx context.Context, dir string, o TestRecordOptions) (dynrec.Result, error) {
	var res dynrec.Result
	ws, err := OpenWorkspace(ctx, dir, false)
	if err != nil {
		return res, err
	}
	stateDir := o.StateDir
	if stateDir == "" {
		if !ws.Paths.Initialized() {
			return res, errors.New("dự án chưa bint init nên không có thư mục state để ghi bản ghi")
		}
		stateDir = workflow.BgraphDir(filepath.Join(ws.Paths.Runtime, "tasks"))
	}
	jobs := o.Jobs
	if jobs <= 0 && o.IfStale {
		jobs = max(1, runtime.NumCPU()/4)
	}
	opt := recordOptions(ws, stateDir, o, jobs)
	if o.Out != nil {
		opt.Progress = func(done, total int, rec bgraph.DynamicRecord, elapsed time.Duration, tail string) {
			state := "ok"
			switch {
			case !rec.Pass:
				state = "FAIL"
			case !rec.Complete:
				state = "chưa đủ: " + rec.Incomplete
			}
			fmt.Fprintf(o.Out, "[%d/%d] %s %s (%s)\n", done, total, rec.Unit, state, elapsed.Round(time.Millisecond))
		}
	}
	toplevel := ws.Repo.Toplevel
	head, _ := gitrepo.Run(ctx, toplevel, "rev-parse", "HEAD")
	// Lượt nền (--if-stale) đuổi theo HEAD: commit đến lúc đang ghi thì lượt kích hoạt của nó bị bỏ (khoá bận) và vòng này chỉ ghi cho HEAD cũ,
	// nên ghi thêm vòng cho HEAD mới khi cây sạch. Lượt tay (không --if-stale) chỉ ghi một lần.
	rounds := 1
	if o.IfStale {
		rounds = dynrec.MaxFollowRounds
	}
	head = strings.TrimSpace(head)
	// Vòng sau không đòi cây sạch khi có worktree tạm: Record tự chọn ghi tại chỗ (cây sạch) hay ở worktree ở HEAD mới (cây bẩn, hệ Go). Vòng
	// vừa bị từ chối vì cây bẩn (hệ không phải Go không cô lập) thì làm lại chỉ khi cây đã sạch, không lặp vô ích.
	dirtyRefused := false
	record := func(ctx context.Context) (dynrec.Result, error) {
		r, err := dynrec.Record(ctx, opt)
		dirtyRefused = errors.Is(err, dynrec.ErrDirty)
		return r, err
	}
	clean := func(ctx context.Context) bool {
		return (opt.Worktree != nil && !dirtyRefused) || dynrec.TreeClean(ctx, toplevel)
	}
	res, last, err := dynrec.RecordFollowing(ctx, head, rounds, record,
		func(ctx context.Context) string {
			h, _ := gitrepo.Run(ctx, toplevel, "rev-parse", "HEAD")
			return strings.TrimSpace(h)
		},
		clean)
	dynrec.Finish(stateDir, last, res, err)
	return res, err
}

// TestRecordStatus trả trạng thái bản ghi dynamic của dự án theo từng hệ sinh thái (bgraph dynamic status), kèm kết luận cũ/thiếu.
// stateDir rỗng: <state>/bgraph của dự án.
func TestRecordStatus(ctx context.Context, dir, stateDir string, ecos []string) ([]dynrec.EcoStatus, error) {
	ws, err := OpenWorkspace(ctx, dir, false)
	if err != nil {
		return nil, err
	}
	if stateDir == "" && ws.Paths.Initialized() {
		stateDir = workflow.BgraphDir(filepath.Join(ws.Paths.Runtime, "tasks"))
	}
	return dynrec.Status(ctx, ws.Repo.Toplevel, stateDir, ecos, projectRunners(ws))
}

// FormatRecordStatus in trạng thái từng hệ sinh thái, một khối mỗi hệ.
func FormatRecordStatus(sts []dynrec.EcoStatus) string {
	if len(sts) == 0 {
		return "không có hệ sinh thái nào có bản ghi hoặc đơn vị test\n"
	}
	var b strings.Builder
	for i, st := range sts {
		if i > 0 {
			b.WriteString("\n")
		}
		verdict := "mới"
		switch {
		case st.Stale && st.Records == 0:
			verdict = "THIẾU (chưa có bản ghi)"
		case st.Stale:
			verdict = "CŨ (bản ghi không còn dùng được ở HEAD)"
		case st.EnvError != "":
			verdict = "không xét được: " + st.EnvError
		case st.TestUnits == 0:
			verdict = "không có đơn vị test"
		}
		fmt.Fprintf(&b, "%s: %s\n  bản ghi: %d (%d/%d đơn vị test), cùng môi trường: %d, dùng được ở HEAD: %d\n", st.Eco, verdict, st.Records, st.Units,
			st.TestUnits, st.CurrentEnv, st.Usable)
		for _, k := range bgraph.SortedReasons(st.Unusable) {
			fmt.Fprintf(&b, "  không dùng được: %4d  %s\n", st.Unusable[k], k)
		}
	}
	return b.String()
}

// FormatRecordSummary là phần tóm tắt một dòng-mỗi-mục của lượt ghi, để in ra người dùng.
func FormatRecordSummary(r dynrec.Result) string {
	if !r.Ran {
		return "bản ghi đã mới: không có gì để ghi"
	}
	s := r.Summary
	var b strings.Builder
	fmt.Fprintf(&b, "hệ sinh thái: %s\nđơn vị: %d, đã ghi: %d (dùng được: %d, chưa đủ: %d, test đỏ: %d)\n",
		strings.Join(s.Ecos, ", "), s.Units, s.Recorded, s.Complete, s.Incomplete, s.Failed)
	if s.Reused > 0 {
		fmt.Fprintf(&b, "dùng lại (bản ghi còn đúng, không chạy lại): %d\n", s.Reused)
	}
	if r.Isolated {
		fmt.Fprintf(&b, "ghi trong worktree tạm ở HEAD %s (cây làm việc đang sửa không bị đụng tới)\n", shortCommit(r.Commit))
	}
	fmt.Fprintf(&b, "kho: %s\nthời gian: %s\n", s.Store, s.Elapsed.Round(time.Second))
	for _, why := range bgraph.SortedReasons(s.Reasons) {
		fmt.Fprintf(&b, "  chưa đủ: %4d  %s\n", s.Reasons[why], why)
	}
	for _, w := range s.Warnings {
		fmt.Fprintf(&b, "cảnh báo: %s\n", w)
	}
	return b.String()
}

// projectRunners là tham số runner của lớp dynamic theo cấu hình dự án và eval.test_command (cùng bộ mà `bint test affected` dùng).
func projectRunners(ws *Workspace) dynrec.Runners {
	tc := ""
	if ws.Config.Eval.TestCommand != nil {
		tc = strings.TrimSpace(*ws.Config.Eval.TestCommand)
	}
	return workflow.DynamicRunners(ws.Config, tc, ws.Repo.Toplevel)
}

// shortCommit rút một mã commit về 12 ký tự đầu để in.
func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// recordWorktreePrefix là tiền tố worktree tạm của lượt ghi bản ghi dynamic; chỉ dynrec.Record (giữ khoá độc quyền) dùng nên dọn theo tiền tố được.
const recordWorktreePrefix = "dr"

// recordOptions dựng dynrec.Options của `bint test record`. Cây bẩn mà không AllowDirty: ghi trong worktree tạm ở HEAD thay vì từ chối (bản ghi
// khoá theo blob OID nên dùng được ở cây chính); cần thư mục state của dự án (đã bint init) để đặt worktree tạm cạnh các worktree tạm khác.
func recordOptions(ws *Workspace, stateDir string, o TestRecordOptions, jobs int) dynrec.Options {
	opt := dynrec.Options{Root: ws.Repo.Toplevel, StateDir: stateDir, Runners: projectRunners(ws), Eco: o.Eco, Units: o.Units, Jobs: jobs, Timeout: o.Timeout,
		AllowDirty: o.AllowDirty, IfStale: o.IfStale}
	if !o.AllowDirty && ws.Paths.Initialized() {
		root, tasksDir := ws.Repo.Toplevel, filepath.Join(ws.Paths.Runtime, "tasks")
		opt.Worktree = func(ctx context.Context, commit string) (string, func(), error) {
			return workflow.AddTempWorktree(ctx, root, tasksDir, recordWorktreePrefix, commit)
		}
		opt.SweepWorktrees = func(ctx context.Context) { workflow.SweepTempWorktrees(ctx, root, tasksDir, recordWorktreePrefix) }
	}
	return opt
}
