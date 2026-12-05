package dynrec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qxbao/bgraph"

	"bint/internal/gitrepo"
	"bint/internal/testutil"
)

// tempWT dựng worktree tạm bằng cơ chế git thật (như workflow.AddTempWorktree) và đếm số lần dựng/gỡ.
type tempWT struct {
	t               *testing.T
	repo            string
	base            string
	added, cleaned  int
	addErr          error
	lastDir, commit string
}

func (w *tempWT) add(ctx context.Context, commit string) (string, func(), error) {
	w.added++
	if w.addErr != nil {
		return "", nil, w.addErr
	}
	dir := filepath.Join(w.base, "wt"+string(rune('a'+w.added)))
	if err := gitrepo.WorktreeAddDetached(ctx, w.repo, dir, commit); err != nil {
		return "", nil, err
	}
	w.lastDir, w.commit = dir, commit
	return dir, func() {
		w.cleaned++
		_ = gitrepo.WorktreeForget(context.Background(), w.repo, dir)
		_ = os.RemoveAll(dir)
	}, nil
}

func newTempWT(t *testing.T, repo string) *tempWT {
	return &tempWT{t: t, repo: repo, base: t.TempDir()}
}

func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	ea, err1 := filepath.EvalSymlinks(a)
	eb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return strings.EqualFold(ea, eb)
}

