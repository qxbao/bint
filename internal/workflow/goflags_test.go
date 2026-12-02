package workflow

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bint/internal/affected"
	"bint/internal/task"
)

func TestGoTestFlags(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
		ok   bool
	}{
		{"go test -timeout 30m ./...", []string{"-timeout=30m"}, true},
		{"go test -timeout=30m -race -count 1 {test_dirs}", []string{"-timeout=30m", "-race", "-count=1"}, true},
		{"go test -run TestX -coverprofile c.out -p 2 ./...", []string{"-p=2"}, true},
		{"go test --tags=integration ./...", []string{"-tags=integration"}, true},
		{"go test ./...", nil, true},
		{"cd x && go test -timeout 30m ./...", nil, false},
		{"make test", nil, false},
		{"go test -run 'A|B' ./...", nil, false},
	}
	for _, c := range cases {
		got, ok := goTestFlags(c.cmd)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("goTestFlags(%q) = %v, %v; muốn %v, %v", c.cmd, got, ok, c.want, c.ok)
		}
	}
}

func goSel() affected.Selection {
	return affected.Selection{Scope: affected.TierGraph, Commands: []affected.Command{
		{Runner: "go", Argv: []string{"go", "test", "./internal/a", "./internal/b"}},
		{Runner: "go", Argv: []string{"go", "test", "-count=1", "./internal/c"}},
		{Runner: "jest", Argv: []string{"npx", "jest", "x.test.js"}},
	}}
}

// Hồi quy: kiểm hẹp chạy `go test <gói>` không có -timeout của lệnh kiểm chứng nên gói chậm chết ở trần mặc định 10 phút.
func TestTestRunInheritsVerifyFlags(t *testing.T) {
	sel := goSel()
	ran, run := testRun(&sel, "go test -timeout 30m -count 2 ./...", "", Runners{})
	if !run {
		t.Fatal("phải chạy")
	}
	want := "rc=0; (go test -timeout=30m -count=2 ./internal/a ./internal/b) || rc=1; (go test -timeout=30m -count=1 ./internal/c) || rc=1; " +
		"(npx jest x.test.js) || rc=1; exit $rc"
	if ran != want {
		t.Fatalf("ran =\n%s\nmuốn\n%s", ran, want)
	}
	if !slices.Equal(sel.Commands[0].Argv, []string{"go", "test", "./internal/a", "./internal/b"}) {
		t.Fatalf("không được sửa phần chọn gốc: %v", sel.Commands[0].Argv)
	}
	// Lệnh kiểm chứng không gọi go test nào, không có runner_args: giữ nguyên lệnh của bgraph.
	sel = goSel()
	ran, _ = testRun(&sel, "npm test", "", Runners{})
	if want := "rc=0; (go test ./internal/a ./internal/b) || rc=1; (go test -count=1 ./internal/c) || rc=1; (npx jest x.test.js) || rc=1; exit $rc"; ran != want {
		t.Fatalf("ran =\n%s\nmuốn\n%s", ran, want)
	}
	// Lệnh gọi go test qua make mà không đọc được Makefile: không biết cờ nên chạy đúng lệnh gốc (phiếu cestlavie 9-1).
	sel = goSel()
	if ran, _ = testRun(&sel, "make test", "", Runners{}); ran != "make test" || sel.Scope != affected.TierFull {
		t.Fatalf("make không đọc được: ran=%q scope=%s", ran, sel.Scope)
	}
}

