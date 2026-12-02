// Package uishot chụp giao diện web toàn trang ở nhiều độ rộng bằng Chrome/Edge/Chromium có sẵn trên máy (headless, qua Chrome
// DevTools Protocol) và đo vài chỉ số tất định: tràn ngang (scrollWidth > độ rộng khung nhìn) và ảnh hỏng. Bint dùng nó sau bước
// b-feat (workflow: cổng giao diện, docs/b-ui-plan.md mục 7) để reviewer và vòng sửa thấy giao diện mà agent không cần trình duyệt.
// Không cài gì: không tìm thấy trình duyệt thì trả ErrNoBrowser.
package uishot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ErrNoBrowser: máy không có Chrome/Edge/Chromium ở chỗ quen thuộc và cấu hình không chỉ đường dẫn.
var ErrNoBrowser = errors.New("không tìm thấy Chrome, Edge hay Chromium trên máy")

// MaxHeight là chiều cao tối đa của một ảnh toàn trang (px): trang dài hơn bị cắt (ghi rõ trong Shot.Clipped).
const MaxHeight = 12000

// Target là một trang cần chụp.
type Target struct {
	// Name dùng làm tiền tố tên tệp ảnh (đã làm sạch).
	Name string
	// URL là http(s):// hoặc file://.
	URL string
}

// Request mô tả một lượt chụp.
type Request struct {
	Browser string // đường dẫn trình duyệt; rỗng = FindBrowser
	Targets []Target
	Widths  []int
	OutDir  string
	// PageTimeout là hạn cho mỗi trang ở mỗi độ rộng (tải, chờ font, cuộn, chụp); 0 = 30 giây.
	PageTimeout time.Duration
}

// Shot là kết quả một trang ở một độ rộng.
type Shot struct {
	Target      string `json:"target"`
	URL         string `json:"url"`
	Width       int    `json:"width"`
	Path        string `json:"path,omitempty"`
	Height      int    `json:"height"`
	Clipped     bool   `json:"clipped,omitempty"`
	ScrollWidth int    `json:"scroll_width"`
	// Overflow: trang rộng hơn khung nhìn (cuộn ngang được) — lỗi bố cục đo được, không phải gu.
	Overflow bool `json:"overflow,omitempty"`
	// BrokenImages: số ảnh đã tải xong mà không có kích thước (đường dẫn hỏng); có thể do mạng nên chỉ báo, không chặn.
	BrokenImages int    `json:"broken_images,omitempty"`
	Error        string `json:"error,omitempty"`
}

