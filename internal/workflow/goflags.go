package workflow

import (
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"bint/internal/affected"
	"bint/internal/config"
	"bint/internal/dynrec"
	"bint/internal/task"
)

// Lệnh chọn lọc do bgraph dựng chỉ là `go test <gói>…`, không mang cờ của lệnh kiểm chứng của phiếu. Lệnh kiểm chứng
// `go test -timeout 30m ./...` mà kiểm hẹp chạy `go test ./a ./b` thì mỗi gói dùng trần mặc định 10 phút của go test: gói chậm (workflow,
// tui/app trên Windows, nhất là khi agent và thăm dò chạy song song) chết ở `panic: test timed out after 10m0s` và mọi lần kiểm hẹp đều đỏ.
// withRunnerArgs chép cờ đó (và workflow.verify.runner_args cho mọi runner) sang các lệnh của phần chọn; inferGoFlags đọc cờ cả khi go test
// nằm sau `&&` hay trong recipe của Makefile.

// goValued: cờ của go test/go build nhận giá trị, viết được dạng rời (`-timeout 30m`).
var goValued = map[string]bool{
	"-timeout": true, "-count": true, "-p": true, "-parallel": true, "-cpu": true, "-tags": true, "-run": true, "-skip": true,
	"-bench": true, "-benchtime": true, "-fuzz": true, "-fuzztime": true, "-list": true, "-shuffle": true, "-vet": true, "-exec": true,
	"-covermode": true, "-coverpkg": true, "-coverprofile": true, "-cpuprofile": true, "-memprofile": true, "-blockprofile": true,
	"-mutexprofile": true, "-trace": true, "-outputdir": true, "-o": true, "-C": true, "-mod": true, "-ldflags": true, "-gcflags": true,
	"-asmflags": true, "-modfile": true, "-overlay": true, "-pgo": true, "-buildvcs": false,
}

// goNoInherit: cờ chọn test hoặc ghi tệp riêng của lệnh gốc: không chép sang lệnh chọn lọc (lệnh đó tự chọn gói; tệp xuất sẽ bị các lô
// ghi đè lẫn nhau).
var goNoInherit = map[string]bool{
	"-run": true, "-skip": true, "-bench": true, "-fuzz": true, "-list": true, "-coverprofile": true, "-cpuprofile": true,
	"-memprofile": true, "-blockprofile": true, "-mutexprofile": true, "-trace": true, "-outputdir": true, "-o": true, "-C": true,
}

// goTestFlags trả cờ chép được của lệnh `go test` thuần cmd, chuẩn hoá về dạng `-tên=giá_trị` (cờ bool giữ nguyên). ok=false khi cmd không
// phải `go test …` thuần (có dấu nháy, ký tự shell, lệnh khác đứng trước): khi đó không chép gì.
func goTestFlags(cmd string) (flags []string, ok bool) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || strings.ContainsAny(cmd, "&|;<>$`'\"()\\\n") {
		return nil, false
	}
	f := strings.Fields(cmd)
	if len(f) < 2 || f[0] != "go" || f[1] != "test" {
		return nil, false
	}
	for i := 2; i < len(f); i++ {
		a := f[i]
		if !strings.HasPrefix(a, "-") {
			continue // mẫu gói, {test_dirs}
		}
		if strings.HasPrefix(a, "--") {
			a = a[1:]
		}
		name, val, hasVal := strings.Cut(a, "=")
		if !hasVal && goValued[name] && i+1 < len(f) {
			val, hasVal = f[i+1], true
			i++
		}
		if goNoInherit[name] {
			continue
		}
		if hasVal {
			flags = append(flags, name+"="+val)
		} else {
			flags = append(flags, name)
		}
	}
	return flags, true
}

// goFlagName là tên cờ của a (`--x=1` và `-x` cùng là `-x`).
func goFlagName(a string) string {
	name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
	return "-" + name
}

