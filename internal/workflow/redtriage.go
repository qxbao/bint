package workflow

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"bint/internal/eval"
	"bint/internal/task"
	"bint/internal/testreport"
)

// Phân loại lần kiểm chứng đỏ (docs/bprime-budget-plan.md mục 1.3 và 1.9). Lịch sử 60 tác vụ của repo này: 57 % lần kiểm chứng đỏ, trong đó ít nhất
// 38 lần do hết giờ hoặc test hay đỏ chứ không do mã của tác vụ, và mỗi lần như vậy mở một vòng sửa b-feat. Sau lần kiểm chứng đỏ mà biết được test
// nào đỏ (testreport), Bint chạy lại RIÊNG các test đó: trên cây hiện tại (xanh → flaky/hết giờ: không mở vòng sửa) rồi, nếu còn đỏ, trên mốc tác vụ
// (cũng đỏ → đỏ sẵn từ trước: không mở vòng sửa, cổng done vẫn chặn để người quyết). Còn lại là đỏ do mã.

// Giá trị của task.Verification.RedClass.
const (
	redCode        = "code"
	redFlaky       = "flaky"
	redTimeout     = "timeout"
	redPreexisting = "preexisting"
	// redUnstable: đỏ cả khi chạy lại ở mốc, nhưng cây mốc từng có lần kiểm chứng xanh phủ các gói đó (baseWasGreen): lần chạy lại ở mốc
	// trùng lúc máy tải nặng. Không mở vòng sửa; cổng done chạy lại tuần tự lúc máy rảnh (doneRerun).
	redUnstable = "unstable"
	// redInfra: lần cổng mục tiêu đỏ mà log có dấu hiệu lỗi hạ tầng (Docker/testcontainers, kéo image: infraSignature), không phải do mã. Không mở
	// vòng sửa; goalGate tự chạy lại một lần, còn đỏ thì finalize chặn với lý do nêu rõ lỗi hạ tầng và resume chạy lại cổng.
	redInfra = "infra"
)

// infraRe là các dấu hiệu lỗi hạ tầng trong đầu ra lệnh kiểm (phiếu cestlavie phase 3 mục 2: testcontainers mất container ryuk làm cổng mục tiêu
// đỏ). Chỉ khớp thông báo của Docker daemon/registry/testcontainers: "connection refused" trần (test tự dựng máy chủ) không tính.
var infraRe = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`no such container`,
	`cannot connect to the docker daemon`,
	`error during connect:[^\n]{0,200}docker`,
	`(?:docker\.sock|docker_engine|docker daemon)[^\n]{0,200}(?:connection refused|connection reset|broken pipe|i/o timeout)`,
	`connection refused[^\n]{0,200}(?:docker|daemon)`,
	`(?:pull(?:ing)?|image)[^\n]{0,200}(?:i/o timeout|tls handshake timeout|deadline exceeded|timed out|toomanyrequests)`,
	`toomanyrequests: you have reached your pull rate limit`,
	`(?:creating|create|starting|start) (?:container|reaper)[^\n]{0,200}(?:failed|error)`,
	`\bryuk\b[^\n]{0,200}(?:failed|error|timeout|refused|no such)`,
	`port is already allocated`,
}, "|"))

// infraLogTail: chỉ đọc phần cuối log (lệnh kiểm in rất nhiều; lỗi hạ tầng nằm cạnh chỗ hỏng).
const infraLogTail = 1 << 20

// infraSignature trả dòng log đầu tiên khớp dấu hiệu lỗi hạ tầng (đã cắt ngắn); rỗng khi không có hoặc không đọc được log.
func infraSignature(log string) string {
	if log == "" {
		return ""
	}
	f, err := os.Open(log)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > infraLogTail {
		f.Seek(st.Size()-infraLogTail, io.SeekStart)
	}
	data, err := io.ReadAll(io.LimitReader(f, infraLogTail))
	if err != nil {
		return ""
	}
	return infraLine(string(data))
}

