package app

import (
	"context"
	"strings"
	"testing"

	"bint/internal/testutil"
)

// Doctor cảnh báo khi không đọc được cờ go test của lệnh kiểm thử (recipe gọi script, `env … go test`) mà runner_args chưa phủ mọi module Go:
// khi đó mọi lần chọn hẹp có test Go bị nới ra chạy cả lệnh kiểm thử (cestlavie: `make check && make check-slow`).
func TestDoctorGoFlagsUnreadable(t *testing.T) {
	testutil.Isolate(t)
	root := testutil.NewRepo(t, map[string]string{
		"Makefile":         "check:\n\t@busy=$$(sh scripts/busy.sh); cd server && go test ./...\n\ncheck-ok:\n\tcd server && go test -count=1 ./...\n",
		"server/go.mod":    "module s\n",
		"tools/go.mod":     "module t\n",
		"web/package.json": `{"scripts":{"test":"vitest run"}}`,
	})
	run := func(tc string, ra map[string][]string) []Check {
		r := &DoctorReport{}
		goFlagsCheck(context.Background(), r, root, tc, ra)
		return r.Checks
	}
	cs := run("make check", nil)
	if len(cs) != 1 || cs[0].Level != LevelWarn || !strings.Contains(cs[0].Detail, "runner_args.go") || !strings.Contains(cs[0].Detail, "busy") {
		t.Fatalf("thiếu cảnh báo: %+v", cs)
	}
	for _, c := range []struct {
		tc string
		ra map[string][]string
	}{
		{"make check-ok", nil}, // đọc được cờ
		{"make check", map[string][]string{"go": {"-count=1"}}},
		{"make check", map[string][]string{"go@server": {}, "go@tools": {"-count=1"}}}, // mọi module có khoá riêng
	} {
		if cs := run(c.tc, c.ra); len(cs) != 0 {
			t.Errorf("%q %v: không được cảnh báo: %+v", c.tc, c.ra, cs)
		}
	}
	if cs := run("make check", map[string][]string{"go@server": {}}); len(cs) != 1 {
		t.Errorf("module tools chưa có khoá: phải cảnh báo: %+v", cs)
	}
	// Repo không có module Go: không cảnh báo.
	node := testutil.NewRepo(t, map[string]string{"package.json": `{"scripts":{"test":"sh scripts/t.sh"}}`})
	r := &DoctorReport{}
	goFlagsCheck(context.Background(), r, node, "sh scripts/missing.sh", nil)
	if len(r.Checks) != 0 {
		t.Errorf("repo không có Go: %+v", r.Checks)
	}
}
