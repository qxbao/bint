package workflow

import (
	"bint/internal/testreport"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"bint/internal/affected"
	"bint/internal/eval"
	"bint/internal/fslock"
	"bint/internal/task"
)

// Kiểm hẹp theo mốc của b-feat (luồng B′, giai đoạn 3). Bint tự chạy nó khi cây làm việc đứng yên; agent chỉ gọi `bint task check` khi cần kết quả để đi tiếp và một lần cuối trước khi kết thúc lượt
// (bgverify.go). Kiểm hẹp chạy phần chọn của bgraph kể từ lần kiểm hẹp xanh trước (lần đầu: so với mốc tác vụ). bgraph đòi chạy cả bộ (kèm lý do)
// thì chạy lệnh của phiếu. Mọi lần gọi đều ghi vào State.Checks, kể cả lần bị bỏ qua (Skipped kèm lý do), để biết "không gọi" khác "gọi nhưng không
// chạy". Không tính vào cổng done.

// checkReason, checkAutoReason, checkGateReason là Verification.Reason của kiểm hẹp do agent gọi, do Bint tự chạy khi cây đứng yên, và do Bint chạy
// làm cổng sau lượt b-feat LÕI/SỬA LÕI của B′ (cổng theo pha: thay lần kiểm chứng rộng chặn luồng; kiểm rộng để lượt mở rộng và kiểm nền).
const (
	checkReason     = "kiểm hẹp theo mốc"
	checkAutoReason = "kiểm hẹp tự động (cây đứng yên)"
	checkGateReason = "kiểm hẹp cổng lõi"
)

// CheckResult là kết quả một lần kiểm hẹp.
type CheckResult struct {
	Check      task.Verification
	Skipped    string // lý do không chạy (kể cả phạm vi full)
	Background *task.Verification
	// Cached: cây không đổi kể từ lần kiểm hẹp đã chạy gần nhất nên trả lại kết quả đó, không chạy lại.
	Cached bool
	// Note: ghi chú cho agent khi kiểm nền đỏ mà kiểm hẹp xanh (bgRedNote).
	Note string
	// Summary: tóm tắt đỏ của lần kiểm hẹp (redSummary) khi nó không qua; rỗng khi qua.
	Summary string
}

// bgRedNote: kiểm nền đỏ trong khi kiểm hẹp gần nhất xanh thì lỗi có thể do môi trường chứ không do mã. Kiểm nền chạy trên checkout sạch của ảnh chụp cây
// (git worktree tạm): tệp bị .gitignore (mã sinh, vendor tải về, .env test) và submodule chưa khởi tạo không có ở đó. Không bảo agent sửa mã ngay.
func bgRedNote(t *task.Task) string {
	bg := lastBackground(t)
	last := lastRanCheck(t)
	if bg == nil || bg.Passed || last == nil || !last.Passed {
		return ""
	}
	return "kiểm nền ĐỎ nhưng kiểm hẹp gần nhất XANH: kiểm nền chạy trên checkout sạch của ảnh chụp cây (không có tệp bị .gitignore như mã sinh, vendor, .env test, " +
		"và submodule chưa khởi tạo), khác thư mục làm việc thật. Đọc log " + bg.Log + ": nếu lỗi do thiếu thứ đó thì đừng sửa mã; ghi `bint task error " +
		t.State.ID + " --step b-feat \"<lỗi môi trường checkout sạch>\"` và đi tiếp."
}

// checkRunShell chạy lệnh kiểm hẹp (seam cho test: giả lỗi sh không khởi động được trong sandbox).
var checkRunShell = eval.RunShell

