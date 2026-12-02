package detect

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Đoán lệnh kiểm thử cho monorepo: gốc repo không có manifest nào của SuggestCommands, các dự án nằm ở thư mục con (backend Go một
// go.mod mỗi service, frontend là pnpm workspace, Cargo workspace lồng trong thư mục con…). Mỗi "gốc chạy test" là một workspace (go.work,
// pnpm-workspace.yaml / "workspaces" của package.json, [workspace] của Cargo.toml) hoặc một dự án đứng riêng không nằm trong workspace nào;
// thành viên của workspace không có lệnh riêng (lệnh của workspace đã chạy chúng). Lệnh ghép chạy hết các gốc rồi thoát khác 0 nếu một gốc
// đỏ, giống script bgraph dựng cho phần chọn.

// monorepoMaxDepth: chỉ xét manifest nằm trong thư mục sâu tối đa chừng này cấp tính từ gốc repo. Mã bên thứ ba chép vào repo (FreeSWITCH,
// thư viện C kèm setup.py…) thường nằm sâu hơn các dự án của chính repo.
const monorepoMaxDepth = 4

// monorepoSkipDirs: thư mục không bao giờ chứa dự án của repo (phụ thuộc đã cài, đầu ra build, mã bên thứ ba).
var monorepoSkipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "third_party": true, "third-party": true, "thirdparty": true, "external": true,
	"target": true, "dist": true, "build": true, "out": true, "bin": true, "obj": true, "testdata": true, "fixtures": true,
	"__pycache__": true, "venv": true, "env": true,
}

// mrRoot là một gốc chạy test của monorepo.
type mrRoot struct {
	dir    string // tương đối gốc repo, gạch xuôi
	test   string // lệnh chạy trong dir
	setup  string // lệnh dựng môi trường trong dir (rỗng: không có)
	reason string // manifest làm căn cứ, tương đối gốc repo
}

// suggestMonorepo đoán lệnh kiểm thử của monorepo dưới root; Commands rỗng khi không thấy dự án nào ở thư mục con.
func suggestMonorepo(root string) Commands {
	dirs := scanManifests(root)
	var roots []mrRoot
	roots = append(roots, goRoots(root, dirs)...)
	roots = append(roots, nodeRoots(root, dirs)...)
	roots = append(roots, cargoRoots(root, dirs)...)
	roots = append(roots, pythonRoots(dirs)...)
	if len(roots) == 0 {
		return Commands{}
	}
	slices.SortStableFunc(roots, func(a, b mrRoot) int { return strings.Compare(a.dir, b.dir) })
	var tests, setups, reasons []string
	for _, r := range roots {
		tests = append(tests, inDir(r.dir, r.test))
		if r.setup != "" {
			setups = append(setups, inDir(r.dir, r.setup))
		}
		if !slices.Contains(reasons, r.reason) {
			reasons = append(reasons, r.reason)
		}
	}
	c := Commands{Setup: strings.Join(setups, " && ")}
	if len(tests) == 1 {
		c.Test = tests[0]
	} else {
		c.Test = "rc=0; " + strings.Join(tests, " || rc=1; ") + " || rc=1; exit $rc"
	}
	reason := strings.Join(reasons, ", ")
	if len(reasons) > 4 {
		reason = strings.Join(reasons[:4], ", ") + ", …"
	}
	c.Reason = "monorepo, " + strconv.Itoa(len(roots)) + " gốc test: " + reason
	return c
}

// inDir: lệnh cmd chạy trong thư mục dir (tương đối gốc repo) bằng subshell, để các lệnh sau vẫn bắt đầu từ gốc repo.
func inDir(dir, cmd string) string {
	if dir == "." || dir == "" {
		return cmd
	}
	return "(cd " + shellQuote(dir) + " && " + cmd + ")"
}

