package dynrec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qxbao/bgraph"

	"bint/internal/fslock"
	"bint/internal/testutil"
)

func TestDueAfterCommit(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name          string
		m             marker
		head          string
		want, wantSel bool // wantSel: kết quả của due (đường lần chọn test)
	}{
		{"chưa có marker", marker{}, "B", true, true},
		{"hết cooldown", marker{RetryAfter: now.Add(-time.Second), Result: "ok", Head: "B"}, "B", true, true},
		{"ok, HEAD cũ, trong cooldown", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownOK), Result: "ok", Head: "A"}, "A", false, false},
		// Commit thứ hai trong CooldownMoved: đường lần chọn test bỏ, đường sau commit làm.
		{"ok, HEAD mới, chưa qua CooldownMoved", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownOK), Result: "ok", Head: "A"}, "B", true, false},
		{"fresh, HEAD mới", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownOK), Result: "fresh", Head: "A"}, "B", true, false},
		// Lượt trước bị bỏ vì cây bẩn: commit làm cây sạch lại thì không chờ 15 phút.
		{"dirty, HEAD mới", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownDirty), Result: "dirty", Head: "A"}, "B", true, false},
		{"dirty, cùng HEAD", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownDirty), Result: "dirty", Head: "A"}, "A", false, false},
		// Vừa tách ở HEAD A: không tách đôi cho A, nhưng commit B tới thì tách (lượt đang chạy bận khoá thì bị bỏ ở refresh).
		{"started, cùng HEAD", marker{LastRun: now.Add(-time.Second), RetryAfter: now.Add(CooldownFail), Result: "started", Head: "A"}, "A", false, false},
		{"started, HEAD mới", marker{LastRun: now.Add(-time.Second), RetryAfter: now.Add(CooldownFail), Result: "started", Head: "A"}, "B", true, false},
		// Lỗi bền không chạy lại ở mỗi commit.
		{"error, HEAD mới", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownFail), Result: "error: x", Head: "A"}, "B", false, false},
		{"không biết HEAD", marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownOK), Result: "ok", Head: "A"}, "", false, false},
	}
	for _, c := range cases {
		if got := dueAfterCommit(c.m, c.head, now); got != c.want {
			t.Errorf("%s: dueAfterCommit = %v, muốn %v", c.name, got, c.want)
		}
		if got := due(c.m, c.head, now); got != c.wantSel {
			t.Errorf("%s: due = %v, muốn %v", c.name, got, c.wantSel)
		}
	}
}

