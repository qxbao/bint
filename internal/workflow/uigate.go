package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bint/internal/config"
	"bint/internal/eval"
	"bint/internal/task"
	"bint/internal/uishot"
)

// uiCheckPrefix mở đầu Command của mọi lần chụp giao diện (State.UIChecks).
const uiCheckPrefix = "chụp giao diện: "

// uiExts là phần mở rộng của tệp giao diện (khớp scripts/floor.sh của skill b-ui).
var uiExts = []string{".tsx", ".jsx", ".vue", ".svelte", ".astro", ".html", ".htm", ".css", ".scss", ".sass", ".less", ".mdx"}

// uiCaptureTimeout chặn cả bước chụp (chờ app lên, mọi trang, mọi độ rộng).
const uiCaptureTimeout = 4 * time.Minute

// uiGate là bước Bint chụp giao diện sau bước b-feat cuối (workflow.ui_preview, docs/b-ui-plan.md mục 7): tác vụ có sửa tệp giao diện
// và có cách chụp (tệp .html tài liệu đầy đủ trong tập tệp của tác vụ, hoặc ui_preview.url) thì chụp toàn trang ở mọi độ rộng bằng
// trình duyệt của máy, ghi ảnh và báo cáo vào thư mục tác vụ, ghi State.UIChecks. Trang tràn ngang là số đo nên lần đó đỏ: coi như
// kiểm chứng không qua (redVerification → vòng sửa). Bint chụp chứ không phải agent nên chạy được cả khi agent ở sandbox không trình
// duyệt (Codex). Không có trình duyệt, app không lên hay lỗi chụp: ghi chú và bỏ qua, không chặn.
func (r *Runner) uiGate(ctx context.Context, rs *runState) {
	up := r.Cfg.Workflow.UIPreview
	if up.Mode == config.UIPreviewOff || rs.activeSlice() != nil {
		return
	}
	files := rs.scopeFiles
	if len(files) == 0 {
		files = rs.t.State.Touched
	}
	if !slices.ContainsFunc(files, isUIFile) {
		return
	}
	var targets []uishot.Target
	if up.URL == "" {
		for _, f := range files {
			if ext := strings.ToLower(filepath.Ext(f)); ext != ".html" && ext != ".htm" {
				continue
			}
			abs := filepath.Join(r.Root, filepath.FromSlash(f))
			if !isHTMLDocument(abs) {
				continue // mảnh template (không có <html>/<!doctype>) mở qua file:// không phải trang thật
			}
			targets = append(targets, uishot.Target{Name: f, URL: uishot.FileURL(abs)})
		}
		if len(targets) == 0 {
			return
		}
	} else {
		routes := up.Routes
		if len(routes) == 0 {
			routes = []string{"/"}
		}
		base := strings.TrimRight(up.URL, "/")
		for _, rt := range routes {
			name := strings.Trim(rt, "/")
			if name == "" {
				name = "index"
			}
			targets = append(targets, uishot.Target{Name: name, URL: base + rt})
		}
	}
	round := len(rs.t.State.UIChecks) + 1
	dir := filepath.Join(rs.t.Dir, "ui", fmt.Sprintf("round-%d", round))
	cctx, cancel := context.WithTimeout(ctx, uiCaptureTimeout)
	defer cancel()
	if up.URL != "" {
		stop, err := r.startPreviewApp(cctx, rs, up, dir)
		if err != nil {
			r.uiSkip(rs, err.Error())
			return
		}
		defer stop()
	}
	r.logf("  chụp giao diện: %d trang × %v px", len(targets), up.Widths)
	shots, err := uishot.Capture(cctx, uishot.Request{Browser: up.Browser, Targets: targets, Widths: up.Widths, OutDir: dir})
	if err != nil && len(shots) == 0 {
		r.uiSkip(rs, err.Error())
		return
	}
	report := filepath.Join(dir, "report.md")
	summary, over := uiReport(shots)
	_ = os.WriteFile(report, []byte(uiReportMarkdown(shots)), 0o644)
	if b, err := json.MarshalIndent(shots, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "shots.json"), b, 0o644)
	}
	exit := 0
	if over {
		exit = 1
	}
	v := task.Verification{At: r.at(), Command: uiCheckPrefix + summary, Confirmed: true, ExitCode: exit, Passed: !over, By: r.actor(), RunID: r.RunID, Log: report}
	if nt, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
		t.State.UIChecks = append(t.State.UIChecks, v)
		return nil
	}); err == nil {
		rs.t = nt
	}
	r.logf("  chụp giao diện: %s → %s", summary, passWord(!over))
}

func (r *Runner) uiSkip(rs *runState, why string) {
	msg := "bỏ bước chụp giao diện: " + why
	r.logf("  %s", msg)
	rs.res.Notes = append(rs.res.Notes, msg)
}

