package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bint/internal/config"
	"bint/internal/task"
)

// Test của bước tự commit khi tác vụ done (commit.go): commit đúng tập tệp của tác vụ, không cuốn thay đổi khác của người dùng.

// commitHarness bật workflow.commit: auto (harness thường tắt) và cho Bint một danh tính git (testutil.Isolate cô lập HOME nên
// không có user.name toàn cục; testutil.Git chỉ đặt danh tính cho lệnh của chính nó). core.autocrlf tắt ở cấu hình repo để so byte.
func commitHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.cfg.Workflow.Commit = config.CommitAuto
	t.Setenv("GIT_AUTHOR_NAME", "Người dùng")
	t.Setenv("GIT_AUTHOR_EMAIL", "user@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Người dùng")
	t.Setenv("GIT_COMMITTER_EMAIL", "user@example.com")
	h.git("config", "core.autocrlf", "false")
	h.git("config", "commit.gpgsign", "false")
	return h
}

func (h *harness) head() string { return h.git("rev-parse", "HEAD") }

// changedIn trả "<trạng thái> <tệp>" của một commit, đã sắp xếp.
func (h *harness) changedIn(rev string) []string {
	var out []string
	for _, l := range strings.Split(h.git("show", "--name-status", "--format=", "--no-renames", rev), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
	}
	slices.Sort(out)
	return out
}

func (h *harness) runDone(r *Runner, id string) *Result {
	h.t.Helper()
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: id})
	if err != nil || res.Status != task.StatusDone {
		h.t.Fatalf("run: %+v %v", res, err)
	}
	return res
}

// Chỉ commit tệp của tác vụ (sửa, mới, xoá); thứ người dùng đã staged, sửa chưa staged hay tệp mới chưa theo dõi không bị cuốn vào.
func TestAutoCommitOnlyTaskFiles(t *testing.T) {
	h := commitHarness(t)
	h.write("keep.txt", "k1\n")
	h.write("old.txt", "old\n")
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "thêm keep, old")
	h.behave = featWrites(h, func(e *Env) error { return os.Remove(filepath.Join(e.Root, "old.txt")) })
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	if c := tk.State.Classification; c.Commit != task.CommitAuto || c.CommitReason != task.CommitReasonDefault {
		t.Fatalf("phân loại commit: %+v", c)
	}
	// Việc của người dùng trước khi tác vụ chạy: sửa chưa staged, tệp mới đã staged, tệp mới chưa theo dõi.
	h.write("keep.txt", "k2 của người dùng\n")
	h.write("staged.txt", "s\n")
	h.git("add", "staged.txt")
	h.write("scratch.txt", "nháp\n")
	base := h.head()

	res := h.runDone(r, id)
	head := h.head()
	if head == base || res.Commit == nil || res.Commit.SHA != head {
		t.Fatalf("chưa commit: head=%s base=%s commit=%+v notes=%v", head, base, res.Commit, res.Notes)
	}
	if got, want := h.changedIn(head), []string{"A done.txt", "D old.txt", "M app.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tệp trong commit = %v, muốn %v", got, want)
	}
	msg := h.git("log", "-1", "--format=%B")
	if !strings.HasPrefix(msg, "Thêm tính năng phiên bản v2 cho app.txt\n") || !strings.Contains(msg, "\nBint-Task: "+id) {
		t.Fatalf("thông điệp commit:\n%s", msg)
	}
	if got := h.git("log", "-1", "--format=%an <%ae>"); got != "Người dùng <user@example.com>" {
		t.Fatalf("danh tính: %s", got)
	}
	// Việc của người dùng nguyên vẹn.
	if got := h.git("diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Fatalf("chỉ mục của người dùng bị đổi: %q", got)
	}
	if h.readFile(h.root, "keep.txt") != "k2 của người dùng\n" || h.readFile(h.root, "scratch.txt") != "nháp\n" {
		t.Fatal("thay đổi của người dùng bị đụng")
	}
	st := h.git("status", "--porcelain")
	for _, want := range []string{"M keep.txt", "?? scratch.txt", "A  staged.txt"} {
		if !strings.Contains(st, want) {
			t.Errorf("status thiếu %q:\n%s", want, st)
		}
	}
	got := loadTask(t, h, id)
	if got.State.Status != task.StatusDone || got.State.Committed == nil || got.State.Committed.SHA != head ||
		!slices.Equal(got.State.Committed.Files, []string{"app.txt", "done.txt", "old.txt"}) {
		t.Fatalf("state.committed: %+v", got.State.Committed)
	}
}

