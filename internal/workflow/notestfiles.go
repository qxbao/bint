package workflow

import (
	"bufio"
	"go/build/constraint"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"bint/internal/affected"
)

// Lưới an toàn của kiểm hẹp: lệnh thu hẹp báo `[no test files]` cho một gói mà thư mục của nó có tệp test chỉ build với tag lệnh gốc bật
// (phiếu cestlavie 9-1: `cestlavie/tools/balancesim [no test files]` vì test chỉ có dưới //go:build slow). Lần thu hẹp đó không phủ gói, không
// được tính là xanh: người gọi nới ra full và chạy lại lệnh gốc (coverGap).

var noTestFilesRe = regexp.MustCompile(`(?m)^\?\s+(\S+)\s+\[no test files\]`)

// narrowedSel là phần chọn sel với lệnh đã mang cờ thật sẽ chạy (withRunnerArgs với cờ go test suy ra từ cmd).
func narrowedSel(sel affected.Selection, cmd, root string, runnerArgs map[string][]string) affected.Selection {
	var goSets [][]string
	if _, set := runnerArgs["go"]; !set {
		goSets = inferGoFlags(cmd, root).sets
	}
	return withRunnerArgs(sel, goSets, runnerArgs)
}

// coverGap: lần chạy phần chọn sel (scope hẹp) với log logPath đã xanh nhưng không phủ gói có test chỉ build với tag của lệnh gốc
// (narrowNoTestFiles). Khi đó nới sel ra full (ReasonNarrowNoTestFiles) và trả true: người gọi chạy lại lệnh gốc cmd.
func coverGap(root string, sel *affected.Selection, cmd string, runnerArgs map[string][]string, logPath string) bool {
	if sel.Scope == affected.TierFull || sel.Scope == affected.TierNone || logPath == "" {
		return false
	}
	gap := narrowNoTestFiles(root, narrowedSel(*sel, cmd, root, runnerArgs), cmd, logPath)
	if len(gap) == 0 {
		return false
	}
	widenFull(sel, affected.ReasonNarrowNoTestFiles, "lệnh thu hẹp báo [no test files] cho gói có test chỉ build với tag của lệnh gốc: "+
		strings.Join(gap, ", "))
	return true
}

// narrowNoTestFiles trả các gói (import path) mà log của lệnh thu hẹp (sel, lệnh đã mang cờ thật) báo `[no test files]` trong khi thư mục gói
// có tệp *_test.go build được trên máy này với tag của lệnh gốc cmd nhưng không với tag của lệnh thu hẹp nào. Không đọc được cờ của cmd
// (inferGoFlags không chính xác) thì coi như lệnh gốc có thể bật tag bất kỳ.
func narrowNoTestFiles(root string, sel affected.Selection, cmd, logPath string) []string {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil
	}
	ms := noTestFilesRe.FindAllStringSubmatch(string(data), -1)
	if len(ms) == 0 {
		return nil
	}
	var narrow [][]string
	mods := map[string]string{} // đường dẫn module → thư mục
	for _, c := range sel.Commands {
		if c.Runner != "go" {
			continue
		}
		narrow = append(narrow, goBuildTags(c.Argv))
		dir := filepath.Join(root, filepath.FromSlash(c.Project))
		if m := goModulePath(dir); m != "" {
			mods[m] = dir
		}
	}
	if len(narrow) == 0 {
		return nil
	}
	var orig [][]string // nil: không rõ (tag bất kỳ)
	if gi := inferGoFlags(cmd, root); gi.ok && gi.exact {
		if len(gi.sets) == 0 {
			return nil // lệnh gốc không chạy go test nào
		}
		for _, s := range gi.sets {
			orig = append(orig, goBuildTags(append([]string{"go", "test"}, s...)))
		}
	}
	var gap []string
	for _, m := range ms {
		pkg := m[1]
		dir := pkgDir(mods, pkg)
		if dir == "" || slices.Contains(gap, pkg) {
			continue
		}
		if tagGatedTests(dir, narrow, orig) {
			gap = append(gap, pkg)
		}
	}
	return gap
}

// pkgDir là thư mục của gói pkg theo các module mods; rỗng khi không thuộc module nào.
func pkgDir(mods map[string]string, pkg string) string {
	for m, dir := range mods {
		if pkg == m {
			return dir
		}
		if rest, ok := strings.CutPrefix(pkg, m+"/"); ok {
			return filepath.Join(dir, filepath.FromSlash(rest))
		}
	}
	return ""
}