// startPreviewApp chạy ui_preview.command (nếu có) ở nền và chờ ui_preview.url trả lời; trả hàm tắt app (giết cả cây tiến trình).
func (r *Runner) startPreviewApp(ctx context.Context, rs *runState, up config.WorkflowUIPreview, dir string) (func(), error) {
	stop := func() {}
	if cmd := strings.TrimSpace(up.Command); cmd != "" {
		// Lệnh chạy với quyền người dùng: như workflow.perf.command, chỉ chạy khi lệnh kiểm chứng của phiếu đã được người xác nhận
		// (hoặc security.require_approval_for_commands tắt).
		if !r.VerifyConfirmed(rs.t) && r.Cfg.Security.RequireApprovalForCommands {
			return nil, fmt.Errorf("chưa chạy %q: lệnh chạy app chỉ chạy khi lệnh kiểm chứng của phiếu đã được người xác nhận (bint task approve %s)", cmd, rs.t.State.ID)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		actx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			eval.RunShell(actx, r.Root, cmd, uiCaptureTimeout, filepath.Join(dir, "app.log"), nil)
		}()
		stop = func() { cancel(); <-done }
	}
	deadline := time.Now().Add(90 * time.Second)
	client := &http.Client{Timeout: 5 * time.Second}
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, up.URL, nil)
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return stop, nil
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			stop()
			return nil, fmt.Errorf("%s không trả lời sau 90 giây (log app: %s)", up.URL, filepath.Join(dir, "app.log"))
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func isUIFile(p string) bool {
	return slices.Contains(uiExts, strings.ToLower(filepath.Ext(p)))
}

// isHTMLDocument: tệp là tài liệu HTML đầy đủ (có <!doctype html> hoặc <html trong 4 KiB đầu).
func isHTMLDocument(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	head := strings.ToLower(string(buf[:n]))
	return strings.Contains(head, "<!doctype html") || strings.Contains(head, "<html")
}

// uiReport tóm tắt một lượt chụp thành một dòng; over = có trang tràn ngang.
func uiReport(shots []uishot.Shot) (string, bool) {
	var overs, errs []string
	ok := 0
	for _, s := range shots {
		switch {
		case s.Error != "":
			errs = append(errs, fmt.Sprintf("%s@%d", s.Target, s.Width))
		case s.Overflow:
			overs = append(overs, fmt.Sprintf("%s@%dpx rộng %dpx", s.Target, s.Width, s.ScrollWidth))
		default:
			ok++
		}
	}
	parts := []string{fmt.Sprintf("%d ảnh", len(shots)-len(errs))}
	if len(overs) > 0 {
		parts = append(parts, "tràn ngang: "+strings.Join(overs, ", "))
	} else {
		parts = append(parts, "không tràn ngang")
	}
	if len(errs) > 0 {
		parts = append(parts, "lỗi chụp: "+strings.Join(errs, ", "))
	}
	return strings.Join(parts, "; "), len(overs) > 0
}

func uiReportMarkdown(shots []uishot.Shot) string {
	var b strings.Builder
	b.WriteString("# Ảnh chụp giao diện (Bint chụp sau b-feat)\n\n| Trang | Độ rộng | Ảnh | Cao | Tràn ngang | Ảnh hỏng | Lỗi |\n|---|---|---|---|---|---|---|\n")
	for _, s := range shots {
		over := "không"
		if s.Overflow {
			over = fmt.Sprintf("**có** (rộng %dpx)", s.ScrollWidth)
		}
		h := fmt.Sprint(s.Height)
		if s.Clipped {
			h += " (cắt)"
		}
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %d | %s |\n", s.Target, s.Width, filepath.ToSlash(s.Path), h, over, s.BrokenImages, s.Error)
	}
	return b.String()
}

// uiReviewBlock đưa lần chụp giao diện gần nhất vào đề bài b-review (rỗng khi chưa chụp). Bint chụp sau mỗi b-feat cuối nên lần gần nhất
// ứng với đầu ra b-feat mới nhất, kể cả khi review chạy ở lượt resume sau đó.
func (r *Runner) uiReviewBlock(t *task.Task) string {
	v := t.State.LastUICheck()
	if v == nil {
		return ""
	}
	var shots []uishot.Shot
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(v.Log), "shots.json")); err == nil {
		_ = json.Unmarshal(b, &shots)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Ảnh chụp giao diện (Bint chụp sau b-feat, toàn trang)\n%s.\n", strings.TrimPrefix(v.Command, uiCheckPrefix))
	for _, s := range shots {
		if s.Path != "" {
			fmt.Fprintf(&b, "- %s @ %dpx: %s\n", s.Target, s.Width, filepath.ToSlash(s.Path))
		}
	}
	b.WriteString("Mở từng ảnh bằng công cụ Read để xem giao diện thật. Lỗi hiển thị thấy được (tràn ngang, chữ chồng hay bị cắt, phần tử đè nhau, vỡ bố cục, " +
		"khoảng trống chết, nút chính không thấy ở màn đầu) ghi là bug có `repro` là đường dẫn ảnh kèm vùng và tệp:dòng gây ra. Nhận xét thẩm mỹ (gu, " +
		"\"trông như AI làm\") chỉ là `suggestion` mức `low`, không mở vòng sửa.\n")
	return b.String()
}