func shellQuote(s string) string {
	if !strings.ContainsAny(s, " \t'\"$`\\!*?[]{}()&;|<>#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// manifestNames là các tệp scanManifests ghi lại.
var manifestNames = map[string]bool{
	"go.mod": true, "go.work": true, "package.json": true, "pnpm-workspace.yaml": true, "pnpm-lock.yaml": true, "yarn.lock": true,
	"package-lock.json": true, "bun.lock": true, "bun.lockb": true, "Cargo.toml": true, "pyproject.toml": true, "pytest.ini": true,
	"uv.lock": true, "poetry.lock": true,
}

// scanManifests trả thư mục (tương đối gốc repo, gạch xuôi; gốc là ".") → tên các manifest trong đó, trong phạm vi monorepoMaxDepth.
func scanManifests(root string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || monorepoSkipDirs[strings.ToLower(name)] || strings.Count(rel, "/")+1 > monorepoMaxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if manifestNames[d.Name()] {
			dir := path.Dir(rel)
			if out[dir] == nil {
				out[dir] = map[string]bool{}
			}
			out[dir][d.Name()] = true
		}
		return nil
	})
	return out
}

// under: dir nằm trong (hoặc là) anc.
func under(dir, anc string) bool {
	return anc == "." || dir == anc || strings.HasPrefix(dir, anc+"/")
}

func sortedDirs(dirs map[string]map[string]bool, file string) []string {
	var out []string
	for d, fs := range dirs {
		if fs[file] {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// goWorkUses đọc các thư mục `use` của go.work (dạng một dòng và dạng khối), tương đối thư mục của go.work.
func goWorkUses(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var uses []string
	block := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		switch {
		case block && line == ")":
			block = false
		case block && line != "":
			uses = append(uses, strings.Trim(line, `"`))
		case line == "use (":
			block = true
		case strings.HasPrefix(line, "use "):
			uses = append(uses, strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "use ")), `"`))
		}
	}
	return uses
}

// goRoots: mỗi module của một go.work chạy `go test ./...` trong thư mục của nó (go.work phía trên vẫn áp dụng); module không thuộc go.work
// nào cũng vậy. Module lồng trong module khác là một build riêng nên có lệnh riêng.
func goRoots(root string, dirs map[string]map[string]bool) []mrRoot {
	var out []mrRoot
	seen := map[string]bool{}
	for _, w := range sortedDirs(dirs, "go.work") {
		for _, u := range goWorkUses(filepath.Join(root, filepath.FromSlash(w), "go.work")) {
			m := path.Clean(path.Join(w, filepath.ToSlash(u)))
			if strings.HasPrefix(m, "..") || seen[m] {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(m), "go.mod")); err != nil {
				continue
			}
			seen[m] = true
			out = append(out, mrRoot{dir: m, test: "go test ./...", setup: "go mod download", reason: path.Join(w, "go.work")})
		}
	}
	for _, m := range sortedDirs(dirs, "go.mod") {
		if !seen[m] {
			seen[m] = true
			out = append(out, mrRoot{dir: m, test: "go test ./...", setup: "go mod download", reason: path.Join(m, "go.mod")})
		}
	}
	return out
}

type pkgJSON struct {
	Scripts    map[string]string `json:"scripts"`
	Workspaces json.RawMessage   `json:"workspaces"`
}

func readPkg(file string) (pkgJSON, bool) {
	var p pkgJSON
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &p) != nil {
		return p, false
	}
	return p, true
}

func (p pkgJSON) hasTest() bool {
	s, ok := p.Scripts["test"]
	return ok && !strings.Contains(s, "no test specified")
}

func (p pkgJSON) hasWorkspaces() bool {
	w := strings.TrimSpace(string(p.Workspaces))
	return w != "" && w != "null" && w != "[]" && w != "{}"
}

// nodePM là trình quản lý gói của thư mục dir: theo lockfile của dir hoặc của thư mục cha gần nhất có lockfile.
func nodePM(dirs map[string]map[string]bool, dir string) (pm string, lock bool) {
	for d := dir; ; d = path.Dir(d) {
		fs := dirs[d]
		switch {
		case fs["pnpm-lock.yaml"], fs["pnpm-workspace.yaml"]:
			return "pnpm", fs["pnpm-lock.yaml"]
		case fs["yarn.lock"]:
			return "yarn", true
		case fs["bun.lock"], fs["bun.lockb"]:
			return "bun", true
		case fs["package-lock.json"]:
			return "npm", true
		}
		if d == "." {
			return "npm", false
		}
	}
}