// TestRecordIsolatedOnDirtyTree: cây chính bẩn thì ghi trong worktree tạm ở HEAD; bản ghi vào kho dùng chung, cây chính không bị đụng, worktree
// tạm được gỡ.
func TestRecordIsolatedOnDirtyTree(t *testing.T) {
	repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
	head, err := gitrepo.Run(context.Background(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	write(t, repo, "a.txt", "người dùng đang sửa\n") // cây chính bẩn
	write(t, repo, "bgraph.toml", "[dynamic_layer]\necosystems = [\"go\"]\n")
	state := t.TempDir()
	wt := newTempWT(t, repo)
	var sawRoot, sawA, sawRules string
	var inWT bool
	res, err := Record(context.Background(), Options{Root: repo, StateDir: state, Eco: []string{"go"}, Worktree: wt.add,
		record: func(_ context.Context, ix *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			sawRoot = ix.Root()
			// So khi thư mục còn tồn tại: sau khi gỡ, EvalSymlinks không chuẩn hoá được tên ngắn 8.3 (RUNNER~1) của Windows.
			inWT = sameDir(t, sawRoot, wt.lastDir)
			b, _ := os.ReadFile(filepath.Join(ix.Root(), "a.txt"))
			sawA = string(b)
			b, _ = os.ReadFile(filepath.Join(ix.Root(), "bgraph.toml"))
			sawRules = string(b)
			write(t, filepath.Dir(o.Out), filepath.Base(o.Out), recordLine("u"))
			return bgraph.RecordSummary{Ecos: []string{"go"}, Recorded: 1}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if wt.added != 1 || wt.cleaned != 1 {
		t.Errorf("worktree dựng %d, gỡ %d, muốn 1/1", wt.added, wt.cleaned)
	}
	if _, serr := os.Stat(wt.lastDir); !os.IsNotExist(serr) {
		t.Errorf("thư mục worktree tạm còn đó (err=%v)", serr)
	}
	if !inWT {
		t.Errorf("ghi ở %q, muốn worktree tạm %q", sawRoot, wt.lastDir)
	}
	// Checkout do Bint gọi có thể ra CRLF trên Windows (autocrlf của máy); test chỉ cần nội dung HEAD, không phải nội dung đang sửa.
	if strings.ReplaceAll(sawA, "\r\n", "\n") != "a\n" {
		t.Errorf("worktree phải ở nội dung HEAD, thấy %q", sawA)
	}
	if !strings.Contains(sawRules, "dynamic_layer") {
		t.Errorf("bgraph.toml chưa theo dõi phải được chép vào worktree, thấy %q", sawRules)
	}
	if !res.Isolated || res.Commit != strings.TrimSpace(head) || wt.commit != strings.TrimSpace(head) {
		t.Errorf("Isolated=%v Commit=%q worktree ở %q, muốn HEAD %q", res.Isolated, res.Commit, wt.commit, head)
	}
	got, rerr := os.ReadFile(storePath(state, "go"))
	if rerr != nil || !strings.Contains(string(got), `"unit":"u"`) {
		t.Fatalf("bản ghi chưa vào kho dùng chung: %q %v", got, rerr)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(b) != "người dùng đang sửa\n" {
		t.Errorf("cây chính bị đụng tới: %q", b)
	}
}

// TestRecordInPlaceOnCleanTree: cây sạch giữ cách cũ, không dựng worktree.
func TestRecordInPlaceOnCleanTree(t *testing.T) {
	repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
	state := t.TempDir()
	wt := newTempWT(t, repo)
	var sawRoot string
	res, err := Record(context.Background(), Options{Root: repo, StateDir: state, Eco: []string{"go"}, Worktree: wt.add,
		record: func(_ context.Context, ix *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			sawRoot = ix.Root()
			write(t, filepath.Dir(o.Out), filepath.Base(o.Out), recordLine("u"))
			return bgraph.RecordSummary{Ecos: []string{"go"}, Recorded: 1}, nil
		}})
	if err != nil || wt.added != 0 || res.Isolated {
		t.Fatalf("err=%v worktree dựng %d isolated=%v", err, wt.added, res.Isolated)
	}
	if !sameDir(t, sawRoot, repo) {
		t.Errorf("ghi ở %q, muốn %q", sawRoot, repo)
	}
}

// TestRecordIsolatedCleansUpOnFailure: worktree tạm gỡ cả khi record lỗi, khi ctx bị huỷ, và khi test sửa worktree (ErrIsolatedChanged, không
// phải ErrMoved nên RecordFollowing không lặp lại vô ích).
func TestRecordIsolatedCleansUpOnFailure(t *testing.T) {
	run := func(t *testing.T, rec recordFunc, ctx context.Context) (*tempWT, string, error) {
		repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
		write(t, repo, "a.txt", "sửa\n")
		state := t.TempDir()
		wt := newTempWT(t, repo)
		_, err := Record(ctx, Options{Root: repo, StateDir: state, Eco: []string{"go"}, Worktree: wt.add, record: rec})
		got, _ := os.ReadFile(storePath(state, "go"))
		return wt, string(got), err
	}
	boom := errors.New("boom")
	t.Run("record lỗi", func(t *testing.T) {
		wt, _, err := run(t, func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			return bgraph.RecordSummary{}, boom
		}, context.Background())
		if !errors.Is(err, boom) || wt.added != 1 || wt.cleaned != 1 {
			t.Fatalf("err=%v dựng %d gỡ %d", err, wt.added, wt.cleaned)
		}
		if _, serr := os.Stat(wt.lastDir); !os.IsNotExist(serr) {
			t.Errorf("thư mục còn đó (err=%v)", serr)
		}
	})
	t.Run("ctx bị huỷ", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		wt, _, err := run(t, func(ctx context.Context, _ *bgraph.Index, _ bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			cancel()
			return bgraph.RecordSummary{}, ctx.Err()
		}, ctx)
		if err == nil || wt.added != 1 || wt.cleaned != 1 {
			t.Fatalf("err=%v dựng %d gỡ %d", err, wt.added, wt.cleaned)
		}
		if _, serr := os.Stat(wt.lastDir); !os.IsNotExist(serr) {
			t.Errorf("thư mục còn đó (err=%v)", serr)
		}
	})
	t.Run("test sửa worktree", func(t *testing.T) {
		wt, got, err := run(t, func(_ context.Context, ix *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			write(t, filepath.Dir(o.Out), filepath.Base(o.Out), recordLine("u"))
			write(t, ix.Root(), "sinh-ra.txt", "x")
			return bgraph.RecordSummary{Ecos: []string{"go"}, Recorded: 1}, nil
		}, context.Background())
		if !errors.Is(err, ErrIsolatedChanged) || errors.Is(err, ErrMoved) || got != "" {
			t.Fatalf("err=%v kho=%q", err, got)
		}
		if wt.added != 1 || wt.cleaned != 1 {
			t.Errorf("dựng %d gỡ %d", wt.added, wt.cleaned)
		}
		// Finish ghi cooldown lỗi, không "moved" (không làm lại ngay).
		state := t.TempDir()
		Finish(state, "A", Result{Ran: true}, err)
		if m := readMarker(state); !strings.HasPrefix(m.Result, "error") {
			t.Errorf("marker = %+v", m)
		}
	})
	t.Run("không dựng được worktree", func(t *testing.T) {
		repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
		write(t, repo, "a.txt", "sửa\n")
		wt := newTempWT(t, repo)
		wt.addErr = boom
		_, err := Record(context.Background(), Options{Root: repo, StateDir: t.TempDir(), Eco: []string{"go"}, Worktree: wt.add,
			record: func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error) {
				t.Error("không được ghi khi không có worktree")
				return bgraph.RecordSummary{}, nil
			}})
		if !errors.Is(err, boom) || errors.Is(err, ErrDirty) {
			t.Fatalf("err=%v", err)
		}
	})
}

// TestRecordIfStaleSkipsWorktreeWhenNothingStale: không có gì cần ghi thì không dựng worktree (đắt trên repo lớn).
func TestRecordIfStaleSkipsWorktreeWhenNothingStale(t *testing.T) {
	repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
	write(t, repo, "a.txt", "sửa\n")
	wt := newTempWT(t, repo)
	res, err := Record(context.Background(), Options{Root: repo, StateDir: t.TempDir(), IfStale: true, Worktree: wt.add,
		record: func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			t.Error("không có đơn vị test nào để ghi")
			return bgraph.RecordSummary{}, nil
		}})
	if err != nil || res.Ran || wt.added != 0 {
		t.Fatalf("err=%v ran=%v dựng %d", err, res.Ran, wt.added)
	}
}

// TestRecordAllowDirtyDoesNotIsolate: --allow-dirty ghi chính cây đang sửa.
func TestRecordAllowDirtyDoesNotIsolate(t *testing.T) {
	repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
	write(t, repo, "a.txt", "sửa\n")
	wt := newTempWT(t, repo)
	_, err := Record(context.Background(), Options{Root: repo, StateDir: t.TempDir(), Eco: []string{"go"}, AllowDirty: true, Worktree: wt.add,
		record: func(_ context.Context, ix *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
			write(t, filepath.Dir(o.Out), filepath.Base(o.Out), recordLine("u"))
			return bgraph.RecordSummary{Ecos: []string{"go"}, Recorded: 1}, nil
		}})
	if err != nil || wt.added != 0 {
		t.Fatalf("err=%v dựng %d", err, wt.added)
	}
}

// TestRecordIsolatedRealGoUsableInMainTree: bgraph thật ghi một repo Go ở worktree tạm khi cây chính bẩn, và bản ghi dùng được ở cây chính
// (khoá theo đường dẫn tương đối và blob OID, không theo thư mục checkout).
func TestRecordIsolatedRealGoUsableInMainTree(t *testing.T) {
	if testing.Short() {
		t.Skip("chạy go test -cover thật")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("không có go")
	}
	repo := testutil.NewRepo(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.21\n",
		"a/a.go":      "package a\n\nfunc Add(x, y int) int { return x + y }\n",
		"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n",
		"b/b.go":      "package b\n\nfunc Neg(x int) int { return -x }\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestNeg(t *testing.T) {\n\tif Neg(1) != -1 {\n\t\tt.Fatal(\"neg\")\n\t}\n}\n",
		".gitignore":  "ignored/\n",
	})
	write(t, repo, "bgraph.toml", "[dynamic_layer]\necosystems = [\"go\"]\n") // chưa theo dõi: riêng máy
	write(t, repo, "a/a.go", "package a\n\nfunc Add(x, y int) int { return y + x } // người dùng đang sửa\n")
	ctx := context.Background()
	state := t.TempDir()
	wt := newTempWT(t, repo)
	res, err := Record(ctx, Options{Root: repo, StateDir: state, Eco: []string{"go"}, Worktree: wt.add, Jobs: 2})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if !res.Isolated || res.Summary.Complete == 0 || wt.cleaned != 1 {
		t.Fatalf("isolated=%v summary=%+v cleaned=%d", res.Isolated, res.Summary, wt.cleaned)
	}
	sts, err := Status(ctx, repo, state, []string{"go"}, Runners{})
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status: %v %v", sts, err)
	}
	if st := sts[0]; st.Usable == 0 || st.Usable != st.CurrentEnv || st.Stale {
		t.Errorf("bản ghi ghi ở worktree tạm phải dùng được ở cây chính: %+v", st)
	}
}