// Phiếu không commit: --no-commit, workflow.commit: off, và phiếu cũ (Classification không ghi chế độ).
func TestNoCommitVariants(t *testing.T) {
	cases := []struct {
		name       string
		cfg        string
		noCommit   bool
		clearField bool
		reason     string
	}{
		{"flag", config.CommitAuto, true, false, task.CommitReasonUser},
		{"config", config.CommitOff, false, false, task.CommitReasonConfig},
		{"phiếu cũ", config.CommitAuto, false, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := commitHarness(t)
			h.cfg.Workflow.Commit = c.cfg
			h.behave = featWrites(h, nil)
			r := h.runner()
			tk := h.newDo(r, NewTaskOptions{NoCommit: c.noCommit})
			id := tk.State.ID
			if c.clearField {
				if _, err := h.tasks.Update(id, time.Now(), func(t *task.Task) error {
					t.State.Classification.Commit, t.State.Classification.CommitReason = "", ""
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			} else if cl := tk.State.Classification; cl.Commit != task.CommitOff || cl.CommitReason != c.reason {
				t.Fatalf("phân loại: %+v", cl)
			}
			base := h.head()
			res := h.runDone(r, id)
			if h.head() != base || res.Commit != nil || loadTask(t, h, id).State.Committed != nil {
				t.Fatalf("không được commit: %+v", res.Commit)
			}
			if got := h.git("status", "--porcelain"); !strings.Contains(got, "app.txt") || !strings.Contains(got, "done.txt") {
				t.Fatalf("thay đổi phải còn chưa commit:\n%s", got)
			}
			if hasNote(res.Notes, "tự commit") {
				t.Fatalf("không commit theo ý người dùng thì không có ghi chú bỏ qua: %v", res.Notes)
			}
		})
	}
}

func TestChooseCommit(t *testing.T) {
	e := &Env{Cfg: config.Default()}
	if m, r := e.chooseCommit(false); m != task.CommitAuto || r != task.CommitReasonDefault {
		t.Fatalf("mặc định: %s %s", m, r)
	}
	if m, r := e.chooseCommit(true); m != task.CommitOff || r != task.CommitReasonUser {
		t.Fatalf("--no-commit: %s %s", m, r)
	}
	e.Cfg.Workflow.Commit = config.CommitOff
	if m, r := e.chooseCommit(false); m != task.CommitOff || r != task.CommitReasonConfig {
		t.Fatalf("config off: %s %s", m, r)
	}
	if m, r := e.chooseCommit(true); m != task.CommitOff || r != task.CommitReasonUser {
		t.Fatalf("cờ thắng config: %s %s", m, r)
	}
}

// Tệp của tác vụ lẫn thay đổi chưa commit có sẵn của người dùng: bỏ qua CẢ commit (không commit một phần), tác vụ vẫn done.
func TestAutoCommitSkipsWhenMixedWithUserChanges(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	h.write("app.txt", "người dùng đã sửa dở\n") // app.txt là tệp tác vụ cũng sửa
	base := h.head()

	res := h.runDone(r, tk.State.ID)
	if h.head() != base || res.Commit == nil || res.Commit.SHA != "" || !strings.Contains(res.Commit.Skipped, "app.txt") {
		t.Fatalf("phải bỏ qua vì lẫn: %+v", res.Commit)
	}
	if !hasNote(res.Notes, "không tự commit") || !strings.Contains(strings.Join(res.Notes, "\n"), "app.txt") {
		t.Fatalf("thiếu ghi chú: %v", res.Notes)
	}
	got := loadTask(t, h, tk.State.ID)
	if got.State.Committed == nil || got.State.Committed.SHA != "" || got.State.Committed.Skipped == "" || got.State.Status != task.StatusDone {
		t.Fatalf("phiếu: %+v %s", got.State.Committed, got.State.Status)
	}
	if h.git("diff", "--cached", "--name-only") != "" {
		t.Fatal("không được để sót tệp trong chỉ mục")
	}
}

// Hook pre-commit lỗi: bỏ qua có ghi chú stderr của hook, tệp mới được gỡ khỏi chỉ mục (như trước khi thử), tác vụ vẫn done.
func TestAutoCommitSkipsWhenPreCommitHookFails(t *testing.T) {
	h := commitHarness(t)
	hook := filepath.Join(h.root, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'lint: lỗi giả lập' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	base := h.head()

	res := h.runDone(r, tk.State.ID)
	if h.head() != base || res.Commit == nil || res.Commit.SHA != "" || !strings.Contains(res.Commit.Skipped, "lint: lỗi giả lập") {
		t.Fatalf("phải bỏ qua vì hook: %+v", res.Commit)
	}
	if !hasNote(res.Notes, "lint: lỗi giả lập") {
		t.Fatalf("ghi chú thiếu stderr của hook: %v", res.Notes)
	}
	if got := h.git("diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("chỉ mục phải về như cũ, còn: %q", got)
	}
	if st := h.git("status", "--porcelain"); !strings.Contains(st, "?? done.txt") || !strings.Contains(st, "M app.txt") {
		t.Fatalf("thay đổi phải còn nguyên chưa commit:\n%s", st)
	}
}

// Hook pre-commit qua thì commit như thường (hook chạy thật, không --no-verify).
func TestAutoCommitRunsPreCommitHook(t *testing.T) {
	h := commitHarness(t)
	marker := filepath.ToSlash(filepath.Join(t.TempDir(), "hook-ran"))
	hook := filepath.Join(h.root, ".git", "hooks", "pre-commit")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho ran > '"+marker+"'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	res := h.runDone(r, tk.State.ID)
	if res.Commit == nil || res.Commit.SHA == "" {
		t.Fatalf("phải commit: %+v %v", res.Commit, res.Notes)
	}
	if _, err := os.Stat(filepath.FromSlash(marker)); err != nil {
		t.Fatalf("hook không chạy: %v", err)
	}
}

// Repo đang merge dở: không commit (git cấm commit từng phần khi merge), ghi chú nêu merge.
func TestAutoCommitSkipsDuringMerge(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	if err := os.WriteFile(filepath.Join(h.root, ".git", "MERGE_HEAD"), []byte(h.head()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := h.head()
	res := h.runDone(r, tk.State.ID)
	if h.head() != base || res.Commit == nil || res.Commit.SHA != "" || !strings.Contains(res.Commit.Skipped, "merge") {
		t.Fatalf("phải bỏ qua vì merge: %+v", res.Commit)
	}
}

// Tác vụ không đổi gì so với HEAD thì không có gì để commit: bỏ qua có ghi chú.
func TestAutoCommitNothingToCommit(t *testing.T) {
	h := commitHarness(t)
	// Người dùng tự commit kết quả của tác vụ ngay trong lúc review (trước finalize): tệp của tác vụ đã giống HEAD.
	inner := featWrites(h, nil)
	var base string
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if err := inner(ctx, step, e, id); err != nil {
			return err
		}
		if step == StepReview {
			h.git("add", "-A")
			h.git("commit", "-q", "-m", "người dùng tự commit")
			base = h.head()
		}
		return nil
	}
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	res := h.runDone(r, tk.State.ID)
	if base == "" || h.head() != base || res.Commit == nil || res.Commit.SHA != "" || !strings.Contains(res.Commit.Skipped, "không còn gì để commit") {
		t.Fatalf("phải báo không còn gì để commit: %+v %v", res.Commit, res.Notes)
	}
}

// Tác vụ worktree: sau khi land các tệp về cây gốc thì commit đúng các tệp đó; chỉ mục của người dùng giữ nguyên.
func TestAutoCommitWorktreeAfterLand(t *testing.T) {
	h := commitHarness(t).wtHarness()
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	id := tk.State.ID
	h.write("staged.txt", "s\n")
	h.git("add", "staged.txt")
	base := h.head()

	res := h.runDone(r, id)
	head := h.head()
	if !res.Landed || head == base || res.Commit == nil || res.Commit.SHA != head {
		t.Fatalf("land+commit: landed=%v head=%s base=%s commit=%+v notes=%v", res.Landed, head, base, res.Commit, res.Notes)
	}
	if got, want := h.changedIn(head), []string{"A done.txt", "M app.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tệp trong commit = %v, muốn %v", got, want)
	}
	if got := h.git("diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Fatalf("chỉ mục của người dùng bị đổi: %q", got)
	}
	if got := loadTask(t, h, id).State.Committed; got == nil || got.SHA != head {
		t.Fatalf("state.committed: %+v", got)
	}
}

// Tác vụ worktree land lên tệp mà cây gốc đã có thay đổi chưa commit của người dùng (gộp sạch): không commit tệp lẫn, bỏ qua cả commit.
func TestAutoCommitWorktreeSkipsMixedFile(t *testing.T) {
	h := commitHarness(t).wtHarness()
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, "dòng "+string(rune('a'+i-1)))
	}
	h.write("multi.txt", strings.Join(lines, "\n")+"\n")
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "thêm multi")
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		if step == StepFeat {
			// Worktree dựng từ ảnh chụp cây gốc nên đã mang sẵn thay đổi chưa commit của người dùng: chỉ sửa dòng đầu.
			edited := strings.Replace(h.readFile(e.Root, "multi.txt"), lines[0], "dòng đầu do tác vụ sửa", 1)
			if err := writeAt(e.Root, "multi.txt", edited); err != nil {
				return err
			}
			return writeAt(e.Root, "done.txt", "ok\n")
		}
		return h.happy(ctx, step, e, id)
	}
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	// Người dùng sửa dòng cuối của cùng tệp ở cây gốc, chưa commit: land gộp sạch nhưng tệp thành lẫn.
	user := slices.Clone(lines)
	user[19] = "dòng cuối do người dùng sửa"
	h.write("multi.txt", strings.Join(user, "\n")+"\n")
	base := h.head()

	res := h.runDone(r, tk.State.ID)
	if !res.Landed || h.head() != base || res.Commit == nil || res.Commit.SHA != "" || !strings.Contains(res.Commit.Skipped, "multi.txt") {
		t.Fatalf("phải bỏ qua vì tệp lẫn: landed=%v commit=%+v notes=%v", res.Landed, res.Commit, res.Notes)
	}
	body := h.readFile(h.root, "multi.txt")
	if !strings.Contains(body, "dòng đầu do tác vụ sửa") || !strings.Contains(body, "dòng cuối do người dùng sửa") {
		t.Fatalf("cây gốc phải giữ cả hai thay đổi:\n%s", body)
	}
	if h.git("diff", "--cached", "--name-only") != "" {
		t.Fatal("không được để sót tệp trong chỉ mục")
	}
}