// infraLine là phần thuần của infraSignature: dòng đầu tiên của out khớp infraRe (cắt ngắn), rỗng nếu không có.
func infraLine(out string) string {
	loc := infraRe.FindStringIndex(out)
	if loc == nil {
		return ""
	}
	start := strings.LastIndexByte(out[:loc[0]], '\n') + 1
	end := len(out)
	if i := strings.IndexByte(out[loc[0]:], '\n'); i >= 0 {
		end = loc[0] + i
	}
	return truncate(strings.TrimSpace(out[start:end]), 160)
}

// triageMaxTests: đỏ nhiều test hơn thế thì gần như chắc là do mã; không chạy lại.
const triageMaxTests = 20

// triageDefaultTimeout là trần mặc định của `go test` (lệnh không đặt -timeout).
const triageDefaultTimeout = 10 * time.Minute

// redTestsOf trả các test đỏ và hết giờ đọc được từ log của v; ok=false khi không phân loại được (định dạng lạ, lỗi build, panic khác, cả gói hết giờ
// không rõ test nào, quá nhiều test đỏ).
func redTestsOf(v *task.Verification) (failed, timed []testreport.Test, ok bool) {
	failed, timed, build, ok := redReportOf(v)
	if !ok || len(build) > 0 {
		return nil, nil, false
	}
	return failed, timed, true
}

// redReportOf như redTestsOf nhưng chấp nhận gói build-failed (build): có thể không còn test đỏ nào, chỉ có lỗi build. ok=false khi không phân loại
// được (định dạng lạ, panic khác, cả gói hết giờ không rõ test nào, quá nhiều test hoặc gói đỏ, không có gì đỏ).
func redReportOf(v *task.Verification) (failed, timed []testreport.Test, build []string, ok bool) {
	if v == nil || v.Log == "" {
		return nil, nil, nil, false
	}
	data, err := os.ReadFile(v.Log)
	if err != nil {
		return nil, nil, nil, false
	}
	rep := testreport.Parse(string(data))
	if !strings.HasPrefix(rep.Format, "gotest") || len(rep.Panicked) > 0 || len(rep.BuildFailed) > triageMaxBuildPkgs {
		return nil, nil, nil, false
	}
	all := append(slices.Clone(rep.Failed), rep.TimedOut...)
	if len(all)+len(rep.BuildFailed) == 0 || len(all) > triageMaxTests || slices.ContainsFunc(all, func(t testreport.Test) bool { return t.Package == "" || t.Name == "" }) {
		return nil, nil, nil, false
	}
	return rep.Failed, rep.TimedOut, rep.BuildFailed, true
}

// goFlagsTimeoutOK tách cờ của lệnh `go test` thuần và trần -timeout của nó (mặc định của go test khi không đặt). Nhận cả cờ có giá trị
// rời (`-timeout 30m`, goTestFlags); ok=false khi cmd không phải go test thuần.
func goFlagsTimeoutOK(cmd string) ([]string, time.Duration, bool) {
	flags, _, ok := goTestCommand(cmd)
	if !ok {
		if flags, ok = goTestFlags(cmd); !ok {
			return nil, triageDefaultTimeout, false
		}
	}
	d := triageDefaultTimeout
	for _, f := range flags {
		if v, found := strings.CutPrefix(f, "-timeout="); found {
			if p, err := time.ParseDuration(v); err == nil && p > 0 {
				d = p
			}
		}
	}
	return flags, d, true
}

