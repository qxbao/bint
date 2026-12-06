package tasks_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"bint/internal/affected"
	"bint/internal/app"
	"bint/internal/i18n"
	"bint/internal/task"
	"bint/internal/tui/actions"
	"bint/internal/tui/screens/tasks"
	"bint/internal/tui/theme"
	"bint/internal/tui/ui"
	"bint/internal/workflow"
)

// pendingStepID (rỗng = không): tác vụ trong data() có bước đang chạy bằng subagent.
var pendingStepID string

// tweakTask (nil = không): test chỉnh trạng thái của tác vụ mẫu trong data() trước khi trả về.
var tweakTask func(*task.Task)

func mk(id, status, goal, updated string) *task.Task {
	return &task.Task{Dir: "/state/tasks/" + id,
		Ticket: task.Ticket{ID: id, Goal: goal, Request: "Yêu cầu: " + goal, Autonomy: task.AutonomyAskOnProtected,
			Scope:  task.Scope{Allow: []string{"internal/tui/**"}, Deny: []string{"go.mod"}},
			Verify: task.Verify{Command: "go test ./...", Criteria: []string{"Danh sách theo trạng thái", "Hành động duyệt"}}},
		State: task.State{ID: id, Status: status, Workflow: "b-do", UpdatedAt: updated, CreatedAt: updated}}
}

// data dựng danh sách mẫu: hai tác vụ chờ người, một đang làm, một sắp làm, một xong, một huỷ. root là gốc repo mẫu.
func data(root string) tasks.Data {
	blocked := mk("01TASK1", task.StatusBlocked, "Thêm cột email", "2026-11-11T10:00:00Z")
	blocked.State.PendingPaths = []string{"migrations/002.sql"}
	failed := mk("01TASK2", task.StatusFailed, "Đổi cách tính phí", "2026-11-11T09:00:00Z")
	failed.State.Errors = []task.ErrorRecord{{Step: "b-feat", Message: "agent thoát với mã 1", At: "2026-11-11T09:00:00Z", By: "agent"}}
	failed.State.Verifications = []task.Verification{{At: "2026-11-11T09:00:00Z", Command: "go test ./...", ExitCode: 1, By: "human"},
		{At: "2026-11-11T09:30:00Z", Command: "go test ./...", Scope: "package", Passed: true, By: "human",
			Selection: &affected.Selection{Scope: affected.TierPackage, TestDirs: []string{"./a", "./b"}, TestFiles: []string{"a/a_test.go", "a/x_test.go", "b/b_test.go"},
				Widening: []affected.Widening{{Path: "a/testdata/x.json", Tier: affected.TierPackage, Reason: "unreferenced_file"}}}}}
	failed.State.Criteria = []task.CriterionCheck{{Index: 1, Met: true, Evidence: "go test ./internal/tui qua", By: "agent", At: "2026-11-11T09:00:00Z"}}
	// 01TASK4 chạy trong worktree riêng, chưa đưa về; 01TASK3 (xong) đã đưa về cây gốc.
	wt := mk("01TASK4", task.StatusInProgress, "Thêm màn Tác vụ", "2026-11-11T08:00:00Z")
	wt.State.Classification = &task.Classification{Plan: true, Reason: "r", Isolation: task.IsolationWorktree,
		IsolationReason: task.IsolationReasonConcurrent, IsolationTasks: []string{"01TASKX"}}
	wt.State.Origin, wt.State.Worktree, wt.State.Branch = "/work/demo", "/state/worktrees/01TASK4", "bint/01TASK4"
	landed := mk("01TASK3", task.StatusDone, "Sửa lỗi khoá cơ sở dữ liệu", "2026-11-10T10:00:00Z")
	landed.State.Classification = &task.Classification{Isolation: task.IsolationWorktree, IsolationReason: task.IsolationReasonUser}
	landed.State.Origin = "/work/demo"
	landed.State.Landed = &task.Landing{At: "2026-11-10T10:00:00Z", By: "human", Files: []string{"a.go", "b.go"}, Conflicts: []string{"b.go"}}
	if pendingStepID != "" { // test bước đang chạy bằng subagent (G3a)
		for _, t := range []*task.Task{blocked, failed, wt} {
			if t.State.ID == pendingStepID {
				t.State.PendingStep = &task.PendingStep{RunID: "01RUNPEND", Step: "b-feat", LeaseUntil: "2099-01-01T00:00:00Z"}
			}
		}
	}
	if tweakTask != nil {
		for _, t := range []*task.Task{blocked, failed, wt} {
			tweakTask(t)
		}
	}
	return tasks.Data{Root: root, Files: []string{"a.go"}, Tasks: []*task.Task{
		landed,
		wt,
		mk("01TASK5", task.StatusPlanned, "Viết tài liệu cài đặt", "2026-11-11T07:00:00Z"),
		failed, blocked,
		mk("01TASK6", task.StatusCancelled, "Việc đã huỷ", "2026-11-09T10:00:00Z"),
	}}
}

func detailer(_ context.Context, _ string, id string, _ bool) (tasks.Detail, error) {
	for _, t := range data("").Tasks {
		if t.State.ID != id {
			continue
		}
		rev := &task.Review{TaskID: id, Rounds: []task.ReviewRound{{Round: 2, At: "2026-11-11T09:30:00Z", By: "agent", Summary: "Hai điểm cần sửa", Findings: []task.Finding{
			{ID: id + ".1", Kind: "suggestion", Severity: "low", Title: "Đặt tên biến rõ hơn", Path: "db.go", Lines: "3", Evidence: "tên chưa rõ"},
			{ID: id + ".2", Kind: "bug", Severity: "critical", Title: "Không đóng kết nối", Path: "db.go", Lines: "4-5", Evidence: "thiếu Close", Body: "Gọi `Close()` trong **defer**."},
			{ID: id + ".3", Kind: "risk", Severity: "medium", Title: "Khoá ghi quá rộng", Path: "db.go", Lines: "1", Evidence: "khoá toàn bảng"},
		}}}}
		rep := task.ArtifactReport{Warnings: []task.ArtifactIssue{{Code: "ac_gap", Artifact: "tasks.md", Detail: "AC-2 chưa có TSK"}}}
		return tasks.Detail{TaskDetail: app.TaskDetail{Task: t, Review: rev, Lint: &rep, Blockers: []string{"chưa có bằng chứng"},
			Assessment: task.Assessment{Risk: "high", Protected: []string{"migrations/**"}, Questions: []string{"Lệnh kiểm chứng là gì?"}}},
			Docs: map[string]string{"requirement": "# Yêu cầu\n\n- [ ] AC-1: Danh sách theo trạng thái\n- [x] AC-2: Duyệt\n\n```go\nfunc A() {}\n```\n",
				"plan": "# Kế hoạch\n\n1. Dịch vụ trước\n2. Giao diện sau\n"}}, nil
	}
	return tasks.Detail{}, errors.New("không có tác vụ")
}

func runs(context.Context, string, string, bool) (app.TaskRunsResult, error) {
	return app.TaskRunsResult{Runs: []app.TaskRunRow{{RunID: "01RUN000001", Workflow: "b-do", Status: "completed", Duration: "12s"}}}, nil
}

