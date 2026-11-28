package omp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bint/internal/harness/claude"
	"bint/internal/harness/hookcore"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		tool  string
		input map[string]any
		kind  hookcore.ToolKind
		paths []string
		skill string
		mcp   string
		cmd   string
	}{
		{tool: "read", input: map[string]any{"path": "a.go"}, kind: hookcore.ToolRead, paths: []string{"a.go"}},
		{tool: "read", input: map[string]any{"path": "skill://b-feat"}, kind: hookcore.ToolSkill, skill: "b-feat"},
		{tool: "read", input: map[string]any{"path": "skill://b-feat/SKILL.md"}, kind: hookcore.ToolSkill, skill: "b-feat"},
		{tool: "read", input: map[string]any{"path": "skill://b-feat/refs/x.md"}, kind: hookcore.ToolRead, paths: []string{"skill://b-feat/refs/x.md"}},
		{tool: "write", input: map[string]any{"path": "b.txt", "content": "ok"}, kind: hookcore.ToolEdit, paths: []string{"b.txt"}},
		{tool: "edit", input: map[string]any{"path": "x.go", "paths": []any{"x.go", "y.go"}, "input": "..."}, kind: hookcore.ToolEdit, paths: []string{"x.go", "y.go"}},
		{tool: "edit", input: map[string]any{"input": "[src/a.go#1A2B]\n+1:x\n# docs/b.md\n# TODO\n"}, kind: hookcore.ToolEdit, paths: []string{"src/a.go", "docs/b.md"}},
		{tool: "edit", input: map[string]any{"input": "*** Begin Patch\n*** Update File: c.go\n*** Move to: d.go\n*** End Patch"}, kind: hookcore.ToolEdit, paths: []string{"c.go", "d.go"}},
		{tool: "ast_edit", input: map[string]any{"paths": []any{"pkg/**/*.go"}}, kind: hookcore.ToolEdit, paths: []string{"pkg/**/*.go"}},
		{tool: "bash", input: map[string]any{"command": "go test ./..."}, kind: hookcore.ToolShell, cmd: "go test ./..."},
		{tool: "mcp__bint_context_for_task", kind: hookcore.ToolMCP, mcp: "context_for_task"},
		{tool: "mcp__bint__cite_knowledge", kind: hookcore.ToolMCP, mcp: "cite_knowledge"},
		{tool: "grep", input: map[string]any{"pattern": "x"}, kind: hookcore.ToolOther},
	}
	for _, c := range cases {
		got := Classify(c.tool, c.input)
		if got.Kind != c.kind || !slices.Equal(got.Paths, c.paths) || got.Skill != c.skill || got.MCPTool != c.mcp || got.Command != c.cmd {
			t.Errorf("%s %v → %+v", c.tool, c.input, got)
		}
	}
}

func TestShimInstallLifecycle(t *testing.T) {
	root := t.TempDir()
	p, err := HooksPath(claude.ScopeProject, root)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, ".omp", "hooks", "pre", "bint.ts"); p != want {
		t.Fatalf("path = %s", p)
	}
	backups := filepath.Join(t.TempDir(), "b")
	now := time.Now()
	if ok, _ := HooksInstalled(p); ok {
		t.Fatal("chưa cài mà báo đã cài")
	}
	bin := filepath.Join(t.TempDir(), "Tools", "bint.exe") // Windows: dấu \ được đổi thành / trong shim
	res, err := InstallHooks(p, bin, backups, now)
	if err != nil || !res.Changed || res.SHA256 == "" || res.Prev != "" {
		t.Fatalf("cài: %+v %v", res, err)
	}
	b, _ := os.ReadFile(p)
	want, _ := json.Marshal(filepath.ToSlash(bin))
	if !strings.Contains(string(b), "const BINT: string = "+string(want)+";") || strings.Contains(string(b), "__BINT_PATH__") {
		t.Fatalf("shim:\n%s", b)
	}
	if ok, _ := HooksInstalled(p); !ok {
		t.Fatal("cài rồi mà không nhận ra")
	}
	if cur, err := HooksCurrent(p); err != nil || !cur {
		t.Fatalf("current = %v %v", cur, err)
	}
	if res, _ := InstallHooks(p, bin, backups, now); res.Changed {
		t.Fatal("cài lần hai phải không đổi")
	}
	res, err = InstallHooks(p, "bint", backups, now)
	if err != nil || !res.Changed || res.BackupPath == "" || res.Prev == "" {
		t.Fatalf("đổi đường dẫn: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), `const BINT: string = "bint";`) {
		t.Fatalf("shim sau khi đổi:\n%s", b)
	}
	os.WriteFile(p, append(b, []byte("\n// sửa tay\n")...), 0o644)
	if cur, _ := HooksCurrent(p); cur {
		t.Fatal("shim bị sửa vẫn báo hiện hành")
	}
	if res, err := UninstallHooks(p, backups, now); err != nil || !res.Changed {
		t.Fatalf("gỡ: %+v %v", res, err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("gỡ mà tệp còn: %v", err)
	}
	if res, err := UninstallHooks(p, backups, now); err != nil || res.Changed {
		t.Fatalf("gỡ lần hai: %+v %v", res, err)
	}
}

func TestShimRefusesForeignFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bint.ts")
	os.WriteFile(p, []byte("export default function (pi) {}\n"), 0o644)
	if _, err := InstallHooks(p, "bint", t.TempDir(), time.Now()); !errors.Is(err, ErrForeignHook) {
		t.Fatalf("cài đè tệp lạ: %v", err)
	}
	if _, err := UninstallHooks(p, t.TempDir(), time.Now()); !errors.Is(err, ErrForeignHook) {
		t.Fatalf("gỡ tệp lạ: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "export default function (pi) {}\n" {
		t.Fatalf("tệp lạ bị đổi: %s", b)
	}
}

func TestUserHooksPathFollowsAgentDir(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", d)
	p, err := HooksPath(claude.ScopeUser, "")
	if err != nil || p != filepath.Join(d, "hooks", "pre", "bint.ts") {
		t.Fatalf("%s %v", p, err)
	}
}

func TestMCPInstall(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	res, err := InstallMCP(root, "bint", t.TempDir(), true, now)
	if err != nil || !res.Changed || !MCPInstalled(root) {
		t.Fatalf("%+v %v", res, err)
	}
	if res, _ := InstallMCP(root, "bint", t.TempDir(), true, now); res.Changed {
		t.Fatal("đăng ký lần hai phải không đổi")
	}
	if _, err := InstallMCP(root, "bint", t.TempDir(), false, now); err != nil || MCPInstalled(root) {
		t.Fatalf("gỡ: %v", err)
	}
}
