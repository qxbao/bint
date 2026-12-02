package uishot

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bint/internal/testutil"
)

// Chụp thật bằng trình duyệt của máy (bỏ qua khi không có, như CI Linux tối giản): đo đúng tràn ngang, chụp toàn trang kể cả phần
// chỉ hiện khi cuộn tới.
func TestCaptureMeasuresOverflowAndFullPage(t *testing.T) {
	if testing.Short() {
		t.Skip("cần trình duyệt thật")
	}
	if FindBrowser() == "" {
		t.Skip("máy không có Chrome/Edge/Chromium")
	}
	testutil.Isolate(t) // môi trường cô lập (USERPROFILE tạm): trình duyệt vẫn phải mở được (browserEnv)
	dir := t.TempDir()
	write := func(name, body string) Target {
		p := filepath.Join(dir, name+".html")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return Target{Name: name, URL: FileURL(p)}
	}
	wide := write("wide", `<!doctype html><meta name="viewport" content="width=device-width"><body style="margin:0"><div style="width:900px;height:40px;background:#ccc"></div>`)
	tall := write("tall", `<!doctype html><meta name="viewport" content="width=device-width"><body style="margin:0">
<div style="height:3000px"></div><p id="late" style="opacity:0">x</p>
<script>new IntersectionObserver((es) => es.forEach((e) => e.isIntersecting && (e.target.style.opacity = 1))).observe(document.getElementById("late"))</script>`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	shots, err := Capture(ctx, Request{Targets: []Target{wide, tall}, Widths: []int{375, 1280}, OutDir: filepath.Join(dir, "out")})
	if err != nil {
		t.Fatal(err)
	}
	if len(shots) != 4 {
		t.Fatalf("muốn 4 ảnh, có %d: %+v", len(shots), shots)
	}
	for _, s := range shots {
		if s.Error != "" {
			t.Fatalf("%s@%d: %s", s.Target, s.Width, s.Error)
		}
		if fi, err := os.Stat(s.Path); err != nil || fi.Size() == 0 {
			t.Fatalf("thiếu ảnh %s: %v", s.Path, err)
		}
		wantOverflow := s.Target == "wide" && s.Width == 375
		if s.Overflow != wantOverflow {
			t.Fatalf("%s@%d: overflow=%v (scrollWidth %d), muốn %v", s.Target, s.Width, s.Overflow, s.ScrollWidth, wantOverflow)
		}
		if s.Target == "tall" && s.Height < 3000 {
			t.Fatalf("ảnh toàn trang phải cao ≥ 3000px, có %d", s.Height)
		}
	}
}

func TestCaptureNoBrowser(t *testing.T) {
	_, err := Capture(context.Background(), Request{Browser: filepath.Join(t.TempDir(), "khong-co"), Widths: []int{375}, OutDir: t.TempDir(),
		Targets: []Target{{Name: "x", URL: "about:blank"}}})
	if err == nil {
		t.Fatal("trình duyệt không tồn tại phải báo lỗi")
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"index.html": "index-html", "/pricing": "pricing", "": "page", "a b/c": "a-b-c"} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, muốn %q", in, got, want)
		}
	}
}
