package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/testutil"
)

func doctorCheck(t *testing.T, root, name string) *Check {
	t.Helper()
	for _, c := range Doctor(context.Background(), root).Checks {
		if c.Name == name {
			return &c
		}
	}
	return nil
}

// --git local: bint init ghi khối vào .git/info/exclude và không đụng .gitignore, nên doctor kiểm exclude thay vì đòi khối ở
// .gitignore (lời nhắc "chạy lại bint init" khi đó không sửa được gì).
func TestDoctorGitLocalChecksExcludeNotGitignore(t *testing.T) {
	testutil.Isolate(t)
	root := testutil.NewRepo(t, map[string]string{"go.mod": "module demo\n", ".gitignore": "*.exe\n"})
	mustInit(t, InitOptions{Dir: root, Hooks: yes(), GitMode: GitLocal})

	if c := doctorCheck(t, root, ".gitignore"); c != nil {
		t.Fatalf("chế độ local không kiểm .gitignore: %+v", c)
	}
	c := doctorCheck(t, root, excludeRel)
	if c == nil || c.Level != LevelOK {
		t.Fatalf("khối bint ở exclude: %+v", c)
	}

	// Mất khối ở exclude: cảnh báo, và bint init sửa được.
	ex := filepath.Join(root, ".git", "info", "exclude")
	if err := os.WriteFile(ex, []byte("# trống\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := doctorCheck(t, root, excludeRel); c == nil || c.Level != LevelWarn || !strings.Contains(c.Detail, "thiếu khối bint") {
		t.Fatalf("thiếu khối: %+v", c)
	}
	mustInit(t, InitOptions{Dir: root, Hooks: yes()})
	if c := doctorCheck(t, root, excludeRel); c == nil || c.Level != LevelOK {
		t.Fatalf("bint init phải trả lại khối: %+v", c)
	}
}

func TestDoctorGitTrackChecksGitignore(t *testing.T) {
	testutil.Isolate(t)
	root := testutil.NewRepo(t, nil)
	mustInit(t, InitOptions{Dir: root, Hooks: yes()})
	if c := doctorCheck(t, root, ".gitignore"); c == nil || c.Level != LevelOK {
		t.Fatalf("chế độ track kiểm .gitignore: %+v", c)
	}
	if c := doctorCheck(t, root, excludeRel); c != nil {
		t.Fatalf("chế độ track không kiểm exclude: %+v", c)
	}
}
