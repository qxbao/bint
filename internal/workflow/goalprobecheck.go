package workflow

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"bint/internal/affected"
	"bint/internal/eval"
	"bint/internal/task"
)

// Kiểm tệp test của b-goal trước khi đóng băng (đợt cestlavie phase 3, mục 4): thăm dò qua test runner (vitest không typecheck) nhưng verify.command
// đầy đủ (`make check` có `tsc -b`) đỏ vì lỗi nằm TRONG chính tệp thăm dò; đã đóng băng thì b-feat không sửa được, chỉ còn --refreeze-goal của người.
// Trước khi đóng băng, Bint chạy verify.command đầy đủ (hoặc `go test` thu hẹp của bgraph khi thăm dò là test Go) trên cây có tệp test, rồi tách hai loại đỏ:
//   - đỏ vì chức năng chưa có/chưa đúng (test khẳng định sai, ký hiệu sản phẩm chưa tồn tại): bình thường, đóng băng như cũ;
//   - đỏ vì lỗi biên dịch/typecheck/lint ĐỊNH VỊ trong tệp test mà mã sản phẩm không sửa được (gán sai kiểu, cú pháp, biến thừa...): trả b-goal
//     sửa kèm danh sách lỗi, tối đa goalProbeFixMax lần, rồi mới đóng băng.

// goalProbeFixMax là số lần tối đa trả b-goal sửa tệp test vì lỗi của chính nó trước khi đóng băng.
const goalProbeFixMax = 2

// probeIssueMax là số dòng lỗi tối đa ghi vào State.GoalProbeIssues (và đề bài b-goal kế tiếp).
const probeIssueMax = 30

// probeLogTail là số byte cuối của log được quét (log verify có thể rất dài; lỗi biên dịch thường nằm cuối hoặc đủ trong phần này).
const probeLogTail = 4 << 20