// workflow.verify.runner_args: runner khác go nối vào cuối; go có khoá thì dùng khoá thay cho cờ của verify.command, `go: []` tắt việc chép.
func TestTestRunRunnerArgs(t *testing.T) {
	sel := goSel()
	args := map[string][]string{"go": {"-timeout=1h", "-count", "1"}, "jest": {"--runInBand", "--config", "jest.ci.js"}}
	ran, _ := testRun(&sel, "npm test", "", Runners{Args: args})
	want := "rc=0; (go test -timeout=1h -count 1 ./internal/a ./internal/b) || rc=1; (go test -timeout=1h -count=1 ./internal/c) || rc=1; " +
		"(npx jest x.test.js --runInBand --config jest.ci.js) || rc=1; exit $rc"
	if ran != want {
		t.Fatalf("ran =\n%s\nmuốn\n%s", ran, want)
	}
	ran, _ = testRun(&sel, "go test -timeout 30m ./...", "", Runners{Args: map[string][]string{"go": {}}})
	if want := "rc=0; (go test ./internal/a ./internal/b) || rc=1; (go test -count=1 ./internal/c) || rc=1; (npx jest x.test.js) || rc=1; exit $rc"; ran != want {
		t.Fatalf("go: [] phải tắt việc chép cờ:\n%s", ran)
	}
}

// Monorepo: khoá `<runner>@<project>` chỉ áp cho lệnh của project đó và thắng khoá `<runner>`; mọi lệnh go đều có khoá áp dụng thì không cần
// đọc cờ của verify.command (lệnh `make check` gọi script không đọc được cũng không nới ra full).
func TestTestRunRunnerArgsPerProject(t *testing.T) {
	sel := affected.Selection{Scope: affected.TierGraph, Commands: []affected.Command{
		{Runner: "go", Project: "server", Argv: []string{"go", "test", "./cmd/server"}},
		{Runner: "go", Project: "tools", Argv: []string{"go", "test", "./sim"}},
		{Runner: "vitest", Project: "web", Argv: []string{"npx", "vitest", "run", "src/a.test.ts"}},
	}}
	args := map[string][]string{"go@server": {"-tags=dev"}, "go@./tools/": {"-count=1"}, "vitest": {"--reporter=dot"}, "vitest@other": {"--x"}}
	ran, _ := testRun(&sel, "make check", "", Runners{Args: args})
	want := "rc=0; (cd server && go test -tags=dev ./cmd/server) || rc=1; (cd tools && go test -count=1 ./sim) || rc=1; " +
		"(cd web && npx vitest run src/a.test.ts --reporter=dot) || rc=1; exit $rc"
	if ran != want || sel.Scope != affected.TierGraph {
		t.Fatalf("ran =\n%s\nmuốn\n%s (scope %s)", ran, want, sel.Scope)
	}
	// Một module go chưa có khoá: vẫn phải đọc cờ của verify.command; không đọc được thì nới ra full.
	sel.Commands = append(sel.Commands, affected.Command{Runner: "go", Project: "lib", Argv: []string{"go", "test", "."}})
	if ran, _ = testRun(&sel, "make check", "", Runners{Args: args}); ran != "make check" || sel.Scope != affected.TierFull {
		t.Fatalf("module chưa có khoá: ran=%q scope=%s", ran, sel.Scope)
	}
	if a, ok := RunnerArgsFor(args, "go", "."); ok {
		t.Fatalf("gốc repo không có khoá go: %v", a)
	}
}