// withRunnerArgs trả bản sao của sel mà mỗi lệnh mang thêm tham số của runner đó trong runnerArgs (workflow.verify.runner_args): lệnh `go test`
// chèn ngay sau `go test`, runner khác nối vào cuối (pytest, jest, vitest, cargo, dotnet, maven, gradle đều nhận tùy chọn ở cuối; tham số cho
// chương trình test của cargo thì người dùng tự ghi kèm `--`). Runner go không có khoá thì dùng goSets: các bộ cờ của từng lần gọi go test
// trong verify.command (inferGoFlags); nhiều bộ khác nhau (`make check && make check-slow`: không tag và -tags slow) thì mỗi lệnh go của phần
// chọn chạy một lần với từng bộ. Tham số mà lệnh đã có (cùng tên cờ) thì giữ của lệnh. Khoá `<runner>@<thư mục project>` (monorepo) thắng khoá
// `<runner>` cho lệnh của project đó (RunnerArgsFor).
func withRunnerArgs(sel affected.Selection, goSets [][]string, rs Runners) affected.Selection {
	if len(sel.Commands) == 0 {
		return sel
	}
	setsFor := func(runner, project string) [][]string {
		if a, ok := RunnerArgsFor(rs.Args, runner, project); ok {
			return [][]string{a}
		}
		if runner == "go" && len(goSets) > 0 {
			return goSets
		}
		return [][]string{nil}
	}
	var cmds []affected.Command
	for _, c := range sel.Commands {
		for _, args := range setsFor(c.Runner, c.Project) {
			c := c
			c.Argv = slices.Clone(c.Argv)
			if extra := missingArgs(c.Argv, args); len(extra) > 0 {
				if len(c.Argv) >= 2 && c.Argv[0] == "go" && c.Argv[1] == "test" {
					c.Argv = append(append([]string{"go", "test"}, extra...), c.Argv[2:]...)
				} else {
					c.Argv = append(c.Argv, extra...)
				}
			}
			if env, ok := RunnerArgsFor(rs.Env, c.Runner, c.Project); ok {
				c.Env = append(slices.Clone(c.Env), slices.DeleteFunc(slices.Clone(env), func(e string) bool { return slices.Contains(c.Env, e) })...)
			}
			cmds = append(cmds, c)
		}
	}
	sel.Commands = cmds
	return sel
}

// missingArgs trả các tham số của args mà argv chưa có: cờ (bắt đầu bằng -) so theo tên, kèm giá trị rời ngay sau nó; tham số khác so nguyên văn.
func missingArgs(argv, args []string) []string {
	have := map[string]bool{}
	for _, a := range argv {
		have[a] = true
		if strings.HasPrefix(a, "-") {
			have[goFlagName(a)] = true
		}
	}
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		key := a
		if strings.HasPrefix(a, "-") && a != "--" {
			key = goFlagName(a)
		}
		if have[key] && a != "--" {
			// Cờ đã có: bỏ cả giá trị rời đi kèm (tham số kế không bắt đầu bằng -).
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// goFlagsTimeoutOf là cờ và trần -timeout của lần kiểm chứng v, dùng để chạy lại riêng test đỏ: theo lệnh đã chạy (Ran: `go test` thuần hay
// script nhiều lô của bgraph), không thì theo lệnh kiểm chứng của phiếu (đọc cả recipe Makefile ở root, inferGoFlags). ok=false khi không
// đọc được cờ hoặc các lần gọi go test mang cờ build khác nhau (`make check && make check-slow`: không tag và -tags slow): chạy lại test đỏ
// với một bộ cờ đoán có thể bỏ tag, test không build được mà lần chạy lại "xanh" rồi bị coi là test hay đỏ. Trần là trần lớn nhất.
func goFlagsTimeoutOf(v task.Verification, root string) ([]string, time.Duration, bool) {
	src := v.Ran
	if src == "" {
		src = v.Command
	}
	var sets [][]string
	if flags, _, ok := goFlagsTimeoutOK(src); ok {
		sets = [][]string{flags}
	} else if gi := inferGoFlags(strings.NewReplacer("(", " ", ")", " ").Replace(src), root); gi.ok && len(gi.sets) > 0 {
		sets = gi.sets
	} else {
		return nil, triageDefaultTimeout, false
	}
	d := time.Duration(0)
	for _, s := range sets {
		if _, sd, _ := goFlagsTimeoutOK("go test " + strings.Join(s, " ") + " ./..."); sd > d {
			d = sd
		}
		if !slices.Equal(goBuildKey(s), goBuildKey(sets[0])) {
			return nil, d, false
		}
	}
	return sets[0], d, true
}

// goBuildKey là các cờ của s ảnh hưởng tới test nào được build và chạy (bỏ -count, -timeout, -v, -p… chỉ đổi cách chạy).
func goBuildKey(s []string) []string {
	var k []string
	for _, f := range s {
		switch goFlagName(f) {
		case "-count", "-timeout", "-v", "-p", "-parallel", "-failfast", "-shuffle", "-json", "-cpu", "-benchtime", "-fuzztime":
			continue
		}
		k = append(k, f)
	}
	slices.Sort(k)
	return k
}

// rerunRanNothing: log của lần chạy lại test đỏ cho thấy có gói không build test nào hoặc -run không khớp test nào: lần chạy lại "xanh" đó
// không chứng minh gì (thiếu tag build của lệnh gốc), không được coi là test hay đỏ.
func rerunRanNothing(logPath string) bool {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "[no test files]") || strings.Contains(string(data), "[no tests to run]") ||
		strings.Contains(string(data), "testing: warning: no tests to run")
}

// RunnerArgsFor là tham số của workflow.verify.runner_args cho lệnh của runner chạy trong project (thư mục tương đối gốc repo, như
// affected.Command.Project): khoá `<runner>@<project>` (monorepo: frontend và backend cần cờ khác nhau) thắng khoá `<runner>`. ok=false khi
// không khoá nào áp dụng.
func RunnerArgsFor(runnerArgs map[string][]string, runner, project string) ([]string, bool) {
	if p := normProject(project); p != "" {
		for k, a := range runnerArgs {
			if r, kp, ok := strings.Cut(k, "@"); ok && r == runner && normProject(kp) == p {
				return a, true
			}
		}
	}
	a, ok := runnerArgs[runner]
	return a, ok
}

// normProject chuẩn hoá thư mục project để so khoá runner_args: gạch xuôi, bỏ "./" đầu và "/" cuối; gốc repo là ".".
func normProject(p string) string {
	p = strings.Trim(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "./"), "/")
	if p == "" {
		return "."
	}
	return p
}