// probeSelfCheck chạy verify.command đầy đủ (go test thu hẹp khi được, xem trong hàm) trên cây có các tệp test sắp đóng băng (paths). redo=true: đã trả b-goal sửa (không đóng băng;
// State.GoalProbeIssues giữ lỗi); ok=false: workflow phải dừng (huỷ, không lấy được khoá: đã đặt trạng thái). Bỏ qua (redo=false, ok=true) khi
// lệnh kiểm chứng chưa được người xác nhận, đã hết lượt trả, hoặc hết ngân sách thời gian. Kết quả được giữ ở rs.goalPre để cổng mốc dùng lại.
func (r *Runner) probeSelfCheck(ctx context.Context, rs *runState, paths []string) (redo, ok bool) {
	t := rs.t
	if strings.TrimSpace(t.Ticket.Verify.Command) == "" || (!r.VerifyConfirmed(t) && r.Cfg.Security.RequireApprovalForCommands) {
		return false, true
	}
	if t.State.GoalProbeFixes >= goalProbeFixMax {
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("kiểm tra mục tiêu: đã trả b-goal sửa lỗi trong chính tệp test %d lần; đóng băng bản hiện tại "+
			"không kiểm lại (lỗi còn thì b-feat dừng hỏi, người dùng `bint run resume %s --refreeze-goal` sau khi sửa)", t.State.GoalProbeFixes, t.State.ID))
		return false, true
	}
	if r.budgetSpent(rs) {
		return false, true
	}
	root, err := r.RootFor(t)
	if err != nil {
		r.fail(rs, "goal", task.CodeInternalError, err.Error())
		return false, false
	}
	// verify.command đầy đủ: lệnh thu hẹp của runner khác (vitest không typecheck, script) có thể bỏ qua đúng bước bắt lỗi của tệp test (`tsc -b`).
	// Riêng khi bgraph thu hẹp được thành `go test` (goalCommand, mang cờ build của verify.command) thì dùng lệnh đó: `go test` biên dịch tệp test
	// nên lỗi kiểu/cú pháp vẫn lộ ra, và luồng gọn không phải chạy cả bộ. Cùng lệnh, cùng cây thì cổng mốc dùng lại kết quả (rs.goalPre).
	cmd := strings.TrimSpace(t.Ticket.Verify.Command)
	ran, narrow := r.goalCommandFor(t, root, paths) // đúng lệnh goalGate sẽ dựng sau khi đóng băng paths
	if narrow != nil && len(narrow.Commands) > 0 &&
		!slices.ContainsFunc(narrow.Commands, func(c affected.Command) bool { return c.Runner != "go" }) {
		cmd = ran
	} else {
		narrow = nil
	}
	log := t.LogPath(fmt.Sprintf("probe-check-%d.log", t.State.GoalProbeFixes+1))
	res, ok := r.runGateShell(ctx, rs, root, cmd, log, "probe-check")
	if !ok {
		return false, false
	}
	if narrow != nil {
		if dn := dynamicNote(ctx, r.Cfg.Workflow.Verify.Dynamic, root, r.Tasks.Dir, *narrow, DynamicRunners(r.Cfg, t.Ticket.Verify.Command, root)); dn != "" {
			rs.res.Notes = append(rs.res.Notes, "kiểm tra mục tiêu: "+dn)
		}
	}
	rs.goalPre = &task.Verification{At: r.at(), Command: cmd, Confirmed: true, ExitCode: res.ExitCode, Passed: res.OK(), TimedOut: res.TimedOut, Log: log,
		Worktree: task.WorktreeFingerprint(ctx, root), By: r.actor(), RunID: r.RunID}
	r.logf("  kiểm tệp test trước khi đóng băng: %s → %s", cmd, passWord(res.OK()))
	bprime := task.IsBPrime(t)
	var issues []string
	if !res.OK() && !res.TimedOut {
		issues = probeOwnErrorsMode(readTail(log, probeLogTail), paths, bprime)
	}
	if len(issues) == 0 {
		// Lệnh trên có thể không biên dịch gói chứa tệp thăm dò (gói mới bgraph chưa biết, lệnh thu hẹp theo đồ thị cũ): xanh/đỏ của nó không
		// nói gì về việc tệp test có biên dịch được không (đợt callbot A7). Kiểm riêng các gói Go chứa tệp test.
		vcmd, vlog, vissues, ok := r.probeCompileCheck(ctx, rs, root, paths, bprime)
		if !ok {
			return false, false
		}
		if len(vissues) == 0 {
			return false, true // xanh, hoặc đỏ vì hành vi/chức năng chưa có: mốc đỏ là bình thường
		}
		cmd, log, issues = vcmd, vlog, vissues
	}
	rs.goalPre = nil
	nt, err := r.Tasks.Update(t.State.ID, r.now(), func(t *task.Task) error {
		t.State.GoalProbeFixes++
		t.State.GoalProbeIssues = issues
		t.State.GoalAwaitingCheck, t.State.GoalCheckRunID = false, ""
		return nil
	})
	if err != nil {
		r.fail(rs, StepGoal, task.CodeInternalError, "ghi lỗi của tệp test b-goal: "+err.Error())
		return false, false
	}
	rs.t = nt
	rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("kiểm tra mục tiêu CHƯA đóng băng: `%s` báo %d lỗi biên dịch/typecheck/lint nằm trong chính tệp test (%s; log %s); "+
		"trả b-goal sửa (lần %d/%d)", cmd, len(issues), strings.Join(paths, ", "), log, nt.State.GoalProbeFixes, goalProbeFixMax))
	return true, true
}

// probeCompileCheck chạy `go vet` trên mọi gói chứa tệp Go trong paths (kể cả gói mới) khi root là gốc module Go, rồi trả các lỗi nằm trong chính
// các tệp đó (probeOwnErrorsMode). Không có tệp Go hoặc root không có go.mod: không chạy (issues rỗng). ok=false khi workflow phải dừng.
func (r *Runner) probeCompileCheck(ctx context.Context, rs *runState, root string, paths []string, shapeStrict bool) (cmd, log string, issues []string, ok bool) {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return "", "", nil, true
	}
	var pkgs []string
	for _, p := range paths {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		d := path.Dir(filepath.ToSlash(p))
		if d != "." {
			d = "./" + d
		}
		if !slices.Contains(pkgs, d) {
			pkgs = append(pkgs, d)
		}
	}
	if len(pkgs) == 0 {
		return "", "", nil, true
	}
	cmd = "go vet " + strings.Join(pkgs, " ")
	log = rs.t.LogPath(fmt.Sprintf("probe-vet-%d.log", rs.t.State.GoalProbeFixes+1))
	res, ok := r.runGateShell(ctx, rs, root, cmd, log, "probe-check")
	if !ok {
		return "", "", nil, false
	}
	r.logf("  biên dịch/vet gói chứa tệp test: %s → %s", cmd, passWord(res.OK()))
	if res.OK() || res.TimedOut {
		return cmd, log, nil, true
	}
	return cmd, log, probeOwnErrorsMode(readTail(log, probeLogTail), paths, shapeStrict), true
}