// shellStartNote là chỉ dẫn cho agent khi shell không khởi động được (sh của Git for Windows trong sandbox Codex chết với "CreateFileMapping … Win32
// error 5"): lỗi môi trường, không phải mã; chạy thẳng lệnh test rồi đi tiếp thay vì dừng hỏi người.
func shellStartNote(root, ran, log string) string {
	return "không khởi động được shell để chạy lệnh kiểm (sh của Git for Windows chết trước khi chạy lệnh, thường do sandbox chặn: " +
		"\"CreateFileMapping … Win32 error 5\"; log " + log + "). Đây là giới hạn môi trường, không phải lỗi mã, đừng dừng hỏi người: " +
		"chạy trực tiếp lệnh test trong " + root + ":\n    " + ran + "\nrồi đi tiếp; Bint vẫn tự kiểm chứng ngoài sandbox sau lượt b-feat."
}

// lastRanCheck là lần kiểm hẹp gần nhất có chạy (không bị bỏ qua); nil nếu chưa có.
func lastRanCheck(t *task.Task) *task.Verification {
	for i := len(t.State.Checks) - 1; i >= 0; i-- {
		if c := t.State.Checks[i]; c.Skipped == "" {
			return &c
		}
	}
	return nil
}

// Check chạy kiểm hẹp cho tác vụ ref (agent gọi qua `bint task check`). Cùng luật xác nhận lệnh như Verify.
func (e *Env) Check(ctx context.Context, ref string) (*task.Task, CheckResult, error) {
	return e.check(ctx, ref, checkReason)
}

