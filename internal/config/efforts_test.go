package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Mặc định không đặt effort nào: Bint không truyền gì, harness tự quyết như trước.
func TestDefaultEffortsEmpty(t *testing.T) {
	cfg := Default()
	for _, h := range KnownHarnesses {
		e := cfg.Harnesses.Efforts(h)
		for _, role := range append(append([]string{}, RoleNames...), "goal") {
			if v := e.For(role); v != "" {
				t.Errorf("harnesses.%s.efforts.%s mặc định phải rỗng, nhận %q", h, role, v)
			}
		}
	}
}

func TestDecodeEffortsWithExtraRole(t *testing.T) {
	cfg := Default()
	src := "harnesses:\n  codex:\n    efforts:\n      planner: high\n      goal: medium\n"
	if err := Decode(strings.NewReader(src), &cfg); err != nil {
		t.Fatal(err)
	}
	e := cfg.Harnesses.Efforts("codex")
	if e.For("planner") != "high" || e.For("goal") != "medium" || e.For("reviewer") != "" {
		t.Fatalf("efforts = %+v", e)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cấu hình hợp lệ bị từ chối: %v", err)
	}
	if e := Default().Harnesses.Efforts("codex"); e.Extra != nil {
		t.Fatalf("Default không được có Extra: %+v", e)
	}
}

func TestValidateEfforts(t *testing.T) {
	cases := []struct {
		name    string
		harness string
		yaml    string
		want    string // "" = hợp lệ
	}{
		{"codex minimal", "codex", "      reviewer: minimal\n", ""},
		{"codex max không có", "codex", "      reviewer: max\n", "harnesses.codex.efforts.reviewer"},
		{"claude max", "claude", "      goal: max\n", ""},
		{"claude minimal không có", "claude", "      planner: minimal\n", "harnesses.claude.efforts.planner"},
		{"antigravity xhigh", "antigravity", "      implementer: xhigh\n", ""},
		{"giá trị lạ role tuỳ biến", "codex", "      goal: ultra\n", "harnesses.codex.efforts.goal"},
		{"viết hoa", "codex", "      goal: High\n", "harnesses.codex.efforts.goal"},
		{"tên role tuỳ biến sai", "codex", "      Bad_Role: low\n", "harnesses.codex.efforts.Bad_Role"},
		{"role trùng role cố định ở Extra không xảy ra", "codex", "      planner: low\n", ""},
		{"omp chưa hỗ trợ: không lỗi", "omp", "      planner: whatever\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := Default()
			if err := Decode(strings.NewReader("harnesses:\n  "+c.harness+":\n    efforts:\n"+c.yaml), &cfg); err != nil {
				t.Fatal(err)
			}
			err := cfg.Validate()
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("không được lỗi: %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("muốn lỗi chứa %q, nhận %v", c.want, err)
			}
		})
	}
}

// Lớp sau có `efforts:` không được làm mất role tuỳ biến của lớp trước (yaml.v3 đặt lại map inline).
func TestMergeFileKeepsExtraEfforts(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.yml"), filepath.Join(dir, "b.yml")
	if err := os.WriteFile(a, []byte("harnesses:\n  codex:\n    efforts:\n      goal: medium\n      qa: low\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("harnesses:\n  codex:\n    efforts:\n      planner: high\n      qa: high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	for _, p := range []string{a, b} {
		if _, err := mergeFile(&cfg, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	e := cfg.Harnesses.Codex.Efforts
	if want := map[string]string{"goal": "medium", "qa": "high"}; !reflect.DeepEqual(e.Extra, want) {
		t.Errorf("Efforts.Extra = %v, muốn %v", e.Extra, want)
	}
	if e.Planner != "high" {
		t.Errorf("planner = %q", e.Planner)
	}
}

// Mẫu Render có khối efforts cho mọi harness và giải mã ra đúng Default (TestRenderMatchesDefaults) .
func TestRenderMentionsEfforts(t *testing.T) {
	out := Render(InitParams{ProjectName: "p"})
	if n := strings.Count(out, "    efforts: {}"); n != len(KnownHarnesses) {
		t.Fatalf("mẫu có %d khối efforts, muốn %d", n, len(KnownHarnesses))
	}
	if !strings.Contains(out, "efforts: { goal: medium }") {
		t.Error("mẫu thiếu ví dụ hạ goal xuống medium")
	}
}