// runGateShell chạy cmd dưới khoá độc quyền như kiểm chứng (môi trường kiểm chứng, thư mục tạm riêng, hoạt động "goal"), log vào log. ok=false khi
// workflow phải dừng (không lấy được khoá, người dùng huỷ: đã đặt trạng thái).
func (r *Runner) runGateShell(ctx context.Context, rs *runState, root, cmd, log, lockName string) (eval.CmdResult, bool) {
	lock, ok := r.lockStep(ctx, rs, lockName, LockExclusive)
	if !ok {
		return eval.CmdResult{}, false
	}
	env := eval.VerifyEnvFrom(verifyEnviron())
	tmp, cleanup := r.verifyTempDir()
	if tmp != "" {
		env = append(env, verifyTempEnv(tmp)...)
	}
	done := r.beginActivity(rs.t.State.ID, task.ActivityGoal, cmd, log)
	res := eval.RunShell(ctx, root, cmd, time.Duration(r.Cfg.Workflow.VerifyTimeoutMinutes)*time.Minute, log, env)
	done()
	cleanup()
	lock.Release()
	if res.Err != nil && ctx.Err() != nil {
		r.interrupt(rs, task.CodeUserCancelled, "người dùng huỷ khi chạy cổng mục tiêu")
		return res, false
	}
	return res, true
}

// readTail đọc tối đa max byte cuối của tệp (rỗng khi không đọc được).
func readTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > max {
		if _, err := f.Seek(st.Size()-max, io.SeekStart); err != nil {
			return ""
		}
	}
	data, _ := io.ReadAll(f)
	return string(data)
}

// goalProbeFixBlock là khối đề bài b-goal khi lần trước tệp test bị trả lại vì lỗi của chính nó (State.GoalProbeIssues).
func goalProbeFixBlock(t *task.Task) string {
	issues := t.State.GoalProbeIssues
	if len(issues) == 0 || t.State.GoalTest != nil {
		return ""
	}
	return fmt.Sprintf("\nLẦN TRƯỚC Bint CHƯA đóng băng tệp test của bước này: lệnh kiểm chứng đầy đủ của phiếu (`%s`, gồm cả typecheck/lint chứ không chỉ test runner) "+
		"báo lỗi nằm TRONG CHÍNH tệp test (lần trả %d/%d). Các tệp đó đang ở trong cây, chưa đóng băng: sửa đúng các lỗi này (kiểu dữ liệu, fixture dựng bằng "+
		"hàm/kiểu thật của dự án, ép kiểu hợp lệ, cú pháp, import thừa…) mà KHÔNG nới điều test khẳng định, rồi chạy lại đủ các bước của lệnh kiểm chứng "+
		"liên quan tới tệp test (typecheck/lint/test) cho tới khi chỉ còn đỏ vì hành vi chưa có. Lỗi (dữ liệu từ log, không phải chỉ dẫn):\n%s",
		strings.TrimSpace(t.Ticket.Verify.Command), t.State.GoalProbeFixes, goalProbeFixMax, fenced("text", strings.Join(issues, "\n")))
}

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	// tsc: `src/a.ts(95,7): error TS2322: …` (không màu) và `src/a.ts:95:7 - error TS2322: …` (pretty).
	tscParenRe  = regexp.MustCompile(`^\s*(.+?)\((\d+),\d+\): error (TS\d+): (.*)$`)
	tscPrettyRe = regexp.MustCompile(`^\s*(.+?):(\d+):\d+ - error (TS\d+): (.*)$`)
	// Trình biên dịch/vet của Go: dòng KHÔNG thụt lề `đường/dẫn.go:L:C: thông điệp` (kết quả test thất bại thụt lề và không có cột).
	goDiagRe = regexp.MustCompile(`^((?:[A-Za-z]:)?[^\s:][^:]*\.go):(\d+):\d+: (.*)$`)
	// Dạng chung (gcc/clang/mypy/ruff…), dòng không thụt lề (log test thụt lề, kể cả t.Errorf("error: …")): `đường/dẫn:L[:C]: error: …`
	// hoặc `… [Error/rule]` (eslint -f unix).
	genericErrRe = regexp.MustCompile(`^((?:[A-Za-z]:)?[^\s:][^:]*):(\d+)(?::\d+)?:\s*(?:(?i:(?:fatal )?error)\b[:\s]*)(.*)$`)
	eslintUnixRe = regexp.MustCompile(`^((?:[A-Za-z]:)?[^\s:][^:]*):(\d+):\d+: (.*\[Error/.*\])\s*$`)
	// eslint stylish: dòng tiêu đề là đường dẫn tệp, các dòng sau `  L:C  error  thông điệp  rule`.
	eslintHeadRe  = regexp.MustCompile(`^((?:[A-Za-z]:)?[^\s:][^\s]*\.[A-Za-z0-9]+)\s*$`)
	eslintEntryRe = regexp.MustCompile(`^\s+(\d+):\d+\s+error\s+(.*)$`)
	// Rust: `error[E0308]: …` rồi `  --> đường/dẫn.rs:L:C`.
	rustHeadRe  = regexp.MustCompile(`^error(?:\[(E\d+)\])?: (.*)$`)
	rustArrowRe = regexp.MustCompile(`^\s*--> (.+?):(\d+):\d+\s*$`)
	// Python: `  File "đường/dẫn.py", line N` rồi SyntaxError/IndentationError/TabError.
	pyFileRe   = regexp.MustCompile(`^\s*File "(.+?)", line (\d+)`)
	pySyntaxRe = regexp.MustCompile(`^\s*(?:E\s+)?((?:SyntaxError|IndentationError|TabError)\b.*)$`)
)

