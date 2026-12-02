package testutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTreeBintKeyTracksBuildInputs: khoá đệm của bint dựng từ cây đổi khi đầu vào của go build đổi (mã, tệp nhúng, go.mod,
// GOFLAGS), không đổi theo test và testdata.
func TestTreeBintKeyTracksBuildInputs(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module bint\n")
	write("cmd/bint/main.go", "package main\n")
	write("internal/a/a.go", "package a\n")
	write("internal/a/a_test.go", "package a\n")
	write("internal/a/core/SKILL.md", "x\n")
	write("internal/a/testdata/x.txt", "x\n")
	write("docs/x.md", "x\n")
	key := func() string {
		t.Helper()
		k, err := treeBintKey(root)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	base := key()
	same := func(what string) {
		t.Helper()
		if k := key(); k != base {
			t.Fatalf("%s đổi khoá", what)
		}
	}
	changed := func(what string) {
		t.Helper()
		k := key()
		if k == base {
			t.Fatalf("%s không đổi khoá", what)
		}
		base = k
	}
	write("internal/a/a_test.go", "package a\n\n// đổi\n")
	same("tệp _test.go")
	write("internal/a/testdata/x.txt", "y\n")
	same("testdata")
	write("docs/x.md", "y\n")
	same("tệp ngoài cmd/ và internal/")
	write("internal/a/a.go", "package a\n\n// đổi\n")
	changed("mã nguồn")
	write("internal/a/core/SKILL.md", "y\n")
	changed("tệp nhúng")
	write("internal/a/b.go", "package a\n")
	changed("tệp mới")
	write("go.mod", "module bint\n\ngo 1.25\n")
	changed("go.mod")
	t.Setenv("GOFLAGS", "-tags=x")
	changed("GOFLAGS")
}

func TestSweepTreeBintRemovesStale(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{"old": 2 * treeBintStaleAfter, "old.tmp-1": 2 * treeBintStaleAfter, "fresh": time.Minute} {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, bintExeName()), nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	sweepTreeBint(base, now)
	for name, want := range map[string]bool{"old": false, "old.tmp-1": false, "fresh": true} {
		if _, err := os.Stat(filepath.Join(base, name)); (err == nil) != want {
			t.Errorf("%s còn = %v, muốn %v", name, err == nil, want)
		}
	}
}