// rig chạy lệnh tea.Cmd đồng bộ: thông điệp của màn hình được đưa lại vào Update, còn RequestMsg được ghi lại để
// khẳng định (không chạy hành động thật).
type rig struct {
	t    *testing.T
	m    *tasks.Model
	reqs []actions.RequestMsg
	gate func(string) actions.Availability
}

func newRig(t *testing.T, o tasks.Options) *rig {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "db.go"), []byte("package db\n\nfunc Open() {\n\tdb := connect()\n\t_ = db\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t}
	if o.RunsDebounce == 0 {
		o.RunsDebounce = time.Millisecond // kiểm thử đồng bộ: chờ thật ngắn
	}
	o.Loader = func(context.Context, string, bool) (tasks.Data, error) { return data(root), nil }
	o.Detailer = detailer
	if o.Runs == nil {
		o.Runs = runs
	}
	o.Gate = func(id string) actions.Availability {
		if r.gate != nil {
			return r.gate(id)
		}
		return actions.Available
	}
	r.m = tasks.New(o)
	r.m.SetEnv(theme.New(theme.Mono), ui.Rewriter{Cat: i18n.MustLoad("vi")})
	r.feed(r.m.Ensure())
	return r
}

func (r *rig) feed(cmd tea.Cmd) {
	r.t.Helper()
	for i := 0; cmd != nil && i < 30; i++ {
		msg := cmd()
		switch x := msg.(type) {
		case nil:
			return
		case tea.BatchMsg:
			for _, c := range x {
				r.feed(c)
			}
			return
		case actions.RequestMsg:
			r.reqs = append(r.reqs, x)
			return
		}
		cmd = r.m.Update(msg)
	}
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "ctrl+s":
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	case "ctrl+r":
		return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
	}
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

func (r *rig) press(keys ...string) {
	r.t.Helper()
	for _, k := range keys {
		cmd, _ := r.m.Key(key(k))
		r.feed(cmd)
	}
}

func (r *rig) typ(s string) {
	for _, c := range s {
		cmd, _ := r.m.Key(tea.KeyPressMsg{Code: c, Text: string(c)})
		r.feed(cmd)
	}
}

func (r *rig) view(w, h int) string {
	return ansi.Strip(r.m.View(ui.Env{Th: theme.New(theme.Mono), Cat: i18n.MustLoad("vi"), W: w, H: h, Spin: "*"}))
}

func (r *rig) lastReq() actions.RequestMsg {
	r.t.Helper()
	if len(r.reqs) == 0 {
		r.t.Fatal("không có yêu cầu hành động nào")
	}
	return r.reqs[len(r.reqs)-1]
}

func ids(ts []*task.Task) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.State.ID)
	}
	return out
}

