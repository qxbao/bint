package skills

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// floorScript là đường dẫn tuyệt đối (dấu /) tới scripts/floor.sh của skill b-ui.
func floorScript(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("cần sh để chạy floor.sh")
	}
	p, err := filepath.Abs(filepath.Join("core", "b-ui", "scripts", "floor.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(p)
}

// runFloor chạy floor.sh trong dir với các đối số; trả đầu ra gộp và mã thoát.
func runFloor(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{floorScript(t)}, args...)...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &ee):
		return out.String(), ee.ExitCode()
	default:
		t.Fatalf("chạy floor.sh: %v", err)
		return "", 0
	}
}

// floorSections tách đầu ra floor.sh thành mã luật → các dòng ứng viên (tệp:dòng:nội dung); kèm tập luật "chưa kiểm".
func floorSections(out string) (map[string][]string, map[string]bool) {
	secs, unchecked := map[string][]string{}, map[string]bool{}
	cur := ""
	for _, ln := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(ln, "== "):
			cur = strings.Fields(ln)[1]
			if cur == "Tóm" {
				cur = "summary"
			}
		case ln == "":
			if cur != "summary" {
				cur = ""
			}
		case cur == "summary":
			if f := strings.Split(ln, "\t"); len(f) >= 2 && strings.HasPrefix(f[1], "chưa kiểm") {
				unchecked[f[0]] = true
			}
		case cur != "":
			secs[cur] = append(secs[cur], ln)
		}
	}
	return secs, unchecked
}

// Mỗi luật quét được có ít nhất một dòng phải trúng và một dòng không được trúng; các ca không trúng là báo nhầm đã gặp
// thật (CSS 100%, max-width trong trang một tệp, docs/b-ui-plan.md và phản hồi review b-ui EX-03).
func TestBUIFloorRules(t *testing.T) {
	cases := []struct {
		rule, ext, line string
		hit             bool
	}{
		{"F1", "html", "<p>Hơn 10.000 khách hàng tin dùng</p>", true},
		{"F1", "html", "<p>Doanh thu: tăng 40%</p>", true},
		{"F1", "css", "html { -webkit-text-size-adjust: 100%; }", false},
		{"F1", "css", ".wrap { max-width: 1120px; width: 100%; }", false},
		{"F1", "html", "<style>.m { transform: translate(-50%, -50%); }</style>", false},
		{"F1", "tsx", `<div style={{ width: '100%' }} className="md:w-[50%]" />`, false},
		{"F2", "css", ".a:focus { outline: none; }", true},
		{"F2", "tsx", `<button className="outline-none focus-visible:ring-2">Lưu</button>`, false},
		{"F3", "tsx", "<div onClick={go}>Mở</div>", true},
		{"F3", "tsx", "<button onClick={go}>Mở</button>", false},
		{"F4", "html", `<img src="a.png">`, true},
		{"F4", "html", `<img src="a.png" alt="">`, false},
		{"F4b", "tsx", "<button><XIcon /></button>", true},
		{"F4b", "tsx", `<button aria-label="Đóng"><XIcon /></button>`, false},
		{"F5", "html", `<input type="text">`, true},
		{"F5", "html", `<input aria-label="Tìm" type="text">`, false},
		{"F6", "css", "@keyframes spin { to { transform: rotate(1turn); } }", true},
		{"F6", "tsx", `<div className="animate-spin motion-reduce:animate-none" />`, false},
		{"F11", "css", ".bad { width: 900px; }", true},
		{"F11", "css", ".bad { min-width: 900px; }", true},
		{"F11", "tsx", `<div className="w-[600px]" />`, true},
		{"F11", "css", "body { overflow-x: hidden; }", true},
		{"F11", "css", ".wrap { max-width: 1120px; margin: 0 auto; }", false},
		{"F11", "css", ".wrap { max-width: 1120px; width: 100%; }", false},
		{"R0", "html", `<p style="color:#f00">x</p>`, true},
		{"R0", "css", "  --brand: #0a7;", false},
		{"R1", "tsx", `<div className="bg-gradient-to-r from-purple-500 to-blue-500" />`, true},
		{"R1", "tsx", `<div className="bg-primary" />`, false},
		{"R2", "tsx", `<div className="shadow-lg shadow-purple-500/50" />`, true},
		{"R2", "tsx", `<div className="shadow-sm" />`, false},
		{"R3", "tsx", `<p className="uppercase tracking-widest">Mới</p>`, true},
		{"R3", "tsx", `<p className="tracking-tight">Mới</p>`, false},
		{"R5", "html", "<a href=\"/x\">Xem thêm →</a>", true},
		{"R5", "html", "<a href=\"/x\">Xem thêm</a>", false},
		{"R6", "html", "<span>01</span>", true},
		{"R6", "html", "<span>10</span>", false},
		{"R9", "tsx", `<div className="hover:scale-105" />`, true},
		{"R9", "tsx", `<div className="transition-colors" />`, false},
		{"R10", "tsx", `<div className="mt-[13px]" />`, true},
		{"R10", "tsx", `<div className="mt-4" />`, false},
		{"R14", "html", "<h1>Unlock your potential</h1>", true},
		{"R14", "html", "<h1>Lưu thay đổi</h1>", false},
		{"R15", "html", `<img alt="" src="https://picsum.photos/200">`, true},
		{"R15", "html", `<img alt="" src="/img/team.jpg">`, false},
		{"R17", "css", ".p { transition: width .2s; }", true},
		{"R17", "css", ".p { transition: transform .2s; }", false},
		{"R17", "css", ".acc { transition: height .2s; height: var(--radix-accordion-content-height); }", false},
		{"R18", "html", "<button>🚀 Bắt đầu</button>", true},
		{"R18", "html", "<button>Bắt đầu</button>", false},
		{"R18", "html", "<p>Tiếng Việt — “trích” · đủ dấu</p>", false}, // dấu câu 3 byte E2 80 xx không phải emoji
	}
	dir := t.TempDir()
	var files []string
	for i, c := range cases {
		name := fmt.Sprintf("c%02d.%s", i, c.ext)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(c.line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, name)
	}
	out, code := runFloor(t, dir, files...)
	if code != 0 {
		t.Fatalf("mã thoát %d:\n%s", code, out)
	}
	secs, unchecked := floorSections(out)
	for _, id := range []string{"F7", "F8"} {
		if len(secs[id]) > 0 || strings.Contains(out, "\n"+id+"\t") {
			t.Errorf("%s đã chuyển sang REFLEX (R17/R18), script không được còn in mã cũ", id)
		}
	}
	for i, c := range cases {
		if unchecked[c.rule] {
			continue // grep không có -P: luật in "chưa kiểm", không đo được ở máy này
		}
		prefix := fmt.Sprintf("c%02d.%s:1:", i, c.ext)
		got := false
		for _, ln := range secs[c.rule] {
			if strings.HasPrefix(ln, prefix) {
				got = true
			}
		}
		if got != c.hit {
			t.Errorf("%s trên %q: trúng=%v, muốn %v", c.rule, c.line, got, c.hit)
		}
	}
	if t.Failed() {
		t.Logf("đầu ra floor.sh:\n%s", out)
	}
}

