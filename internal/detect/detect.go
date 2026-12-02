// Package detect chứa các phát hiện xác định được bằng chương trình: harness đã
// cài, lệnh kiểm thử / dựng môi trường đề xuất, và nhận diện lệnh kiểm thử.
// Không chạy bất kỳ lệnh nào của dự án.
package detect

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"bint/internal/iso"
)

// Harness mô tả một harness được phát hiện trên máy.
type Harness struct {
	Name    string
	Binary  string // đường dẫn chương trình, rỗng nếu không thấy trong PATH
	Home    string // thư mục cấu hình người dùng, rỗng nếu không có
	Present bool
}

var harnessSpecs = []struct {
	name  string
	bins  []string
	homes []string
}{
	{"claude", []string{"claude"}, []string{".claude"}},
	{"codex", []string{"codex"}, []string{".codex"}},
	// Antigravity CLI cài chương trình `agy`; cấu hình nằm trong ~/.gemini.
	{"antigravity", []string{"agy", "antigravity"}, []string{".gemini/antigravity-cli", ".gemini/antigravity", ".antigravity"}},
	// omp (oh-my-pi): chương trình `omp`, cấu hình ~/.omp.
	{"omp", []string{"omp"}, []string{".omp"}},
}

// realHome là thư mục home thật: iso.RealHome() (chạy trong profile `bint iso` thì HOME của tiến trình là HOME giả, nhưng harness
// đã cài thật nằm ở ~/.claude, ~/.codex của máy), lỗi thì os.UserHomeDir.
func realHome() string {
	if h, err := iso.RealHome(); err == nil && h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// Harnesses phát hiện các harness Bint biết.
func Harnesses() []Harness {
	home := realHome()
	out := make([]Harness, 0, len(harnessSpecs))
	for i := range harnessSpecs {
		out = append(out, detectSpec(i, home))
	}
	return out
}

// Find trả về kết quả phát hiện của một harness. Chỉ dò harness được hỏi: màn System và Describe gọi Find cho từng
// harness, dò cả danh sách mỗi lần nhân số lần tra PATH lên.
func Find(name string) Harness {
	for i, s := range harnessSpecs {
		if s.name == name {
			return detectSpec(i, realHome())
		}
	}
	return Harness{Name: name}
}

func detectSpec(i int, home string) Harness {
	s := harnessSpecs[i]
	h := Harness{Name: s.name}
	for _, b := range s.bins {
		if p := lookPath(b); p != "" {
			h.Binary = p
			break
		}
	}
	if home != "" {
		for _, d := range s.homes {
			if fi, err := os.Stat(filepath.Join(home, filepath.FromSlash(d))); err == nil && fi.IsDir() {
				h.Home = filepath.Join(home, filepath.FromSlash(d))
				break
			}
		}
	}
	h.Present = h.Binary != "" || h.Home != ""
	return h
}

// lookPathTTL: exec.LookPath trên Windows stat mọi thư mục trong PATH × mọi đuôi PATHEXT (~8 ms với PATH 70+ mục);
// TUI gọi phát hiện harness ở mỗi lần nạp màn hình. Kết quả được nhớ ngắn hạn theo (PATH, PATHEXT, tên): đổi PATH thì
// tra lại ngay, cài harness mới thì thấy sau tối đa lookPathTTL.
//
// Kết quả tìm thấy được nhớ lâu hơn (lookPathFoundTTL): đổi PATH đã nằm trong khoá và harness đã cài hiếm khi biến mất;
// kết quả không thấy chỉ nhớ lookPathTTL. Nhờ vậy kiểm thử (PATH ổn định, harness giả luôn tìm thấy) không dò lại: mỗi
// lần dò trên Windows là hàng trăm dòng stat trong testlog mà go test băm lại ở lần chạy sau (docs/workflows.md).
// Gói này không import testing; kiểm thử chỉnh hạn qua export_test.go.
var (
	lookPathTTL      = 2 * time.Second
	lookPathFoundTTL = 10 * time.Minute
)

type lookPathEntry struct {
	path string
	at   time.Time
}

var (
	lookPathMu    sync.Mutex
	lookPathCache = map[string]lookPathEntry{}
)

func lookPath(name string) string {
	key := strings.Join([]string{os.Getenv("PATH"), os.Getenv("PATHEXT"), name}, "\n")
	now := time.Now()
	lookPathMu.Lock()
	e, ok := lookPathCache[key]
	lookPathMu.Unlock()
	ttl := lookPathTTL
	if ok && e.path != "" {
		ttl = lookPathFoundTTL
	}
	if ok && now.Sub(e.at) < ttl {
		return e.path
	}
	p, err := exec.LookPath(name)
	if err != nil {
		p = ""
	}
	lookPathMu.Lock()
	if len(lookPathCache) > 256 {
		clear(lookPathCache)
	}
	lookPathCache[key] = lookPathEntry{p, now}
	lookPathMu.Unlock()
	return p
}

// Commands là lệnh kiểm thử và dựng môi trường đề xuất.
type Commands struct {
	Test   string
	Setup  string
	Reason string // tệp làm căn cứ
}

func exists(root, name string) bool {
	_, err := os.Stat(filepath.Join(root, name))
	return err == nil
}

// SuggestCommands đoán lệnh kiểm thử và dựng môi trường từ manifest ở thư mục gốc; gốc không có lệnh test (không manifest, package.json
// không có script test) thì theo Makefile gốc có đích test, rồi theo các dự án ở thư mục con (monorepo, suggestMonorepo).
// Kết quả chỉ là đề xuất; người dùng phải xác nhận trước khi Bint dùng.
func SuggestCommands(root string) Commands {
	c := suggestRoot(root)
	if c.Test != "" {
		return c
	}
	if exists(root, "Makefile") && makefileHasTarget(filepath.Join(root, "Makefile"), "test") {
		return Commands{Test: "make test", Setup: c.Setup, Reason: "Makefile"}
	}
	if m := suggestMonorepo(root); m.Test != "" {
		if c.Setup != "" && !strings.Contains(m.Setup, c.Setup) {
			// Dựng môi trường của gốc (package.json chỉ chứa công cụ, không test) vẫn cần, trước các dự án con.
			m.Setup = strings.Join(slices.DeleteFunc([]string{c.Setup, m.Setup}, func(s string) bool { return s == "" }), " && ")
		}
		return m
	}
	return c
}

// suggestRoot đoán lệnh từ manifest của một dự án ở đúng thư mục gốc.
func suggestRoot(root string) Commands {
	switch {
	case exists(root, "go.mod"):
		return Commands{Test: "go test ./...", Setup: "go mod download", Reason: "go.mod"}
	case exists(root, "package.json"):
		pm := "npm"
		switch {
		case exists(root, "pnpm-lock.yaml"):
			pm = "pnpm"
		case exists(root, "yarn.lock"):
			pm = "yarn"
		case exists(root, "bun.lockb"), exists(root, "bun.lock"):
			pm = "bun"
		}
		setup := pm + " install"
		if pm == "npm" && exists(root, "package-lock.json") {
			setup = "npm ci"
		}
		c := Commands{Setup: setup, Reason: "package.json"}
		if hasNpmScript(filepath.Join(root, "package.json"), "test") {
			if pm == "bun" {
				c.Test = "bun run test"
			} else {
				c.Test = pm + " test"
			}
		}
		return c
	case exists(root, "Cargo.toml"):
		if cargoIsWorkspace(filepath.Join(root, "Cargo.toml")) {
			return Commands{Test: "cargo test --workspace", Setup: "cargo fetch", Reason: "Cargo.toml"}
		}
		return Commands{Test: "cargo test", Setup: "cargo fetch", Reason: "Cargo.toml"}
	case exists(root, "pyproject.toml"), exists(root, "pytest.ini"), exists(root, "setup.py"):
		c := Commands{Test: "pytest", Reason: "pyproject.toml/pytest.ini/setup.py"}
		if exists(root, "uv.lock") {
			c.Test, c.Setup = "uv run pytest", "uv sync"
		} else if exists(root, "poetry.lock") {
			c.Test, c.Setup = "poetry run pytest", "poetry install"
		}
		return c
	case exists(root, "pom.xml"):
		return Commands{Test: "mvn -q test", Reason: "pom.xml"}
	case exists(root, "gradlew"):
		return Commands{Test: "./gradlew test", Reason: "gradlew"}
	}
	return Commands{}
}

func hasNpmScript(path, name string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return false
	}
	s, ok := pkg.Scripts[name]
	// Mẫu mặc định của npm init không phải kiểm thử thật.
	return ok && !strings.Contains(s, "no test specified")
}