func TestRecordedEcos(t *testing.T) {
	dir := t.TempDir()
	if got := RecordedEcos(dir); got != nil {
		t.Fatalf("chưa có thư mục dynamic: %v", got)
	}
	if got := RecordedEcos(""); got != nil {
		t.Fatalf("stateDir rỗng: %v", got)
	}
	dd := filepath.Join(dir, "dynamic")
	if err := os.MkdirAll(dd, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dd, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.jsonl", "{}\n")
	write("node.jsonl", "") // rỗng: bgraph coi là chưa có bản ghi
	write("python.jsonl", "{}\n")
	write("lạ.jsonl", "{}\n") // không phải hệ sinh thái của bgraph
	write("ruby.txt", "{}\n") // sai đuôi
	if err := os.Mkdir(filepath.Join(dd, "jvm.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := RecordedEcos(dir), []string{"python", "go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RecordedEcos = %v, muốn %v", got, want)
	}
}

func TestDirtyStatus(t *testing.T) {
	cases := []struct {
		out  string
		want bool
	}{
		{"", false},
		{"?? bgraph.toml\x00", false}, // cấu hình riêng máy chưa commit: bgraph bỏ qua (localRules)
		{" M a.go\x00", true},
		{"M  a.go\x00", true},
		{"?? new.go\x00", true},
		{"?? bgraph.toml\x00 M a.go\x00", true},
		{"?? sub/bgraph.toml\x00", true},
		{" M bgraph.toml\x00", true}, // đã theo dõi mà sửa: là thay đổi
	}
	for _, c := range cases {
		if got := dirtyStatus(c.out); got != c.want {
			t.Errorf("dirtyStatus(%q) = %v, muốn %v", c.out, got, c.want)
		}
	}
}

func write(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestTreeClean: cùng tiêu chí với bgraph (Index.Record "differs from HEAD") trên repo git thật.
func TestTreeClean(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t, map[string]string{"a.go": "package a\n", ".gitignore": "ignored/\n"})
	if !TreeClean(ctx, repo) {
		t.Fatal("repo vừa commit phải sạch")
	}
	write(t, repo, "ignored/x.txt", "x")
	if !TreeClean(ctx, repo) {
		t.Error("tệp bị ignore không làm bẩn")
	}
	write(t, repo, "bgraph.toml", "[dynamic_layer]\n")
	if !TreeClean(ctx, repo) {
		t.Error("bgraph.toml chưa theo dõi không làm bẩn")
	}
	write(t, repo, "untracked.go", "package a\n")
	if TreeClean(ctx, repo) {
		t.Error("tệp chưa theo dõi (không ignore) làm bẩn")
	}
	if err := os.Remove(filepath.Join(repo, "untracked.go")); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "a.go", "package a // sửa\n")
	if TreeClean(ctx, repo) {
		t.Error("tệp theo dõi bị sửa làm bẩn")
	}
	testutil.Git(t, repo, "add", "a.go")
	if TreeClean(ctx, repo) {
		t.Error("thay đổi đã stage làm bẩn")
	}
	testutil.Git(t, repo, "commit", "-q", "-m", "sửa")
	if !TreeClean(ctx, repo) {
		t.Error("sau commit phải sạch lại")
	}
	if TreeClean(ctx, filepath.Join(t.TempDir(), "khong-co")) {
		t.Error("lỗi git: coi là bẩn")
	}
}

type spawnRec struct {
	calls [][]string
	ok    bool
}

func (s *spawnRec) spawn(root, stateDir string, args []string) bool {
	s.calls = append(s.calls, args)
	return s.ok
}

func TestRefreshSkipsDirtyTreeWithoutMarker(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t, nil)
	state := t.TempDir()
	write(t, repo, "README.md", "# sửa\n")
	sp := &spawnRec{ok: true}
	for _, after := range []bool{false, true} {
		if refresh(ctx, repo, state, nil, "H1", after, sp.spawn) {
			t.Fatalf("afterCommit=%v: cây bẩn mà vẫn tách", after)
		}
	}
	if len(sp.calls) != 0 {
		t.Fatalf("không được tách: %v", sp.calls)
	}
	if _, err := os.Stat(markerPath(state)); !os.IsNotExist(err) {
		t.Fatalf("cây bẩn không được ghi marker (err=%v): marker dirty/started chặn lượt đúng lúc sau commit", err)
	}
	// Sạch lại (commit): tách ngay, marker ghi HEAD lúc tách.
	testutil.Git(t, repo, "commit", "-q", "-am", "sửa")
	if !refresh(ctx, repo, state, []string{"go", "node"}, "H2", false, sp.spawn) {
		t.Fatal("cây sạch phải tách")
	}
	if len(sp.calls) != 1 {
		t.Fatalf("calls = %v", sp.calls)
	}
	if got := strings.Join(sp.calls[0], " "); got != "test record --if-stale --quiet --state-dir "+state+" --eco go,node" {
		t.Errorf("args = %q", got)
	}
	if m := readMarker(state); m.Result != "started" || m.Head != "H2" {
		t.Errorf("marker = %+v, muốn started ở H2", m)
	}
	// Cùng HEAD: không tách đôi.
	if refresh(ctx, repo, state, nil, "H2", true, sp.spawn) {
		t.Error("cùng HEAD vừa tách không được tách lại")
	}
}

func TestRefreshAfterCommitSkipsCooldownMoved(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t, nil)
	state := t.TempDir()
	now := time.Now()
	writeMarker(state, marker{LastRun: now.Add(-time.Minute), RetryAfter: now.Add(CooldownOK), Result: "ok", Head: "A"})
	sp := &spawnRec{ok: true}
	if refresh(ctx, repo, state, nil, "B", false, sp.spawn) {
		t.Fatal("đường lần chọn test: commit thứ hai trong CooldownMoved bị bỏ")
	}
	if !refresh(ctx, repo, state, nil, "B", true, sp.spawn) {
		t.Fatal("đường sau commit: HEAD đổi phải tách ngay")
	}
	if len(sp.calls) != 1 || strings.Contains(strings.Join(sp.calls[0], " "), "--eco") {
		t.Fatalf("ecos rỗng thì không có --eco: %v", sp.calls)
	}
}