// redRerun phân loại một lần kiểm đỏ v bằng cách chạy lại RIÊNG các test đỏ của nó: trên cây hiện tại (xanh → flaky, hoặc timeout khi chỉ hết giờ),
// rồi nếu còn đỏ thì trên mốc tác vụ (cũng đỏ → preexisting); còn lại là code. logBase là tiền tố tệp log ("verify-3", "check-9").
// rerunTimed=false (cổng hẹp): test hết giờ không chạy lại vì lần chạy lại có thể tốn gấp đôi trần; hết giờ ở cổng hẹp là chưa kết luận, kiểm rộng sau đó
// đo lại. Khi đó lần đỏ chỉ vì hết giờ là timeout ngay, không chạy gì. ok=false: không phân loại được (log lạ, không chạy lại được, bị huỷ: xem ctx.Err()).
//
// Gói build-failed (build; có cả trong names, kèm " [build failed]") chỉ phân loại được khi mọi gói đều đỏ build sẵn ở mốc (buildPreexisting: không có
// tệp nào của tác vụ trong gói, và gói cũng không build được ở mốc); không thì ok=false (đỏ do mã, như trước). Khi đó phần test vẫn chạy như thường,
// nhưng lớp cuối không thể là flaky/timeout (lần kiểm chứng vẫn đỏ vì lỗi build, không được ghi thành xanh): thành preexisting.
func (r *Runner) redRerun(ctx context.Context, rs *runState, v task.Verification, logBase string, rerunTimed bool) (class string, names, build []string, ok bool) {
	failed, timed, build, parsed := redReportOf(&v)
	if !parsed {
		return "", nil, nil, false
	}
	root, err := r.RootFor(rs.t)
	if err != nil {
		return "", nil, nil, false
	}
	flags, limit, known := goFlagsTimeoutOf(v, root)
	if !known {
		return "", nil, nil, false
	}
	if len(build) > 0 && !r.buildPreexisting(ctx, rs, root, build, flags, limit, logBase, v.Log) {
		return "", nil, nil, false
	}
	all := append(slices.Clone(failed), timed...)
	names = make([]string, len(all))
	for i, x := range all {
		names[i] = x.String()
	}
	finish := func(class string) (string, []string, []string, bool) {
		if len(build) > 0 && (class == redFlaky || class == redTimeout) {
			class = redPreexisting
		}
		return class, append(names, buildNames(build)...), build, true
	}
	if len(all) == 0 {
		return finish(redPreexisting)
	}
	rerun := all
	if !rerunTimed {
		if len(failed) == 0 {
			return finish(redTimeout)
		}
		rerun = failed
	}
	id := rs.t.State.ID
	run := func(dir string, ts []testreport.Test, tag string) (eval.CmdResult, testreport.Report, bool) {
		cmd := testreport.GoRerunCommand(flags, ts, 2*limit)
		if cmd == "" {
			return eval.CmdResult{}, testreport.Report{}, false
		}
		lock, locked := r.lockStep(ctx, rs, "verify", LockExclusive)
		if !locked {
			return eval.CmdResult{}, testreport.Report{}, false
		}
		defer lock.Release()
		log := rs.t.LogPath(fmt.Sprintf("%s-%s.log", logBase, tag))
		env := eval.VerifyEnvFrom(verifyEnviron())
		tmp, cleanup := r.verifyTempDir()
		if tmp != "" {
			env = append(env, verifyTempEnv(tmp)...)
		}
		done := r.beginActivity(id, task.ActivityRerun, cmd, log)
		res := eval.RunShell(ctx, dir, cmd, 2*limit+time.Minute, log, env)
		done()
		cleanup()
		if res.OK() && rerunRanNothing(log) {
			return eval.CmdResult{}, testreport.Report{}, false
		}
		data, _ := os.ReadFile(log)
		return res, testreport.Parse(string(data)), true
	}
	class = redCode
	cur, curRep, ran := run(root, rerun, "rerun")
	switch {
	case ctx.Err() != nil, !ran:
		return "", nil, nil, false
	case cur.OK() && len(failed) == 0:
		class = redTimeout
	case cur.OK():
		class = redFlaky
	case strings.TrimSpace(rs.t.State.Base) != "" && curRep.Complete():
		if r.redAtBase(ctx, rs, root, curRep.Failed, run) {
			class = redPreexisting
			if r.baseWasGreen(rs.t, curRep.Failed) {
				class = redUnstable
			}
		}
		if ctx.Err() != nil {
			return "", nil, nil, false
		}
	}
	return finish(class)
}

// limitOf là trần -timeout của lệnh đã chạy của v (mặc định của go test khi không đặt).
func limitOf(v task.Verification) time.Duration {
	_, d, _ := goFlagsTimeoutOf(v, "")
	return d
}

