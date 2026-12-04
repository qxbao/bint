package dynrec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qxbao/bgraph"

	"bint/internal/testutil"
)

// backdate đặt mtime về quá khứ để lần ghi trong test chắc chắn đổi mtime dù đồng hồ hệ tệp thô.
func backdate(t *testing.T, repo string, names ...string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, n := range names {
		if err := os.Chtimes(filepath.Join(repo, filepath.FromSlash(n)), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func depLine(eco, unit, dep, more string) string {
	return `{"eco":"` + eco + `","unit":"` + unit + `","collector":"c","env":"e","deps":{"` + dep + `":"1"},"complete":true,"pass":true,"recorded":"2026-01-01T00:00:00Z"` + more + "}\n"
}

// record chạy Record với bgraph giả: nối lines vào tệp tạm rồi gọi during.
func fakeRun(t *testing.T, repo, eco, lines string, during func()) (Result, string, error) {
	t.Helper()
	state := t.TempDir()
	res, err := Record(context.Background(), Options{Root: repo, StateDir: state, Eco: []string{eco},
		record: func(_ context.Context, _ *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			write(t, filepath.Dir(o.Out), filepath.Base(o.Out), lines)
			during()
			return bgraph.RecordSummary{Ecos: []string{eco}, Recorded: strings.Count(lines, "\n")}, nil
		}})
	got, _ := os.ReadFile(storePath(state, eco))
	return res, string(got), err
}

func TestRecordDetectsEditThenRevert(t *testing.T) {
	repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
	backdate(t, repo, "a.txt")
	_, got, err := fakeRun(t, repo, "go", depLine("go", "u", "a.txt", ""), func() {
		write(t, repo, "a.txt", "b\n")
		write(t, repo, "a.txt", "a\n")
	})
	if !errors.Is(err, ErrMoved) || got != "" {
		t.Fatalf("err=%v kho=%q", err, got)
	}
}

// TestRecordKeepsUntouchedRecords: commit giữa chừng chỉ bỏ bản ghi chạm tệp đã đổi.
func TestRecordKeepsUntouchedRecords(t *testing.T) {
	files := map[string]string{"a/a.go": "package a\n", "b/b.go": "package b\n", "c/c.go": "package c\n", "d/d.go": "package d\n"}
	lines := depLine("go", "hit", "a/a.go", "") + depLine("go", "untouched", "b/b.go", "") +
		depLine("go", "newfile", "c/c.go", "") + depLine("go", "closure", "b/b.go", `,"dirs":["d"]`)
	commit := func(t *testing.T, repo string, change map[string]string) func() {
		return func() {
			for n, body := range change {
				write(t, repo, n, body)
			}
			testutil.Git(t, repo, "add", "-A")
			testutil.Git(t, repo, "commit", "-q", "-m", "x")
		}
	}
	t.Run("lọc theo phụ thuộc", func(t *testing.T) {
		repo := testutil.NewRepo(t, files)
		backdate(t, repo, "a/a.go", "b/b.go", "c/c.go", "d/d.go")
		res, got, err := fakeRun(t, repo, "go", lines, commit(t, repo, map[string]string{"a/a.go": "package a // 2\n", "c/new.go": "package c\n", "d/d.go": "package d // 2\n"}))
		if !errors.Is(err, ErrMoved) || res.Summary.Recorded != 1 || !strings.Contains(got, `"untouched"`) || strings.Count(got, "\n") != 1 {
			t.Fatalf("err=%v recorded=%d kho=%q", err, res.Summary.Recorded, got)
		}
	})
	t.Run("đổi manifest: bỏ hết", func(t *testing.T) {
		repo := testutil.NewRepo(t, files)
		res, got, err := fakeRun(t, repo, "go", lines, commit(t, repo, map[string]string{"go.mod": "module x\n"}))
		if !errors.Is(err, ErrMoved) || got != "" || res.Summary.Recorded != 0 {
			t.Fatalf("err=%v kho=%q", err, got)
		}
	})
	t.Run("hệ biên dịch cả bộ: bỏ hết", func(t *testing.T) {
		repo := testutil.NewRepo(t, files)
		_, got, err := fakeRun(t, repo, "jvm", depLine("jvm", "u", "b/b.go", ""), commit(t, repo, map[string]string{"z.txt": "z"}))
		if !errors.Is(err, ErrMoved) || got != "" {
			t.Fatalf("err=%v kho=%q", err, got)
		}
	})
}

func TestQuietWaiter(t *testing.T) {
	type obs struct {
		key   string
		clean bool
	}
	wait := func(w *quietWaiter, seq []obs) (bool, int) {
		i, sleeps := 0, 0
		w.probe = func(context.Context) (string, bool) {
			o := seq[min(i, len(seq)-1)]
			i++
			return o.key, o.clean
		}
		w.sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
		return w.wait(context.Background()), sleeps
	}
	// bẩn, sạch, HEAD đổi, đứng yên.
	w := &quietWaiter{poll: time.Second, left: time.Minute}
	if ok, n := wait(w, []obs{{"A", false}, {"A", true}, {"B", true}, {"B", true}}); !ok || n != 3 {
		t.Errorf("ok=%v sleeps=%d", ok, n)
	}
	// Hạn chờ tính chung cho mọi lần gọi.
	w = &quietWaiter{poll: time.Second, left: 3 * time.Second}
	if ok, n := wait(w, []obs{{"A", false}}); ok || n != 3 {
		t.Errorf("hết hạn: ok=%v sleeps=%d", ok, n)
	}
	if ok, n := wait(w, []obs{{"A", true}}); ok || n != 0 {
		t.Errorf("hết hạn rồi: ok=%v sleeps=%d", ok, n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w = &quietWaiter{poll: time.Hour, left: time.Hour, probe: func(context.Context) (string, bool) { return "A", true }, sleep: sleepCtx}
	if w.wait(ctx) {
		t.Error("ctx huỷ phải dừng")
	}
}

// TestRecordFollowingRetriesDirty: cây bẩn lúc bắt đầu vòng cũng được làm lại sau khi chờ cây sạch.
func TestRecordFollowingRetriesDirty(t *testing.T) {
	calls := 0
	_, _, err := RecordFollowing(context.Background(), "A", 5,
		func(context.Context) (Result, error) {
			calls++
			if calls == 1 {
				return Result{Ran: true}, ErrDirty
			}
			return Result{Ran: true}, nil
		},
		func(context.Context) string { return "A" },
		func(context.Context) bool { return true })
	if err != nil || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

// TestOpenLogKeepsRunningOwnerOutput: lượt tách thứ hai không cắt nhật ký của lượt đang chạy; tệp quá lớn thì xoay.
func TestOpenLogKeepsRunningOwnerOutput(t *testing.T) {
	state := t.TempDir()
	put := func(s string) {
		f, err := openLog(state)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	put("một\n")
	put("hai\n")
	if b, _ := os.ReadFile(logPath(state)); string(b) != "một\nhai\n" {
		t.Fatalf("log = %q", b)
	}
	put(strings.Repeat("x", maxLog))
	put("mới\n")
	if b, _ := os.ReadFile(logPath(state)); string(b) != "mới\n" {
		t.Fatalf("sau xoay: %d byte", len(b))
	}
	if _, err := os.Stat(logPath(state) + ".1"); err != nil {
		t.Fatal(err)
	}
}
