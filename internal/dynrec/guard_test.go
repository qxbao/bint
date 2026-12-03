package dynrec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qxbao/bgraph"

	"bint/internal/testutil"
)

func recordLine(unit string) string {
	return `{"eco":"go","unit":"` + unit + `","collector":"c","env":"e","deps":{},"complete":true,"pass":true,"recorded":"2026-01-01T00:00:00Z"}` + "\n"
}

// TestRecordPublishesOnlyWhenCheckoutUnchanged: bản ghi chỉ vào kho khi HEAD và cây làm việc đứng yên suốt lượt ghi.
func TestRecordPublishesOnlyWhenCheckoutUnchanged(t *testing.T) {
	cases := []struct {
		name   string
		during func(t *testing.T, repo string)
		moved  bool
	}{
		{"đứng yên", func(*testing.T, string) {}, false},
		{"commit giữa chừng", func(t *testing.T, repo string) {
			write(t, repo, "b.txt", "b")
			testutil.Git(t, repo, "add", "b.txt")
			testutil.Git(t, repo, "commit", "-q", "-m", "b")
		}, true},
		{"HEAD đi rồi về", func(t *testing.T, repo string) {
			testutil.Git(t, repo, "commit", "-q", "--allow-empty", "-m", "x")
			testutil.Git(t, repo, "reset", "-q", "--hard", "HEAD~1")
		}, true},
		{"cây bẩn lúc xong", func(t *testing.T, repo string) { write(t, repo, "new.txt", "x") }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := testutil.NewRepo(t, map[string]string{"a.txt": "a\n"})
			state := t.TempDir()
			old := recordLine("old")
			write(t, state, "dynamic/go.jsonl", old)
			res, err := Record(context.Background(), Options{Root: repo, StateDir: state, Eco: []string{"go"},
				record: func(_ context.Context, _ *bgraph.Index, o bgraph.RecordOptions) (bgraph.RecordSummary, error) {
					seed, err := os.ReadFile(o.Out)
					if err != nil || string(seed) != old {
						t.Errorf("tệp tạm phải chứa kho cũ cho Resume: %q %v", seed, err)
					}
					write(t, filepath.Dir(o.Out), filepath.Base(o.Out), old+recordLine("new"))
					c.during(t, repo)
					return bgraph.RecordSummary{Ecos: []string{"go"}, Recorded: 1}, nil
				}})
			got, rerr := os.ReadFile(storePath(state, "go"))
			if rerr != nil {
				t.Fatal(rerr)
			}
			if c.moved {
				if !errors.Is(err, ErrMoved) || string(got) != old || res.Summary.Recorded != 0 {
					t.Fatalf("err=%v recorded=%d kho=%q", err, res.Summary.Recorded, got)
				}
				return
			}
			if err != nil || !strings.Contains(string(got), `"unit":"new"`) || !strings.Contains(string(got), `"unit":"old"`) {
				t.Fatalf("err=%v kho=%q", err, got)
			}
		})
	}
}

func TestRecordFollowingRetriesMoved(t *testing.T) {
	ctx := context.Background()
	follow := func(moves, rounds int, clean bool) (calls int, err error) {
		_, _, err = RecordFollowing(ctx, "A", rounds,
			func(context.Context) (Result, error) {
				calls++
				if calls <= moves {
					return Result{Ran: true}, ErrMoved
				}
				return Result{Ran: true}, nil
			},
			func(context.Context) string { return "A" }, // HEAD đã quay về: vẫn phải làm lại
			func(context.Context) bool { return clean })
		return calls, err
	}
	if n, err := follow(1, 5, true); n != 2 || err != nil {
		t.Errorf("bỏ một vòng rồi thành công: calls=%d err=%v", n, err)
	}
	if n, err := follow(1, 5, false); n != 1 || !errors.Is(err, ErrMoved) {
		t.Errorf("cây bẩn: calls=%d err=%v", n, err)
	}
	if n, err := follow(9, 3, true); n != 3 || !errors.Is(err, ErrMoved) {
		t.Errorf("hết vòng: calls=%d err=%v", n, err)
	}
}

func TestFinishMovedHasNoCooldown(t *testing.T) {
	state := t.TempDir()
	Finish(state, "A", Result{Ran: true}, ErrMoved)
	m := readMarker(state)
	now := time.Now()
	if m.Result != "moved" || !due(m, "A", now) || !dueAfterCommit(m, "A", now) {
		t.Fatalf("marker = %+v", m)
	}
}

// TestConcurrentRefreshSpawnsOnce: nhiều lượt sau-commit cùng HEAD chạy song song chỉ tách một tiến trình.
func TestConcurrentRefreshSpawnsOnce(t *testing.T) {
	repo := testutil.NewRepo(t, nil)
	state := t.TempDir()
	var mu sync.Mutex
	spawned := 0
	spawn := func(string, string, []string) bool {
		mu.Lock()
		defer mu.Unlock()
		spawned++
		return true
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			refresh(context.Background(), repo, state, nil, "H", true, spawn)
		}()
	}
	wg.Wait()
	if spawned != 1 {
		t.Fatalf("spawned = %d, muốn 1", spawned)
	}
}
