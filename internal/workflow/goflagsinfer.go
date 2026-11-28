package workflow

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Lệnh kiểm chứng của phiếu thường không phải `go test` thuần: `make check && make check-slow` (check-slow chạy `go test -tags slow ./...`),
// `go vet ./... && go test -race ./...`. Kiểm hẹp chạy `go test <gói>` do bgraph dựng nên phải mang đúng cờ build của từng lần gọi go test
// trong lệnh gốc (-tags, -race, -count, -timeout, -short…); không thì slow test không bao giờ chạy mà tác vụ vẫn xanh (phiếu cestlavie 9-1).
// inferGoFlags đọc các lần gọi go test thấy được trong lệnh, kể cả recipe của đích make trong Makefile ở gốc repo. Lần gọi nào bị giấu
// (biến Makefile, script, GOFLAGS, go test lồng trong lệnh khác) thì không suy ra được: người gọi chạy đúng lệnh gốc, không thu hẹp.

// goFlagInfo là kết quả suy ra cờ go test của lệnh kiểm chứng.
type goFlagInfo struct {
	// sets: mỗi bộ cờ (chép được, goTestFlags) của một lần gọi go test thấy được, bỏ trùng; rỗng khi lệnh không gọi go test nào.
	sets [][]string
	// exact: mọi đoạn lệnh đều hiểu được (go test, đích make đã đọc, công cụ không chạy test), nên sets đúng là cờ lệnh gốc dùng.
	exact bool
	// ok=false: có lần gọi go test mà không đọc được cờ; why nêu đoạn đó.
	ok  bool
	why string
}

// inferGoFlags suy ra cờ của mọi lần gọi go test trong cmd; root là gốc repo (đọc Makefile), rỗng thì không đọc được đích make.
func inferGoFlags(cmd, root string) goFlagInfo {
	in := &goFlagInfer{root: root, info: goFlagInfo{ok: true, exact: true}, seen: map[string]bool{}}
	in.line(cmd, 0)
	if !in.info.ok {
		in.info.sets = nil
	}
	return in.info
}

type goFlagInfer struct {
	root string
	info goFlagInfo
	mk   *makefile
	mkOK bool
	seen map[string]bool // đích make đã đọc
}

func (in *goFlagInfer) fail(why string) {
	if in.info.ok {
		in.info.ok, in.info.why = false, why
	}
}

func (in *goFlagInfer) add(flags []string) {
	if flags == nil {
		flags = []string{}
	}
	if !slices.ContainsFunc(in.info.sets, func(s []string) bool { return slices.Equal(s, flags) }) {
		in.info.sets = append(in.info.sets, flags)
	}
}

// shellSep tách một dòng lệnh shell thành các lệnh đơn (đủ dùng để tìm lần gọi go test: đoạn nào chứa go test mà không phải go test thuần
// thì goTestFlags từ chối).
var shellSep = regexp.MustCompile(`&&|\|\||[;|\n]`)

// goTestWord: dòng có gọi `go test`.
var goTestWord = regexp.MustCompile(`(^|[^\w.-])go\s+test(\s|$)`)

// goHideTests: lệnh có thể chạy go test với cờ riêng mà Bint không thấy.
var goHideTests = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "pwsh": true, "powershell": true, "cmd": true, "xargs": true, "env": true,
	"gotestsum": true, "richgo": true, "ginkgo": true, "task": true, "just": true, "mage": true, "earthly": true, "bazel": true, "nix": true,
	"docker": true, "go-task": true,
}

// goNoTests: lệnh biết là không chạy test Go (đoạn lệnh này không làm suy luận kém chính xác).
var goNoTests = map[string]bool{
	"echo": true, "printf": true, "true": true, "false": true, ":": true, "cd": true, "mkdir": true, "rm": true, "cp": true, "mv": true,
	"touch": true, "test": true, "[": true, "gofmt": true, "goimports": true, "staticcheck": true, "golangci-lint": true, "govulncheck": true,
	"revive": true, "errcheck": true, "ineffassign": true, "misspell": true, "exit": true,
}

// goNoTestSub: lệnh con của go không chạy test.
var goNoTestSub = map[string]bool{
	"vet": true, "build": true, "mod": true, "fmt": true, "generate": true, "install": true, "list": true, "env": true, "version": true,
	"work": true, "clean": true, "doc": true, "fix": true, "tool": true,
}