// goModulePath là đường dẫn module trong go.mod của dir (rỗng khi không có).
func goModulePath(dir string) string {
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`)
		}
	}
	return ""
}

// goBuildTags là tag build mà lệnh go test argv bật (-tags, cùng "race" khi có -race).
func goBuildTags(argv []string) []string {
	var tags []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, val, has := strings.Cut(strings.TrimLeft(a, "-"), "=")
		switch name {
		case "race":
			if !has || val == "true" {
				tags = append(tags, "race")
			}
		case "tags":
			if !has && i+1 < len(argv) {
				val, has = argv[i+1], true
				i++
			}
			if has {
				tags = append(tags, strings.FieldsFunc(val, func(r rune) bool { return r == ',' || r == ' ' })...)
			}
		}
	}
	return tags
}

// tagGatedTests: thư mục dir có tệp *_test.go build được trên máy này với tag của lệnh gốc (orig; nil là tag bất kỳ) mà không build với
// bộ tag nào của lệnh thu hẹp (narrow).
func tagGatedTests(dir string, narrow, orig [][]string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, "_test.go") || !goodOSArchFile(name) {
			continue
		}
		expr := goBuildExpr(filepath.Join(dir, name))
		if expr == nil {
			continue // không có ràng buộc: [no test files] không do tag
		}
		builds := func(tags []string, anyTag bool) bool {
			return expr.Eval(func(tag string) bool { return goTagOn(tag, tags, anyTag) })
		}
		if slices.ContainsFunc(narrow, func(tags []string) bool { return builds(tags, false) }) {
			continue
		}
		if orig == nil && builds(nil, true) || slices.ContainsFunc(orig, func(tags []string) bool { return builds(tags, false) }) {
			return true
		}
	}
	return false
}

// goBuildExpr là ràng buộc build (//go:build, không có thì gộp các // +build) ở đầu tệp; nil khi không có hoặc không đọc được.
func goBuildExpr(file string) constraint.Expr {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var plus constraint.Expr
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "package ") {
			break
		}
		switch {
		case constraint.IsGoBuild(l):
			if x, err := constraint.Parse(l); err == nil {
				return x
			}
			return nil
		case constraint.IsPlusBuild(l):
			if x, err := constraint.Parse(l); err == nil {
				if plus == nil {
					plus = x
				} else {
					plus = &constraint.AndExpr{X: plus, Y: x}
				}
			}
		}
	}
	return plus
}

var (
	knownGOOS = map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true, "illumos": true,
		"ios": true, "js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true,
		"windows": true, "zos": true}
	knownGOARCH = map[string]bool{"386": true, "amd64": true, "amd64p32": true, "arm": true, "armbe": true, "arm64": true, "arm64be": true,
		"loong64": true, "mips": true, "mipsle": true, "mips64": true, "mips64le": true, "mips64p32": true, "mips64p32le": true, "ppc": true,
		"ppc64": true, "ppc64le": true, "riscv": true, "riscv64": true, "s390": true, "s390x": true, "sparc": true, "sparc64": true, "wasm": true}
	unixGOOS = map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true, "illumos": true,
		"ios": true, "linux": true, "netbsd": true, "openbsd": true, "solaris": true}
)

// goTagOn: tag build có bật trên máy này với các tag tags (anyTag: mọi tag tự đặt đều coi là bật).
func goTagOn(tag string, tags []string, anyTag bool) bool {
	switch {
	case knownGOOS[tag]:
		return tag == runtime.GOOS || tag == "linux" && runtime.GOOS == "android" || tag == "solaris" && runtime.GOOS == "illumos" ||
			tag == "darwin" && runtime.GOOS == "ios"
	case tag == "unix":
		return unixGOOS[runtime.GOOS]
	case knownGOARCH[tag]:
		return tag == runtime.GOARCH
	case tag == "gc" || tag == "cgo" || strings.HasPrefix(tag, "go1."):
		return true
	case tag == "gccgo":
		return false
	}
	return anyTag || slices.Contains(tags, tag)
}

// goodOSArchFile: hậu tố _GOOS/_GOARCH của tên tệp (nếu có) khớp máy này.
func goodOSArchFile(name string) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".go"), "_test")
	l := strings.Split(base, "_")
	n := len(l)
	switch {
	case n >= 3 && knownGOOS[l[n-2]] && knownGOARCH[l[n-1]]:
		return l[n-2] == runtime.GOOS && l[n-1] == runtime.GOARCH
	case n >= 2 && knownGOOS[l[n-1]]:
		return l[n-1] == runtime.GOOS
	case n >= 2 && knownGOARCH[l[n-1]]:
		return l[n-1] == runtime.GOARCH
	}
	return true
}
