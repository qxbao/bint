package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bint/internal/state"
)

// ageTree lùi thời điểm sửa của mọi mục trong cây p về trước now một khoảng d.
func ageTree(t *testing.T, p string, d time.Duration) {
	t.Helper()
	old := time.Now().Add(-d)
	if err := filepath.WalkDir(p, func(q string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(q, old, old)
	}); err != nil {
		t.Fatal(err)
	}
}

func gcWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestStateGC(t *testing.T) {
	ws, root, _ := taskRepo(t)
	ctx := context.Background()
	orphan := addOrphanWorktree(t, ws, root, "01STRAY")
	paths := ws.K.Paths
	base := filepath.Dir(paths.Root)

	oldRoot := filepath.Join(paths.Root, "go-build-x")
	gcWrite(t, filepath.Join(oldRoot, "00", "a"), "0123456789")
	ageTree(t, oldRoot, 48*time.Hour)
	freshRuntime := filepath.Join(paths.Runtime, "phase-tmp")
	gcWrite(t, filepath.Join(freshRuntime, "b"), "x")
	oldBase := filepath.Join(base, "tool.exe")
	gcWrite(t, oldBase, "exe")
	ageTree(t, oldBase, 48*time.Hour)
	// Thư mục trạng thái của repository khác (có repo.json) và gateway là của Bint.
	other := filepath.Join(base, "other")
	gcWrite(t, filepath.Join(other, "repo.json"), "{}")
	gcWrite(t, filepath.Join(base, "gateway", "gateway.json"), "{}")
	ageTree(t, other, 48*time.Hour)

	// Mặc định: gỡ worktree mồ côi, chỉ liệt kê mục lạ.
	rep, err := StateGC(ctx, root, StateGCOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Worktrees) != 1 || !rep.Worktrees[0].Remove || !exists(orphan) {
		t.Fatalf("dry-run phải chọn nhưng không gỡ worktree: %+v", rep.Worktrees)
	}
	got := map[string]GCForeign{}
	for _, f := range rep.Foreign {
		got[f.Path] = f
	}
	if len(got) != 3 || got[oldRoot].Scope != "root" || got[freshRuntime].Scope != "runtime" || got[oldBase].Scope != "base" {
		t.Fatalf("mục lạ: %+v", rep.Foreign)
	}
	for _, f := range rep.Foreign {
		if f.Remove {
			t.Fatalf("không có Foreign thì không xoá mục lạ: %+v", f)
		}
	}
	if got[oldRoot].Bytes != 10 {
		t.Fatalf("dung lượng: %+v", got[oldRoot])
	}

	rep, err = StateGC(ctx, root, StateGCOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if exists(orphan) || branchExists(t, root, "bint/01STRAY") {
		t.Fatal("worktree mồ côi và nhánh phải bị gỡ")
	}
	if !exists(oldRoot) || !exists(oldBase) {
		t.Fatal("không có Foreign thì mục lạ phải còn")
	}

	// Foreign: xoá mục lạ cũ, giữ mục vừa sửa; mục của Bint không bị đụng.
	rep, err = StateGC(ctx, root, StateGCOptions{Foreign: true})
	if err != nil {
		t.Fatal(err)
	}
	if exists(oldRoot) || exists(oldBase) || !exists(freshRuntime) {
		t.Fatalf("Foreign: %+v", rep.Foreign)
	}
	for _, p := range []string{paths.DB, paths.RepoInfo, filepath.Join(paths.Runtime, "tasks"), other, filepath.Join(base, "gateway")} {
		if !exists(p) {
			t.Fatalf("mục của Bint bị xoá: %s", p)
		}
	}
	if rep.Freed < 13 {
		t.Fatalf("Freed = %d", rep.Freed)
	}
}

// state.dir tuỳ biến: thư mục cha không phải thư mục gốc chung của Bint, không được quét.
func TestStateGCSkipsBaseForCustomStateDir(t *testing.T) {
	if _, ok := defaultStateBase(state.At("r-0123456789ab", filepath.Join(t.TempDir(), "custom"))); ok {
		t.Fatal("state.dir tuỳ biến không được coi là mặc định")
	}
}
