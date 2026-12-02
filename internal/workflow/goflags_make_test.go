package workflow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bint/internal/affected"
	"bint/internal/task"
	"bint/internal/testutil"
)

// Makefile của phiếu cestlavie phase 9-1: `make check` chạy go test thường, `make check-slow` chạy go test -tags slow.
const cestlavieMakefile = ".PHONY: check check-slow vet\n\n" +
	"check: vet\n\tgo test ./...\n\n" +
	"vet:\n\t@go vet ./...\n\n" +
	"check-slow:\n\tgo test -tags slow ./...\n"

func writeMakefile(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestInferGoFlags(t *testing.T) {
	cases := []struct {
		name, makefile, cmd string
		ok, exact           bool
		sets                [][]string
	}{
		{"go test thuần", "", "go test -timeout 30m -race ./...", true, true, [][]string{{"-timeout=30m", "-race"}}},
		{"hai lần go test khác cờ", "", "go vet ./... && go test ./... && go test -tags slow -count 1 ./...", true, true,
			[][]string{{}, {"-tags=slow", "-count=1"}}},
		{"make: đọc recipe của từng đích và đích phụ thuộc", cestlavieMakefile, "make check && make check-slow", true, true,
			[][]string{{}, {"-tags=slow"}}},
		{"make không đích: đích mặc định", cestlavieMakefile, "make", true, true, [][]string{{}}},
		{"$(MAKE) lồng", ".PHONY: ci\nci:\n\t$(MAKE) check-slow\n\ncheck-slow:\n\tgo test -short -tags=slow ./...\n", "make ci", true, true,
			[][]string{{"-short", "-tags=slow"}}},
		{"go test giấu sau biến Makefile", "GOTEST = go test -tags slow\ncheck-slow:\n\t$(GOTEST) ./...\n", "make check-slow", false, false, nil},
		{"Makefile đặt GOFLAGS", "export GOFLAGS=-tags=slow\ncheck:\n\tgo test ./...\n", "make check", false, false, nil},
		{"đích không có trong Makefile", cestlavieMakefile, "make test", false, false, nil},
		{"không có Makefile", "", "make check", false, false, nil},
		{"script có thể chạy go test", "", "./scripts/test.sh", false, false, nil},
		{"go test lồng trong lệnh khác", "", "sh -c 'go test -tags slow ./...'", false, false, nil},
		{"GOFLAGS trong môi trường", "", "GOFLAGS=-tags=slow go test ./...", false, false, nil},
		{"go test có nháy", "", `go test -run "A|B" ./...`, false, false, nil},
		{"lệnh không chạy go test", "", "echo FULL > /tmp/x", true, true, nil},
		{"lệnh lạ không lộ go test", "", "npm test && go test -race ./...", true, false, [][]string{{"-race"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if c.makefile != "" {
				root = writeMakefile(t, c.makefile)
			}
			gi := inferGoFlags(c.cmd, root)
			if gi.ok != c.ok {
				t.Fatalf("ok = %v, muốn %v (%+v)", gi.ok, c.ok, gi)
			}
			if !c.ok {
				if gi.why == "" {
					t.Errorf("thiếu lý do khi không suy ra được cờ")
				}
				return
			}
			if gi.exact != c.exact || !slices.EqualFunc(gi.sets, c.sets, func(a, b []string) bool { return slices.Equal(a, b) }) {
				t.Fatalf("= %+v; muốn sets %v exact %v", gi, c.sets, c.exact)
			}
		})
	}
}

// Script sh đọc được: duyệt từng dòng thay vì coi là lệnh giấu cờ (verify.command dạng `sh <script>` không bị nới ra cả bộ khi script không
// gọi go test; gọi go test thì lấy đúng cờ của nó).
func TestInferGoFlagsReadsShellScript(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("rec.sh", "#!/bin/sh\n# ghi lần chạy\necho \"$1\" >> rec.log\nexit 0\n")
	write("ci.sh", "#!/bin/sh\r\nset -e\r\ngo vet ./...\r\ngo test -tags slow ./...\r\n")
	write("hide.sh", "GOTEST=\"go test -race\"\n$GOTEST ./...\n")
	abs := filepath.ToSlash(filepath.Join(root, "rec.sh"))
	cases := []struct {
		name, cmd string
		ok        bool
		sets      [][]string
	}{
		{"sh <script> không gọi go test", "sh rec.sh full", true, nil},
		{"đường dẫn tuyệt đối", "sh " + abs + " full", true, nil},
		{"script gọi go test có tag (CRLF)", "./ci.sh", true, [][]string{{"-tags=slow"}}},
		{"script giấu go test sau biến", "bash hide.sh", false, nil},
		{"script không tồn tại", "sh missing.sh", false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gi := inferGoFlags(c.cmd, root)
			if gi.ok != c.ok || (c.ok && !slices.EqualFunc(gi.sets, c.sets, func(a, b []string) bool { return slices.Equal(a, b) })) {
				t.Fatalf("= %+v; muốn ok %v sets %v", gi, c.ok, c.sets)
			}
		})
	}
}

func goOnlySel() affected.Selection {
	return affected.Selection{Scope: affected.TierGraph, Source: "bgraph", Commands: []affected.Command{
		{Runner: "go", Argv: []string{"go", "test", "./balance", "./tools/balancesim"}},
	}}
}

// Hồi quy phiếu cestlavie 9-1: lệnh `make check && make check-slow` bị thu hẹp thành `go test ./balance …` mất -tags slow, slow test không
// bao giờ chạy. Thu hẹp phải chạy phần chọn với từng bộ cờ của lệnh gốc.
func TestTestRunMakeTargetsKeepBuildTags(t *testing.T) {
	root := writeMakefile(t, cestlavieMakefile)
	sel := goOnlySel()
	ran, run := testRun(&sel, "make check && make check-slow", root, Runners{})
	want := "rc=0; (go test ./balance ./tools/balancesim) || rc=1; (go test -tags=slow ./balance ./tools/balancesim) || rc=1; exit $rc"
	if !run || ran != want {
		t.Fatalf("ran =\n%s\nmuốn\n%s", ran, want)
	}
	if sel.Scope != affected.TierGraph {
		t.Fatalf("suy ra được cờ thì vẫn thu hẹp: %+v", sel)
	}
}

// Không đọc được cờ của go test (giấu trong Makefile bằng biến): chạy đúng lệnh gốc, phần chọn nới ra full kèm lý do.
func TestTestRunUnknownGoFlagsRunsOriginal(t *testing.T) {
	root := writeMakefile(t, "GOTEST = go test -tags slow\ncheck-slow:\n\t$(GOTEST) ./...\n")
	sel := goOnlySel()
	cmd := "make check-slow"
	ran, run := testRun(&sel, cmd, root, Runners{})
	if !run || ran != cmd {
		t.Fatalf("phải chạy lệnh gốc: %q %v", ran, run)
	}
	if sel.Scope != affected.TierFull || len(sel.Commands) != 0 || !strings.Contains(fullReason(sel), affected.ReasonGoFlagsUnknown) {
		t.Fatalf("phần chọn phải nới ra full kèm lý do: %+v (%q)", sel, fullReason(sel))
	}
	// runner_args.go do người khai báo: dùng nó, không cần suy ra cờ.
	sel = goOnlySel()
	ran, _ = testRun(&sel, cmd, root, Runners{Args: map[string][]string{"go": {"-tags=slow"}}})
	if ran != "go test -tags=slow ./balance ./tools/balancesim" || sel.Scope != affected.TierGraph {
		t.Fatalf("runner_args.go: %q %+v", ran, sel)
	}
}

// (b): gói báo `[no test files]` dưới lệnh thu hẹp trong khi nó có tệp test chỉ build với một tag của lệnh gốc → lần thu hẹp không phủ gói đó.
func TestNarrowNoTestFilesGap(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module cestlavie\n\ngo 1.22\n")
	write("tools/balancesim/sim.go", "package balancesim\n")
	write("tools/balancesim/sim_test.go", "//go:build slow\n\npackage balancesim\n")
	write("tools/empty/empty.go", "package empty\n")
	write("tools/other/other_test.go", "//go:build plan9\n\npackage other\n") // chỉ build trên GOOS khác: không phải do thiếu tag
	log := filepath.Join(t.TempDir(), "verify.log")
	out := "ok  \tcestlavie/balance\t0.1s\n" +
		"?   \tcestlavie/tools/balancesim\t[no test files]\n" +
		"?   \tcestlavie/tools/empty\t[no test files]\n" +
		"?   \tcestlavie/tools/other\t[no test files]\n"
	if err := os.WriteFile(log, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	narrowed := func(argv ...string) affected.Selection {
		return affected.Selection{Scope: affected.TierGraph, Commands: []affected.Command{{Runner: "go", Argv: argv}}}
	}
	plain := narrowed("go", "test", "./balance", "./tools/...")
	cases := []struct {
		name string
		sel  affected.Selection
		cmd  string
		want []string
	}{
		// Lệnh gốc không đọc được cờ (runner_args.go đặt tay): tag nào cũng có thể là của lệnh gốc.
		{"lệnh gốc không rõ tag", plain, "./ci.sh", []string{"cestlavie/tools/balancesim"}},
		{"lệnh gốc có -tags slow", plain, "go test -tags slow ./...", []string{"cestlavie/tools/balancesim"}},
		{"lệnh gốc cũng không bật slow", plain, "go test ./...", nil},
		{"lệnh thu hẹp đã có tag", narrowed("go", "test", "-tags=slow", "./balance", "./tools/..."), "./ci.sh", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := narrowNoTestFiles(root, c.sel, c.cmd, log)
			if !slices.Equal(got, c.want) {
				t.Fatalf("= %v; muốn %v", got, c.want)
			}
		})
	}
}

// slowHarness là goHarness thêm gói sim chỉ có test dưới //go:build slow; test đó đỏ (như TestAfterlifeIsReachableAndComparableToALife của
// cestlavie: chỉ `make check-slow` bắt được).
func slowHarness(t *testing.T, verify string) *harness {
	h := goHarness(t)
	h.cfg.Eval.TestCommand = &verify
	h.write("Makefile", cestlavieMakefile)
	h.write("sim/sim.go", "package sim\n\nfunc Ratio() float64 { return 1.30 }\n")
	h.write("sim/sim_test.go", "//go:build slow\n\npackage sim\n\nimport \"testing\"\n\n"+
		"func TestRatio(t *testing.T) {\n\tif r := Ratio(); r > 1.35 {\n\t\tt.Fatalf(\"%.2fx > 1.35x\", r)\n\t}\n}\n")
	testutil.Git(t, h.root, "add", "-A")
	testutil.Git(t, h.root, "commit", "-m", "sim")
	return h
}

// Kịch bản phiếu cestlavie 9-1: lệnh kiểm chứng `make check && make check-slow`, b-feat làm đỏ slow test của gói đang sửa. Kiểm chứng thu hẹp
// phải chạy cả bộ cờ -tags slow và báo đỏ, không được xanh với `sim [no test files]`.
func TestVerifyMakeCheckSlowKeepsTags(t *testing.T) {
	h := slowHarness(t, "make check && make check-slow")
	h.behaveFeat(func() {
		h.write("sim/sim.go", "package sim\n\nfunc Ratio() float64 { return 1.38 }\n")
		h.write("done.txt", "ok\n")
	})
	id := h.runFeat("Chỉnh tỉ lệ của sim", "").TaskID
	vs := h.load(id).State.Verifications
	if len(vs) == 0 {
		t.Fatal("chưa kiểm chứng lần nào")
	}
	v := vs[0]
	if v.Passed || !strings.Contains(v.Ran, "go test -tags=slow ./sim") || v.Scope == string(affected.TierFull) {
		t.Fatalf("kiểm chứng thu hẹp phải chạy -tags slow và đỏ: %+v", v)
	}
	if b, _ := os.ReadFile(v.Log); !strings.Contains(string(b), "1.38x > 1.35x") {
		t.Fatalf("log phải có slow test đỏ:\n%s", b)
	}
	// Phân loại đỏ không được chạy lại TestRatio thiếu -tags slow rồi coi lần "xanh" đó là test hay đỏ.
	tk := h.load(id)
	if last := tk.State.LastVerification(); last == nil || last.Passed || tk.State.Status == task.StatusDone {
		t.Fatalf("tác vụ không được xanh/done: status=%s last=%+v", tk.State.Status, last)
	}
}

// (b) lưới an toàn: runner_args.go (người khai báo) không có tag nên lệnh thu hẹp báo `sim [no test files]`; lần đó không phủ gói: Bint chạy
// lại lệnh gốc (có -tags slow) và báo đỏ.
func TestVerifyNoTestFilesUnderNarrowRunsOriginal(t *testing.T) {
	h := slowHarness(t, "go test -tags slow ./...")
	h.cfg.Workflow.Verify.RunnerArgs = map[string][]string{"go": {}}
	h.behaveFeat(func() {
		h.write("sim/sim.go", "package sim\n\nfunc Ratio() float64 { return 1.38 }\n")
		h.write("done.txt", "ok\n")
	})
	id := h.runFeat("Chỉnh tỉ lệ của sim", "").TaskID
	vs := h.load(id).State.Verifications
	if len(vs) == 0 {
		t.Fatal("chưa kiểm chứng lần nào")
	}
	v := vs[0]
	if v.Passed || v.Ran != "" || v.Scope != string(affected.TierFull) || v.Selection == nil ||
		!strings.Contains(fullReason(*v.Selection), affected.ReasonNarrowNoTestFiles) {
		t.Fatalf("phải nới ra full, chạy lệnh gốc và đỏ: %+v sel=%+v", v, v.Selection)
	}
}