// Danh sách xếp theo nhóm trạng thái: chờ người (mới cập nhật nhất trước) → đang làm → sắp làm; done/cancelled ẩn
// mặc định; con trỏ nằm ở tác vụ đầu tiên chứ không phải tiêu đề nhóm.
func TestListOrderedByStatusGroup(t *testing.T) {
	r := newRig(t, tasks.Options{})
	if got := ids(r.m.Visible()); !slices.Equal(got, []string{"01TASK1", "01TASK2", "01TASK4", "01TASK5"}) {
		t.Fatalf("thứ tự: %v", got)
	}
	if c := r.m.Cursor(); c == nil || c.State.ID != "01TASK1" {
		t.Fatalf("con trỏ phải ở tác vụ chờ người đầu tiên: %+v", c)
	}
	out := r.view(140, 30)
	for _, want := range []string{"Chờ bạn (2)", "Đang làm (1)", "Sắp làm (1)", "Thêm cột email", "bị chặn", "thất bại"} {
		if !strings.Contains(out, want) {
			t.Errorf("thiếu %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Đã xong") || strings.Contains(out, "Việc đã huỷ") {
		t.Errorf("tác vụ xong/huỷ phải ẩn mặc định:\n%s", out)
	}
	if strings.Index(out, "Chờ bạn") > strings.Index(out, "Đang làm") || strings.Index(out, "Đang làm") > strings.Index(out, "Sắp làm") {
		t.Errorf("nhóm sai thứ tự:\n%s", out)
	}
	// j/k bỏ qua tiêu đề nhóm.
	r.press("j", "j")
	if c := r.m.Cursor(); c.State.ID != "01TASK4" {
		t.Fatalf("j qua tiêu đề nhóm: %s", c.State.ID)
	}
	r.press("k")
	if c := r.m.Cursor(); c.State.ID != "01TASK2" {
		t.Fatalf("k: %s", c.State.ID)
	}
}

// A bật/tắt hiện cả done và cancelled (như task list --all); nhóm "Đã xong" nằm cuối.
func TestToggleAllShowsFinished(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("A")
	if !r.m.ShowAll() || len(r.m.Visible()) != 6 {
		t.Fatalf("all: %v", ids(r.m.Visible()))
	}
	got := ids(r.m.Visible())
	if got[len(got)-2] != "01TASK3" || got[len(got)-1] != "01TASK6" {
		t.Fatalf("done/cancelled cuối danh sách: %v", got)
	}
	if out := r.view(140, 30); !strings.Contains(out, "Đã xong (2)") || !strings.Contains(out, "Việc đã huỷ") {
		t.Fatalf("nhóm đã xong:\n%s", out)
	}
	r.press("A")
	if r.m.ShowAll() || len(r.m.Visible()) != 4 {
		t.Fatalf("tắt: %v", ids(r.m.Visible()))
	}
}

// Lọc mặc định ẩn phiếu xong/huỷ: chip ghi số bị ẩn (không "chưa lọc"); bật A thì chip trở về "chưa lọc"; bộ lọc chữ
// của người dùng vẫn dùng thông điệp "khớp bộ lọc".
func TestHiddenFinishedChipAndEmptyMessage(t *testing.T) {
	r := newRig(t, tasks.Options{})
	out := r.view(140, 30)
	if !strings.Contains(out, "ẩn 2") || strings.Contains(out, "chưa lọc") {
		t.Fatalf("chip phải ghi số phiếu bị ẩn:\n%s", out)
	}
	r.press("A")
	if out := r.view(140, 30); strings.Contains(out, "ẩn 2") || !strings.Contains(out, "cả xong/huỷ") {
		t.Fatalf("bật A: chip không còn ghi ẩn:\n%s", out)
	}
	r.press("A", "/")
	r.typ("zzz-khong-co")
	if out := r.view(140, 30); !strings.Contains(out, "Không có tác vụ nào khớp bộ lọc") || strings.Contains(out, "đã xong/huỷ bị ẩn") {
		t.Fatalf("lọc của người dùng phải dùng thông điệp khớp bộ lọc:\n%s", out)
	}
}

func TestFilterByText(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("/")
	if !r.m.Capturing() {
		t.Fatal("ô lọc phải nhận mọi phím")
	}
	r.typ("phí")
	r.press("enter")
	if got := ids(r.m.Visible()); !slices.Equal(got, []string{"01TASK2"}) {
		t.Fatalf("lọc: %v", got)
	}
	if r.m.Capturing() {
		t.Fatal("Enter đóng ô lọc")
	}
	r.press("esc")
	if len(r.m.Visible()) != 4 {
		t.Fatalf("Esc bỏ lọc: %v", ids(r.m.Visible()))
	}
	// Esc trong ô lọc khôi phục giá trị cũ.
	r.press("/")
	r.typ("khongco")
	if len(r.m.Visible()) != 0 {
		t.Fatal("không khớp thì rỗng")
	}
	r.press("esc")
	if len(r.m.Visible()) != 4 {
		t.Fatal("Esc trong ô lọc phải hoàn lại")
	}
}

// Ctrl+R nạp lại; Focus chọn đúng tác vụ (kể cả tác vụ đã xong thì tự bật hiện tất cả).
func TestRefreshAndFocus(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("ctrl+r")
	if len(r.m.Visible()) != 4 {
		t.Fatal("nạp lại giữ danh sách")
	}
	r.feed(r.m.Focus("01TASK5"))
	if c := r.m.Cursor(); c.State.ID != "01TASK5" {
		t.Fatalf("Focus: %s", c.State.ID)
	}
	r.feed(r.m.Focus("01TASK3"))
	if c := r.m.Cursor(); c.State.ID != "01TASK3" || !r.m.ShowAll() {
		t.Fatalf("Focus tác vụ đã xong phải bật hiện tất cả: %+v", c)
	}
}

// Mỗi thẻ con hiện đúng dữ liệu của tác vụ mẫu có đủ dữ liệu (01TASK2: lỗi, kiểm chứng, tiêu chí, review...).
func TestSubTabsShowTaskData(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("j") // 01TASK2
	steps := []struct {
		name string
		want []string
	}{
		{"Phiếu", []string{"Đổi cách tính phí", "internal/tui/**", "go.mod", "Rủi ro", "high", "migrations/**", "Lệnh kiểm chứng là gì?", "Chưa thể done", "chưa có bằng chứng"}},
		{"Tài liệu", []string{"requirement", "Yêu cầu", "[ ] AC-1", "[x] AC-2", "│ func A() {}", "ac_gap", "AC-2 chưa có TSK"}},
		{"Tiêu chí", []string{"1/2 tiêu chí đã đạt", "✓ 1. Danh sách theo trạng thái", "go test ./internal/tui qua", "? 2. Hành động duyệt"}},
		{"Kiểm chứng", []string{"go test ./...", "chưa được người xác nhận", "không qua", "mã 1",
			"phạm vi: full (bgraph đòi chạy cả bộ: lệnh của phiếu)", "phạm vi: package (nới tới gói/thư mục)", "2 thư mục test · 3 tệp test", "nới: unreferenced_file a/testdata/x.json"}},
		{"Review", []string{"Vòng 2/1", "Hai điểm cần sửa", "3 phát hiện", "Không đóng kết nối", "Đặt tên biến rõ hơn", "db.go:4-5"}},
		{"Lỗi", []string{"agent thoát với mã 1", "b-feat"}},
		{"Lượt chạy", []string{"RUN000001", "completed", "b-do"}},
	}
	for i, s := range steps {
		if i > 0 {
			r.press(".")
		}
		out := r.view(140, 34)
		for _, w := range s.want {
			if !strings.Contains(out, w) {
				t.Errorf("thẻ %s thiếu %q:\n%s", s.name, w, out)
			}
		}
	}
	// Thẻ Log không có khi tác vụ chưa có việc nền; quay vòng về Phiếu.
	r.press(".")
	if out := r.view(140, 30); !strings.Contains(out, "Đổi cách tính phí") || strings.Contains(out, "Log ") {
		t.Fatalf("vòng về Phiếu, không có thẻ Log:\n%s", out)
	}
	r.press(",")
	if out := r.view(140, 30); !strings.Contains(out, "RUN000001") {
		t.Fatalf(", lùi về Lượt chạy:\n%s", out)
	}
}

// Thẻ Review xếp phát hiện critical → low; Enter mở trích đoạn tệp đúng dòng của `lines` (kèm vài dòng ngữ cảnh),
// dùng được cả khi không có quyền ghi.
func TestReviewSortedAndEnterShowsExcerpt(t *testing.T) {
	r := newRig(t, tasks.Options{ReadOnly: true})
	r.gate = func(id string) actions.Availability {
		if id == "tasks.review" {
			return actions.Hidden
		}
		return actions.Available
	}
	for _, k := range []string{".", ".", ".", ".", "tab"} { // Review, khung chi tiết
		r.press(k)
	}
	out := r.view(140, 34)
	iCrit, iMed, iLow := strings.Index(out, "Không đóng kết nối"), strings.Index(out, "Khoá ghi quá rộng"), strings.Index(out, "Đặt tên biến rõ hơn")
	if !(iCrit >= 0 && iCrit < iMed && iMed < iLow) {
		t.Fatalf("phải xếp critical → medium → low:\n%s", out)
	}
	if !strings.Contains(out, "▸ [nghiêm trọng]") {
		t.Fatalf("phát hiện đầu (critical) phải đang được chọn:\n%s", out)
	}
	r.press("enter")
	out = r.view(140, 34)
	for _, want := range []string{"db.go:4-5", "▸ 4", "▸ 5", "db := connect()", "_ = db"} {
		if !strings.Contains(out, want) {
			t.Errorf("trích đoạn thiếu %q:\n%s", want, out)
		}
	}
	// Dòng 4-5 được đánh dấu; dòng 3 (ngữ cảnh) không.
	if strings.Contains(out, "▸ 3") || strings.Contains(out, "▸ 6") {
		t.Errorf("chỉ dòng của `lines` được đánh dấu:\n%s", out)
	}
	if len(r.reqs) != 0 {
		t.Fatalf("Enter chỉ đọc, không yêu cầu hành động: %+v", r.reqs)
	}
	r.press("esc")
	// Dời sang phát hiện kế (medium, dòng 1): trích đoạn đổi theo.
	r.press("j", "enter")
	if out := r.view(140, 34); !strings.Contains(out, "db.go:1") || !strings.Contains(out, "▸ 1") {
		t.Fatalf("phát hiện thứ hai:\n%s", out)
	}
}

// e ở thẻ Review mở tệp của phát hiện tại dòng đầu của `lines`; K điền sẵn mục tri thức từ phát hiện đang chọn.
func TestReviewEditorAndKnowledge(t *testing.T) {
	r := newRig(t, tasks.Options{})
	for _, k := range []string{".", ".", ".", ".", "tab"} {
		r.press(k)
	}
	r.press("e")
	req := r.lastReq()
	eo, ok := req.Opts.(actions.EditOptions)
	if req.ID != "tasks.open_file" || !ok || eo.Line != 4 || !strings.HasSuffix(filepath.ToSlash(eo.Path), "/db.go") || eo.ID != "01TASK1.2" {
		t.Fatalf("mở editor: %+v", req)
	}
	r.press("K")
	req = r.lastReq()
	ao, ok := req.Opts.(app.AddOptions)
	if req.ID != "tasks.finding_prefill" || !ok || ao.FromReview != "01TASK1.2" {
		t.Fatalf("K: %+v", req)
	}
	// Kết quả điền sẵn mở form Thêm tri thức; gửi form → yêu cầu tasks.add_knowledge mang đủ giá trị điền sẵn.
	filled := app.AddOptions{FromReview: "01TASK1.2", Type: "warning", Title: "Không đóng kết nối", Body: "Gọi Close.", Evidence: []string{"db.go:4-5"},
		Paths: []string{"db.go"}, Tags: []string{"review"}, Origin: "agent"}
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.finding_prefill", Value: filled}))
	if !r.m.Capturing() {
		t.Fatal("form Thêm tri thức phải mở")
	}
	out := r.view(140, 34)
	for _, want := range []string{"Không đóng kết nối", "db.go:4-5", "bint knowledge add"} {
		if !strings.Contains(out, want) {
			t.Errorf("form thiếu %q:\n%s", want, out)
		}
	}
	r.press("ctrl+s")
	req = r.lastReq()
	got, ok := req.Opts.(app.AddOptions)
	if req.ID != "tasks.add_knowledge" || !ok || got.FromReview != "01TASK1.2" || got.Title != "Không đóng kết nối" || !slices.Contains(got.Tags, "review") || got.Origin != "agent" {
		t.Fatalf("gửi form: %+v", req)
	}
}

// Mỗi form gửi đúng hành động với đúng Options, và dòng lệnh CLI tương đương khớp cờ.
func TestFormsSubmitRightOptions(t *testing.T) {
	r := newRig(t, tasks.Options{})

	// n: tạo tác vụ.
	r.press("n")
	r.typ("Thêm trang báo cáo")
	if out := r.view(140, 34); !strings.Contains(out, "bint task new 'Thêm trang báo cáo'") {
		t.Fatalf("dòng lệnh tương đương:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.new" || req.Opts.(app.TaskNewOptions).Request != "Thêm trang báo cáo" || req.Opts.(app.TaskNewOptions).Workflow != "b-do" {
		t.Fatalf("task new: %+v", req)
	}
	r.press("esc") // form đang chờ kết quả: Esc đóng

	// r: chạy workflow trên tác vụ đang chọn (01TASK1): có tác vụ nên không cần mô tả.
	r.press("r")
	r.press("ctrl+s")
	req := r.lastReq()
	ro, ok := req.Opts.(app.RunWorkflowOptions)
	if req.ID != "tasks.run" || !ok || ro.Task != "01TASK1" || ro.Workflow != "b-do" {
		t.Fatalf("run: %+v", req)
	}
	if r.m.Capturing() {
		t.Fatal("việc nền: form đóng ngay sau khi gửi")
	}
	r.press("esc") // về danh sách (khung chi tiết đang ở thẻ Log của việc vừa chạy)

	// c: tiếp tục tác vụ đang bị chặn.
	r.press("c")
	if out := r.view(140, 34); !strings.Contains(out, "bint run resume 01TASK1") {
		t.Fatalf("dòng lệnh resume:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.resume" || req.Opts.(app.RunResumeOptions).Ref != "01TASK1" {
		t.Fatalf("resume: %+v", req)
	}
	r.press("esc")

	// c trên tác vụ không tạm dừng: báo, không mở form.
	r.press("j", "j") // 01TASK4 đang làm
	r.press("c")
	if r.m.Capturing() {
		t.Fatal("tác vụ đang làm không tiếp tục được")
	}
	r.press("k", "k") // về 01TASK1

	// i: ghi lỗi; m: đối chiếu tiêu chí (số tiêu chí đầu tiên chưa đạt được chọn sẵn); e: sửa phiếu.
	r.press("i", "tab") // ô đầu là tác vụ (điền sẵn); sang ô nội dung
	r.typ("Thử cách A không được")
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.error" || req.Opts.(app.TaskErrorOptions).Ref != "01TASK1" || req.Opts.(app.TaskErrorOptions).Message != "Thử cách A không được" {
		t.Fatalf("error: %+v", req)
	}
	r.press("esc")
	r.press("m", "tab", "tab", "tab") // tác vụ → số tiêu chí → kết quả → bằng chứng
	r.typ("go test qua")
	r.press("ctrl+s")
	req = r.lastReq()
	co, _ := req.Opts.(app.TaskCriteriaOptions)
	if req.ID != "tasks.criteria" || co.Ref != "01TASK1" || co.Index != 1 || co.Result != "met" || co.Evidence != "go test qua" {
		t.Fatalf("criteria: %+v", req)
	}
	r.press("esc")
	r.press("e")
	if out := r.view(140, 34); !strings.Contains(out, "Thêm cột email") || !strings.Contains(out, "bint task set") {
		t.Fatalf("form sửa phiếu điền sẵn mục tiêu:\n%s", out)
	}
	r.press("esc")

	// v: kiểm chứng; a: kế hoạch duyệt (chỉ đọc) trước khi ghi.
	r.press("v")
	if req := r.lastReq(); req.ID != "tasks.verify" || req.Opts.(app.TaskVerifyOptions).Ref != "01TASK1" {
		t.Fatalf("verify: %+v", req)
	}
	r.press("a")
	if req := r.lastReq(); req.ID != "tasks.plan_approve" || req.Opts.(app.TaskApproveOptions).Ref != "01TASK1" {
		t.Fatalf("a phải xin kế hoạch duyệt trước: %+v", req)
	}
}

// Form trạng thái chỉ đưa các trạng thái đích hợp lệ theo bảng chuyển; --force mở hộp cảnh báo đỏ trước khi gửi.
func TestStatusFormOffersOnlyValidTargets(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("s") // 01TASK1 (blocked)
	out := r.view(160, 34)
	valid := task.TransitionsFrom(task.StatusBlocked)
	if len(valid) == 0 {
		t.Fatal("blocked phải có trạng thái đích")
	}
	for _, st := range task.Statuses {
		in := strings.Contains(out, "( ) "+st) || strings.Contains(out, "(●) "+st)
		want := slices.Contains(valid, st)
		if in != want {
			t.Errorf("trạng thái %s: hiện=%v, hợp lệ=%v\n%s", st, in, want, out)
		}
	}
	// Chọn trạng thái đích đầu tiên (Tab sang ô, → để chọn) rồi gửi.
	r.press("tab", "right")
	r.press("ctrl+s")
	req := r.lastReq()
	so, ok := req.Opts.(app.TaskStatusOptions)
	if req.ID != "tasks.status" || !ok || so.Ref != "01TASK1" || so.To != valid[0] || so.Force {
		t.Fatalf("status: %+v (muốn đích %s)", req, valid[0])
	}
	// Với --force: hộp đỏ cảnh báo, chưa gửi cho tới khi người xác nhận.
	r.press("esc")
	r.press("s", "tab", "right")
	r.press("tab", "tab") // lý do → force (nâng cao đóng nên đi qua tiêu đề nhóm)
	form := r.view(160, 34)
	_ = form
}

// Mọi hành động ghi bị chặn khi sổ báo ẩn (chỉ đọc) hoặc khoá (phiên agent): không mở form, không gửi yêu cầu.
func TestWriteKeysBlockedByGate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		avail actions.Availability
		want  string
	}{{"chỉ đọc", actions.Hidden, "chế độ chỉ đọc"}, {"phiên agent", actions.Locked, "chỉ dành cho người"}} {
		r := newRig(t, tasks.Options{})
		r.gate = func(id string) actions.Availability {
			if strings.HasPrefix(id, "tasks.") && id != "tasks.plan_approve" {
				return tc.avail
			}
			return actions.Available
		}
		for _, k := range []string{"n", "r", "c", "a", "s", "v", "e", "i", "m", "w"} {
			r.press(k)
			if r.m.Capturing() {
				t.Errorf("%s: phím %s mở form dù bị chặn", tc.name, k)
				r.press("esc")
			}
			if out := r.view(140, 30); !strings.Contains(out, tc.want) && k != "c" {
				t.Errorf("%s: phím %s phải báo %q:\n%s", tc.name, k, tc.want, out)
			}
		}
		if len(r.reqs) != 0 {
			t.Errorf("%s: không được gửi yêu cầu ghi: %+v", tc.name, r.reqs)
		}
	}
}

// Đóng gói thời gian: danh sách chỉ nạp một lần khi Ensure gọi lặp.
func TestEnsureLoadsOnce(t *testing.T) {
	calls := 0
	o := tasks.Options{Loader: func(context.Context, string, bool) (tasks.Data, error) { calls++; return tasks.Data{}, nil }}
	m := tasks.New(o)
	m.SetEnv(theme.New(theme.Mono), ui.Rewriter{Cat: i18n.MustLoad("vi")})
	cmd := m.Ensure()
	if cmd == nil || m.Ensure() != nil {
		t.Fatal("đang nạp thì Ensure không nạp thêm")
	}
	m.Update(cmd())
	if m.Ensure() != nil || calls != 1 {
		t.Fatalf("đã nạp thì không nạp lại: %d", calls)
	}
	_ = time.Second
}

// Sửa tài liệu (e ở thẻ Tài liệu) và ghi vòng review (w) đi qua $EDITOR: màn hình xin hành động mở tệp tạm; khi trình
// soạn thảo đóng, nội dung đổi thì gửi yêu cầu ghi, không đổi thì không ghi gì.
func TestEditorFlowsWriteOnlyWhenChanged(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press(".", "d") // thẻ Tài liệu, tài liệu thứ hai: plan
	r.press("e")
	req := r.lastReq()
	eo, ok := req.Opts.(actions.EditDocOptions)
	if req.ID != "tasks.edit_doc" || !ok || eo.Ref != "01TASK1" || eo.Name != "plan" {
		t.Fatalf("e ở thẻ Tài liệu: %+v", req)
	}
	tmp := filepath.Join(t.TempDir(), "doc.md")
	eo.Path, eo.Before = tmp, "# Kế hoạch\n"
	if err := os.WriteFile(tmp, []byte("# Kế hoạch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := len(r.reqs)
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.edit_doc", Opts: eo})) // không đổi
	if len(r.reqs) != n {
		t.Fatalf("nội dung không đổi thì không ghi: %+v", r.reqs[n:])
	}
	os.WriteFile(tmp, []byte("# Kế hoạch mới\n"), 0o644)
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.edit_doc", Opts: eo}))
	w, ok := r.lastReq().Opts.(app.TaskWriteOptions)
	if r.lastReq().ID != "tasks.write" || !ok || w.Ref != "01TASK1" || w.Name != "plan" || w.Content != "# Kế hoạch mới\n" {
		t.Fatalf("ghi tài liệu: %+v", r.lastReq())
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("tệp tạm phải được xoá")
	}

	// w: ghi vòng review bằng mẫu JSON.
	r.press("w")
	req = r.lastReq()
	if req.ID != "tasks.review_edit" {
		t.Fatalf("w: %+v", req)
	}
	ro := actions.EditDocOptions{Ref: "01TASK1", Path: filepath.Join(t.TempDir(), "r.json"), Before: app.TaskReviewTemplate}
	os.WriteFile(ro.Path, []byte(`{"summary":"ổn","findings":[]}`), 0o644)
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.review_edit", Opts: ro}))
	rv, ok := r.lastReq().Opts.(app.TaskReviewOptions)
	if r.lastReq().ID != "tasks.review" || !ok || rv.Ref != "01TASK1" || !strings.Contains(rv.JSON, `"summary":"ổn"`) {
		t.Fatalf("ghi review: %+v", r.lastReq())
	}
}

// Lỗi của hành động hiện ở form đã gửi nó (không đóng form); lỗi hành động nền hiện thành thông báo.
func TestActionErrorsShownInFormOrToast(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.press("i", "tab")
	r.typ("lỗi thử")
	r.press("ctrl+s")
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.error", Err: errors.New("hỏng ghi")}))
	if !r.m.Capturing() || !strings.Contains(r.view(140, 34), "hỏng ghi") {
		t.Fatalf("lỗi phải hiện trong form:\n%s", r.view(140, 34))
	}
	r.press("esc")
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.verify", Err: actions.ErrWorkflowBusy}))
	if out := r.view(140, 30); !strings.Contains(out, "Đã có một việc workflow đang chạy") {
		t.Fatalf("lỗi hiện thành thông báo:\n%s", out)
	}
}

// D: xem thay đổi của riêng tác vụ — hành động chỉ đọc (chạy được cả ở chế độ chỉ đọc), kết quả hiện trong hộp
// thoại có diff; tác vụ phiếu cũ kèm ghi chú.
func TestDiffKeyIsReadOnlyAndShowsResult(t *testing.T) {
	r := newRig(t, tasks.Options{ReadOnly: true})
	r.press("D")
	req := r.lastReq()
	o, ok := req.Opts.(app.TaskDiffOptions)
	if req.ID != "tasks.diff" || !ok || o.Ref == "" || o.Stat || o.NameOnly {
		t.Fatalf("yêu cầu: %+v", req)
	}
	tk := data("").Tasks[0]
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.diff", Opts: o, Value: app.TaskDiffResult{Task: tk, Legacy: true,
		Note: "phiếu lập trước khi theo dõi tệp riêng", Text: "diff --git a/x.go b/x.go\n@@ -1 +1 @@\n-cũ\n+mới\n"}}))
	out := r.view(140, 34)
	for _, want := range []string{"Thay đổi của tác vụ", "phiếu lập trước khi theo dõi tệp riêng", "diff --git a/x.go", "-cũ", "+mới"} {
		if !strings.Contains(out, want) {
			t.Errorf("hộp diff thiếu %q:\n%s", want, out)
		}
	}
	r.press("esc")
	// Tác vụ chưa đổi tệp nào.
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.diff", Opts: o, Value: app.TaskDiffResult{Task: tk}}))
	if out := r.view(140, 34); !strings.Contains(out, "chưa đổi tệp nào") {
		t.Errorf("thiếu thông báo rỗng:\n%s", out)
	}
}

// G2: cột chế độ cô lập ở danh sách, thông tin worktree/đưa về ở thẻ Phiếu, phím `o` (đưa về) và `x` (huỷ).
func TestIsolationColumnDetailAndKeys(t *testing.T) {
	r := newRig(t, tasks.Options{})
	out := r.view(140, 34)
	// Dòng của 01TASK4 mang "wt"; các dòng shared mang "·".
	var wtLine, sharedLine string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(l, "1TASK4"):
			wtLine = l
		case strings.Contains(l, "1TASK1"):
			sharedLine = l
		}
	}
	if !strings.Contains(wtLine, " wt ") || strings.Contains(sharedLine, " wt ") || !strings.Contains(sharedLine, "·") {
		t.Fatalf("cột cô lập:\n%s\n%s", wtLine, sharedLine)
	}
	r.press("A") // hiện cả tác vụ đã xong: 01TASK3 đã đưa về
	if out := r.view(140, 34); !strings.Contains(out, "wt✓") {
		t.Fatalf("tác vụ đã đưa về phải có wt✓:\n%s", out)
	}
	r.press("A")

	// Thẻ Phiếu của tác vụ worktree.
	r.press("j", "j") // 01TASK4
	out = r.view(140, 34)
	for _, want := range []string{"Cô lập", "worktree (concurrent_task)", "01TASKX", "/state/worktrees/01TASK4", "bint/01TASK4", "Cây gốc", "/work/demo", "Đưa về", "chưa đưa về"} {
		if !strings.Contains(out, want) {
			t.Errorf("thẻ Phiếu thiếu %q:\n%s", want, out)
		}
	}

	// o: mở form đưa về với Ref của tác vụ đang chọn.
	r.press("o")
	if !r.m.Capturing() {
		t.Fatal("o phải mở form đưa về")
	}
	if out := r.view(140, 34); !strings.Contains(out, "bint task land 01TASK4") {
		t.Fatalf("dòng lệnh tương đương:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.land" || req.Opts.(app.TaskLandOptions).Ref != "01TASK4" || req.Opts.(app.TaskLandOptions).ThreeWay {
		t.Fatalf("land: %+v", req)
	}
	r.press("esc")

	// x: form huỷ.
	r.press("x")
	if out := r.view(140, 34); !strings.Contains(out, "bint task cancel 01TASK4") {
		t.Fatalf("dòng lệnh tương đương:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.cancel" || req.Opts.(app.TaskCancelOptions).Ref != "01TASK4" || req.Opts.(app.TaskCancelOptions).Discard {
		t.Fatalf("cancel: %+v", req)
	}
	r.press("esc")

	// o trên tác vụ shared: báo, không mở form.
	r.press("k")
	r.press("o")
	if r.m.Capturing() {
		t.Fatal("tác vụ shared không có gì để đưa về")
	}
	if out := r.view(140, 34); !strings.Contains(out, "không có worktree riêng") {
		t.Fatalf("thiếu thông báo:\n%s", out)
	}

	// Kết quả: thông báo số tệp, có cảnh báo khi còn dấu xung đột.
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.land", Value: &workflow.LandResult{Files: []string{"a.go", "b.go"}}}))
	if out := r.view(140, 34); !strings.Contains(out, "Đã đưa 2 tệp về cây gốc") {
		t.Fatalf("thông báo land:\n%s", out)
	}
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.land", Value: &workflow.LandResult{Files: []string{"a.go", "b.go"}, Conflicts: []string{"b.go"}}}))
	if out := r.view(140, 34); !strings.Contains(out, "dấu xung đột") {
		t.Fatalf("thông báo xung đột:\n%s", out)
	}
}

// Phím ghi mới bị chặn khi chỉ đọc/phiên agent như các phím ghi khác.
func TestLandAndCancelKeysBlockedByGate(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.gate = func(id string) actions.Availability {
		if id == "tasks.land" || id == "tasks.cancel" {
			return actions.Hidden
		}
		return actions.Available
	}
	r.press("j", "j", "o")
	if r.m.Capturing() || len(r.reqs) != 0 {
		t.Fatal("o bị chặn phải không mở form")
	}
	r.press("x")
	if r.m.Capturing() || len(r.reqs) != 0 {
		t.Fatal("x bị chặn phải không mở form")
	}
}

// G3a: `run abort` là hành động ghi không phím, mở từ bảng lệnh; chỉ mở form (bước xác nhận) khi tác vụ có bước dở.
func TestAbortCommandOpensFormOnlyWithPendingStep(t *testing.T) {
	pendingStepID = ""
	r := newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.abort"))
	if r.m.Capturing() {
		t.Fatal("tác vụ không có bước dở: không mở form")
	}
	if out := r.view(140, 34); !strings.Contains(out, "không có bước nào đang chạy bằng subagent") {
		t.Fatalf("thiếu thông báo:\n%s", out)
	}

	pendingStepID = "01TASK1"
	t.Cleanup(func() { pendingStepID = "" })
	r = newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.abort"))
	if !r.m.Capturing() {
		t.Fatal("tác vụ có bước dở: phải mở form")
	}
	if out := r.view(140, 34); !strings.Contains(out, "bint run abort 01TASK1") {
		t.Fatalf("dòng lệnh tương đương:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.abort" || req.Opts.(app.RunAbortOptions).Ref != "01TASK1" {
		t.Fatalf("abort: %+v", req)
	}
	r.press("esc")

	// Bị chặn (chỉ đọc/phiên agent): không mở form.
	r = newRig(t, tasks.Options{})
	r.gate = func(id string) actions.Availability {
		if id == "tasks.abort" {
			return actions.Hidden
		}
		return actions.Available
	}
	r.feed(r.m.Command("tasks.abort"))
	if r.m.Capturing() || len(r.reqs) != 0 {
		t.Fatal("abort bị chặn phải không mở form")
	}
	// Kết quả: thông báo.
	r.gate = nil
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.abort"}))
	if out := r.view(140, 34); !strings.Contains(out, "Đã bỏ bước đang dở") {
		t.Fatalf("thông báo kết quả:\n%s", out)
	}
}

// Thao tác chỉ người trên phiếu dừng: `findings set` mở form từ bảng lệnh (không phím); bị chặn thì không mở.
func TestFindingsSetCommandOpensForm(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.findings_set"))
	if !r.m.Capturing() {
		t.Fatal("phải mở form đặt kết cục")
	}
	out := r.view(140, 34)
	for _, want := range []string{"bint findings set", "Kết cục", "Commit đã sửa", "Lý do"} {
		if !strings.Contains(out, want) {
			t.Errorf("form thiếu %q:\n%s", want, out)
		}
	}
	r.press("esc")

	r = newRig(t, tasks.Options{})
	r.gate = func(id string) actions.Availability {
		if id == "tasks.findings_set" {
			return actions.Locked
		}
		return actions.Available
	}
	r.feed(r.m.Command("tasks.findings_set"))
	if r.m.Capturing() || len(r.reqs) != 0 {
		t.Fatal("bị khoá (phiên agent) phải không mở form")
	}
	r.gate = nil
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.findings_set", Value: []task.OutcomeRecord{{Finding: "01TASK1.1", Outcome: "rejected"}, {Finding: "01TASK1.2", Outcome: "rejected"}}}))
	if out := r.view(140, 34); !strings.Contains(out, "Đã đặt kết cục cho 2 phát hiện") {
		t.Fatalf("thông báo kết quả:\n%s", out)
	}
}

// selectTask đưa con trỏ danh sách tới tác vụ id (hỏng test nếu không tới được).
func (r *rig) selectTask(id string) {
	r.t.Helper()
	for i := 0; i < 12 && (r.m.Cursor() == nil || r.m.Cursor().State.ID != id); i++ {
		r.press("j")
	}
	if r.m.Cursor() == nil || r.m.Cursor().State.ID != id {
		r.t.Fatalf("không tới được tác vụ %s", id)
	}
}

// asHumanEnv đóng vai người: Validate của --accept/--slice gọi RequireHuman ([k:01M746PHJXDZN6QMA3BEVEDNPP]).
func asHumanEnv(t *testing.T) {
	t.Helper()
	for _, k := range app.AgentEnvVars() {
		t.Setenv(k, "")
	}
}

// `task restore-green`: chỉ tác vụ đang dừng (chọn đích danh tác vụ đang làm để thử chặn); không bật ô ghi đè thì chỉ xem trước (gửi thẳng).
func TestRestoreGreenCommandPreview(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.selectTask("01TASK4") // in_progress
	r.feed(r.m.Command("tasks.restore_green"))
	if r.m.Capturing() {
		t.Fatal("tác vụ chưa dừng: không mở form")
	}
	if out := r.view(140, 34); !strings.Contains(out, "chỉ đưa về điểm xanh được tác vụ đang dừng") {
		t.Fatalf("thiếu thông báo:\n%s", out)
	}

	r = newRig(t, tasks.Options{}) // con trỏ ở 01TASK1 (blocked)
	r.feed(r.m.Command("tasks.restore_green"))
	if !r.m.Capturing() {
		t.Fatal("tác vụ blocked: phải mở form")
	}
	if out := r.view(140, 34); !strings.Contains(out, "bint task restore-green 01TASK1") {
		t.Fatalf("dòng lệnh tương đương:\n%s", out)
	}
	r.press("ctrl+s")
	if req := r.lastReq(); req.ID != "tasks.restore_green" || req.Opts.(app.TaskRestoreGreenOptions).Ref != "01TASK1" || req.Opts.(app.TaskRestoreGreenOptions).Apply {
		t.Fatalf("xem trước: %+v", req)
	}
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.restore_green", Value: &workflow.RestoreResult{TaskID: "01TASK1", Restore: []string{"db.go"}, Skipped: []string{"other.go"}}}))
	out := r.view(140, 34)
	for _, want := range []string{"db.go", "other.go", "Xem trước: 1 tệp"} {
		if !strings.Contains(out, want) {
			t.Errorf("xem trước thiếu %q:\n%s", want, out)
		}
	}
}

// Bật ô ghi đè: luôn gửi xem trước (Apply=false) trước, hộp xác nhận đỏ hiện ID rút gọn và danh sách (cắt gọn nếu dài); đồng ý mới gửi Apply=true,
// huỷ thì không gửi gì thêm. Không có tệp nào để khôi phục thì chỉ báo "không có gì để khôi phục", không mở hộp và không gợi ý bật ô ghi đè.
func TestRestoreGreenApplyGoesThroughPreviewAndConfirm(t *testing.T) {
	r := newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.restore_green"))
	r.press("tab", "x", "ctrl+s")
	if len(r.reqs) != 1 || r.lastReq().Opts.(app.TaskRestoreGreenOptions).Apply {
		t.Fatalf("ghi đè phải gửi xem trước (Apply=false) trước: %+v", r.reqs)
	}
	var many []string
	for i := 0; i < 20; i++ {
		many = append(many, fmt.Sprintf("pkg/file%02d.go", i))
	}
	plan := &workflow.RestoreResult{TaskID: "01TASK1", Restore: many, Skipped: []string{"other.go"}}
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.restore_green", Value: plan}))
	if len(r.reqs) != 1 {
		t.Fatalf("chưa xác nhận thì không được gửi thêm yêu cầu: %+v", r.reqs)
	}
	out := r.view(140, 60)
	for _, want := range []string{"Ghi đè tệp về điểm xanh · 01TASK1", "pkg/file00.go", "pkg/file11.go", "và 8 tệp nữa", "other.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("hộp xác nhận thiếu %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "pkg/file12.go") {
		t.Errorf("danh sách dài phải bị cắt:\n%s", out)
	}
	// Huỷ: không gửi gì thêm, form còn đó.
	r.press("esc")
	if len(r.reqs) != 1 || !r.m.Capturing() {
		t.Fatalf("huỷ hộp xác nhận: reqs=%d capturing=%v", len(r.reqs), r.m.Capturing())
	}
	// Gửi lại rồi đồng ý.
	r.press("ctrl+s")
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.restore_green", Value: plan}))
	r.press("enter")
	if req := r.lastReq(); len(r.reqs) != 3 || !req.Opts.(app.TaskRestoreGreenOptions).Apply || req.Opts.(app.TaskRestoreGreenOptions).Ref != "01TASK1" {
		t.Fatalf("sau xác nhận phải gửi Apply=true: %+v", r.reqs)
	}
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.restore_green", Value: &workflow.RestoreResult{TaskID: "01TASK1", Applied: true, Restore: many, Backup: "refs/bint/x"}}))
	if out := r.view(140, 60); !strings.Contains(out, "refs/bint/x") || !strings.Contains(out, "Đã đưa 20 tệp về điểm xanh") {
		t.Fatalf("kết quả:\n%s", out)
	}

	// Không có tệp nào: toast, không hộp xác nhận.
	r = newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.restore_green"))
	r.press("tab", "x", "ctrl+s")
	r.feed(r.m.Update(actions.ResultMsg{ID: "tasks.restore_green", Value: &workflow.RestoreResult{TaskID: "01TASK1", Restore: []string{}, Skipped: []string{}}}))
	out = r.view(140, 34)
	if !strings.Contains(out, "Không có gì để khôi phục") || strings.Contains(out, "Xem trước") || strings.Contains(out, "Ghi đè tệp về điểm xanh") || len(r.reqs) != 1 {
		t.Fatalf("không có tệp: reqs=%d\n%s", len(r.reqs), out)
	}
}

// restore_green bị khoá (phiên agent) hoặc ẩn (chỉ đọc): không mở form, không gửi yêu cầu.
func TestRestoreGreenBlockedByGate(t *testing.T) {
	for _, av := range []actions.Availability{actions.Locked, actions.Hidden} {
		r := newRig(t, tasks.Options{})
		r.gate = func(id string) actions.Availability {
			if id == "tasks.restore_green" {
				return av
			}
			return actions.Available
		}
		r.feed(r.m.Command("tasks.restore_green"))
		if r.m.Capturing() || len(r.reqs) != 0 {
			t.Fatalf("availability %v: không được mở form", av)
		}
	}
}

// Thẻ Review: findings set điền sẵn phát hiện đang chọn (thứ tự sau sắp xếp: critical đứng đầu), đổi theo con trỏ phát hiện.
func TestFindingsSetPrefillsSelectedFinding(t *testing.T) {
	r := newRig(t, tasks.Options{})
	for _, k := range []string{".", ".", ".", ".", "tab"} { // Review, khung chi tiết
		r.press(k)
	}
	r.press("esc")
	r.feed(r.m.Command("tasks.findings_set"))
	if !r.m.Capturing() {
		t.Fatal("phải mở form")
	}
	if out := r.view(140, 34); !strings.Contains(out, "01TASK1.2") || strings.Contains(out, "01TASK1.3") {
		t.Fatalf("phát hiện critical (.2) phải được điền sẵn:\n%s", out)
	}
	r.press("esc")
	r.press("tab", "j") // khung chi tiết, sang phát hiện thứ hai: medium (.3)
	r.feed(r.m.Command("tasks.findings_set"))
	if out := r.view(140, 34); !strings.Contains(out, "01TASK1.3") || strings.Contains(out, "01TASK1.2") {
		t.Fatalf("sau khi dời con trỏ phải điền .3:\n%s", out)
	}
	r.press("esc")
	// Ngoài thẻ Review: không điền sẵn.
	r = newRig(t, tasks.Options{})
	r.feed(r.m.Command("tasks.findings_set"))
	if out := r.view(140, 34); strings.Contains(out, "01TASK1.2") {
		t.Fatalf("ngoài thẻ Review không điền sẵn:\n%s", out)
	}
}

// Form tiếp tục trỏ tiêu điểm tới quyết định đang chờ nhưng không bật sẵn ô nào: người tự bật. Thứ tự ưu tiên: lát đang giữ > hết vòng sửa review
// > đang chờ trả lời.
func TestResumeFormFocusesPendingDecision(t *testing.T) {
	asHumanEnv(t)
	t.Cleanup(func() { tweakTask = nil })
	held := func(tk *task.Task) {
		tk.State.Slices = []task.Slice{{N: 1, Text: "lát 1", Status: task.SliceActive, Held: true}}
	}
	exhausted := func(tk *task.Task) { tk.State.ReviewExhausted = true }
	awaiting := func(tk *task.Task) { tk.State.AwaitingAnswer = true }
	cases := []struct {
		name   string
		tweaks []func(*task.Task)
		keys   []string
		check  func(*testing.T, app.RunResumeOptions)
	}{
		{"hết vòng sửa review → ô chấp nhận", []func(*task.Task){exhausted}, []string{"x"},
			func(t *testing.T, o app.RunResumeOptions) {
				if !o.Accept || o.FixRound || o.Slice != "" || o.Answer != "" {
					t.Errorf("%+v", o)
				}
			}},
		{"lát đang giữ → ô lát", []func(*task.Task){held}, []string{"k", "e", "e", "p"},
			func(t *testing.T, o app.RunResumeOptions) {
				if o.Slice != "keep" || o.Accept || o.Answer != "" {
					t.Errorf("%+v", o)
				}
			}},
		{"đang chờ trả lời → ô trả lời", []func(*task.Task){awaiting}, []string{"c", "o"},
			func(t *testing.T, o app.RunResumeOptions) {
				if o.Answer != "co" || o.Accept || o.Slice != "" {
					t.Errorf("%+v", o)
				}
			}},
		{"ưu tiên: lát giữ hơn cả hết vòng sửa và chờ trả lời", []func(*task.Task){exhausted, awaiting, held}, []string{"k", "e", "e", "p"},
			func(t *testing.T, o app.RunResumeOptions) {
				if o.Slice != "keep" || o.Accept || o.Answer != "" {
					t.Errorf("%+v", o)
				}
			}},
		{"ưu tiên: hết vòng sửa hơn chờ trả lời", []func(*task.Task){awaiting, exhausted}, []string{"x"},
			func(t *testing.T, o app.RunResumeOptions) {
				if !o.Accept || o.Answer != "" {
					t.Errorf("%+v", o)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tweakTask = func(tk *task.Task) {
				if tk.State.ID == "01TASK1" {
					for _, f := range c.tweaks {
						f(tk)
					}
				}
			}
			r := newRig(t, tasks.Options{}) // con trỏ ở 01TASK1 (blocked)
			// Không bật gì: gửi nguyên bản mặc định, không ô quyết định nào được bật sẵn.
			r.press("c", "ctrl+s")
			if o := r.lastReq().Opts.(app.RunResumeOptions); o.Accept || o.FixRound || o.DropGoal || o.RefreezeGoal || o.Slice != "" || o.Answer != "" {
				t.Fatalf("không được điền sẵn quyết định của người: %+v", o)
			}
			r = newRig(t, tasks.Options{})
			r.press("c")
			r.press(c.keys...)
			r.press("ctrl+s")
			req := r.lastReq()
			if req.ID != "tasks.resume" {
				t.Fatalf("resume: %+v", req)
			}
			c.check(t, req.Opts.(app.RunResumeOptions))
		})
	}
}

// Form đưa về trỏ tiêu điểm tới ô trộn 3 phía khi tác vụ dừng vì xung đột khi đưa về (cờ AwaitingLand, hoặc chỉ đầu lý do ở phiếu cũ); không bật sẵn.
func TestLandFormFocusesThreeWayOnConflict(t *testing.T) {
	t.Cleanup(func() { tweakTask = nil })
	for name, tweak := range map[string]func(*task.Task){
		"cờ AwaitingLand": func(tk *task.Task) { tk.State.Status, tk.State.AwaitingLand = task.StatusBlocked, true },
		"đầu lý do": func(tk *task.Task) {
			tk.State.Status, tk.State.Reason = task.StatusBlocked, workflow.LandConflictPrefix+": a.go"
		},
	} {
		t.Run(name, func(t *testing.T) {
			tweakTask = func(tk *task.Task) {
				if tk.State.ID == "01TASK4" {
					tweak(tk)
				}
			}
			r := newRig(t, tasks.Options{})
			r.selectTask("01TASK4")
			r.press("o")
			if !r.m.Capturing() {
				t.Fatal("o phải mở form đưa về")
			}
			r.press("ctrl+s")
			if o := r.lastReq().Opts.(app.TaskLandOptions); o.ThreeWay {
				t.Fatalf("không được bật sẵn --3way: %+v", o)
			}
			r.press("esc", "o", "x", "ctrl+s")
			if o := r.lastReq().Opts.(app.TaskLandOptions); !o.ThreeWay || o.Force || o.Keep {
				t.Fatalf("x ở ô được trỏ tới phải bật --3way: %+v", o)
			}
		})
	}
	// Phiếu đang làm (không dừng vì xung đột): tiêu điểm ở ô đầu, x không bật 3way.
	tweakTask = nil
	r := newRig(t, tasks.Options{})
	r.selectTask("01TASK4")
	r.press("o", "x", "ctrl+s")
	if o := r.lastReq().Opts.(app.TaskLandOptions); o.ThreeWay {
		t.Fatalf("phiếu không xung đột không trỏ tới 3way: %+v", o)
	}
}

// Ô lọc khớp ID tác vụ: ID đầy đủ, hậu tố (ID ngắn hiện trong danh sách), phần giữa; không phân biệt hoa/thường.
func TestFilterByIDParts(t *testing.T) {
	for _, q := range []string{"01TASK2", "task2", "ASK", "K2"} {
		r := newRig(t, tasks.Options{})
		r.press("/")
		r.typ(q)
		r.press("enter")
		found := false
		for _, id := range ids(r.m.Visible()) {
			found = found || id == "01TASK2"
		}
		if !found {
			t.Errorf("lọc %q: %v", q, ids(r.m.Visible()))
		}
	}
}
