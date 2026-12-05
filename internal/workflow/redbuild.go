package workflow

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"bint/internal/eval"
	"bint/internal/gitrepo"
	"bint/internal/task"
	"bint/internal/testreport"
)

// Lỗi BUILD có sẵn (gói không build được, vet đỏ, setup failed). Monorepo nhiều module Go (mỗi service một go.mod): lệnh kiểm chứng phủ cả repo
// thì module ngoài phạm vi phiếu không build được (vd syscall.Handle trên Windows) làm lần kiểm chứng đỏ và mở vòng sửa vô ích. Lỗi build chỉ được
// coi là đỏ sẵn khi MỌI gói build-failed (1) không có tệp nào của tác vụ (kể cả go.mod/go.sum của module đó) và (2) cũng không build được ở mốc tác vụ
// (biên dịch riêng các gói ấy trong worktree tạm dựng từ mốc, đúng thư mục module), và (3) tập dòng lỗi biên dịch của lần kiểm chứng là TẬP CON của
// tập ở mốc (compileErrors): tác vụ đổi gói dùng chung làm gói vốn hỏng hỏng thêm, hay mốc hỏng vì lý do khác (thiếu tệp bị git-ignore trong worktree
// tạm), thì không phải đỏ sẵn.
//
// Chủ ý: workflow.preexisting_red: accept KHÔNG áp cho đỏ build (doneRerun chỉ nhận lớp preexisting có test đỏ đọc được): cổng done vẫn do người quyết.

// triageMaxBuildPkgs: quá nhiều gói build-failed thì gần như chắc là do mã (hoặc môi trường hỏng toàn bộ): không phân loại.
const triageMaxBuildPkgs = 40

// buildPkg là một gói build-failed đã định vị: ModDir là thư mục của go.mod chứa nó, Dir là thư mục của chính gói (cả hai tương đối gốc repo, gạch
// xuôi; "." là gốc).
type buildPkg struct {
	Pkg, ModDir, Dir string
}

// parseModulePath đọc đường dẫn module từ nội dung go.mod; rỗng khi không có dòng `module`.
func parseModulePath(data string) string {
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		rest, ok := strings.CutPrefix(line, "module")
		if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t' && rest[0] != '"' && rest[0] != '`') {
			continue
		}
		if i := strings.Index(rest, "//"); i >= 0 {
			rest = rest[:i]
		}
		return strings.Trim(strings.TrimSpace(rest), "\"`")
	}
	return ""
}

// locateBuildPkgs gán mỗi gói (đường dẫn import) cho module có đường dẫn là tiền tố dài nhất (mods: thư mục go.mod → đường dẫn module). ok=false khi có
// gói không thuộc module nào (không biết chạy ở đâu: không phân loại được).
func locateBuildPkgs(pkgs []string, mods map[string]string) ([]buildPkg, bool) {
	out := make([]buildPkg, 0, len(pkgs))
	for _, p := range pkgs {
		best, bestDir := "", ""
		for dir, mp := range mods {
			if mp == "" || (p != mp && !strings.HasPrefix(p, mp+"/")) {
				continue
			}
			if len(mp) > len(best) || len(mp) == len(best) && dir < bestDir {
				best, bestDir = mp, dir
			}
		}
		if best == "" {
			return nil, false
		}
		out = append(out, buildPkg{Pkg: p, ModDir: bestDir, Dir: path.Join(bestDir, strings.TrimPrefix(strings.TrimPrefix(p, best), "/"))})
	}
	return out, true
}