func TestRefreshRespectsLockAndRestoresMarkerOnSpawnFailure(t *testing.T) {
	ctx := context.Background()
	repo := testutil.NewRepo(t, nil)
	state := t.TempDir()
	sp := &spawnRec{ok: true}
	// Lượt khác đang giữ khoá: bỏ (lượt đó tự đuổi theo HEAD mới), không ghi marker.
	f, err := os.OpenFile(lockPath(state), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if busy, err := fslock.Try(f, true); err != nil || busy {
		t.Fatalf("giữ khoá: busy=%v err=%v", busy, err)
	}
	if refresh(ctx, repo, state, nil, "B", true, sp.spawn) {
		t.Fatal("khoá bận mà vẫn tách")
	}
	if _, err := os.Stat(markerPath(state)); !os.IsNotExist(err) {
		t.Fatalf("khoá bận không được ghi marker (err=%v)", err)
	}
	f.Close() // nhả khoá
	// Không tách được: trả marker cũ để lần sau thử lại.
	old := marker{LastRun: time.Now().Add(-time.Hour), RetryAfter: time.Now().Add(-time.Minute), Result: "ok", Head: "A"}
	writeMarker(state, old)
	sp.ok = false
	if refresh(ctx, repo, state, nil, "B", true, sp.spawn) {
		t.Fatal("spawn lỗi phải trả false")
	}
	got := readMarker(state)
	if got.Result != "ok" || got.Head != "A" {
		t.Errorf("marker sau spawn lỗi = %+v, muốn marker cũ", got)
	}
}

func TestRecordFollowing(t *testing.T) {
	ctx := context.Background()
	ran := func(units int) Result {
		return Result{Ran: true, Summary: summaryOf(units)}
	}
	// heads: giá trị HEAD trả ở mỗi lần đọc sau một vòng.
	run := func(t *testing.T, head string, rounds int, heads []string, clean bool, recErr map[int]error) (res Result, last string, calls, reads int, err error) {
		t.Helper()
		res, last, err = RecordFollowing(ctx, head, rounds,
			func(context.Context) (Result, error) {
				calls++
				return ran(1), recErr[calls]
			},
			func(context.Context) string {
				reads++
				if reads <= len(heads) {
					return heads[reads-1]
				}
				return heads[len(heads)-1]
			},
			func(context.Context) bool { return clean })
		return
	}
	t.Run("HEAD đứng yên: một vòng", func(t *testing.T) {
		res, last, calls, _, err := run(t, "A", 5, []string{"A"}, true, nil)
		if err != nil || calls != 1 || last != "A" || !res.Ran {
			t.Fatalf("res=%+v last=%s err=%v calls=%d", res, last, err, calls)
		}
	})
	t.Run("HEAD đổi, cây sạch: ghi tiếp, marker ghi HEAD vòng cuối", func(t *testing.T) {
		res, last, calls, _, err := run(t, "A", 5, []string{"B", "C", "C"}, true, nil)
		if err != nil || calls != 3 || last != "C" {
			t.Fatalf("last=%s err=%v calls=%d", last, err, calls)
		}
		if res.Summary.Units != 3 {
			t.Errorf("tóm tắt phải gộp các vòng: Units=%d", res.Summary.Units)
		}
	})
	t.Run("HEAD đổi nhưng cây bẩn: dừng", func(t *testing.T) {
		_, last, calls, _, err := run(t, "A", 5, []string{"B"}, false, nil)
		if err != nil || calls != 1 || last != "A" {
			t.Fatalf("last=%s err=%v calls=%d", last, err, calls)
		}
	})
	t.Run("giới hạn số vòng", func(t *testing.T) {
		n := 0
		_, last, err := RecordFollowing(ctx, "H0", 5,
			func(context.Context) (Result, error) { n++; return ran(1), nil },
			func(context.Context) string { return "H" + string(rune('0'+n)) }, // đổi sau mọi vòng
			func(context.Context) bool { return true })
		if err != nil || n != 5 || last != "H4" {
			t.Fatalf("n=%d last=%s err=%v", n, last, err)
		}
	})
	t.Run("lỗi vòng sau dừng và trả HEAD của vòng lỗi", func(t *testing.T) {
		boom := errors.New("boom")
		res, last, calls, _, err := run(t, "A", 5, []string{"B"}, true, map[int]error{2: boom})
		if !errors.Is(err, boom) || calls != 2 || last != "B" || !res.Ran {
			t.Fatalf("res=%+v last=%s err=%v calls=%d", res, last, err, calls)
		}
	})
	t.Run("lỗi vòng đầu (ErrDirty) không đọc HEAD", func(t *testing.T) {
		_, last, calls, reads, err := run(t, "A", 5, []string{"B"}, true, map[int]error{1: ErrDirty})
		if !errors.Is(err, ErrDirty) || calls != 1 || reads != 0 || last != "A" {
			t.Fatalf("last=%s err=%v calls=%d reads=%d", last, err, calls, reads)
		}
	})
	t.Run("maxRounds=1 (lượt tay): không đọc HEAD", func(t *testing.T) {
		_, _, calls, reads, err := run(t, "A", 1, []string{"B"}, true, nil)
		if err != nil || calls != 1 || reads != 0 {
			t.Fatalf("err=%v calls=%d reads=%d", err, calls, reads)
		}
	})
	t.Run("HEAD không đọc được: dừng", func(t *testing.T) {
		_, last, calls, _, err := run(t, "A", 5, []string{""}, true, nil)
		if err != nil || calls != 1 || last != "A" {
			t.Fatalf("last=%s err=%v calls=%d", last, err, calls)
		}
	})
	t.Run("vòng sau không ghi gì vẫn giữ Ran của vòng đầu", func(t *testing.T) {
		n := 0
		res, _, err := RecordFollowing(ctx, "A", 5,
			func(context.Context) (Result, error) {
				n++
				if n == 1 {
					return ran(2), nil
				}
				return Result{}, nil // fresh
			},
			func(context.Context) string { return "B" },
			func(context.Context) bool { return true })
		if err != nil || !res.Ran || res.Summary.Units != 2 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
	})
}

func summaryOf(units int) bgraph.RecordSummary { return bgraph.RecordSummary{Units: units} }
