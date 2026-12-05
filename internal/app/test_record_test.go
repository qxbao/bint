package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bint/internal/dynrec"
	"bint/internal/gitrepo"
	"bint/internal/state"
	"bint/internal/testutil"
)

func recordWS(t *testing.T, repo string, initialized bool) *Workspace {
	t.Helper()
	root := t.TempDir()
	p := state.Paths{Root: root, Runtime: filepath.Join(root, "runtime"), RepoInfo: filepath.Join(root, "repo.json")}
	if initialized {
		if err := os.WriteFile(p.RepoInfo, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Workspace{Repo: gitrepo.Repo{Toplevel: repo}, Paths: p}
}

// TestRecordOptionsWorktreeWiring: worktree tạm (và dọn mồ côi) chỉ có khi dự án đã bint init và không --allow-dirty.
func TestRecordOptionsWorktreeWiring(t *testing.T) {
	repo := testutil.NewRepo(t, nil)
	cases := []struct {
		name        string
		initialized bool
		allowDirty  bool
		want        bool
	}{
		{"đã init", true, false, true},
		{"chưa init", false, false, false},
		{"allow-dirty", true, true, false},
	}
	for _, c := range cases {
		opt := recordOptions(recordWS(t, repo, c.initialized), "state", TestRecordOptions{AllowDirty: c.allowDirty, IfStale: true}, 2)
		if (opt.Worktree != nil) != c.want || (opt.SweepWorktrees != nil) != c.want {
			t.Errorf("%s: Worktree=%v Sweep=%v, muốn %v", c.name, opt.Worktree != nil, opt.SweepWorktrees != nil, c.want)
		}
		if opt.Root != repo || opt.StateDir != "state" || opt.Jobs != 2 || !opt.IfStale || opt.AllowDirty != c.allowDirty {
			t.Errorf("%s: opt = %+v", c.name, opt)
		}
	}
}

// TestRecordOptionsWorktreeRoundTrip: hook dựng được worktree tạm tiền tố dr từ repo thật; Sweep gỡ cái mồ côi, hàm gỡ xoá thư mục.
func TestRecordOptionsWorktreeRoundTrip(t *testing.T) {
	repo := testutil.NewRepo(t, nil)
	opt := recordOptions(recordWS(t, repo, true), "state", TestRecordOptions{}, 0)
	ctx := context.Background()
	wt, cleanup, err := opt.Worktree(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(wt), recordWorktreePrefix) {
		t.Errorf("thư mục %s thiếu tiền tố %q", wt, recordWorktreePrefix)
	}
	if _, err := os.Stat(filepath.Join(wt, "README.md")); err != nil {
		t.Errorf("worktree phải có nội dung HEAD: %v", err)
	}
	opt.SweepWorktrees(ctx) // lượt trước chết: cái này thành mồ côi
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("Sweep chưa gỡ %s (err=%v)", wt, err)
	}
	cleanup() // gọi sau Sweep không được lỗi
	wt2, cleanup2, err := opt.Worktree(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	cleanup2()
	if _, err := os.Stat(wt2); !os.IsNotExist(err) {
		t.Errorf("hàm gỡ chưa xoá %s (err=%v)", wt2, err)
	}
}

func TestFormatRecordSummaryIsolatedLine(t *testing.T) {
	r := dynrec.Result{Ran: true}
	if s := FormatRecordSummary(r); strings.Contains(s, "worktree tạm") {
		t.Errorf("ghi tại chỗ mà in dòng worktree:\n%s", s)
	}
	r.Isolated, r.Commit = true, "0123456789abcdef0123"
	s := FormatRecordSummary(r)
	if !strings.Contains(s, "ghi trong worktree tạm ở HEAD 0123456789ab (") {
		t.Errorf("thiếu dòng cô lập với commit rút gọn:\n%s", s)
	}
	if !strings.Contains(FormatRecordSummary(dynrec.Result{}), "đã mới") {
		t.Error("không ghi gì: giữ câu cũ")
	}
}

func TestRefreshNote(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	plain := refreshNote(at, "ok")
	if !strings.Contains(plain, "10:00 06/12") || !strings.Contains(plain, "(lượt trước: ok)") || strings.Contains(plain, "tự ghi tệp") {
		t.Errorf("plain = %q", plain)
	}
	bad := refreshNote(at, "error: go: "+dynrec.ErrIsolatedChanged.Error()+": HEAD hoặc cây làm việc đổi")
	if !strings.Contains(bad, "tự ghi tệp vào cây làm việc") {
		t.Errorf("lỗi worktree tạm bị đổi phải được giải thích: %q", bad)
	}
}