// FindBrowser trả đường dẫn Chrome/Edge/Chromium đầu tiên có trên máy ("" nếu không có).
func FindBrowser() string {
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")} {
			if base == "" {
				continue
			}
			cands = append(cands,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Chromium", "Application", "chrome.exe"))
		}
	case "darwin":
		cands = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	}
	for _, p := range cands {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// Capture chụp mọi Target ở mọi độ rộng trong một phiên trình duyệt. Lỗi của từng trang nằm ở Shot.Error; lỗi trả về là lỗi của
// cả lượt (không có trình duyệt, không mở được trình duyệt).
func Capture(ctx context.Context, req Request) ([]Shot, error) {
	browser := req.Browser
	if browser == "" {
		browser = FindBrowser()
	}
	if browser == "" {
		return nil, ErrNoBrowser
	}
	if err := os.MkdirAll(req.OutDir, 0o755); err != nil {
		return nil, err
	}
	pageTimeout := req.PageTimeout
	if pageTimeout <= 0 {
		pageTimeout = 30 * time.Second
	}
	b, err := launch(ctx, browser)
	if err != nil {
		return nil, err
	}
	defer b.close()
	var out []Shot
	for _, t := range req.Targets {
		for _, w := range req.Widths {
			pctx, cancel := context.WithTimeout(ctx, pageTimeout)
			s := b.shoot(pctx, t, w, req.OutDir)
			cancel()
			out = append(out, s)
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
		}
	}
	return out, nil
}

type browserProc struct {
	cmd     *exec.Cmd
	profile string
	ws      *wsConn
	id      int
}

func launch(ctx context.Context, path string) (*browserProc, error) {
	profile, err := os.MkdirTemp("", "bint-uishot-")
	if err != nil {
		return nil, err
	}
	args := []string{"--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--mute-audio", "--remote-debugging-port=0", "--user-data-dir=" + profile, "about:blank"}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		args = append([]string{"--no-sandbox"}, args...) // Chrome từ chối chạy sandbox dưới root (container CI)
	}
	cmd := exec.Command(path, args...)
	cmd.Env = browserEnv()
	if err := cmd.Start(); err != nil {
		os.RemoveAll(profile)
		return nil, fmt.Errorf("mở trình duyệt %s: %w", path, err)
	}
	b := &browserProc{cmd: cmd, profile: profile}
	port, err := waitPort(ctx, profile)
	if err != nil {
		b.close()
		return nil, err
	}
	wsURL, err := pageWS(ctx, port)
	if err != nil {
		b.close()
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if b.ws, err = dialWS(dctx, wsURL); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

// waitPort đọc cổng DevTools mà trình duyệt ghi vào DevToolsActivePort của profile (cổng 0 = hệ điều hành chọn, không đụng cổng khác).
func waitPort(ctx context.Context, profile string) (int, error) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			line, _, _ := strings.Cut(string(b), "\n")
			if p, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && p > 0 {
				return p, nil
			}
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, errors.New("trình duyệt không mở cổng DevTools sau 20 giây")
}

func pageWS(ctx context.Context, port int) (string, error) {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(rctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var list []struct {
		Type string `json:"type"`
		WS   string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", err
	}
	for _, t := range list {
		if t.Type == "page" && t.WS != "" {
			return t.WS, nil
		}
	}
	return "", errors.New("trình duyệt không có trang nào để điều khiển")
}

func (b *browserProc) close() {
	if b.ws != nil {
		b.ws.Close()
	}
	if b.cmd.Process != nil {
		b.cmd.Process.Kill()
		b.cmd.Wait()
	}
	// Windows: tiến trình con của trình duyệt có thể còn giữ tệp profile một lúc sau khi tiến trình chính thoát.
	for i := 0; i < 20; i++ {
		if os.RemoveAll(b.profile) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type cdpErr struct {
	Message string `json:"message"`
}

// call gửi một lệnh CDP và chờ kết quả cùng id (bỏ qua sự kiện xen giữa).
func (b *browserProc) call(ctx context.Context, method string, params any, out any) error {
	b.id++
	id := b.id
	msg, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if err := b.ws.writeFrame(0x1, msg); err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	for {
		raw, err := b.ws.readMessage(deadline)
		if err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		var r struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *cdpErr         `json:"error"`
		}
		if json.Unmarshal(raw, &r) != nil || r.ID != id {
			continue
		}
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	}
}

// eval chạy biểu thức JS (Promise thì chờ) và giải mã giá trị trả về vào out.
func (b *browserProc) eval(ctx context.Context, expr string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := b.call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true}, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return fmt.Errorf("JS: %s", r.Exception.Text)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// settleJS chờ trang tải xong, font sẵn sàng, rồi cuộn hết trang (bật nội dung hiện khi cuộn: IntersectionObserver, ảnh lazy) và về đầu.
const settleJS = `(async () => {
  const s = (ms) => new Promise((r) => setTimeout(r, ms));
  for (let i = 0; i < 100 && document.readyState !== "complete"; i++) await s(100);
  if (document.fonts) { try { await Promise.race([document.fonts.ready, s(5000)]); } catch (e) {} }
  const h = () => document.documentElement.scrollHeight;
  for (let y = 0; y < h() && y < 30000; y += Math.max(200, innerHeight / 2)) { scrollTo(0, y); await s(120); }
  scrollTo(0, 0);
  await s(600);
  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  return true;
})()`

const measureJS = `JSON.stringify({
  sw: document.documentElement.scrollWidth,
  sh: Math.max(document.documentElement.scrollHeight, document.body ? document.body.scrollHeight : 0),
  broken: Array.from(document.images).filter((i) => i.complete && i.naturalWidth === 0 && (i.currentSrc || i.src)).length
})`

func (b *browserProc) shoot(ctx context.Context, t Target, width int, outDir string) Shot {
	s := Shot{Target: t.Name, URL: t.URL, Width: width}
	fail := func(err error) Shot {
		s.Error = err.Error()
		return s
	}
	if err := b.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 800, "deviceScaleFactor": 1,
		"mobile": width < 600}, nil); err != nil {
		return fail(err)
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := b.call(ctx, "Page.navigate", map[string]any{"url": t.URL}, &nav); err != nil {
		return fail(err)
	}
	if nav.ErrorText != "" {
		return fail(fmt.Errorf("không mở được %s: %s", t.URL, nav.ErrorText))
	}
	if err := b.eval(ctx, settleJS, nil); err != nil {
		return fail(err)
	}
	var js string
	if err := b.eval(ctx, measureJS, &js); err != nil {
		return fail(err)
	}
	var m struct {
		SW, SH, Broken int
	}
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		return fail(err)
	}
	s.ScrollWidth, s.BrokenImages, s.Overflow = m.SW, m.Broken, m.SW > width
	s.Height = m.SH
	if s.Height > MaxHeight {
		s.Height, s.Clipped = MaxHeight, true
	}
	if s.Height <= 0 {
		s.Height = 800
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := b.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": true,
		"clip": map[string]any{"x": 0, "y": 0, "width": width, "height": s.Height, "scale": 1}}, &shot); err != nil {
		return fail(err)
	}
	png, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return fail(err)
	}
	s.Path = filepath.Join(outDir, fmt.Sprintf("%s-%d.png", safeName(t.Name), width))
	if err := os.WriteFile(s.Path, png, 0o644); err != nil {
		return fail(err)
	}
	return s
}

// safeName làm sạch tên trang thành tên tệp (chữ, số, gạch; còn lại thành gạch).
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	n := strings.Trim(b.String(), "-")
	if n == "" {
		return "page"
	}
	return n
}

// FileURL dựng URL file:// cho một đường dẫn tuyệt đối trên máy (Windows: file:///C:/...).
func FileURL(abs string) string {
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// browserEnv là môi trường của tiến trình trình duyệt: như tiến trình Bint, riêng Windows đặt USERPROFILE về thư mục người dùng thật do
// hệ điều hành báo (os/user, không đọc biến môi trường). Chrome trên Windows không mở được khi USERPROFILE trỏ vào thư mục trống (profile
// `bint iso`, môi trường test cô lập); dữ liệu của trình duyệt vẫn nằm trong --user-data-dir tạm riêng.
func browserEnv() []string {
	env := os.Environ()
	if runtime.GOOS != "windows" {
		return env
	}
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, "USERPROFILE") {
			out = append(out, kv)
		}
	}
	return append(out, "USERPROFILE="+u.HomeDir)
}
