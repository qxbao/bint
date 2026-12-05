package task

import (
	"slices"
	"testing"
)

func TestScopeOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		// cụ thể với cụ thể
		{"internal/cli/task.go", "internal/cli/task.go", true},
		{"internal/cli", "internal/cli/task.go", true},
		{"internal/cli/task.go", "internal/cli/", true},
		{"internal/cli/task.go", "internal/cli/run.go", false},
		{"internal/cli", "internal/clix/run.go", false},
		{"./a/b.go", "a/b.go", true},
		// cụ thể với glob
		{"internal/cli/task.go", "internal/cli/**", true},
		{"internal/cli/task.go", "internal/cli/*.go", true},
		{"internal/cli/task.go", "internal/app/*.go", false},
		{"internal/cli/task.go", "*.md", false},
		{"README.md", "*.md", true},
		{"docs/x.md", "*.md", true},
		{"internal", "internal/cli/**", true},
		{"internal/app", "internal/cli/**", false},
		// glob với glob
		{"internal/cli/**", "internal/cli/*.go", true},
		{"internal/cli/*.go", "internal/cli/*.md", false},
		{"internal/cli/task_*.go", "internal/cli/*_test.go", true},
		{"internal/cli/**", "internal/app/**", false},
		{"internal/**", "internal/cli/*.go", true},
		{"**/*.go", "internal/app/*.go", true},
		{"**/*.go", "internal/app/*.md", false},
		{"*.go", "docs/*.md", false},
		{"*.go", "internal/app/**", true},
		{"internal/app/**", "internal/app/sub/*.go", true},
		{"cmd/**", "internal/**", false},
		// tên không có / là mẫu theo tên tệp (pathglob): khớp ở mọi thư mục
		{"Makefile", "internal/**", true},
		{"go.mod", "internal/**", true},
		{"task.go", "internal/cli/*.go", true},
		{"task.go", "internal/cli/*.md", false},
		{"task.go", "internal/cli/task_*.go", false}, // task.go không khớp task_*.go
		{"task.go", "internal/cli/task.go", true},
		{"Makefile", "docs/*.md", false},
		{"go.mod", "go.mod", true},
		{"go.mod", "Makefile", false},
	}
	for _, c := range cases {
		if got := ScopeOverlap(c.a, c.b); got != c.want {
			t.Errorf("ScopeOverlap(%q, %q) = %v, mong %v", c.a, c.b, got, c.want)
		}
		if got := ScopeOverlap(c.b, c.a); got != c.want {
			t.Errorf("ScopeOverlap(%q, %q) (đảo) = %v, mong %v", c.b, c.a, got, c.want)
		}
	}
	if ScopeOverlap("", "a") || ScopeOverlap("a", " ") {
		t.Error("mẫu rỗng không chồng ai")
	}
}

func TestScopeOverlaps(t *testing.T) {
	got := ScopeOverlaps([]string{"internal/cli/**", "docs/a.md", "x.go"}, []string{"internal/cli/task.go", "docs/a.md"}, 0)
	want := []string{"internal/cli/** ~ internal/cli/task.go", "docs/a.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if got := ScopeOverlaps([]string{"a/**"}, []string{"a/1", "a/2", "a/3"}, 2); len(got) != 2 {
		t.Fatalf("giới hạn: %q", got)
	}
}