// check chạy kiểm hẹp với lý do reason (checkReason: agent gọi, by là actor; lý do khác: Bint tự chạy, by "bint").
func (e *Env) check(ctx context.Context, ref, reason string) (*task.Task, CheckResult, error) {
	var res CheckResult
	t, err := e.Tasks.Load(ref)
	if err != nil {
		return nil, res, err
	}
	res.Background = lastBackground(t)
	cmd := strings.TrimSpace(t.Ticket.Verify.Command)
	by := e.actor()
	if reason != checkReason {
		by = "bint"
	}
	record := func(v task.Verification) (*task.Task, error) {
		nt, err := e.Tasks.Update(t.State.ID, e.now(), func(t *task.Task) error {
			t.State.Checks = append(t.State.Checks, v)
			return nil
		})
		if err != nil {
			return t, err
		}
		return nt, nil
	}
	skip := func(why string, sel *affected.Selection) (*task.Task, CheckResult, error) {
		res.Skipped = why
		v := task.Verification{At: e.at(), Command: cmd, By: by, RunID: e.RunID, Reason: reason, Skipped: why, Selection: sel}
		nt, err := record(v)
		res.Check = v
		return nt, res, err
	}
	// notRunnable: lý do không được chạy lệnh theo state hiện có của t (kiểm hai lần: trước khoá, và sau khi tải lại state dưới khoá).
	notRunnable := func() string {
		switch {
		case cmd == "":
			return "phiếu chưa có verify.command (bint task set --verify-command)"
		case !e.VerifyConfirmed(t) && e.Cfg.Security.RequireApprovalForCommands:
			return "lệnh kiểm chứng chưa được người xác nhận; Bint không chạy lệnh do agent đề xuất (bint task approve " + t.State.ID + ")"
		}
		return ""
	}
	if why := notRunnable(); why != "" {
		return skip(why, nil)
	}
	root, err := e.RootFor(t)
	if err != nil {
		return t, res, err
	}
	// Single-flight liên tiến trình: agent gọi `bint task check` (tiến trình riêng) cùng lúc autoCheck của driver trên cùng cây thì chỉ một bên chạy lệnh;
	// bên kia chờ khoá rồi đọc lại state và dùng kết quả vừa ghi. Khoá giữ từ so fingerprint tới khi ghi xong (record).
	unlock, err := e.lockCheck(ctx, t)
	if err != nil {
		return t, res, err
	}
	defer unlock()
	// Tải lại state dưới khoá (có thể đã có lần kiểm mới, hoặc người đổi/xác nhận lệnh trong lúc chờ) và dựng lại lệnh từ state mới.
	nt, err := e.Tasks.Load(ref)
	if err != nil {
		return t, res, err
	}
	t = nt
	cmd = strings.TrimSpace(t.Ticket.Verify.Command)
	if why := notRunnable(); why != "" {
		return skip(why, nil)
	}
	res.Background = lastBackground(t)
	fp, trackedBefore := task.WorktreeFingerprints(ctx, root)
	if last := lastRanCheck(t); last != nil && fp != "" && last.Worktree == fp && last.Command == cmd {
		// Cây không đổi kể từ lần kiểm gần nhất (thường do Bint tự chạy khi cây đứng yên): trả lại kết quả đó, không tốn thêm một lần go test.
		res.Check, res.Cached, res.Note = *last, true, bgRedNote(t)
		if !last.Passed {
			res.Summary = redSummary(last.Log)
		}
		return t, res, nil
	}
	sel, since := e.narrowSelection(ctx, t, root)
	// Phần chọn của bgraph kể từ lần kiểm xanh trước; bgraph đòi chạy cả bộ thì chạy lệnh của phiếu và ghi lý do (fullReason).
	ra := RunnersOf(e.Cfg)
	ran, run := testRun(&sel, cmd, root, ra)
	if why := fullReason(sel); why != "" {
		reason += " (bgraph nới ra cả bộ: " + why + ")"
	}
	log := t.LogPath(fmt.Sprintf("check-%d.log", len(t.State.Checks)+1))
	var r eval.CmdResult
	if run {
		env := eval.VerifyEnvFrom(verifyEnviron())
		tmp, cleanup := e.verifyTempDir()
		if tmp != "" {
			env = append(env, verifyTempEnv(tmp)...)
		}
		done := e.beginActivity(t.State.ID, task.ActivityCheck, ran, log)
		timeout := time.Duration(e.Cfg.Workflow.VerifyTimeoutMinutes) * verifyTimeoutUnit
		r = checkRunShell(ctx, root, ran, timeout, log, env)
		if ran != cmd && r.OK() && ctx.Err() == nil && coverGap(root, &sel, cmd, ra, log) {
			// Lần thu hẹp không phủ gói có test chỉ build với tag của lệnh gốc: chạy lại đúng lệnh gốc.
			reason += " (nới ra cả bộ: " + fullReason(sel) + ")"
			ran = cmd
			r = checkRunShell(ctx, root, ran, timeout, log, env)
		}
		done()
		cleanup()
		if r.Err != nil && ctx.Err() != nil {
			return t, res, ctx.Err()
		}
		if eval.ShellStartFailed(r) {
			// Không phải lần kiểm đỏ: lệnh chưa chạy. Ghi là bỏ qua để không thành mốc đỏ (narrowSelection) và agent không dừng hỏi người.
			return skip(shellStartNote(root, ran, log), nil)
		}
	} else {
		log = ""
	}
	if since != "" {
		reason += " (gói đổi kể từ lần kiểm trước)"
	}
	// Như Verify: fingerprint và ảnh chụp cây lấy SAU khi chạy (lệnh test có thể sinh tệp), để khớp cây cuối của b-feat. Ảnh chụp không được (sandbox chặn
	// ghi .git) thì Tree rỗng: kiểm nền không khởi chạy từ lần này, chỉ từ lần Bint tự chạy ngoài sandbox.
	// Ngoại lệ: phần đã theo dõi của cây (HEAD, diff) đổi trong lúc lệnh chạy nghĩa là agent sửa mã giữa chừng, kết quả này ứng với cây cũ chứ không phải cây
	// vừa chụp: ghi Worktree rỗng để không bên nào (kể cả bên chờ khoá) nhận nó làm kết quả của cây mới. Tệp CHƯA theo dõi mới xuất hiện thì vẫn tính vào
	// fingerprint sau (lệnh test thường tự sinh tệp, vd. coverage); đó là rủi ro còn lại nếu agent tạo tệp mới đúng lúc lệnh chạy.
	fpAfter, trackedAfter := task.WorktreeFingerprints(ctx, root)
	if trackedAfter != trackedBefore {
		fpAfter = ""
	}
	v := task.Verification{At: e.at(), Command: cmd, Confirmed: true, ExitCode: r.ExitCode, Passed: !run || r.OK(), TimedOut: r.TimedOut, Log: log,
		Worktree: fpAfter, By: by, RunID: e.RunID, Reason: reason, Scope: string(sel.Scope), Selection: &sel}
	if run {
		v.Ran = ran
	}
	if trackedAfter == trackedBefore {
		v.Tree, _ = WorktreeSnapshot(ctx, root) // cây đổi giữa chừng thì không chụp: lần kiểm sau không được lấy ảnh chụp này làm mốc "đã kiểm xanh" (narrowSelection)
	}
	t, err = record(v)
	if err != nil {
		return t, res, err
	}
	res.Check = v
	if !v.Passed {
		res.Summary = redSummary(v.Log)
	}
	res.Background = lastBackground(t)
	res.Note = bgRedNote(t)
	if run {
		if dn := dynamicNote(ctx, e.Cfg.Workflow.Verify.Dynamic, root, e.Tasks.Dir, sel, DynamicRunners(e.Cfg, cmd, root)); dn != "" {
			res.Note = strings.TrimSpace(res.Note + "\n" + dn)
		}
	}
	return t, res, nil
}