// triageRed phân loại lần kiểm chứng cuối của tác vụ khi nó đỏ (kiểm chứng sau bước implement), ghi RedClass/RedTests. flaky/timeout: ghi thêm một lần
// kiểm chứng xanh (lần đầy đủ chỉ đỏ ở đúng các test này, và chúng xanh khi chạy lại). Trả false khi workflow phải dừng (huỷ).
func (r *Runner) triageRed(ctx context.Context, rs *runState) bool {
	t := rs.t
	n := len(t.State.Verifications)
	if n == 0 {
		return true
	}
	v := t.State.Verifications[n-1]
	if v.Passed || v.Voided || v.RedClass != "" || v.Reason != "" || v.RunID == "" {
		return true
	}
	class, names, build, ok := r.redRerun(ctx, rs, v, fmt.Sprintf("verify-%d", n), true)
	if ctx.Err() != nil {
		r.interrupt(rs, task.CodeUserCancelled, "người dùng huỷ khi chạy lại test đỏ")
		return false
	}
	if !ok {
		return true
	}
	nt, err := r.Tasks.Update(t.State.ID, r.now(), func(t *task.Task) error {
		if len(t.State.Verifications) < n {
			return nil
		}
		t.State.Verifications[n-1].RedClass, t.State.Verifications[n-1].RedTests = class, names
		if class == redFlaky || class == redTimeout {
			g := t.State.Verifications[n-1]
			g.Passed, g.ExitCode, g.TimedOut, g.RedClass, g.At = true, 0, false, "", r.at()
			g.Log = t.LogPath(fmt.Sprintf("verify-%d-rerun.log", n))
			t.State.Verifications = append(t.State.Verifications, g)
		}
		return nil
	})
	if err != nil {
		return true
	}
	rs.t = nt
	list := strings.Join(names, ", ")
	switch class {
	case redFlaky:
		rs.res.Notes = append(rs.res.Notes, "kiểm chứng đỏ chỉ ở "+list+" và các test đó xanh khi chạy lại riêng: coi là test hay đỏ, không mở vòng sửa")
	case redTimeout:
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("kiểm chứng đỏ chỉ vì hết giờ (%s) và các test đó xanh khi chạy lại với trần %s: không phải lỗi mã, "+
			"không mở vòng sửa; nên đặt -timeout lớn hơn trong verify.command", list, 2*limitOf(v)))
	case redPreexisting:
		if len(build) > 0 {
			rs.res.Notes = append(rs.res.Notes, "kiểm chứng đỏ do lỗi build ở "+strings.Join(build, ", ")+": tác vụ không đổi tệp nào trong các gói đó và chúng cũng "+
				"không build được ở mốc tác vụ (đỏ build sẵn từ trước): không mở vòng sửa; cổng done vẫn cần người quyết. Nên thu hẹp verify.command về "+
				"các module/gói trong phạm vi (scope.allow) thay vì chạy cả repo")
			if len(names) > len(build) {
				rs.res.Notes = append(rs.res.Notes, "kiểm chứng đỏ còn ở các test trong "+list+": đỏ sẵn ở mốc hoặc không do mã theo luật phân loại test (flaky, hết giờ)")
			}
			break
		}
		rs.res.Notes = append(rs.res.Notes, "kiểm chứng đỏ ở "+list+" nhưng các test đó cũng đỏ ở mốc tác vụ (đỏ sẵn từ trước): không mở vòng sửa; "+
			"cổng done vẫn cần người quyết (sửa riêng, hoặc xác nhận)")
	case redCode:
		if len(build) > 0 {
			rs.res.Notes = append(rs.res.Notes, preexistingBuildNote(build))
		}
	case redUnstable:
		rs.res.Notes = append(rs.res.Notes, "kiểm chứng đỏ ở "+list+" và chạy lại ở mốc cũng đỏ, nhưng cây mốc từng xanh ở các gói đó: coi là test nhạy tải, "+
			"không mở vòng sửa; cổng done chạy lại tuần tự lúc máy rảnh")
	}
	r.logf("  phân loại kiểm chứng đỏ: %s (%s)", class, list)
	return true
}