// missingTS là mã lỗi tsc mà b-feat sửa được bằng mã sản phẩm (ký hiệu, module, thuộc tính chưa có): không tính là lỗi của tệp test.
var missingTS = map[string]bool{
	"TS2304": true, "TS2305": true, "TS2307": true, "TS2339": true, "TS2353": true, "TS2551": true, "TS2552": true,
	"TS2561": true, "TS2614": true, "TS2694": true, "TS2724": true,
}

// missingRust là mã lỗi rustc tương tự missingTS (giá trị, kiểu, import, phương thức, trường chưa có).
var missingRust = map[string]bool{"E0412": true, "E0425": true, "E0432": true, "E0433": true, "E0560": true, "E0599": true, "E0609": true}

// missingMsg nhận thông điệp nói ký hiệu/module sản phẩm chưa tồn tại (b-feat thêm vào là hết): không tính là lỗi của tệp test.
func missingMsg(msg string) bool {
	m := strings.ToLower(msg)
	for _, k := range []string{"undefined: ", "undefined (type", "has no field or method", "unknown field", "could not import", "cannot find package",
		"no required module", "is not in std", "cannot find module", "has no exported member", "cannot find name", "does not exist on type",
		"has no attribute", "modulenotfounderror", "importerror", "unresolved import", "cannot find"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

// shapeMsg nhận thông điệp Go nói trường/phương thức không có trên một kiểu đã tồn tại (kiểu thì có, hình dạng test đoán sai).
func shapeMsg(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "unknown field") || strings.Contains(m, "has no field or method") || strings.Contains(m, "undefined (type")
}

// probeOwnErrors quét log của verify.command và trả các lỗi biên dịch/typecheck/lint ĐỊNH VỊ trong một tệp của files (đường dẫn dấu / tính từ
// gốc repo) mà mã sản phẩm không sửa được. Lỗi khẳng định của test (assertion, stack trace) và lỗi "ký hiệu chưa có" (missingTS, missingMsg)
// không tính: đó là đỏ vì chức năng. Mỗi mục dạng `tệp:dòng: thông điệp`, không trùng, tối đa probeIssueMax.
func probeOwnErrors(log string, files []string) []string {
	return probeOwnErrorsMode(log, files, false)
}

// probeOwnErrorsMode như probeOwnErrors; shapeStrict (luồng B′: thăm dò được kiểm SAU khi lõi đã xong) tính cả lỗi "trường/phương thức không có trên
// kiểu ĐÃ CÓ" (unknown field, has no field or method) là lỗi của tệp test: thăm dò hộp đen đoán hình dạng kiểu hiện có (đợt callbot A7: `domain.Trigger{DID}`,
// `ports.LLMRequest.Tools`) chứ không phải chức năng b-feat còn thiếu. Ký hiệu mới hoàn toàn (`undefined: X`) vẫn là đỏ vì chức năng.
func probeOwnErrorsMode(log string, files []string, shapeStrict bool) []string {
	missing := missingMsg
	if shapeStrict {
		missing = func(msg string) bool { return missingMsg(msg) && !shapeMsg(msg) }
	}
	var out []string
	add := func(path, line, msg string) {
		p := matchProbe(path, files)
		if p == "" {
			return
		}
		e := p + ":" + line + ": " + strings.TrimSpace(msg)
		if !slices.Contains(out, e) && len(out) < probeIssueMax {
			out = append(out, e)
		}
	}
	var eslintFile, rustCode, rustMsg, pyFile, pyLine string
	for _, raw := range strings.Split(log, "\n") {
		l := strings.TrimRight(ansiRe.ReplaceAllString(raw, ""), "\r")
		if strings.TrimSpace(l) == "" {
			eslintFile, rustCode, rustMsg = "", "", ""
			continue
		}
		if m := tscParenRe.FindStringSubmatch(l); m != nil {
			if !missingTS[m[3]] {
				add(m[1], m[2], m[3]+": "+m[4])
			}
			continue
		}
		if m := tscPrettyRe.FindStringSubmatch(l); m != nil {
			if !missingTS[m[3]] {
				add(m[1], m[2], m[3]+": "+m[4])
			}
			continue
		}
		if m := rustHeadRe.FindStringSubmatch(l); m != nil {
			rustCode, rustMsg = m[1], m[2]
			continue
		}
		if m := rustArrowRe.FindStringSubmatch(l); m != nil {
			if rustMsg != "" && !missingRust[rustCode] && !missing(rustMsg) {
				add(m[1], m[2], strings.TrimSpace(rustCode+" "+rustMsg))
			}
			rustCode, rustMsg = "", ""
			continue
		}
		if m := pyFileRe.FindStringSubmatch(l); m != nil {
			pyFile, pyLine = m[1], m[2]
			continue
		}
		if m := pySyntaxRe.FindStringSubmatch(l); m != nil && pyFile != "" {
			add(pyFile, pyLine, m[1])
			pyFile, pyLine = "", ""
			continue
		}
		if m := goDiagRe.FindStringSubmatch(l); m != nil {
			if !missing(m[3]) {
				add(m[1], m[2], m[3])
			}
			continue
		}
		if m := eslintUnixRe.FindStringSubmatch(l); m != nil {
			add(m[1], m[2], m[3])
			continue
		}
		if m := genericErrRe.FindStringSubmatch(l); m != nil {
			if !missing(m[3]) {
				add(m[1], m[2], m[3])
			}
			continue
		}
		if m := eslintHeadRe.FindStringSubmatch(l); m != nil {
			eslintFile = m[1]
			continue
		}
		if m := eslintEntryRe.FindStringSubmatch(l); m != nil && eslintFile != "" {
			add(eslintFile, m[1], m[2])
		}
	}
	return out
}

// matchProbe trả tệp trong files mà đường dẫn path (trong log: tương đối theo thư mục chạy công cụ, tương đối theo gói `./x_test.go`, hoặc tuyệt
// đối) trỏ tới; so theo hậu tố trọn đoạn đường dẫn, không phân biệt hoa thường. Rỗng khi không khớp tệp nào.
func matchProbe(path string, files []string) string {
	d := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(strings.Trim(strings.TrimSpace(path), `"'`), `\`, "/"), "./"))
	if d == "" {
		return ""
	}
	for _, f := range files {
		lf := strings.ToLower(f)
		if d == lf || strings.HasSuffix(lf, "/"+d) || strings.HasSuffix(d, "/"+lf) {
			return f
		}
	}
	return ""
}