// checkLockName là tệp khoá single-flight của kiểm hẹp trong thư mục tác vụ. Không bao giờ xoá/đổi tên (AGENTS.md: khoá liên tiến trình).
const checkLockName = ".check.lock"

// checkLockPoll là chu kỳ thử lại khi khoá kiểm hẹp đang có chủ; biến để kiểm thử.
var checkLockPoll = 50 * time.Millisecond

// lockCheck lấy khoá độc quyền của kiểm hẹp cho tác vụ t (fslock.Try: hệ điều hành nhả khi tiến trình chết; nhả bằng đóng handle). Chờ tới khi lấy được
// hoặc ctx huỷ.
func (e *Env) lockCheck(ctx context.Context, t *task.Task) (func(), error) {
	f, err := os.OpenFile(filepath.Join(t.Dir, checkLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	told := false
	for {
		busy, err := fslock.Try(f, true)
		if err != nil {
			f.Close()
			return nil, err
		}
		if !busy {
			return func() { f.Close() }, nil
		}
		if !told && e.Out != nil {
			// Một dòng, một lần: để agent biết vì sao lệnh đứng (lần kiểm khác của tác vụ này đang chạy, thường do Bint tự kiểm khi cây đứng yên).
			told = true
			fmt.Fprintf(e.Out, "đang chờ lần kiểm khác của tác vụ này xong (tối đa %d phút)…\n", e.Cfg.Workflow.VerifyTimeoutMinutes)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(checkLockPoll):
		}
	}
}

// narrowSelection chọn test bị ảnh hưởng kể từ ảnh chụp của lần kiểm hẹp XANH gần nhất (since là commit giữ cây đó), không thì kể từ mốc tác vụ.
// Lần kiểm trước đỏ thì so với mốc của lần xanh trước nữa, để test đỏ được kiểm lại.
func (e *Env) narrowSelection(ctx context.Context, t *task.Task, root string) (affected.Selection, string) {
	tree := ""
	for i := len(t.State.Checks) - 1; i >= 0; i-- {
		c := t.State.Checks[i]
		if c.Skipped != "" {
			continue
		}
		if c.Passed {
			tree = c.Tree
		}
		break // gói đỏ của lần đó phải chạy lại: không thu hẹp qua nó
	}
	since := greenCommit(ctx, root, t, tree)
	return e.selectFor(ctx, t, root, since, nil), since
}

func lastBackground(t *task.Task) *task.Verification {
	if n := len(t.State.BackgroundVerifications); n > 0 {
		v := t.State.BackgroundVerifications[n-1]
		return &v
	}
	return nil
}

// Cổng theo pha của B′ (docs/bprime-budget-plan.md mục 1.2). Sau lượt b-feat LÕI và SỬA LÕI, cổng chặn luồng là kiểm hẹp (test của chính các gói đổi)
// thay cho kiểm chứng rộng: lịch sử repo này có trung vị 10–19 phút cho mỗi lần kiểm rộng, và lượt lõi luôn có lượt mở rộng theo sau. Kiểm rộng chạy
// một lần ở lượt mở rộng; không có lượt mở rộng (thăm dò không để lại thước đo) thì bprimeAfterCore chạy nó trước review (wideAfterGate).

// useCoreGate: lượt implement vừa xong là lượt LÕI/SỬA LÕI của một tác vụ B′ có tách lõi/mở rộng, và là bước implement cuối của flow.
func (r *Runner) useCoreGate(rs *runState, nextImpl bool) bool {
	t := rs.t
	return !nextImpl && task.IsBPrime(t) && t.State.BPrimePhase == "" && rs.activeSlice() == nil && r.bprimeSplit(rs)
}

// coreGate chạy kiểm hẹp làm cổng sau lượt lõi/sửa lõi. gated=false khi không áp dụng hoặc kiểm hẹp không chạy được (bỏ qua: phạm vi full, thiếu
// affected_command, lệnh chưa xác nhận): người gọi lùi về kiểm chứng rộng như cũ. ok=false khi workflow phải dừng (đã đặt trạng thái).
func (r *Runner) coreGate(ctx context.Context, rs *runState, nextImpl bool) (gated, ok bool) {
	if !r.useCoreGate(rs, nextImpl) {
		return false, true
	}
	lock, locked := r.lockStep(ctx, rs, "verify", LockExclusive)
	if !locked {
		return false, false
	}
	t, cr, err := r.check(ctx, rs.t.State.ID, checkGateReason)
	lock.Release()
	switch {
	case err != nil && ctx.Err() != nil:
		r.interrupt(rs, task.CodeUserCancelled, "người dùng huỷ khi kiểm hẹp")
		return false, false
	case err != nil:
		r.fail(rs, "verify", task.CodeInternalError, err.Error())
		return false, false
	}
	rs.t = t
	if cr.Skipped != "" {
		rs.res.Notes = append(rs.res.Notes, "luồng B′: kiểm hẹp cổng lõi không chạy ("+cr.Skipped+"): kiểm chứng rộng như cũ")
		return false, true
	}
	v := cr.Check
	if cr.Cached {
		// Cây không đổi kể từ lần kiểm hẹp gần nhất (thường do Bint tự chạy khi cây đứng yên): ghi lại đúng kết quả đó với lý do cổng, để redVerification
		// và wideAfterGate nhận ra lần cổng này.
		v.Reason, v.At, v.By, v.RunID = checkGateReason+" (dùng lại kết quả lúc "+cr.Check.At+")", r.at(), "bint", r.RunID
		nt, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
			t.State.Checks = append(t.State.Checks, v)
			return nil
		})
		if err != nil {
			r.fail(rs, "verify", task.CodeInternalError, err.Error())
			return false, false
		}
		rs.t = nt
	}
	r.logf("  kiểm hẹp cổng lõi (scope %s): %s → %s", v.Scope, cmpStr(v.Ran, "không test nào bị ảnh hưởng"), passWord(v.Passed))
	if !v.Passed && !r.triageGate(ctx, rs) { // hết giờ, test hay đỏ, đỏ sẵn ở mốc: không mở lượt sửa lõi (redtriage.go)
		return false, false
	}
	return true, true
}

