package testutil

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"bint/internal/fslock"
)

func TestTrimResultLine(t *testing.T) {
	cases := []struct{ in, want string }{
		{"PASS\n", ""},
		{"--- FAIL: TestX (0.00s)\n    x_test.go:1: boom\nFAIL\n", "--- FAIL: TestX (0.00s)\n    x_test.go:1: boom\n"},
		{"=== RUN   TestA\n\x16=== NAME  \n\x16PASS\n", "=== RUN   TestA\n\x16=== NAME  \n"},
		{"PASS\r\n", ""},
		{"panic: x\nexit\n", "panic: x\nexit\n"},
	}
	for _, c := range cases {
		if got := string(trimResultLine([]byte(c.in))); got != c.want {
			t.Errorf("trimResultLine(%q) = %q, muốn %q", c.in, got, c.want)
		}
	}
}

func TestShardProcsSkipsFilteredRuns(t *testing.T) {
	t.Setenv(envShardChild, "")
	t.Setenv(envShardProcs, "4")
	if got := shardProcs([]string{"-test.v=test2json", "-test.timeout=10m"}); got != 4 {
		t.Fatalf("không cờ lọc: %d, muốn 4", got)
	}
	for _, a := range []string{"-test.run=^TestA$", "-test.skip=X", "-test.coverprofile=c.out", "-test.cpuprofile=p", "-test.bench=."} {
		if got := shardProcs([]string{a}); got != 0 {
			t.Errorf("%s: %d, muốn 0 (không chia)", a, got)
		}
	}
	t.Setenv(envShardProcs, "1")
	if got := shardProcs(nil); got != 0 {
		t.Errorf("%s=1: %d, muốn 0", envShardProcs, got)
	}
	t.Setenv(envShardProcs, "4")
	t.Setenv(envShardChild, "1")
	if got := shardProcs(nil); got != 0 {
		t.Errorf("tiến trình con: %d, muốn 0", got)
	}
}

func TestSplitTestlog(t *testing.T) {
	rest, p := splitTestlog([]string{"-test.v=true", "-test.testlogfile=C:/o/testlog.txt", "-test.paniconexit0"})
	if p != "C:/o/testlog.txt" || len(rest) != 2 {
		t.Fatalf("rest=%v path=%q", rest, p)
	}
}

func TestCompactTestlogDropsTempAndDuplicates(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "mod", "pkg")
	tmp := filepath.Join(root, "tmp")
	scratch := filepath.Join(tmp, "TestX123", "repo", "a.txt")
	c := newTestlogCompactor(mod, tmp)
	batch := testlogMagic +
		"getenv HOME\n" +
		"getenv HOME\n" +
		"open testdata/golden.txt\n" +
		"stat " + scratch + "\n" +
		"open " + scratch + "\n" +
		"chdir " + filepath.Join(tmp, "TestX123") + "\n" +
		"stat repo/b.txt\n" +
		"chdir " + mod + "\n" +
		"open testdata/golden.txt\n"
	c.add(batch)
	c.add(batch) // mẻ thứ hai trùng hoàn toàn: không thêm dòng nào
	want := testlogMagic +
		"chdir " + mod + "\n" +
		"getenv HOME\n" +
		"open " + filepath.Join(mod, "testdata", "golden.txt") + "\n" +
		"chdir " + filepath.Join(tmp, "TestX123") + "\n"
	if got := c.buf.String(); got != want {
		t.Fatalf("nhật ký rút gọn:\n%s\nmuốn:\n%s", got, want)
	}
}

func TestCompactTestlogKeepsTempWhenModuleInTemp(t *testing.T) {
	tmp := t.TempDir()
	mod := filepath.Join(tmp, "mod")
	c := newTestlogCompactor(mod, tmp)
	c.add(testlogMagic + "open " + filepath.Join(tmp, "other", "x.txt") + "\n")
	if !strings.Contains(c.buf.String(), filepath.Join(tmp, "other", "x.txt")) {
		t.Fatalf("module nằm trong thư mục tạm thì không được bỏ dòng: %q", c.buf.String())
	}
}

func TestUnderDir(t *testing.T) {
	base := filepath.Join(t.TempDir(), "a")
	cases := []struct {
		path string
		want bool
	}{
		{base, true},
		{filepath.Join(base, "b", "c"), true},
		{filepath.Join(filepath.Dir(base), "ab"), false},
		{filepath.Dir(base), false},
	}
	for _, c := range cases {
		if got := underDir(c.path, base); got != c.want {
			t.Errorf("underDir(%q, %q) = %v, muốn %v", c.path, base, got, c.want)
		}
	}
}

func TestPlanBatchesGroupsShortMeasuredTests(t *testing.T) {
	known := map[string]float64{"TestLong": 30, "TestMid": 2.5, "TestA": 1.5, "TestB": 1.5, "TestC": 1.5, "TestD": 0.1, "TestE": 0.1}
	got := planBatches([]string{"TestA", "TestNew", "TestB", "TestLong", "TestC", "TestMid", "TestD", "TestE"}, known)
	want := [][]string{{"TestNew"}, {"TestLong"}, {"TestMid"}, {"TestA", "TestB"}, {"TestC", "TestD", "TestE"}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Fatalf("planBatches = %v, muốn %v", got, want)
	}
	if got := planBatches([]string{"TestX", "TestY"}, nil); len(got) != 2 {
		t.Fatalf("chưa đo: mỗi test một mẻ, được %v", got)
	}
}