// nodeWorkspaceTest là lệnh chạy test của mọi package trong workspace Node ở dir (package.json gốc của workspace không có script test).
func nodeWorkspaceTest(pm string) string {
	switch pm {
	case "pnpm":
		return "pnpm -r --if-present test"
	case "npm":
		return "npm test --workspaces --if-present"
	case "bun":
		return "bun run --filter '*' test"
	}
	return "" // yarn: lệnh khác nhau giữa v1 và Berry, không đoán
}

func nodeSetup(pm string, lock bool) string {
	if pm == "npm" && lock {
		return "npm ci"
	}
	return pm + " install"
}

// nodeRoots: workspace Node (pnpm-workspace.yaml hoặc "workspaces" trong package.json) là một gốc; package nằm dưới workspace hay dưới một gốc
// Node khác không có lệnh riêng. Dự án đứng riêng cần script test thật.
func nodeRoots(root string, dirs map[string]map[string]bool) []mrRoot {
	var out []mrRoot
	var taken []string
	for _, d := range sortedDirs(dirs, "package.json") {
		if slices.ContainsFunc(taken, func(a string) bool { return under(d, a) }) {
			continue
		}
		p, ok := readPkg(filepath.Join(root, filepath.FromSlash(d), "package.json"))
		if !ok {
			continue
		}
		ws := dirs[d]["pnpm-workspace.yaml"] || p.hasWorkspaces()
		pm, lock := nodePM(dirs, d)
		test := ""
		switch {
		case p.hasTest():
			test = pm + " test"
			if pm == "bun" {
				test = "bun run test"
			}
		case ws:
			test = nodeWorkspaceTest(pm)
		}
		if ws {
			taken = append(taken, d) // thành viên của workspace chạy qua lệnh của workspace
		}
		if test == "" {
			continue
		}
		taken = append(taken, d)
		out = append(out, mrRoot{dir: d, test: test, setup: nodeSetup(pm, lock), reason: path.Join(d, "package.json")})
	}
	return out
}

func cargoIsWorkspace(file string) bool {
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == "[workspace]" {
			return true
		}
	}
	return false
}

// cargoRoots: Cargo workspace chạy `cargo test --workspace` ở gốc workspace; crate nằm dưới một gốc Cargo khác không có lệnh riêng.
func cargoRoots(root string, dirs map[string]map[string]bool) []mrRoot {
	var out []mrRoot
	var taken []string
	for _, d := range sortedDirs(dirs, "Cargo.toml") {
		if slices.ContainsFunc(taken, func(a string) bool { return under(d, a) }) {
			continue
		}
		test := "cargo test"
		if cargoIsWorkspace(filepath.Join(root, filepath.FromSlash(d), "Cargo.toml")) {
			test = "cargo test --workspace"
		}
		taken = append(taken, d)
		out = append(out, mrRoot{dir: d, test: test, setup: "cargo fetch", reason: path.Join(d, "Cargo.toml")})
	}
	return out
}

// pythonRoots: dự án Python (pyproject.toml, pytest.ini) chạy pytest ở thư mục của nó; dự án lồng trong dự án Python khác không có lệnh riêng.
func pythonRoots(dirs map[string]map[string]bool) []mrRoot {
	var cand []string
	for d, fs := range dirs {
		if fs["pyproject.toml"] || fs["pytest.ini"] {
			cand = append(cand, d)
		}
	}
	slices.Sort(cand)
	var out []mrRoot
	var taken []string
	for _, d := range cand {
		if slices.ContainsFunc(taken, func(a string) bool { return under(d, a) }) {
			continue
		}
		taken = append(taken, d)
		r := mrRoot{dir: d, test: "pytest", reason: path.Join(d, "pyproject.toml")}
		if !dirs[d]["pyproject.toml"] {
			r.reason = path.Join(d, "pytest.ini")
		}
		switch {
		case dirs[d]["uv.lock"]:
			r.test, r.setup = "uv run pytest", "uv sync"
		case dirs[d]["poetry.lock"]:
			r.test, r.setup = "poetry run pytest", "poetry install"
		}
		out = append(out, r)
	}
	return out
}