// goInferNeeded: phần chọn có lệnh go mà runner_args không có khoá nào áp dụng (`go` hoặc `go@<project>`), nên phải suy cờ go test từ
// verify.command (inferGoFlags).
func goInferNeeded(sel affected.Selection, runnerArgs map[string][]string) bool {
	return slices.ContainsFunc(sel.Commands, func(c affected.Command) bool {
		if c.Runner != "go" {
			return false
		}
		_, set := RunnerArgsFor(runnerArgs, "go", c.Project)
		return !set
	})
}

// Runners là tham số và biến môi trường thêm vào lệnh test do bgraph dựng (workflow.verify.runner_args, runner_env), theo khoá
// `<runner>` hoặc `<runner>@<thư mục project>`.
type Runners struct {
	Args map[string][]string
	Env  map[string][]string
}

// RunnersOf trả runner_args và runner_env của cấu hình.
func RunnersOf(cfg config.Config) Runners {
	return Runners{Args: cfg.Workflow.Verify.RunnerArgs, Env: cfg.Workflow.Verify.RunnerEnv}
}

// bgraphRunners là tham số runner chuyển cho bgraph (lớp dynamic ghi và dùng bản ghi theo đúng tham số mà lệnh hẹp sẽ chạy): runner_args, và
// với go chưa có khoá `go` thì cờ go test suy từ lệnh kiểm chứng cmd (như withRunnerArgs chép sang lệnh hẹp). multi: cmd gọi go test với
// nhiều bộ cờ khác nhau (`make check && make check-slow`): một bộ bản ghi không đúng cho mọi bản dựng, người gọi tắt lớp dynamic.
func bgraphRunners(rs Runners, cmd, root string) (args map[string][]string, multi bool) {
	args = maps.Clone(rs.Args)
	if _, set := args["go"]; set || strings.TrimSpace(cmd) == "" {
		return args, false
	}
	gi := inferGoFlags(cmd, root)
	if !gi.ok {
		return args, false // lệnh hẹp có test Go sẽ bị nới ra full (testRun): lớp dynamic không quyết định gì
	}
	switch len(gi.sets) {
	case 0:
	case 1:
		if len(gi.sets[0]) > 0 {
			if args == nil {
				args = map[string][]string{}
			}
			args["go"] = gi.sets[0]
		}
	default:
		return args, true
	}
	return args, false
}

// DynamicRunners là tham số runner mà lớp dynamic của bgraph dùng với cấu hình cfg và lệnh kiểm chứng cmd (bgraphRunners): lượt ghi bản ghi
// (bint test record) và trạng thái bản ghi phải dùng đúng bộ mà lần chọn test dùng.
func DynamicRunners(cfg config.Config, cmd, root string) dynrec.Runners {
	args, _ := bgraphRunners(RunnersOf(cfg), cmd, root)
	return dynrec.Runners{Args: args, Env: cfg.Workflow.Verify.RunnerEnv}
}
