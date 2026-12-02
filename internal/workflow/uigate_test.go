package workflow

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
	"bint/internal/uishot"
)

const (
	wideHTML   = "<!doctype html><meta name=\"viewport\" content=\"width=device-width\"><body style=\"margin:0\"><div style=\"width:900px\">rộng</div>\n"
	narrowHTML = "<!doctype html><meta name=\"viewport\" content=\"width=device-width\"><body style=\"margin:0\"><div style=\"max-width:100%\">vừa</div>\n"
)

// b-feat làm trang tràn ngang ở 375px: Bint chụp sau b-feat, lần chụp đỏ coi như kiểm chứng không qua nên mở vòng sửa (đề bài nêu số đo);
// review thấy đường dẫn ảnh; b-feat sửa xong thì lần chụp sau xanh và tác vụ done.
func TestUIGateOverflowOpensFixRound(t *testing.T) {
	if testing.Short() || uishot.FindBrowser() == "" {
		t.Skip("cần Chrome/Edge/Chromium thật")
	}
	h := newHarness(t)
	feats := 0
	var reviewPrompts []string
	h.behave = func(ctx context.Context, step string, e *Env, id string) error {
		switch step {
		case StepFeat:
			feats++
			body := wideHTML
			if feats > 1 {
				body = narrowHTML
			}
			h.write("index.html", body)
			h.write("done.txt", "ok\n")
			return nil
		case StepReview:
			reviewPrompts = append(reviewPrompts, h.prompts[StepReview])
		}
		return h.happy(ctx, step, e, id)
	}
	res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Làm trang index.html", Plan: ptr(false),
		Edit: TicketEdit{Allow: []string{"index.html", "done.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusDone {
		t.Fatalf("sửa xong tràn ngang thì phải done: %+v", res)
	}
	tk := h.load(res.TaskID)
	if n := len(tk.State.UIChecks); n != 2 {
		t.Fatalf("muốn 2 lần chụp (sau mỗi b-feat), có %d: %+v\nnotes: %v\ncalls: %v", n, tk.State.UIChecks, res.Notes, h.calls)
	}
	first, second := tk.State.UIChecks[0], tk.State.UIChecks[1]
	if first.Passed || !strings.Contains(first.Command, "tràn ngang: index.html@375px") || second.Passed != true {
		t.Fatalf("lần 1 phải đỏ vì tràn ở 375px, lần 2 xanh: %+v / %+v", first, second)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(first.Log), "index-html-375.png")); err != nil {
		t.Fatalf("thiếu ảnh của lần 1: %v", err)
	}
	if feats != 2 {
		t.Fatalf("tràn ngang phải mở đúng một vòng sửa: b-feat chạy %d lần", feats)
	}
	if len(reviewPrompts) == 0 || !strings.Contains(reviewPrompts[0], "Ảnh chụp giao diện") || !strings.Contains(reviewPrompts[0], "index-html-375.png") {
		t.Fatalf("đề bài review phải nêu ảnh chụp:\n%s", strings.Join(reviewPrompts, "\n----\n"))
	}
	if fix := h.prompts[StepFeat]; !strings.Contains(fix, "Giao diện tràn ngang khi Bint chụp") {
		t.Fatalf("đề bài vòng sửa phải nêu tràn ngang:\n%s", fix)
	}
}

// Không chụp khi tắt, khi tác vụ không sửa tệp giao diện, hay khi tệp .html chỉ là mảnh template.
func TestUIGateSkips(t *testing.T) {
	for _, tc := range []struct {
		name  string
		file  string
		body  string
		mode  string
		wants int
	}{
		{"tắt", "index.html", wideHTML, config.UIPreviewOff, 0},
		{"không phải tệp giao diện", "app.txt", "v2\n", config.UIPreviewAuto, 0},
		{"mảnh template", "partial.html", "<div style=\"width:900px\">{{ .X }}</div>\n", config.UIPreviewAuto, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.cfg.Workflow.UIPreview.Mode = tc.mode
			h.behave = func(ctx context.Context, step string, e *Env, id string) error {
				if step == StepFeat {
					h.write(tc.file, tc.body)
					h.write("done.txt", "ok\n")
					return nil
				}
				return h.happy(ctx, step, e, id)
			}
			res, err := h.runner().Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Sửa " + tc.file, Plan: ptr(false),
				Edit: TicketEdit{Allow: []string{tc.file, "done.txt"}}})
			if err != nil {
				t.Fatal(err)
			}
			if n := len(h.load(res.TaskID).State.UIChecks); n != tc.wants {
				t.Fatalf("lần chụp = %d, muốn %d", n, tc.wants)
			}
		})
	}
}

// Bint coi tệp là giao diện (chụp ảnh) theo đúng danh sách đuôi mà floor.sh của b-ui quét.
func TestUIExtsMatchFloorScript(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "skills", "core", "b-ui", "scripts", "floor.sh"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`UI_RE='\\\.\(([^)]*)\)\$'`).FindSubmatch(b)
	if m == nil {
		t.Fatal("không thấy UI_RE trong floor.sh")
	}
	var want []string
	for _, e := range strings.Split(string(m[1]), "|") {
		want = append(want, "."+e)
	}
	got := slices.Clone(uiExts)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("uiExts %v khác UI_RE của floor.sh %v", got, want)
	}
}

func TestUIReportSummary(t *testing.T) {
	s, over := uiReport([]uishot.Shot{{Target: "a.html", Width: 375, Overflow: true, ScrollWidth: 900}, {Target: "a.html", Width: 1280},
		{Target: "b.html", Width: 375, Error: "x"}})
	if !over || !strings.Contains(s, "2 ảnh") || !strings.Contains(s, "tràn ngang: a.html@375px rộng 900px") || !strings.Contains(s, "lỗi chụp: b.html@375") {
		t.Fatalf("%q over=%v", s, over)
	}
	if s, over := uiReport([]uishot.Shot{{Target: "a.html", Width: 375}}); over || !strings.Contains(s, "không tràn ngang") {
		t.Fatalf("%q over=%v", s, over)
	}
}