// TestRecordIsolatesOnlyGo: hệ không phải Go (ghi lại cả bộ) giữ cách cũ khi cây bẩn: không dựng worktree, bgraph từ chối (ErrDirty).
func TestRecordIsolatesOnlyGo(t *testing.T) {
	for _, ecos := range [][]string{{"node"}, {"go", "python"}, nil} {
		repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
		write(t, repo, "a.txt", "sửa\n")
		wt := newTempWT(t, repo)
		_, err := Record(context.Background(), Options{Root: repo, StateDir: t.TempDir(), Eco: ecos, Worktree: wt.add,
			record: func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error) {
				return bgraph.RecordSummary{}, errors.New("the working tree differs from HEAD (1 files, e.g. a.txt)")
			}})
		if !errors.Is(err, ErrDirty) || wt.added != 0 {
			t.Errorf("eco=%v: err=%v dựng %d, muốn ErrDirty và không dựng", ecos, err, wt.added)
		}
	}
}

// TestRecordSweepsOrphansBeforeAdd: dọn worktree mồ côi (khi đã giữ khoá) trước khi dựng cái mới, và không dọn khi không dựng.
func TestRecordSweepsOrphansBeforeAdd(t *testing.T) {
	var order []string
	run := func(repo string, dirty bool) {
		if dirty {
			write(t, repo, "a.txt", "sửa\n")
		}
		wt := newTempWT(t, repo)
		_, err := Record(context.Background(), Options{Root: repo, StateDir: t.TempDir(), Eco: []string{"go"},
			Worktree: func(ctx context.Context, c string) (string, func(), error) {
				order = append(order, "add")
				return wt.add(ctx, c)
			},
			SweepWorktrees: func(context.Context) { order = append(order, "sweep") },
			record: func(context.Context, *bgraph.Index, bgraph.RecordOptions) (bgraph.RecordSummary, error) {
				order = append(order, "record")
				return bgraph.RecordSummary{}, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
	}
	run(testutil.NewRepo(t, map[string]string{"a.txt": "a\n"}), true)
	if got := strings.Join(order, ","); got != "sweep,add,record" {
		t.Errorf("thứ tự = %s, muốn sweep,add,record", got)
	}
	order = nil
	run(testutil.NewRepo(t, map[string]string{"a.txt": "a\n"}), false)
	if got := strings.Join(order, ","); got != "record" {
		t.Errorf("cây sạch: thứ tự = %s, muốn record (không dọn, không dựng)", got)
	}
}

// TestMergeResultKeepsIsolatedCommit: vòng sau ghi tại chỗ không xoá HEAD của vòng cô lập trước, ở cả hai thứ tự và khi vòng sau không ghi.
func TestMergeResultKeepsIsolatedCommit(t *testing.T) {
	iso := Result{Ran: true, Isolated: true, Commit: "C1"}
	plain := Result{Ran: true}
	skipped := Result{}
	if got := mergeResult(iso, plain); !got.Isolated || got.Commit != "C1" {
		t.Errorf("cô lập rồi tại chỗ: %+v", got)
	}
	if got := mergeResult(iso, skipped); !got.Isolated || got.Commit != "C1" || !got.Ran {
		t.Errorf("cô lập rồi không ghi: %+v", got)
	}
	if got := mergeResult(plain, iso); !got.Isolated || got.Commit != "C1" {
		t.Errorf("tại chỗ rồi cô lập: %+v", got)
	}
	if got := mergeResult(iso, Result{Ran: true, Isolated: true, Commit: "C2"}); got.Commit != "C2" {
		t.Errorf("hai vòng cô lập lấy vòng sau: %+v", got)
	}
}