// lastGateCheck là lần kiểm hẹp cổng lõi gần nhất (nil nếu chưa có).
func lastGateCheck(t *task.Task) *task.Verification {
	for i := len(t.State.Checks) - 1; i >= 0; i-- {
		if c := t.State.Checks[i]; c.Skipped == "" && strings.HasPrefix(c.Reason, checkGateReason) {
			return &c
		}
	}
	return nil
}

// gateAfterVerify: lần cổng lõi g mới hơn lần kiểm chứng rộng gần nhất (chưa có kiểm rộng nào kể từ cổng).
func gateAfterVerify(t *task.Task) *task.Verification {
	g := lastGateCheck(t)
	if g == nil || g.Voided {
		return nil
	}
	if v := t.State.LastVerification(); v != nil && v.At > g.At {
		return nil
	}
	return g
}

// wideAfterGate: lượt lõi chỉ qua cổng hẹp mà sẽ không có lượt mở rộng (thăm dò không để lại thước đo, không tách) thì chạy kiểm chứng rộng một lần
// trước review, như luồng không có cổng theo pha. Trả false khi workflow phải dừng.
func (r *Runner) wideAfterGate(ctx context.Context, rs *runState) bool {
	if gateAfterVerify(rs.t) == nil || strings.TrimSpace(rs.t.Ticket.Verify.Command) == "" {
		return true
	}
	if r.reuseBackground(ctx, rs) {
		return true
	}
	return r.verifyAfterImplement(ctx, rs)
}