// preexistingBuildNote: ghi chú cho lớp code khi lần kiểm chứng còn kèm gói build đỏ sẵn ở mốc (không cần sửa, ngoài phạm vi tác vụ).
func preexistingBuildNote(build []string) string {
	return "các gói " + strings.Join(build, ", ") + " không build được và đỏ sẵn ở mốc tác vụ (không do thay đổi này): không cần sửa, đừng sửa module ngoài phạm vi; " +
		"chỉ sửa phần đỏ do mã còn lại"
}

// triageGate phân loại lần kiểm hẹp cổng lõi cuối của B′ khi nó đỏ (redRerun, không chạy lại test hết giờ). Lớp khác code (hết giờ, test hay đỏ, đỏ
// sẵn ở mốc) thì redVerification không coi cổng là đỏ, nên không mở lượt sửa lõi: kiểm rộng sau đó (lượt mở rộng hoặc wideAfterGate) đo lại và có
// phân loại riêng. Đợt 9: cổng lõi đỏ vì một test nhạy tải và một test CLI hết giờ 10 phút, lượt sửa lõi ăn hết ngân sách nên B′ không tới review.
// Trả false khi workflow phải dừng (huỷ).
func (r *Runner) triageGate(ctx context.Context, rs *runState) bool {
	n := len(rs.t.State.Checks)
	if n == 0 {
		return true
	}
	g := rs.t.State.Checks[n-1]
	if g.Passed || g.Voided || g.Skipped != "" || g.RedClass != "" || !strings.HasPrefix(g.Reason, checkGateReason) {
		return true
	}
	class, names, build, ok := r.redRerun(ctx, rs, g, fmt.Sprintf("check-%d", n), false)
	if ctx.Err() != nil {
		r.interrupt(rs, task.CodeUserCancelled, "người dùng huỷ khi chạy lại test đỏ của kiểm hẹp")
		return false
	}
	if !ok {
		return true
	}
	nt, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
		if len(t.State.Checks) >= n {
			t.State.Checks[n-1].RedClass, t.State.Checks[n-1].RedTests = class, names
		}
		return nil
	})
	if err != nil {
		return true
	}
	rs.t = nt
	list := strings.Join(names, ", ")
	r.logf("  phân loại kiểm hẹp cổng lõi đỏ: %s (%s)", class, list)
	if class != redCode {
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("luồng B′: kiểm hẹp cổng lõi đỏ ở %s nhưng không do mã (%s: hết giờ, test hay đỏ hoặc đỏ sẵn ở mốc): "+
			"không mở lượt sửa lõi; kiểm rộng sau đó đo lại", list, class))
	} else if len(build) > 0 {
		rs.res.Notes = append(rs.res.Notes, preexistingBuildNote(build))
	}
	return true
}

// redAtBase chạy riêng các test ts trên mốc tác vụ (worktree tạm): true khi mọi test đó cũng đỏ (hoặc hết giờ) ở mốc. Test không có ở mốc (mới viết)
// làm lần chạy lỗi build hoặc không khớp tên: không phải đỏ sẵn.
func (r *Runner) redAtBase(ctx context.Context, rs *runState, root string, ts []testreport.Test,
	run func(string, []testreport.Test, string) (eval.CmdResult, testreport.Report, bool)) bool {
	if len(ts) == 0 {
		return false
	}
	wt, cleanupWT, err := addTempWorktree(ctx, root, r.Tasks.Dir, "rb", rs.t.State.Base)
	if err != nil {
		return false
	}
	defer cleanupWT()
	res, rep, ran := run(wt, ts, "base")
	if !ran || res.OK() || !rep.Measured {
		return false
	}
	red := append(slices.Clone(rep.Failed), rep.TimedOut...)
	for _, x := range ts {
		if !slices.ContainsFunc(red, func(y testreport.Test) bool { return y.Package == x.Package && y.Top() == x.Top() }) {
			return false
		}
	}
	return true
}