func isMakeCmd(w string) bool {
	switch w {
	case "make", "gmake", "mingw32-make", "$(MAKE)", "${MAKE}":
		return true
	}
	return false
}

// line xử lý một dòng lệnh shell (lệnh kiểm chứng hoặc một dòng recipe).
func (in *goFlagInfer) line(s string, depth int) {
	for _, seg := range shellSep.Split(s, -1) {
		if !in.info.ok {
			return
		}
		in.segment(strings.TrimSpace(seg), depth)
	}
}

func (in *goFlagInfer) segment(seg string, depth int) {
	f := strings.Fields(seg)
	if len(f) == 0 {
		return
	}
	if strings.Contains(seg, "GOFLAGS") {
		in.fail("đặt GOFLAGS: `" + seg + "`")
		return
	}
	envs := 0
	for envs < len(f) && isEnvAssign(f[envs]) {
		envs++
	}
	w := f[envs:]
	if len(w) == 0 {
		return
	}
	name := strings.ToLower(filepath.Base(w[0]))
	switch {
	case len(w) >= 2 && w[0] == "go" && w[1] == "test":
		if envs > 0 {
			in.fail("go test kèm biến môi trường: `" + seg + "`")
			return
		}
		flags, ok := goTestFlags(strings.Join(w, " "))
		if !ok {
			in.fail("không đọc được cờ của `" + seg + "`")
			return
		}
		in.add(flags)
	case isMakeCmd(w[0]):
		in.make(w[1:], depth)
	case goTestWord.MatchString(seg):
		in.fail("go test lồng trong lệnh khác: `" + seg + "`")
	case strings.HasPrefix(w[0], "$"):
		in.fail("lệnh là biến: `" + seg + "`")
	case in.script(w, depth):
		// Script sh đọc được dưới gốc repo: đã duyệt từng dòng của nó như một recipe.
	case goHideTests[name] || strings.ContainsAny(w[0], `/\`) || strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".ps1") ||
		strings.HasSuffix(name, ".bat") || strings.HasSuffix(name, ".cmd"):
		in.fail("lệnh có thể chạy go test với cờ Bint không thấy: `" + seg + "`")
	case w[0] == "go" && len(w) >= 2 && goNoTestSub[w[1]], goNoTests[name]:
	default:
		in.info.exact = false
	}
}

// script duyệt script sh mà đoạn lệnh w chạy (`sh|bash|dash|zsh <tệp> …` hoặc `<tệp>.sh …`; đường dẫn tương đối tính từ root) khi đọc được: mỗi dòng
// (bỏ chú thích) được xử lý như một dòng lệnh. Trả false khi đoạn không phải dạng đó hoặc không đọc được tệp (người gọi coi là lệnh giấu cờ).
// Thiếu bước này thì mọi verify.command dạng `sh <script>` đều bị nới ra cả bộ, kể cả script không gọi go test nào.
func (in *goFlagInfer) script(w []string, depth int) bool {
	if in.root == "" || depth > 16 {
		return false
	}
	var file string
	switch strings.ToLower(filepath.Base(w[0])) {
	case "sh", "bash", "dash", "zsh":
		if len(w) < 2 || strings.HasPrefix(w[1], "-") {
			return false // sh -c '…', cờ của shell: không đọc
		}
		file = w[1]
	default:
		if !strings.HasSuffix(strings.ToLower(w[0]), ".sh") {
			return false
		}
		file = w[0]
	}
	file = strings.Trim(file, `"'`)
	if !filepath.IsAbs(file) {
		file = filepath.Join(in.root, filepath.FromSlash(file))
	}
	key := "script:" + filepath.Clean(file)
	if in.seen[key] {
		return true
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	in.seen[key] = true
	for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !in.info.ok {
			break
		}
		in.line(l, depth+1)
	}
	return true
}

// isEnvAssign: từ dạng TÊN=giá_trị đứng trước lệnh.
func isEnvAssign(w string) bool {
	k, _, ok := strings.Cut(w, "=")
	if !ok || k == "" {
		return false
	}
	for i, r := range k {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// make đọc recipe của các đích trong args (không đích: đích mặc định) từ Makefile ở root.
func (in *goFlagInfer) make(args []string, depth int) {
	var targets []string
	for _, a := range args {
		switch {
		case a == "-s" || a == "--silent" || a == "-k" || a == "--keep-going" || a == "--no-print-directory" || a == "-B" ||
			strings.HasPrefix(a, "-j") || a == "--always-make":
		case strings.HasPrefix(a, "-") || strings.Contains(a, "=") || strings.ContainsAny(a, "$%*"):
			in.fail("make với tham số Bint không đọc được: " + a)
			return
		default:
			targets = append(targets, a)
		}
	}
	mf, why := in.makefile()
	if mf == nil {
		in.fail(why)
		return
	}
	if len(targets) == 0 {
		if mf.def == "" {
			in.fail("Makefile không có đích mặc định")
			return
		}
		targets = []string{mf.def}
	}
	for _, t := range targets {
		in.target(mf, t, depth+1)
	}
}

func (in *goFlagInfer) target(mf *makefile, t string, depth int) {
	if !in.info.ok || in.seen[t] {
		return
	}
	in.seen[t] = true
	if depth > 16 {
		in.fail("đích make lồng quá sâu: " + t)
		return
	}
	r, ok := mf.rules[t]
	if !ok {
		in.fail("không thấy đích make " + t + " trong Makefile")
		return
	}
	for _, p := range r.prereqs {
		if _, isRule := mf.rules[p]; isRule {
			in.target(mf, p, depth+1)
		}
	}
	for _, l := range r.recipe {
		l = strings.TrimLeft(strings.TrimSpace(l), "@-+")
		l = strings.NewReplacer("$(MAKE)", "make", "${MAKE}", "make").Replace(l)
		in.line(l, depth)
	}
}

// makefile là Makefile ở gốc repo, đọc tối giản: luật (đích: phụ thuộc) và recipe (dòng bắt đầu bằng tab).
type makefile struct {
	rules map[string]*makeRule
	def   string
}

type makeRule struct {
	prereqs []string
	recipe  []string
}

func (in *goFlagInfer) makefile() (*makefile, string) {
	if in.mkOK {
		return in.mk, ""
	}
	if in.root == "" {
		return nil, "không biết gốc repo để đọc Makefile"
	}
	var data []byte
	for _, n := range []string{"GNUmakefile", "makefile", "Makefile"} {
		if b, err := os.ReadFile(filepath.Join(in.root, n)); err == nil {
			data = b
			break
		}
	}
	if data == nil {
		return nil, "không có Makefile ở gốc repo"
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.Contains(text, "GOFLAGS") {
		return nil, "Makefile đặt GOFLAGS"
	}
	text = strings.ReplaceAll(text, "\\\n", " ")
	mf := &makefile{rules: map[string]*makeRule{}}
	var cur []*makeRule
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "\t") {
			for _, r := range cur {
				r.recipe = append(r.recipe, l[1:])
			}
			continue
		}
		cur = nil
		s := strings.TrimSpace(l)
		if i := strings.Index(s, "#"); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
		head, rest, isRule := strings.Cut(s, ":")
		if s == "" || !isRule || strings.ContainsAny(head, "=") || strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, ":=") ||
			strings.HasPrefix(head, "define ") || strings.HasPrefix(head, "export ") {
			continue
		}
		rest = strings.TrimPrefix(rest, ":")
		inline := ""
		if i := strings.Index(rest, ";"); i >= 0 {
			rest, inline = rest[:i], rest[i+1:]
		}
		if strings.Contains(rest, "=") {
			continue // biến riêng của đích (đích: X = y)
		}
		for _, t := range strings.Fields(head) {
			r := mf.rules[t]
			if r == nil {
				r = &makeRule{}
				mf.rules[t] = r
			}
			r.prereqs = append(r.prereqs, strings.Fields(rest)...)
			if strings.TrimSpace(inline) != "" {
				r.recipe = append(r.recipe, inline)
			}
			cur = append(cur, r)
			if mf.def == "" && !strings.HasPrefix(t, ".") && !strings.ContainsAny(t, "%$") {
				mf.def = t
			}
		}
	}
	in.mk, in.mkOK = mf, true
	return mf, ""
}