// touchedBy: có tệp trong files (tương đối gốc repo) thuộc gói này: tệp nằm trong thư mục của gói, go.mod/go.sum của module chứa nó, hoặc go.work(.sum)
// ở bất cứ đâu (đổi workspace đổi cách resolve mọi module).
func (b buildPkg) touchedBy(files []string) bool {
	for _, f := range files {
		f = path.Clean(strings.ReplaceAll(f, `\`, "/"))
		d, name := path.Dir(f), path.Base(f)
		switch {
		case name == "go.work" || name == "go.work.sum":
			return true
		case (name == "go.mod" || name == "go.sum") && d == b.ModDir:
			return true
		case d == b.Dir:
			return true
		}
	}
	return false
}

// buildFlags giữ các cờ của lệnh kiểm chứng ảnh hưởng tới việc build (tag, race, mod…), bỏ cờ chỉ đổi cách chạy hay đo.
func buildFlags(flags []string) []string {
	var out []string
	for _, f := range flags {
		switch goFlagName(f) {
		case "-tags", "-mod", "-modfile", "-overlay", "-race", "-msan", "-asan", "-vet", "-gcflags", "-asmflags", "-ldflags", "-trimpath", "-pgo":
			out = append(out, f)
		}
	}
	return out
}

// goModules liệt kê các go.mod của cây root (đã theo dõi và chưa theo dõi nhưng không bị ignore): thư mục tương đối → đường dẫn module.
func goModules(ctx context.Context, root string) map[string]string {
	out, err := gitrepo.Run(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob)**/go.mod")
	if err != nil {
		return nil
	}
	mods := map[string]string{}
	for l := range strings.SplitSeq(out, "\x00") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(l)))
		if err != nil {
			continue
		}
		if mp := parseModulePath(string(data)); mp != "" {
			mods[path.Dir(path.Clean(l))] = mp
		}
	}
	return mods
}

// buildPreexisting: mọi gói build-failed của lần kiểm chứng nằm ngoài phần tác vụ đã sửa và cũng không build được ở mốc tác vụ (đỏ build sẵn từ
// trước). Trả false khi không chắc (không định vị được gói, không dựng được worktree, bị huỷ: xem ctx.Err()).
// curLog là log của lần kiểm chứng đỏ: dòng lỗi biên dịch của nó phải đọc được và là tập con của dòng lỗi ở mốc (compileErrors).
func (r *Runner) buildPreexisting(ctx context.Context, rs *runState, root string, build []string, flags []string, limit time.Duration, logBase, curLog string) bool {
	base := strings.TrimSpace(rs.t.State.Base)
	if base == "" || len(build) == 0 || len(build) > triageMaxBuildPkgs {
		return false
	}
	curData, err := os.ReadFile(curLog)
	if err != nil {
		return false
	}
	curErrs := compileErrors(string(curData))
	if len(curErrs) == 0 {
		return false
	}
	locs, ok := locateBuildPkgs(build, goModules(ctx, root))
	if !ok {
		return false
	}
	files, err := task.ChangedFiles(ctx, root, base)
	if err != nil {
		return false
	}
	files = unionSorted(files, rs.t.State.Touched)
	for _, l := range locs {
		if l.touchedBy(files) {
			return false
		}
	}
	// Khoá trước khi dựng worktree: worktree không nằm chờ khoá (và được dọn trước khi nhả khoá).
	lock, locked := r.lockStep(ctx, rs, "verify", LockExclusive)
	if !locked {
		return false
	}
	defer lock.Release()
	wt, cleanupWT, err := addTempWorktree(ctx, root, r.Tasks.Dir, "rb", base)
	if err != nil {
		return false
	}
	defer cleanupWT()

	byMod := map[string][]string{}
	var mods []string
	for _, l := range locs {
		if _, seen := byMod[l.ModDir]; !seen {
			mods = append(mods, l.ModDir)
		}
		byMod[l.ModDir] = append(byMod[l.ModDir], l.Pkg)
	}
	slices.Sort(mods)
	bf := strings.Join(buildFlags(flags), " ")
	baseErrs := map[string]bool{}
	for i, md := range mods {
		parts := []string{"go", "test", "-count=1", "-run", "'^$'"}
		if bf != "" {
			parts = append(parts, bf)
		}
		cmd := strings.Join(append(parts, byMod[md]...), " ")
		log := rs.t.LogPath(fmt.Sprintf("%s-basebuild-%d.log", logBase, i+1))
		env := eval.VerifyEnvFrom(verifyEnviron())
		tmp, cleanup := r.verifyTempDir()
		if tmp != "" {
			env = append(env, verifyTempEnv(tmp)...)
		}
		done := r.beginActivity(rs.t.State.ID, task.ActivityRerun, cmd, log)
		res := eval.RunShell(ctx, filepath.Join(wt, filepath.FromSlash(md)), cmd, limit+time.Minute, log, env)
		done()
		cleanup()
		if ctx.Err() != nil || res.OK() {
			return false
		}
		data, _ := os.ReadFile(log)
		if !baseBuildRed(testreport.Parse(string(data)), byMod[md]) {
			return false
		}
		for e := range compileErrors(string(data)) {
			baseErrs[e] = true
		}
	}
	return errsSubset(curErrs, baseErrs)
}

var (
	// buildHeaderRe: dòng đầu khối lỗi của một gói trong đầu ra `go test`/`go build` (`# pkg` hoặc `# pkg [pkg.test]`).
	buildHeaderRe = regexp.MustCompile(`^# (\S+)`)
	// compileErrRe: dòng lỗi biên dịch/vet `<tệp>.go:<dòng>:<cột>: <nội dung>` (có thể có tiền tố `vet: `). Bắt buộc có cột và đứng đầu dòng: dòng
	// log của test (`    a_test.go:12: ...`) không khớp.
	compileErrRe = regexp.MustCompile(`^(?:vet: )?(\S+?\.go):(\d+):(\d+): (.+)$`)
)

// compileErrors gom dòng lỗi biên dịch trong log (văn bản hay `go test -json`) thành tập khoá `<gói>|<tên tệp>:<dòng>:<cột>: <nội dung>`: gói lấy từ
// tiêu đề `# <gói>` đứng trước; đường dẫn tệp chuẩn hoá (`./`, `\`) và chỉ giữ tên tệp, vì hai log chạy ở thư mục khác nhau (gốc repo hay thư mục
// module) in đường dẫn tương đối khác nhau.
func compileErrors(text string) map[string]bool {
	set := map[string]bool{}
	pkg := ""
	for line := range strings.SplitSeq(plainGoLog(text), "\n") {
		line = strings.TrimRight(line, "\r")
		if m := buildHeaderRe.FindStringSubmatch(line); m != nil {
			pkg = m[1]
			continue
		}
		if m := compileErrRe.FindStringSubmatch(line); m != nil && pkg != "" {
			f := path.Base(strings.ReplaceAll(m[1], `\`, "/"))
			set[pkg+"|"+f+":"+m[2]+":"+m[3]+": "+strings.TrimSpace(m[4])] = true
			continue
		}
		if line != "" && line[0] != ' ' && line[0] != '\t' {
			if strings.HasPrefix(line, "FAIL") || strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "ok\t") || strings.HasPrefix(line, "?") ||
				strings.HasPrefix(line, "---") || strings.HasPrefix(line, "===") || strings.HasPrefix(line, "panic:") {
				pkg = ""
			}
		}
	}
	return set
}

// plainGoLog đổi log `go test -json` về văn bản (ghép Output theo từng gói); log văn bản trả nguyên.
func plainGoLog(text string) string {
	if !(testreport.GoJSON{}).Detect(text) {
		return text
	}
	var order []string
	outs := map[string]*strings.Builder{}
	for l := range strings.SplitSeq(text, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var ev struct{ Action, Package, ImportPath, Output string }
		if json.Unmarshal([]byte(l), &ev) != nil || ev.Output == "" || (ev.Action != "output" && ev.Action != "build-output") {
			continue
		}
		k := ev.Package + "\x00" + ev.ImportPath
		if outs[k] == nil {
			outs[k] = &strings.Builder{}
			order = append(order, k)
		}
		outs[k].WriteString(ev.Output)
	}
	var b strings.Builder
	for _, k := range order {
		b.WriteString(outs[k].String())
		b.WriteString("\n")
	}
	return b.String()
}

// errsSubset: cur không rỗng, base không rỗng và mọi lỗi của cur đều có ở base.
func errsSubset(cur, base map[string]bool) bool {
	if len(cur) == 0 || len(base) == 0 {
		return false
	}
	for e := range cur {
		if !base[e] {
			return false
		}
	}
	return true
}

// baseBuildRed: báo cáo của lần biên dịch ở mốc cho thấy mọi gói pkgs đều build-failed.
func baseBuildRed(rep testreport.Report, pkgs []string) bool {
	if !rep.Measured {
		return false
	}
	for _, p := range pkgs {
		if !slices.Contains(rep.BuildFailed, p) {
			return false
		}
	}
	return true
}

// buildNames là các mục RedTests của gói build-failed.
func buildNames(build []string) []string {
	out := make([]string, len(build))
	for i, p := range build {
		out[i] = p + " [build failed]"
	}
	return out
}