func TestGoFlagsTimeoutOf(t *testing.T) {
	root := writeMakefile(t, cestlavieMakefile)
	cases := []struct {
		v     task.Verification
		flags []string
		want  time.Duration
		ok    bool
	}{
		{task.Verification{Command: "go test -timeout 30m ./..."}, []string{"-timeout=30m"}, 30 * time.Minute, true},
		{task.Verification{Command: "go test -timeout 30m ./...", Ran: "go test -timeout=30m ./internal/a"}, []string{"-timeout=30m"}, 30 * time.Minute, true},
		{task.Verification{Command: "go test -timeout 30m ./...", Ran: "rc=0; (go test -timeout=30m ./a) || rc=1; exit $rc"}, []string{"-timeout=30m"},
			30 * time.Minute, true},
		{task.Verification{Command: "go test ./..."}, nil, triageDefaultTimeout, true},
		{task.Verification{Command: "make test"}, nil, triageDefaultTimeout, false},
		// Lô khác nhau chỉ ở -count: cùng cờ build.
		{task.Verification{Command: "go test ./...", Ran: "rc=0; (go test -race ./a) || rc=1; (go test -race -count=1 ./b) || rc=1; exit $rc"},
			[]string{"-race"}, triageDefaultTimeout, true},
		// Phiếu cestlavie 9-1: lô không tag và lô -tags slow → không biết test đỏ thuộc lô nào, không chạy lại với cờ đoán.
		{task.Verification{Command: "make check && make check-slow", Ran: "rc=0; (go test ./sim) || rc=1; (go test -tags=slow ./sim) || rc=1; exit $rc"},
			nil, triageDefaultTimeout, false},
		{task.Verification{Command: "make check-slow"}, []string{"-tags=slow"}, triageDefaultTimeout, true},
	}
	for _, c := range cases {
		flags, got, ok := goFlagsTimeoutOf(c.v, root)
		if got != c.want || ok != c.ok || ok && !slices.Equal(flags, c.flags) {
			t.Errorf("goFlagsTimeoutOf(%+v) = %v %v %v; muốn %v %v %v", c.v, flags, got, ok, c.flags, c.want, c.ok)
		}
	}
}

// runner_env thành biến môi trường đặt trước lệnh của runner đó (khoá <runner>@<project> thắng khoá <runner>).
func TestTestRunRunnerEnv(t *testing.T) {
	sel := affected.Selection{Scope: affected.TierGraph, Commands: []affected.Command{
		{Runner: "go", Project: "server", Argv: []string{"go", "test", "./a"}},
		{Runner: "go", Project: "tools", Argv: []string{"go", "test", "./b"}},
	}}
	rs := Runners{Args: map[string][]string{"go": {}}, Env: map[string][]string{"go": {"CGO_ENABLED=0"}, "go@server": {"APP_ENV=test"}}}
	ran, _ := testRun(&sel, "go test ./...", "", rs)
	want := "rc=0; (cd server && APP_ENV=test go test ./a) || rc=1; (cd tools && CGO_ENABLED=0 go test ./b) || rc=1; exit $rc"
	if ran != want {
		t.Fatalf("ran =\n%s\nmuốn\n%s", ran, want)
	}
}

// bgraphRunners: tham số chuyển cho bgraph là runner_args, cộng cờ go test suy từ lệnh kiểm chứng khi chưa có khoá go (như lệnh hẹp sẽ chạy);
// nhiều bộ cờ khác nhau thì báo multi để tắt lớp dynamic.
func TestBgraphRunners(t *testing.T) {
	root := t.TempDir()
	mk := "check:\n\tgo test -tags slow ./...\n\nfast:\n\tgo test ./...\n"
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte(mk), 0o644); err != nil {
		t.Fatal(err)
	}
	args, multi := bgraphRunners(Runners{Args: map[string][]string{"go@server": {"-race"}}}, "go test -tags dev -timeout 30m ./...", root)
	if multi || !slices.Equal(args["go"], []string{"-tags=dev", "-timeout=30m"}) || !slices.Equal(args["go@server"], []string{"-race"}) {
		t.Fatalf("một bộ cờ: %v multi=%v", args, multi)
	}
	if args, _ := bgraphRunners(Runners{Args: map[string][]string{"go": {"-short"}}}, "go test -tags dev ./...", root); !slices.Equal(args["go"], []string{"-short"}) {
		t.Fatalf("khoá go có sẵn phải thắng cờ suy ra: %v", args)
	}
	if _, multi := bgraphRunners(Runners{}, "make check && make fast", root); !multi {
		t.Fatal("hai bộ cờ khác nhau phải báo multi")
	}
	if args, multi := bgraphRunners(Runners{}, "npm test", root); multi || len(args) != 0 {
		t.Fatalf("không có go test: %v %v", args, multi)
	}
}