// Driver session đi qua cùng finalize: complete cuối trả commit và cây có commit.
func TestAutoCommitSessionDriver(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newSession(r, NewTaskOptions{Plan: ptr(false)})
	if c := tk.State.Classification; c.Commit != task.CommitAuto {
		t.Fatalf("phân loại: %+v", c)
	}
	base := h.head()
	_, last := h.drive(r, tk.State.ID, false)
	if last.Action != ActionDone || last.Commit == nil || last.Commit.SHA != h.head() || h.head() == base {
		t.Fatalf("session: head=%s base=%s %+v", h.head(), base, last)
	}
	if got, want := h.changedIn(h.head()), []string{"A done.txt", "M app.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tệp trong commit = %v, muốn %v", got, want)
	}
	// `next` trên tác vụ đã done vẫn báo commit.
	act, err := r.Next(context.Background(), NextOptions{TaskRef: tk.State.ID})
	if err != nil || act.Action != ActionDone || act.Commit == nil || act.Commit.SHA != h.head() {
		t.Fatalf("next sau done: %+v %v", act, err)
	}
}

func TestSessionDriverNoCommit(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newSession(r, NewTaskOptions{Plan: ptr(false), NoCommit: true})
	base := h.head()
	_, last := h.drive(r, tk.State.ID, false)
	if last.Action != ActionDone || last.Commit != nil || h.head() != base {
		t.Fatalf("--no-commit phải để chưa commit: %+v", last)
	}
}

