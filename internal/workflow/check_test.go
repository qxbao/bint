package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bint/internal/eval"
	"bint/internal/task"
)

// AC-1: `bint task check` (Env.Check) chỉ chạy test của gói bị chạm, không bao giờ toàn repo, ghi state.checks và kèm kiểm nền gần nhất.
func TestTaskCheckNarrow(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	ctx := context.Background()
	// Phiếu đã có kiểm chứng (nền) gần nhất để Check in kèm.
	if _, err := e.Tasks.Update(id, e.now(), func(tk *task.Task) error {
		tk.State.BackgroundVerifications = append(tk.State.BackgroundVerifications, task.Verification{At: "2026-11-20T08:00:00Z", Passed: true, Scope: "full"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		edit    func()
		skipped string // chuỗi con của Skipped ("" = có chạy/ghi)
		scope   string
		ran     string // nội dung ran.txt ("" = không chạy gì)
	}{
		{"none", func() { h.write("docs/readme.md", "đổi\n") }, "", "none", ""},
		{"graph", func() { h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n") }, "", "graph", "AFFECTED ./a"},
		{"module", func() { h.write("go.mod", "module example.com/m\n\ngo 1.22\n") }, "", "module", "AFFECTED ./a ./c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.clearRan()
			tc.edit()
			before := len(h.load(id).State.Checks)
			tk, res, err := e.Check(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.skipped != "" {
				// Lần bị bỏ qua vẫn được ghi (Skipped kèm lý do) để phân biệt "không gọi" với "gọi nhưng không chạy".
				if !strings.Contains(res.Skipped, tc.skipped) || len(tk.State.Checks) != before+1 || tk.State.Checks[before].Skipped != res.Skipped ||
					tk.State.Checks[before].Passed {
					t.Fatalf("muốn bỏ qua (%q) và ghi lần bỏ qua: %+v", tc.skipped, res)
				}
			} else {
				if res.Skipped != "" || len(tk.State.Checks) != before+1 || res.Check.Scope != tc.scope || !res.Check.Passed {
					t.Fatalf("kết quả: %+v", res)
				}
			}
			if got := h.ran(); got != tc.ran {
				t.Errorf("ran = %q, muốn %q (kiểm hẹp chạy phần chọn của bgraph)", got, tc.ran)
			}
			if res.Background == nil || res.Background.At != "2026-11-20T08:00:00Z" {
				t.Errorf("thiếu kiểm nền gần nhất: %+v", res.Background)
			}
			if n := len(tk.State.Verifications); n != len(h.load(id).State.Verifications) {
				t.Errorf("Check không được đụng state.verifications")
			}
		})
	}

	// Lệnh chưa được người xác nhận thì không chạy.
	t.Run("chưa xác nhận", func(t *testing.T) {
		e2 := *e
		e2.Cfg.Eval.TestCommand = nil
		h.write("a/a.go", "package a\n\nfunc A() int { return 3 }\n")
		_, res, err := e2.Check(ctx, id)
		if err != nil || !strings.Contains(res.Skipped, "chưa được người xác nhận") {
			t.Fatalf("muốn bỏ qua vì chưa xác nhận: %+v %v", res, err)
		}
	})
}

// Mục 8 (phase 3 cestlavie): trong sandbox Codex trên Windows, sh của Git for Windows chết trước khi chạy lệnh ("CreateFileMapping … Win32 error 5").
// Kiểm hẹp không được coi đó là lần đỏ; nó báo rõ là lỗi môi trường và in đúng lệnh test để agent chạy thẳng thay vì dừng hỏi người.
func TestTaskCheckShellStartFailure(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	ctx := context.Background()

	var ran string
	old := checkRunShell
	checkRunShell = func(_ context.Context, _, command string, _ time.Duration, _ string, _ []string) eval.CmdResult {
		ran = command
		return eval.CmdResult{ExitCode: 256, Tail: "      0 [main] sh (4242) C:\\Program Files\\Git\\usr\\bin\\sh.exe: *** fatal error - CreateFileMapping Global\\cygwin1S5, Win32 error 5.  Terminating.\n"}
	}
	t.Cleanup(func() { checkRunShell = old })

	h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	before := len(h.load(id).State.Checks)
	tk, res, err := e.Check(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if ran == "" {
		t.Fatal("kiểm hẹp phải gọi lệnh test")
	}
	if !strings.Contains(res.Skipped, "không khởi động được shell") || !strings.Contains(res.Skipped, ran) || !strings.Contains(res.Skipped, "chạy trực tiếp") {
		t.Fatalf("phải báo lỗi môi trường kèm đúng lệnh test (%q): %q", ran, res.Skipped)
	}
	if len(tk.State.Checks) != before+1 || tk.State.Checks[before].Skipped == "" || tk.State.Checks[before].Passed {
		t.Fatalf("lần hỏng shell phải ghi là bỏ qua, không phải lần đỏ: %+v", tk.State.Checks[before:])
	}
}

// Tầng hẹp thật (đợt 7: "gói bị chạm" so với mốc tác vụ là 39 gói mỗi lần): sau một kiểm hẹp xanh, lần sau chỉ chạy gói có tệp đổi kể từ
// lần đó, không lan theo đồ thị; cây chưa đổi thì trả lại kết quả cũ, không chạy lại.
func TestTaskCheckSinceLastGreen(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a và c", "").TaskID
	e := h.runner().Env
	ctx := context.Background()

	h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	if _, res, err := e.Check(ctx, id); err != nil || res.Skipped != "" || !res.Check.Passed || res.Check.Tree == "" {
		t.Fatalf("lần 1: %+v %v", res, err)
	}
	if got := h.ran(); got != "AFFECTED ./a" {
		t.Fatalf("lần 1 ran.txt = %q", got)
	}

	// Cây không đổi (ran.txt do chính lần kiểm sinh ra đã nằm trong ảnh chụp): dùng lại kết quả, không chạy.
	h.write("marker.txt", "")
	os.Remove(filepath.Join(h.root, "marker.txt"))
	before := len(h.load(id).State.Checks)
	tk, res, err := e.Check(ctx, id)
	if err != nil || !res.Cached || len(tk.State.Checks) != before {
		t.Fatalf("cây không đổi phải dùng lại kết quả và không ghi thêm: %+v %v", res, err)
	}

	// Chỉ c đổi kể từ lần xanh: chạy ./c, không chạy lại ./a.
	h.clearRan()
	h.write("c/c.go", "package c\n\nfunc C() int { return 1 }\n")
	_, res, err = e.Check(ctx, id)
	if err != nil || res.Cached || !res.Check.Passed {
		t.Fatalf("lần 3: %+v %v", res, err)
	}
	if got := h.ran(); got != "AFFECTED ./c" {
		t.Errorf("lần 3 ran.txt = %q, muốn chỉ gói đổi kể từ lần kiểm xanh trước", got)
	}
	if !strings.Contains(res.Check.Reason, "kể từ lần kiểm trước") {
		t.Errorf("Reason phải nói rõ tầng hẹp so với lần kiểm trước: %q", res.Check.Reason)
	}
}

// Ghi chú kết quả sớm đầu tiên phân biệt "không có lần kiểm nào" với "gọi nhưng mọi lần bị bỏ qua" (đợt 7 đọc nhầm thành agent bỏ chỉ dẫn).
func TestFirstResultNoteSkipped(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	since := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	tk := &task.Task{}
	if n := r.firstResultNote(tk, since); !strings.Contains(n, "không có lần kiểm hẹp nào") {
		t.Errorf("không gọi: %q", n)
	}
	tk.State.Checks = []task.Verification{{At: "2026-11-20T09:05:00Z", Skipped: "không chụp được cây"}, {At: "2026-11-20T09:06:00Z", Skipped: "không chụp được cây"}}
	if n := r.firstResultNote(tk, since); !strings.Contains(n, "gọi 2 lần") || !strings.Contains(n, "bị bỏ qua") {
		t.Errorf("gọi nhưng bỏ qua: %q", n)
	}
	tk.State.Checks = append(tk.State.Checks, task.Verification{At: "2026-11-20T09:10:00Z", Passed: true})
	if n := r.firstResultNote(tk, since); !strings.Contains(n, "kết quả kiểm chứng đầu tiên") {
		t.Errorf("có kết quả: %q", n)
	}
}

// Bint tự chạy kiểm hẹp khi cây đứng yên đủ lâu (không trông agent gọi `bint task check`): một lần cho mỗi cây.
func TestAutoCheckWhenTreeQuiet(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	r := h.runner()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &bgVerifier{r: r, id: id, root: h.root, tried: map[string]bool{}, runCtx: ctx, runCancel: cancel}
	h.write("a/a.go", "package a\n\nfunc A() int { return 5 }\n")
	before := len(h.load(id).State.Checks)
	now := time.Now()
	b.autoCheck(now) // lần thăm đầu: ghi nhận cây
	b.autoCheck(now.Add(autoCheckQuiet / 2))
	b.wg.Wait()
	if n := len(h.load(id).State.Checks); n != before {
		t.Fatalf("chưa đứng yên đủ lâu mà đã tự kiểm: %d → %d", before, n)
	}
	b.autoCheck(now.Add(autoCheckQuiet + time.Second))
	b.wg.Wait()
	cs := h.load(id).State.Checks
	if len(cs) != before+1 || cs[len(cs)-1].By != "bint" || !strings.HasPrefix(cs[len(cs)-1].Reason, checkAutoReason) || !cs[len(cs)-1].Passed {
		t.Fatalf("muốn đúng một lần tự kiểm hẹp do bint ghi: %+v", cs[before:])
	}
	// Lần kiểm sinh ran.txt nên cây đổi; fingerprint sau lần kiểm đã được ghi nên không tự kiểm lại cây đó.
	b.autoCheck(now.Add(2 * autoCheckQuiet))
	b.autoCheck(now.Add(4 * autoCheckQuiet))
	b.wg.Wait()
	if n := len(h.load(id).State.Checks); n != before+1 {
		t.Errorf("cây không đổi kể từ lần tự kiểm mà vẫn kiểm lại: %d lần", n-before)
	}
}

// Single-flight: agent gọi `bint task check` cùng lúc autoCheck của driver trên cùng cây thì lệnh chỉ chạy một lần, cả hai nhận cùng kết quả
// (bên đến sau chờ khoá, đọc lại state rồi dùng lại lần kiểm vừa ghi) và chỉ có một dòng trong State.Checks.
func TestTaskCheckConcurrentSingleFlight(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	ctx := context.Background()

	var mu sync.Mutex
	runs := 0
	old := checkRunShell
	checkRunShell = func(ctx context.Context, root, command string, timeout time.Duration, log string, env []string) eval.CmdResult {
		mu.Lock()
		runs++
		mu.Unlock()
		time.Sleep(400 * time.Millisecond) // đủ lâu để lần gọi thứ hai chạm vào khoá
		return old(ctx, root, command, timeout, log, env)
	}
	t.Cleanup(func() { checkRunShell = old })

	h.write("a/a.go", "package a\n\nfunc A() int { return 7 }\n")
	before := len(h.load(id).State.Checks)
	var wg sync.WaitGroup
	results := make([]CheckResult, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e2 := *e // như hai tiến trình: mỗi bên có Env riêng, chỉ chung tệp khoá và state trên đĩa
			reason := checkReason
			if i == 1 {
				reason = checkAutoReason
			}
			_, results[i], errs[i] = e2.check(ctx, id, reason)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil || results[i].Skipped != "" || !results[i].Check.Passed {
			t.Fatalf("lần %d: %+v %v", i, results[i], err)
		}
	}
	if runs != 1 {
		t.Errorf("lệnh kiểm chạy %d lần, muốn đúng 1", runs)
	}
	if n := len(h.load(id).State.Checks) - before; n != 1 {
		t.Errorf("ghi %d lần kiểm, muốn 1", n)
	}
	if results[0].Check.At != results[1].Check.At || results[0].Check.Log != results[1].Check.Log || results[0].Cached == results[1].Cached {
		t.Errorf("một bên chạy, một bên dùng lại cùng kết quả: %+v / %+v", results[0], results[1])
	}
}

// Chờ khoá kiểm hẹp phải tôn trọng ctx huỷ.
func TestTaskCheckLockHonoursCancel(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	tk := h.load(id)
	unlock, err := e.lockCheck(context.Background(), tk)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	h.write("a/a.go", "package a\n\nfunc A() int { return 9 }\n")
	if _, _, err := e.Check(ctx, id); err == nil || ctx.Err() == nil {
		t.Fatalf("muốn lỗi ctx khi khoá có chủ, được %v", err)
	}
}

// Cây bị SỬA (phần đã theo dõi đổi) trong lúc lệnh kiểm chạy: kết quả ứng với cây cũ nên Worktree ghi rỗng, bên chờ khoá/lần kiểm sau không nhận
// nó làm kết quả của cây mới mà chạy lại.
func TestTaskCheckTreeChangedDuringRunIsNotReused(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	ctx := context.Background()

	runs := 0
	old := checkRunShell
	checkRunShell = func(ctx context.Context, root, command string, timeout time.Duration, log string, env []string) eval.CmdResult {
		runs++
		if runs == 1 {
			h.write("a/a.go", "package a\n\nfunc A() int { return 99 }\n") // agent sửa mã giữa chừng
		}
		return old(ctx, root, command, timeout, log, env)
	}
	t.Cleanup(func() { checkRunShell = old })

	h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	tk, res, err := e.Check(ctx, id)
	if err != nil || res.Cached {
		t.Fatalf("lần 1: %+v %v", res, err)
	}
	if last := lastRanCheck(tk); last == nil || last.Worktree != "" {
		t.Fatalf("cây đổi trong lúc chạy: Worktree phải rỗng, có %+v", last)
	}
	_, res, err = e.Check(ctx, id)
	if err != nil || res.Cached || runs != 2 {
		t.Fatalf("lần 2 phải chạy lại trên cây mới (runs=%d): %+v %v", runs, res, err)
	}
	// Cây yên: lần 3 dùng lại lần 2 (lệnh tự sinh tệp chưa theo dõi như ran.txt không làm mất dùng lại).
	if _, res, err = e.Check(ctx, id); err != nil || !res.Cached || runs != 2 {
		t.Fatalf("lần 3 phải dùng lại (runs=%d): %+v %v", runs, res, err)
	}
}

// Kết quả của lệnh khác (verify.command đã đổi) không được dùng lại dù cây không đổi.
func TestTaskCheckDifferentCommandNotReused(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	ctx := context.Background()
	h.write("a/a.go", "package a\n\nfunc A() int { return 3 }\n")
	if _, res, err := e.Check(ctx, id); err != nil || res.Cached {
		t.Fatalf("lần 1: %+v %v", res, err)
	}
	if _, res, err := e.Check(ctx, id); err != nil || !res.Cached {
		t.Fatalf("cùng lệnh, cây yên phải dùng lại: %+v %v", res, err)
	}
	if _, err := e.Tasks.Update(id, e.now(), func(tk *task.Task) error {
		for i := range tk.State.Checks {
			tk.State.Checks[i].Command = "lệnh cũ khác"
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, res, err := e.Check(ctx, id); err != nil || res.Cached {
		t.Fatalf("lệnh khác không được dùng lại: %+v %v", res, err)
	}
}

// Khoá có chủ: in đúng một dòng chờ ra Env.Out (cho agent biết vì sao lệnh đứng), rồi thoát khi ctx huỷ.
func TestTaskCheckWaitMessageOnce(t *testing.T) {
	h := goHarness(t)
	h.behaveFeat(func() { h.write("done.txt", "ok\n") })
	id := h.runFeat("Thêm tính năng cho gói a", "").TaskID
	e := h.runner().Env
	var out strings.Builder
	e.Out = &out
	unlock, err := e.lockCheck(context.Background(), h.load(id))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	h.write("a/a.go", "package a\n\nfunc A() int { return 4 }\n")
	if _, _, err := e.Check(ctx, id); err == nil {
		t.Fatal("muốn lỗi ctx")
	}
	if n := strings.Count(out.String(), "đang chờ lần kiểm khác"); n != 1 {
		t.Errorf("dòng chờ in %d lần, muốn 1: %q", n, out.String())
	}
}