// Số đo không phình theo việc đổi tên test: tên không còn trong gói bị bỏ, test chưa chạy lần này (phần khác của
// BINT_TEST_SPLIT) giữ số cũ, số mới thay số cũ.
func TestMergeDurationsDropsRemovedTests(t *testing.T) {
	old := map[string]float64{"TestChaoA": 1, "TestKeep": 2, "TestOtherPart": 3}
	measured := map[string]float64{"TestChaoB": 1.5, "TestKeep": 2.5}
	got := mergeDurations(old, measured, []string{"TestChaoB", "TestKeep", "TestOtherPart", "TestNeverRun"})
	want := map[string]float64{"TestChaoB": 1.5, "TestKeep": 2.5, "TestOtherPart": 3}
	if !maps.Equal(got, want) {
		t.Fatalf("mergeDurations = %v, muốn %v", got, want)
	}
}

func TestSweepDurationsRemovesStaleFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{"fresh.json": time.Hour, "stale.json": durationsStaleAfter + time.Hour,
		"stale.json.123.tmp": durationsStaleAfter + time.Hour, "other.txt": durationsStaleAfter + time.Hour} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	sweepDurations(dir, now)
	var left []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		left = append(left, e.Name())
	}
	if want := []string{"fresh.json", "other.txt"}; !slices.Equal(left, want) {
		t.Fatalf("còn lại %v, muốn %v", left, want)
	}
}

func TestSplitNamesPartitionsDeterministically(t *testing.T) {
	names := []string{"TestE", "TestA", "TestD", "TestC", "TestB"}
	var all []string
	for k := 1; k <= 2; k++ {
		all = append(all, splitNames(names, k, 2)...)
	}
	if got, want := splitNames(names, 1, 2), []string{"TestA", "TestC", "TestE"}; !slices.Equal(got, want) {
		t.Fatalf("phần 1/2 = %v, muốn %v", got, want)
	}
	slices.Sort(all)
	if want := []string{"TestA", "TestB", "TestC", "TestD", "TestE"}; !slices.Equal(all, want) {
		t.Fatalf("gộp các phần = %v, muốn đúng mọi test một lần", all)
	}
	if got := splitNames(names[:1], 2, 3); len(got) != 0 {
		t.Fatalf("phần không có test: %v", got)
	}
}

func TestShardSplitParsesEnv(t *testing.T) {
	for v, want := range map[string][2]int{"": {1, 1}, "2/3": {2, 3}, "1/1": {1, 1}, "0/2": {1, 1}, "3/2": {1, 1}, "x": {1, 1}, "1/0": {1, 1}} {
		t.Setenv(envShardSplit, v)
		if k, n := shardSplit(); k != want[0] || n != want[1] {
			t.Errorf("%s=%q: %d/%d, muốn %d/%d", envShardSplit, v, k, n, want[0], want[1])
		}
	}
}

// Vai trò của binary test khi chạy lại làm tiến trình phụ cho TestExitWithParentStopsOrphanBatch.
const envOrphanRole = "BINT_TESTUTIL_ORPHAN_ROLE"

func TestExitWithParentHelper(t *testing.T) {
	dir := os.Getenv("BINT_TESTUTIL_ORPHAN_DIR")
	switch os.Getenv(envOrphanRole) {
	case "parent": // khởi động một mẻ giả rồi thoát ngay, không chờ: mẻ thành mồ côi
		cmd := exec.Command(os.Args[0], "-test.run=^TestExitWithParentHelper$")
		cmd.Env = append(os.Environ(), envOrphanRole+"=orphan", envShardParent+"="+strconv.Itoa(os.Getpid()))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for !fileExists(filepath.Join(dir, "ready")) {
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(0)
	case "orphan": // giữ khoá tới khi thoát; hệ điều hành nhả khoá khi tiến trình chết
		f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if busy, err := fslock.Try(f, true); err != nil || busy {
			t.Fatalf("khoá: busy=%v err=%v", busy, err)
		}
		exitWithParent()
		if os.Getenv(envShardParent) != "" {
			t.Fatal("exitWithParent phải xoá biến PID cha khỏi môi trường của tiến trình cháu")
		}
		os.WriteFile(filepath.Join(dir, "ready"), nil, 0o644)
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
}

func TestExitWithParentStopsOrphanBatch(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitWithParentHelper$")
	cmd.Env = append(os.Environ(), envOrphanRole+"=parent", "BINT_TESTUTIL_ORPHAN_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tiến trình cha giả: %v\n%s", err, out)
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		busy, err := fslock.Try(f, true)
		if err != nil {
			t.Fatal(err)
		}
		if !busy {
			return // mẻ mồ côi đã thoát
		}
		if time.Now().After(deadline) {
			t.Fatal("mẻ mồ côi vẫn chạy sau khi tiến trình cha thoát")
		}
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestLongestFirstPutsUnmeasuredThenSlowest(t *testing.T) {
	known := map[string]float64{"TestA": 1, "TestB": 30, "TestC": 5}
	got := longestFirst([]string{"TestA", "TestNew1", "TestB", "TestC", "TestNew2"}, known)
	want := []string{"TestNew1", "TestNew2", "TestB", "TestC", "TestA"}
	if !slices.Equal(got, want) {
		t.Fatalf("longestFirst = %v, muốn %v", got, want)
	}
}