func makefileHasTarget(path, target string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `\s*:`)
	return re.Match(data)
}

var testRunner = regexp.MustCompile(`(?i)(^|[\s;&|(])(` + strings.Join([]string{
	`go\s+test`,
	`(npm|pnpm|yarn|bun)\s+(run\s+)?test(:\S+)?`,
	`bun\s+test`,
	`npx\s+(jest|vitest|mocha|playwright\s+test)`,
	`(jest|vitest|mocha)(\s|$)`,
	`(python3?\s+-m\s+)?pytest`,
	`(uv|poetry)\s+run\s+pytest`,
	`cargo\s+(test|nextest)`,
	`mvnw?\s+(\S+\s+)*test`,
	`(\./)?gradlew?\s+(\S+\s+)*test`,
	`dotnet\s+test`,
	`(bundle\s+exec\s+)?rspec`,
	`phpunit`,
	`mix\s+test`,
	`make\s+test`,
	`ctest`,
}, "|") + `)(\s|$|[;&|)])`)

// IsTestCommand cho biết lệnh shell có phải lệnh chạy kiểm thử không. Lệnh đã
// được người dùng cấu hình (configured) luôn được nhận diện theo tiền tố.
func IsTestCommand(cmd string, configured ...string) bool {
	c := strings.TrimSpace(cmd)
	if c == "" {
		return false
	}
	for _, k := range configured {
		k = strings.TrimSpace(k)
		if k != "" && strings.Contains(c, k) {
			return true
		}
	}
	return testRunner.MatchString(c)
}

var (
	envAssign   = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|\S+)`)
	secretFlags = regexp.MustCompile(`(?i)(--?(token|password|passwd|secret|api[-_]?key|auth)[= ])("[^"]*"|'[^']*'|\S+)`)
	bearer      = regexp.MustCompile(`(?i)(bearer\s+)\S+`)
	urlCreds    = regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`)
)

// Redact che các giá trị có thể là bí mật trong một lệnh trước khi ghi lại, và
// cắt ngắn tới maxLen ký tự.
func Redact(cmd string, maxLen int) string {
	s := envAssign.ReplaceAllString(cmd, "$1=***")
	s = secretFlags.ReplaceAllString(s, "$1***")
	s = bearer.ReplaceAllString(s, "$1***")
	s = urlCreds.ReplaceAllString(s, "$1***@")
	if maxLen > 0 && len([]rune(s)) > maxLen {
		s = string([]rune(s)[:maxLen]) + "…"
	}
	return s
}