// Không có tệp giao diện nào: mã thoát 2 (SKILL.md: tiêu chí ghi đúng như vậy). Tên tệp có khoảng trắng vẫn quét được.
func TestBUIFloorInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := runFloor(t, dir, "notes.txt"); code != 2 {
		t.Fatalf("không có tệp UI: mã thoát %d, muốn 2\n%s", code, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "trang chủ.html"), []byte("<div onClick=\"go()\">Mở</div>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runFloor(t, dir, "trang chủ.html")
	if secs, _ := floorSections(out); code != 0 || len(secs["F3"]) != 1 || !strings.HasPrefix(secs["F3"][0], "trang chủ.html:1:") {
		t.Fatalf("tên có khoảng trắng: mã %d\n%s", code, out)
	}
}

// Không đối số: quét tệp UI đổi so với HEAD, kể cả tệp mới chưa theo dõi; tệp đã commit không đổi thì không quét.
func TestBUIFloorDefaultsToChangedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("cần git")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("old.html", "<div onClick=\"a()\">cũ</div>\n")
	write("edited.html", "<p>x</p>\n")
	git("add", "-A")
	git("commit", "-qm", "init")
	write("edited.html", "<div onClick=\"b()\">sửa</div>\n")
	write("new.html", "<div onClick=\"c()\">mới</div>\n")
	out, code := runFloor(t, dir)
	secs, _ := floorSections(out)
	joined := strings.Join(secs["F3"], "\n")
	if code != 0 || !strings.Contains(joined, "edited.html:1:") || !strings.Contains(joined, "new.html:1:") || strings.Contains(joined, "old.html") {
		t.Fatalf("muốn quét edited.html và new.html, không quét old.html (mã %d):\n%s", code, out)
	}
}