func TestCommitSubject(t *testing.T) {
	cases := map[string]string{
		"Sửa lỗi A":                        "Sửa lỗi A",
		"  Dòng đầu\n\nChi tiết thêm\n":    "Dòng đầu",
		"\n\nSau dòng trống  nhiều   cách": "Sau dòng trống nhiều cách",
		"":                                 "Bint: tác vụ",
	}
	for in, want := range cases {
		if got := commitSubject(in); got != want {
			t.Errorf("commitSubject(%q) = %q, muốn %q", in, got, want)
		}
	}
	long := strings.Repeat("từ rất dài ", 20)
	got := commitSubject(long)
	if n := len([]rune(got)); n > 72 || !strings.HasSuffix(got, "…") {
		t.Errorf("tiêu đề dài: %q (%d ký tự)", got, n)
	}
}

// Sổ phiếu chỉ đi cùng commit khi đã được Git theo dõi và đang khác HEAD.
func TestTrackedLedgerChanges(t *testing.T) {
	h := commitHarness(t)
	ctx := context.Background()
	const id = "01TESTLEDGER"
	dir := task.LedgerRel(id)
	if got := trackedLedgerChanges(ctx, h.root, id, h.head()); len(got) != 0 {
		t.Fatalf("chưa có sổ: %v", got)
	}
	h.write(dir+"/state.json", "{}\n")
	h.write(dir+"/task.yml", "goal: x\n")
	if got := trackedLedgerChanges(ctx, h.root, id, h.head()); len(got) != 0 {
		t.Fatalf("sổ chưa theo dõi không được tự vào: %v", got)
	}
	h.git("add", dir+"/task.yml", dir+"/state.json")
	h.git("commit", "-q", "-m", "sổ")
	if got := trackedLedgerChanges(ctx, h.root, id, h.head()); len(got) != 0 {
		t.Fatalf("sổ khớp HEAD: %v", got)
	}
	h.write(dir+"/state.json", "{\"status\":\"done\"}\n")
	if got, want := trackedLedgerChanges(ctx, h.root, id, h.head()), []string{dir + "/state.json"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDirtyFiles(t *testing.T) {
	h := commitHarness(t)
	ctx := context.Background()
	h.write("a.txt", "x\n")
	h.write("b.txt", "y\n")
	h.git("add", "-A")
	h.git("commit", "-q", "-m", "ab")
	if got := dirtyFiles(ctx, h.root, []string{"a.txt", "b.txt"}); len(got) != 0 {
		t.Fatalf("cây sạch: %v", got)
	}
	h.write("a.txt", "x2\n")
	h.write("c.txt", "mới\n")
	if got, want := dirtyFiles(ctx, h.root, []string{"a.txt", "b.txt", "c.txt"}), []string{"a.txt", "c.txt"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// index.lock của git khác (phiếu song song, agent, IDE) nhả trong lúc chờ: bước tự commit đợi rồi commit như thường.
func TestAutoCommitWaitsForIndexLock(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	old := indexLockWait
	indexLockWait = time.Minute
	t.Cleanup(func() { indexLockWait = old })
	lock := filepath.Join(h.root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(500 * time.Millisecond)
		os.Remove(lock)
	}()
	base := h.head()
	res := h.runDone(r, tk.State.ID)
	<-released
	if h.head() == base || res.Commit == nil || res.Commit.SHA != h.head() {
		t.Fatalf("phải commit sau khi index.lock nhả: %+v notes=%v", res.Commit, res.Notes)
	}
}

// index.lock không nhả (git bị giết giữa chừng bỏ lại): bỏ commit, ghi rõ đường dẫn khoá và cách gỡ; không tự xoá khoá.
func TestAutoCommitSkipsOnStaleIndexLock(t *testing.T) {
	h := commitHarness(t)
	h.behave = featWrites(h, nil)
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{})
	old := indexLockWait
	indexLockWait = 300 * time.Millisecond
	t.Cleanup(func() { indexLockWait = old })
	lock := filepath.Join(h.root, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	base := h.head()
	res := h.runDone(r, tk.State.ID)
	if h.head() != base || res.Commit == nil || res.Commit.SHA != "" ||
		!strings.Contains(res.Commit.Skipped, "index.lock") || !strings.Contains(res.Commit.Skipped, "xoá tệp đó") {
		t.Fatalf("phải bỏ commit và nêu index.lock: %+v", res.Commit)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("Bint không được tự xoá index.lock: %v", err)
	}
}

// Lệnh git hỏng vì index.lock đang bị giữ được chạy lại một lần sau khi khoá nhả.
func TestRetryOnIndexLock(t *testing.T) {
	gitDir := t.TempDir()
	lock := filepath.Join(gitDir, "index.lock")
	old := indexLockWait
	indexLockWait = time.Minute
	t.Cleanup(func() { indexLockWait = old })
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	out, err := retryOnIndexLock(context.Background(), gitDir, func() (string, error) {
		calls++
		if calls == 1 {
			go func() { time.Sleep(200 * time.Millisecond); os.Remove(lock) }()
			return "", errors.New("fatal: Unable to create '" + lock + "': File exists.")
		}
		return "ok", nil
	})
	if err != nil || out != "ok" || calls != 2 {
		t.Fatalf("out=%q err=%v calls=%d", out, err, calls)
	}
	// Lỗi khác không chạy lại.
	calls = 0
	if _, err := retryOnIndexLock(context.Background(), gitDir, func() (string, error) {
		calls++
		return "", errors.New("hook pre-commit lỗi")
	}); err == nil || calls != 1 {
		t.Fatalf("lỗi khác bị chạy lại: calls=%d err=%v", calls, err)
	}
}
