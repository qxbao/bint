package workflow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"bint/internal/affected"
	"bint/internal/config"
	"bint/internal/testutil"
)

func TestRefreshEcos(t *testing.T) {
	cases := []struct {
		name      string
		mode      string
		noRecords []string
		recorded  []string
		want      []string
		wantOK    bool
	}{
		// on: không lọc theo cảnh báo hay tệp bản ghi, tiến trình con tự xét mọi hệ sinh thái.
		{"on, không có gì", "on", nil, nil, nil, true},
		{"on, có bản ghi", "on", []string{"go"}, []string{"node"}, nil, true},
		{"auto, không biết lớp dynamic bật", "", nil, nil, nil, false},
		{"auto, bgraph báo no records", "auto", []string{"go"}, nil, []string{"go"}, true},
		// Đã ghi một lần: bgraph không còn báo no records, chỉ tệp bản ghi cho biết.
		{"auto, chỉ có tệp bản ghi", "", nil, []string{"go", "node"}, []string{"go", "node"}, true},
		{"auto, hợp không trùng", "auto", []string{"python", "go"}, []string{"go", "node"}, []string{"python", "go", "node"}, true},
	}
	for _, c := range cases {
		got, ok := refreshEcos(c.mode, c.noRecords, c.recorded)
		if ok != c.wantOK || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: refreshEcos = %v, %v; muốn %v, %v", c.name, got, ok, c.want, c.wantOK)
		}
	}
}

func TestNoRecordEcos(t *testing.T) {
	sel := affected.Selection{Warnings: []affected.Widening{
		{Reason: "dynamic_skipped", Detail: "go: no records (run `bgraph record --eco go`)"},
		{Reason: "dynamic_skipped", Detail: "node: environment fingerprint: x"},
		{Reason: "other", Detail: "python: no records"},
		{Reason: "dynamic_skipped", Detail: "jvm: no records"},
	}}
	if got, want := noRecordEcos(sel), []string{"go", "jvm"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("noRecordEcos = %v, muốn %v", got, want)
	}
}

// TestAfterCommitPlan: nhánh dynamic=on/auto/off của RefreshDynamicAfterCommit (phần quyết định, không tách tiến trình).
func TestAfterCommitPlan(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t, nil)
	head := testutil.Git(t, repo, "rev-parse", "HEAD")
	// tasksDir = <state>/runtime/tasks nên thư mục bgraph là <state>/bgraph.
	state := t.TempDir()
	tasksDir := filepath.Join(state, "runtime", "tasks")
	bg := filepath.Join(state, "bgraph")
	cfg := func(dynamic, record string) *config.Config {
		c := config.Default()
		c.Workflow.Verify.Dynamic, c.Workflow.Verify.DynamicRecord = dynamic, record
		return &c
	}

	// on: ecos rỗng kể cả khi không có tệp bản ghi nào, và kể cả khi có (không lọc).
	for _, withRecords := range []bool{false, true} {
		if withRecords {
			if err := os.MkdirAll(filepath.Join(bg, "dynamic"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bg, "dynamic", "go.jsonl"), []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		p, ok := afterCommitPlan(ctx, cfg("on", ""), tasksDir, repo)
		if !ok || len(p.ecos) != 0 || p.head != head || p.stateDir != bg || !samePathTest(t, p.main, repo) {
			t.Errorf("on (records=%v): plan = %+v, ok=%v", withRecords, p, ok)
		}
	}
	// auto: có tệp bản ghi go.jsonl (ở vòng trên) thì xét go.
	for _, mode := range []string{"", "auto"} {
		p, ok := afterCommitPlan(ctx, cfg(mode, "auto"), tasksDir, repo)
		if !ok || !reflect.DeepEqual(p.ecos, []string{"go"}) {
			t.Errorf("auto %q: plan = %+v, ok=%v", mode, p, ok)
		}
	}
	// auto mà chưa có bản ghi nào: không làm gì.
	if err := os.Remove(filepath.Join(bg, "dynamic", "go.jsonl")); err != nil {
		t.Fatal(err)
	}
	if p, ok := afterCommitPlan(ctx, cfg("auto", ""), tasksDir, repo); ok {
		t.Errorf("auto không có bản ghi: plan = %+v", p)
	}
	// off ở một trong hai khoá, hoặc thiếu đầu vào.
	if _, ok := afterCommitPlan(ctx, cfg("off", ""), tasksDir, repo); ok {
		t.Error("dynamic=off phải bỏ")
	}
	if _, ok := afterCommitPlan(ctx, cfg("on", "off"), tasksDir, repo); ok {
		t.Error("dynamic_record=off phải bỏ")
	}
	if _, ok := afterCommitPlan(ctx, nil, tasksDir, repo); ok {
		t.Error("cfg nil phải bỏ")
	}
	if _, ok := afterCommitPlan(ctx, cfg("on", ""), "", repo); ok {
		t.Error("tasksDir rỗng phải bỏ")
	}
	if _, ok := afterCommitPlan(ctx, cfg("on", ""), tasksDir, t.TempDir()); ok {
		t.Error("không phải repo phải bỏ")
	}
}

// samePathTest so hai thư mục theo tệp thật (os.SameFile): trên Windows TempDir có thể ra tên ngắn 8.3 (RUNNER~1) còn git trả tên dài.
func samePathTest(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
