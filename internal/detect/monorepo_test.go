package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for n, body := range files {
		p := filepath.Join(d, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// Monorepo lồng: frontend là pnpm workspace, backend là go.work, engine là Cargo workspace. Mỗi workspace là một gốc test; thành viên của
// workspace không có lệnh riêng; lệnh ghép chạy hết các gốc rồi thoát khác 0 nếu một gốc đỏ.
func TestSuggestCommandsNestedMonorepo(t *testing.T) {
	d := writeTree(t, map[string]string{
		"README.md":                                      "",
		"apps/frontend/package.json":                     `{"name":"fe","private":true}`,
		"apps/frontend/pnpm-workspace.yaml":              "packages:\n  - packages/*\n",
		"apps/frontend/pnpm-lock.yaml":                   "",
		"apps/frontend/packages/ui/package.json":         `{"name":"@fe/ui","scripts":{"test":"vitest run"}}`,
		"apps/backend/go.work":                           "go 1.22\n\nuse (\n\t./libs/common\n\t./svc-a // dịch vụ A\n)\n",
		"apps/backend/libs/common/go.mod":                "module example.com/common\n",
		"apps/backend/svc-a/go.mod":                      "module example.com/svca\n",
		"apps/backend/svc-b/go.mod":                      "module example.com/svcb\n",
		"apps/engine/Cargo.toml":                         "[workspace]\nmembers = [\"core\"]\n",
		"apps/engine/core/Cargo.toml":                    "[package]\nname = \"core\"\n",
		"apps/ml/pyproject.toml":                         "[project]\nname = \"ml\"\n",
		"apps/ml/uv.lock":                                "",
		"apps/frontend/node_modules/x/package.json":      `{"scripts":{"test":"x"}}`,
		"third_party/lib/go.mod":                         "module vendored\n",
		"a/b/c/d/deep/go.mod":                            "module deep\n",
		"apps/frontend/packages/ui/fixtures/go.mod":      "module fixture\n",
		"apps/backend/svc-b/internal/tools/package.json": `{"type":"module"}`,
	})
	got := SuggestCommands(d)
	want := "rc=0; " + strings.Join([]string{
		"(cd apps/backend/libs/common && go test ./...)",
		"(cd apps/backend/svc-a && go test ./...)",
		"(cd apps/backend/svc-b && go test ./...)",
		"(cd apps/engine && cargo test --workspace)",
		"(cd apps/frontend && pnpm -r --if-present test)",
		"(cd apps/ml && uv run pytest)",
	}, " || rc=1; ") + " || rc=1; exit $rc"
	if got.Test != want {
		t.Errorf("Test:\n got %s\nwant %s", got.Test, want)
	}
	for _, s := range []string{"(cd apps/frontend && pnpm install)", "(cd apps/engine && cargo fetch)", "(cd apps/ml && uv sync)", "(cd apps/backend/svc-b && go mod download)"} {
		if !strings.Contains(got.Setup, s) {
			t.Errorf("Setup thiếu %q: %s", s, got.Setup)
		}
	}
	if !strings.HasPrefix(got.Reason, "monorepo, 6 gốc test: ") || strings.Count(got.Reason, "apps/backend/go.work") != 1 {
		t.Errorf("Reason: %s", got.Reason)
	}
}

// Gốc có lệnh test riêng (script test của package.json gốc, Makefile gốc có đích test) thì giữ lệnh đó: đó là lệnh điều phối của người dùng.
// package.json gốc chỉ chứa công cụ (không test) thì vẫn quét thư mục con và giữ bước dựng môi trường của gốc.
func TestSuggestCommandsMonorepoRootWins(t *testing.T) {
	d := writeTree(t, map[string]string{"package.json": `{"scripts":{"test":"turbo test"}}`, "svc/go.mod": "module s\n"})
	if got := SuggestCommands(d); got.Test != "npm test" {
		t.Errorf("script test gốc: %+v", got)
	}
	d = writeTree(t, map[string]string{"go.work": "use ./server\n", "server/go.mod": "module s\n", "Makefile": "test:\n\tcd server && go test ./...\n"})
	if got := SuggestCommands(d); got.Test != "make test" {
		t.Errorf("Makefile gốc: %+v", got)
	}
	d = writeTree(t, map[string]string{"package.json": `{"devDependencies":{"husky":"9"}}`, "package-lock.json": "", "svc/go.mod": "module s\n"})
	got := SuggestCommands(d)
	if got.Test != "cd svc && go test ./..." && got.Test != "(cd svc && go test ./...)" {
		t.Errorf("gốc chỉ có công cụ: Test %q", got.Test)
	}
	if got.Setup != "npm ci && (cd svc && go mod download)" {
		t.Errorf("gốc chỉ có công cụ: Setup %q", got.Setup)
	}
	// npm workspace ở gốc, không script test: chạy test của mọi workspace.
	d = writeTree(t, map[string]string{"package.json": `{"workspaces":["packages/*"]}`, "package-lock.json": "", "packages/a/package.json": `{"scripts":{"test":"jest"}}`})
	if got := SuggestCommands(d); got.Test != "npm test --workspaces --if-present" {
		t.Errorf("npm workspace gốc: %+v", got)
	}
}

// Một gốc test duy nhất ở thư mục con, đường dẫn có dấu cách: lệnh không bọc rc, thư mục được trích dẫn.
func TestSuggestCommandsMonorepoSingle(t *testing.T) {
	d := writeTree(t, map[string]string{"my service/Cargo.toml": "[package]\nname = \"x\"\n"})
	if got := SuggestCommands(d); got.Test != "(cd 'my service' && cargo test)" {
		t.Errorf("%+v", got)
	}
}