// redSummaryMax là trần cỡ bản tóm tắt đỏ in cho agent (đầu ra công cụ đọc lại ở mọi lượt sau, nên giữ nhỏ).
const redSummaryMax = 2048

// redSummary tóm tắt log của một lần kiểm đỏ cho agent: test đỏ, test hết giờ, gói lỗi build (testreport), kèm vài dòng lỗi đầu của mỗi test đỏ.
// Không đọc được định dạng thì lấy phần cuối log. Trần redSummaryMax byte; rỗng khi không có log.
func redSummary(logPath string) string {
	data, err := os.ReadFile(logPath)
	if err != nil || len(data) == 0 {
		return ""
	}
	text := string(data)
	rep := testreport.Parse(text)
	var b strings.Builder
	if !rep.Measured {
		lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
		b.WriteString("cuối log:\n")
		b.WriteString(strings.Join(lines[max(0, len(lines)-25):], "\n"))
		return clip(b.String(), redSummaryMax)
	}
	if len(rep.BuildFailed) > 0 {
		fmt.Fprintf(&b, "lỗi build: %s\n", strings.Join(rep.BuildFailed, ", "))
	}
	if len(rep.TimedOut) > 0 {
		var ns []string
		for _, t := range rep.TimedOut {
			ns = append(ns, cmpStr(t.String(), t.Package+" (cả gói)"))
		}
		fmt.Fprintf(&b, "hết giờ (đang chạy khi bị dừng, chưa chắc là lỗi mã): %s\n", strings.Join(ns, ", "))
	}
	if len(rep.Panicked) > 0 {
		fmt.Fprintf(&b, "panic: %s\n", strings.Join(rep.Panicked, ", "))
	}
	for _, t := range rep.Failed {
		fmt.Fprintf(&b, "ĐỎ %s\n", t)
		if detail := failDetail(text, t.Name, 4); detail != "" {
			b.WriteString(detail)
		}
	}
	return clip(b.String(), redSummaryMax)
}

// failDetail trả tối đa n dòng ngay sau dòng `--- FAIL: <name>` (thông báo lỗi của test), thụt lề.
func failDetail(text, name string, n int) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.TrimSpace(strings.TrimRight(l, "\r")) == "" || !strings.Contains(l, "--- FAIL: "+name+" ") {
			continue
		}
		var out []string
		for _, d := range lines[i+1:] {
			d = strings.TrimRight(d, "\r")
			if len(out) == n || strings.Contains(d, "--- FAIL: ") || strings.HasPrefix(d, "FAIL") || strings.HasPrefix(d, "=== ") {
				break
			}
			if strings.TrimSpace(d) != "" {
				out = append(out, "    "+strings.TrimSpace(d))
			}
		}
		if len(out) == 0 {
			return ""
		}
		return strings.Join(out, "\n") + "\n"
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (cắt bớt; xem log)"
}
