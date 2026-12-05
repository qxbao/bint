package workflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
	"bint/internal/testreport"
	"bint/internal/testutil"
)

// Phân loại lần kiểm chứng đỏ (redtriage.go) trên module Go thật: test hay đỏ, đỏ sẵn ở mốc, đỏ do mã.
func triageHarness(t *testing.T, aTest string) *harness {
	t.Helper()
	h := newHarness(t)
	cmd := "go test -count=1 ./..."
	h.cfg.Eval.TestCommand = &cmd
	h.cfg.Workflow.Verify = config.WorkflowVerify{BintConfigFull: true}
	h.write("go.mod", "module example.com/m\n\ngo 1.21\n")
	h.write("a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	h.write("a/a_test.go", aTest)
	h.write(".gitignore", "*.mark\n")
	testutil.Git(t, h.root, "add", "-A")
	testutil.Git(t, h.root, "commit", "-m", "go module")
	return h
}

func lastRed(tk *task.Task) *task.Verification {
	for i := len(tk.State.Verifications) - 1; i >= 0; i-- {
		if v := tk.State.Verifications[i]; !v.Passed {
			return &v
		}
	}
	return nil
}

func TestTriageRed(t *testing.T) {
	t.Run("test hay đỏ: chạy lại xanh, không mở vòng sửa", func(t *testing.T) {
		mark := filepath.ToSlash(filepath.Join(t.TempDir(), "flaky.mark"))
		h := triageHarness(t, "package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestFlaky(t *testing.T) {\n"+
			"\tif _, err := os.Stat(\""+mark+"\"); err != nil {\n\t\tos.WriteFile(\""+mark+"\", nil, 0o644)\n\t\tt.Fatal(\"lần đầu đỏ\")\n\t}\n}\n")
		h.behaveFeat(func() { h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n"); h.write("done.txt", "ok\n") })
		res := h.runFeat("Đổi A thành 2", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redFlaky || len(red.RedTests) != 1 || !strings.Contains(red.RedTests[0], "TestFlaky") {
			t.Fatalf("muốn lần đỏ được phân loại flaky với TestFlaky: %+v", red)
		}
		if last := tk.State.LastVerification(); last == nil || !last.Passed {
			t.Errorf("sau khi chạy lại xanh phải có lần kiểm chứng xanh cuối: %+v", last)
		}
		if redVerification(tk) != nil {
			t.Errorf("test hay đỏ vẫn mở vòng sửa")
		}
	})

	t.Run("đỏ sẵn ở mốc tác vụ: không mở vòng sửa", func(t *testing.T) {
		h := triageHarness(t, "package a\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) { t.Fatal(\"đỏ từ trước\") }\n")
		h.behaveFeat(func() { h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n"); h.write("done.txt", "ok\n") })
		res := h.runFeat("Đổi A thành 2", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redPreexisting {
			t.Fatalf("muốn đỏ sẵn (preexisting): %+v", red)
		}
		if redVerification(tk) != nil {
			t.Errorf("đỏ sẵn vẫn mở vòng sửa")
		}
		if last := tk.State.LastVerification(); last == nil || last.Passed {
			t.Errorf("đỏ sẵn không được biến thành xanh (cổng done phải chặn): %+v", last)
		}
	})

	t.Run("đỏ do mã: test mới đỏ, mở vòng sửa", func(t *testing.T) {
		h := triageHarness(t, "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
		h.behaveFeat(func() {
			h.write("a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestNew(t *testing.T) {\n\tif A() != 3 {\n\t\tt.Fatal(\"A sai\")\n\t}\n}\n")
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Thêm TestNew", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redCode {
			t.Fatalf("muốn đỏ do mã (code): %+v", red)
		}
		if redVerification(tk) == nil {
			t.Errorf("đỏ do mã phải mở vòng sửa")
		}
	})
}

// Cổng done (donererun.go): test chỉ đỏ lúc máy tải bị gắn nhầm "đỏ sẵn" được chạy lại tuần tự trước khi chặn; test thật sự đỏ sẵn
// ở gói tác vụ không đụng tới được chấp nhận khi workflow.preexisting_red: accept.
func TestDoneGatePreexisting(t *testing.T) {
	t.Run("đỏ lúc phân loại nhưng xanh khi chạy lại ở cổng done: done", func(t *testing.T) {
		mark := filepath.ToSlash(filepath.Join(t.TempDir(), "count.mark"))
		// Đỏ ba lần đầu (kiểm chứng, chạy lại trên cây, chạy lại ở mốc) rồi xanh: như test nhạy tải.
		h := triageHarness(t, "package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestLoad(t *testing.T) {\n"+
			"\tb, _ := os.ReadFile(\""+mark+"\")\n\tos.WriteFile(\""+mark+"\", append(b, 'x'), 0o644)\n"+
			"\tif len(b) < 3 {\n\t\tt.Fatal(\"máy bận\")\n\t}\n}\n")
		h.behaveFeat(func() { h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n"); h.write("done.txt", "ok\n") })
		tk, res := h.runDoneGate()
		if tk.State.Status != task.StatusDone {
			t.Fatalf("muốn done sau khi chạy lại ở cổng done xanh: %s (%s)", tk.State.Status, res.Reason)
		}
		if red := lastRed(tk); red == nil || red.RedClass != redFlaky {
			t.Fatalf("lần đỏ phải được đổi thành flaky: %+v", red)
		}
		if !strings.Contains(strings.Join(res.Notes, "|"), "cổng done: chạy lại tuần tự") {
			t.Fatalf("phải đi qua lần chạy lại ở cổng done: %v", res.Notes)
		}
	})

	oldIn := func(t *testing.T, pkg string, accept bool) *task.Task {
		h := triageHarness(t, "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
		h.write(pkg+"/old_test.go", "package "+pkg+"\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) { t.Fatal(\"đỏ từ trước\") }\n")
		testutil.Git(t, h.root, "add", "-A")
		testutil.Git(t, h.root, "commit", "-m", "test đỏ sẵn")
		if accept {
			h.cfg.Workflow.PreexistingRed = config.PreexistingAccept
		}
		cmd := "go test -count=1 ./..."
		h.cfg.Eval.TestCommand = &cmd
		h.behaveFeat(func() { h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n"); h.write("done.txt", "ok\n") })
		tk, _ := h.runDoneGate()
		return tk
	}
	t.Run("đỏ sẵn ở gói khác, accept: done kèm đánh dấu chấp nhận", func(t *testing.T) {
		tk := oldIn(t, "b", true)
		if tk.State.Status != task.StatusDone {
			t.Fatalf("accept phải cho done: %s", tk.State.Status)
		}
		if v := tk.State.LastVerification(); v == nil || v.Passed || !v.AcceptedPreexisting {
			t.Fatalf("lần đỏ sẵn phải được đánh dấu chấp nhận: %+v", v)
		}
	})
	t.Run("đỏ sẵn, ask (mặc định): vẫn chờ người", func(t *testing.T) {
		if tk := oldIn(t, "b", false); tk.State.Status == task.StatusDone {
			t.Fatal("mặc định không được tự done khi còn test đỏ sẵn")
		}
	})
	t.Run("đỏ sẵn ở gói tác vụ đổi, accept: không áp", func(t *testing.T) {
		if tk := oldIn(t, "a", true); tk.State.Status == task.StatusDone {
			t.Fatal("tác vụ đổi gói của test đỏ thì accept không được áp")
		}
	})
}

func TestTouchedPackages(t *testing.T) {
	ts := []testreport.Test{{Package: "example.com/m/a", Name: "TestX"}, {Package: "example.com/m/b/c", Name: "TestY"}}
	if got := touchedPackages([]string{"a/a.go", "README.md"}, ts); len(got) != 1 || got[0] != "example.com/m/a" {
		t.Fatalf("got %v", got)
	}
	if got := touchedPackages([]string{"b/a.go"}, ts); len(got) != 0 {
		t.Fatalf("thư mục cha không phải gói con: %v", got)
	}
}

// runDoneGate chạy trọn b-do (classic, không b-req) tới cổng done và trả tác vụ.
func (h *harness) runDoneGate() (*task.Task, *Result) {
	h.t.Helper()
	r := h.runner()
	tk := h.newDo(r, NewTaskOptions{Request: "Đổi A thành 2", Variant: config.VariantClassic})
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, TaskRef: tk.State.ID})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.load(tk.State.ID), res
}

// Lỗi build có sẵn (monorepo nhiều go.mod): chỉ là đỏ sẵn khi gói không đổi, hỏng ở mốc với đúng các lỗi biên dịch đó; còn lại là đỏ do mã.
func TestTriageRedBuildPreexisting(t *testing.T) {
	const modA = "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"
	// setup dựng module gốc example.com/m (gói a, thêm extra) và, khi withBad, module lồng example.com/bad hỏng sẵn ở mốc. Lệnh kiểm chứng phủ cả hai
	// (dấu ; để module bad vẫn chạy khi a đỏ).
	setup := func(t *testing.T, aTest string, withBad bool, extra map[string]string) *harness {
		h := triageHarness(t, aTest)
		cmd := "go test -count=1 ./..."
		if withBad {
			cmd += " ; cd bad && go test -count=1 ./..."
			h.write("bad/go.mod", "module example.com/bad\n\ngo 1.21\n")
			h.write("bad/b.go", "package b\n\nfunc B() int { return \"không biên dịch được\" }\n")
			h.write("bad/b_test.go", "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n")
		}
		h.cfg.Eval.TestCommand = &cmd
		for f, c := range extra {
			h.write(f, c)
		}
		testutil.Git(t, h.root, "add", "-A")
		testutil.Git(t, h.root, "commit", "-m", "module hỏng sẵn")
		return h
	}
	// widen: Makefile mới ở gốc làm bgraph không thu hẹp mà chạy nguyên verify.command (phủ cả module bad lồng), như lần kiểm chứng rộng ở finalize.
	widen := func(h *harness) { h.write("Makefile", "all:\n\ttrue\n") }
	notes := func(res *Result) string { return strings.Join(res.Notes, "|") }

	t.Run("gói ngoài phạm vi đỏ build ở mốc: đỏ sẵn, không mở vòng sửa", func(t *testing.T) {
		h := setup(t, modA, true, nil)
		h.behaveFeat(func() {
			h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
			widen(h)
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Đổi A thành 2", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redPreexisting || len(red.RedTests) != 1 || red.RedTests[0] != "example.com/bad [build failed]" {
			t.Fatalf("muốn đỏ build sẵn (preexisting, example.com/bad): %+v; %+v; %v", red, tk.State.Verifications, res)
		}
		if redVerification(tk) != nil {
			t.Errorf("đỏ build sẵn vẫn mở vòng sửa")
		}
		if !strings.Contains(notes(res), "thu hẹp verify.command") {
			t.Errorf("thiếu ghi chú gợi ý thu hẹp verify.command: %v", res.Notes)
		}
	})
	t.Run("tác vụ đổi tệp trong gói build-failed: đỏ do mã", func(t *testing.T) {
		h := setup(t, modA, true, nil)
		h.behaveFeat(func() { h.write("bad/c.go", "package b\n\nfunc C() int { return 1 }\n"); h.write("done.txt", "ok\n") })
		res := h.runFeat("Thêm C vào bad", "")
		tk := h.load(res.TaskID)
		if red := lastRed(tk); red != nil && red.RedClass == redPreexisting {
			t.Fatalf("tác vụ đổi gói build-failed không được coi là đỏ sẵn: %+v", red)
		}
		if redVerification(tk) == nil {
			t.Errorf("đỏ build ở gói tác vụ đổi phải mở vòng sửa")
		}
	})
	t.Run("gói không đổi, build được ở mốc, bị làm hỏng qua gói dùng chung: đỏ do mã", func(t *testing.T) {
		h := setup(t, modA, false, map[string]string{
			"c/c.go":      "package c\n\nimport \"example.com/m/a\"\n\nfunc C() int { return a.A() }\n",
			"c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n", // có test để bgraph chọn c khi a đổi
		})
		h.behaveFeat(func() {
			h.write("a/a.go", "package a\n\nfunc A() string { return \"2\" }\n")
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Đổi A thành chuỗi", "")
		tk := h.load(res.TaskID)
		if red := lastRed(tk); red != nil && red.RedClass == redPreexisting {
			t.Fatalf("gói c build được ở mốc, không được coi là đỏ sẵn: %+v", red)
		}
		if redVerification(tk) == nil {
			t.Errorf("gói bị làm hỏng qua gói dùng chung phải mở vòng sửa")
		}
	})
	t.Run("gói vốn hỏng ở mốc nhưng tác vụ thêm lỗi mới qua gói dùng chung: đỏ do mã", func(t *testing.T) {
		h := setup(t, modA, false, map[string]string{
			"d/d.go":      "package d\n\nimport \"example.com/m/a\"\n\nvar _ int = \"lỗi sẵn có\"\n\nvar _ int = a.A()\n",
			"d/d_test.go": "package d\n\nimport \"testing\"\n\nfunc TestD(t *testing.T) {}\n",
		})
		h.behaveFeat(func() {
			h.write("a/a.go", "package a\n\nfunc A() string { return \"2\" }\n")
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Đổi A thành chuỗi", "")
		tk := h.load(res.TaskID)
		if red := lastRed(tk); red != nil && red.RedClass == redPreexisting {
			t.Fatalf("lỗi mới ở gói d (qua gói dùng chung) không được coi là đỏ sẵn: %+v", red)
		}
		if redVerification(tk) == nil {
			t.Errorf("lỗi build mới phải mở vòng sửa")
		}
	})
	t.Run("build đỏ sẵn kèm test đỏ do mã: đỏ do mã, ghi chú gói build đỏ sẵn", func(t *testing.T) {
		h := setup(t, modA, true, nil)
		h.behaveFeat(func() {
			h.write("a/a_test.go", modA+"\nfunc TestNew(t *testing.T) {\n\tif A() != 3 {\n\t\tt.Fatal(\"A sai\")\n\t}\n}\n")
			widen(h)
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Thêm TestNew", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redCode {
			t.Fatalf("muốn đỏ do mã (code): %+v; %v", red, res)
		}
		if redVerification(tk) == nil {
			t.Errorf("đỏ do mã phải mở vòng sửa")
		}
		if !strings.Contains(notes(res), "example.com/bad") || !strings.Contains(notes(res), "đỏ sẵn ở mốc") {
			t.Errorf("ghi chú phải nêu gói build đỏ sẵn, không cần sửa: %v", res.Notes)
		}
	})
	t.Run("build đỏ sẵn kèm test hay đỏ: preexisting, không ghi lần xanh giả", func(t *testing.T) {
		mark := filepath.ToSlash(filepath.Join(t.TempDir(), "flaky.mark"))
		h := setup(t, "package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestFlaky(t *testing.T) {\n"+
			"\tif _, err := os.Stat(\""+mark+"\"); err != nil {\n\t\tos.WriteFile(\""+mark+"\", nil, 0o644)\n\t\tt.Fatal(\"lần đầu đỏ\")\n\t}\n}\n", true, nil)
		h.behaveFeat(func() {
			h.write("a/a.go", "package a\n\nfunc A() int { return 2 }\n")
			widen(h)
			h.write("done.txt", "ok\n")
		})
		res := h.runFeat("Đổi A thành 2", "")
		tk := h.load(res.TaskID)
		red := lastRed(tk)
		if red == nil || red.RedClass != redPreexisting || len(red.RedTests) != 2 {
			t.Fatalf("muốn preexisting kèm TestFlaky và gói build: %+v; %v", red, res)
		}
		if last := tk.State.LastVerification(); last == nil || last.Passed {
			t.Errorf("còn lỗi build nên không được có lần kiểm chứng xanh: %+v", last)
		}
		if redVerification(tk) != nil {
			t.Errorf("không được mở vòng sửa")
		}
	})
}

func TestCompileErrors(t *testing.T) {
	text := "# example.com/bad [example.com/bad.test]\n.\\b.go:3:25: cannot use \"x\" (untyped string constant) as int value in return statement\n" +
		"./b.go:4:2: undefined: y\nFAIL\texample.com/bad [build failed]\n" +
		"# example.com/v\nvet: v.go:9:3: unreachable code\n" +
		"--- FAIL: TestX (0.00s)\n    x_test.go:12: không phải lỗi biên dịch\nb.go:7:1: ngoài khối lỗi\n"
	got := compileErrors(text)
	want := []string{
		"example.com/bad|b.go:3:25: cannot use \"x\" (untyped string constant) as int value in return statement",
		"example.com/bad|b.go:4:2: undefined: y",
		"example.com/v|v.go:9:3: unreachable code",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("thiếu %q trong %v", w, got)
		}
	}
	json := `{"Action":"output","Package":"p/x","Output":"# p/x\n"}` + "\n" + `{"Action":"output","Package":"p/x","Output":"x.go:1:2: lỗi\n"}` + "\n" +
		`{"Action":"fail","Package":"p/x","FailedBuild":"p/x"}` + "\n"
	if g := compileErrors(json); len(g) != 1 || !g["p/x|x.go:1:2: lỗi"] {
		t.Errorf("log -json: %v", g)
	}
	if g := compileErrors("go: updates to go.mod needed\nFAIL p [setup failed]\n"); len(g) != 0 {
		t.Errorf("không có dòng lỗi biên dịch: %v", g)
	}
}

func TestErrsSubset(t *testing.T) {
	set := func(s ...string) map[string]bool {
		m := map[string]bool{}
		for _, x := range s {
			m[x] = true
		}
		return m
	}
	for _, c := range []struct {
		name      string
		cur, base map[string]bool
		want      bool
	}{
		{"bằng nhau", set("a", "b"), set("a", "b"), true},
		{"tập con", set("a"), set("a", "b"), true},
		{"thêm lỗi mới", set("a", "c"), set("a", "b"), false},
		{"hiện tại rỗng: không đọc được", nil, set("a"), false},
		{"mốc rỗng: không đọc được", set("a"), nil, false},
	} {
		if got := errsSubset(c.cur, c.base); got != c.want {
			t.Errorf("%s: errsSubset = %v, muốn %v", c.name, got, c.want)
		}
	}
}

func TestParseModulePath(t *testing.T) {
	for in, want := range map[string]string{
		"module example.com/m\n\ngo 1.21\n":           "example.com/m",
		"// c\nmodule \"example.com/q\" // ghi chú\n": "example.com/q",
		"modulex example.com/m\n":                     "",
		"go 1.21\n":                                   "",
		"module\texample.com/t\r\n":                   "example.com/t",
	} {
		if got := parseModulePath(in); got != want {
			t.Errorf("parseModulePath(%q) = %q, muốn %q", in, got, want)
		}
	}
}

func TestLocateAndTouchBuildPkgs(t *testing.T) {
	mods := map[string]string{".": "example.com/m", "svc/a": "example.com/svc/a", "svc/a/v2": "example.com/svc/a/v2"}
	got, ok := locateBuildPkgs([]string{"example.com/svc/a/internal/x", "example.com/svc/a/v2", "example.com/m"}, mods)
	want := []buildPkg{
		{"example.com/svc/a/internal/x", "svc/a", "svc/a/internal/x"},
		{"example.com/svc/a/v2", "svc/a/v2", "svc/a/v2"},
		{"example.com/m", ".", "."},
	}
	if !ok || len(got) != len(want) {
		t.Fatalf("got %v ok=%v", got, ok)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("locate[%d] = %+v, muốn %+v", i, got[i], want[i])
		}
	}
	if _, ok := locateBuildPkgs([]string{"other.org/p"}, mods); ok {
		t.Errorf("gói ngoài mọi module phải không định vị được")
	}

	x := got[0]
	for _, c := range []struct {
		files []string
		want  bool
	}{
		{[]string{"svc/a/internal/x/x.go"}, true},
		{[]string{"svc/a/internal/y/y.go", "svc/b/x.go", "README.md"}, false},
		{[]string{"svc/a/go.mod"}, true},
		{[]string{"svc/a/go.sum"}, true},
		{[]string{"svc/b/go.mod", "go.mod"}, false},
		{[]string{"go.work"}, true},
		{[]string{`svc\a\internal\x\x_test.go`}, true},
		{nil, false},
	} {
		if got := x.touchedBy(c.files); got != c.want {
			t.Errorf("touchedBy(%v) = %v, muốn %v", c.files, got, c.want)
		}
	}
	if !got[2].touchedBy([]string{"main.go"}) || got[2].touchedBy([]string{"svc/a/main.go"}) {
		t.Errorf("gói ở gốc module chỉ khớp tệp ở gốc")
	}
}

func TestRedReportOfBuild(t *testing.T) {
	logOf := func(text string) *task.Verification {
		p := filepath.Join(t.TempDir(), "v.log")
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return &task.Verification{Log: p}
	}
	buildOnly := "FAIL\texample.com/bad [build failed]\nok  \texample.com/m/a\t0.01s\nFAIL\n"
	if f, tm, b, ok := redReportOf(logOf(buildOnly)); !ok || len(f)+len(tm) != 0 || len(b) != 1 || b[0] != "example.com/bad" {
		t.Errorf("chỉ lỗi build: %v %v %v %v", f, tm, b, ok)
	}
	if _, _, ok := redTestsOf(logOf(buildOnly)); ok {
		t.Errorf("redTestsOf vẫn phải từ chối log có lỗi build")
	}
	mixed := buildOnly + "--- FAIL: TestX (0.00s)\nFAIL\texample.com/m/a\t0.01s\n"
	if f, _, b, ok := redReportOf(logOf(mixed)); !ok || len(f) != 1 || len(b) != 1 {
		t.Errorf("test đỏ kèm lỗi build: %v %v %v", f, b, ok)
	}
	if _, _, _, ok := redReportOf(logOf("panic: boom\nFAIL\texample.com/m/a\t0.01s\nFAIL\texample.com/bad [build failed]\n")); ok {
		t.Errorf("panic vẫn không phân loại")
	}
	if _, _, _, ok := redReportOf(logOf("ok  \texample.com/m/a\t0.01s\n")); ok {
		t.Errorf("không có gì đỏ thì không phân loại")
	}
}

func TestBaseBuildRed(t *testing.T) {
	rep := testreport.Report{Measured: true, BuildFailed: []string{"p/a", "p/b"}}
	if !baseBuildRed(rep, []string{"p/a"}) || baseBuildRed(rep, []string{"p/a", "p/c"}) || baseBuildRed(testreport.Report{BuildFailed: []string{"p/a"}}, []string{"p/a"}) {
		t.Errorf("baseBuildRed sai")
	}
}
