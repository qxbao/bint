package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"bint/internal/config"
	"bint/internal/task"
	"bint/internal/workflow"
)

const hintTaskID = "01M8Y5NFV4TX0PBXMDZX5A601B"

func hintCfg(t *testing.T) config.Config {
	t.Helper()
	t.Setenv("BINT_LANG", "vi")
	return config.Default()
}

// Các lựa chọn khi hết vòng sửa review (workflow.choicesFor) có hướng dẫn TUI: phím của hành động tiếp tục, ô form của cờ, huỷ bằng phím x.
func TestTUIHintChoices(t *testing.T) {
	cfg := hintCfg(t)
	resume := "bint run resume " + hintTaskID
	res := &workflow.Result{TaskID: hintTaskID, Status: task.StatusBlocked, Reason: "review không hội tụ", Choices: []workflow.Choice{
		{Label: "chấp nhận", Command: resume + " --accept"},
		{Label: "sửa thêm", Command: resume + " --fix-round"},
		{Label: "huỷ", Command: "bint task cancel " + hintTaskID},
	}}
	annotateResultTUI(cfg, res)
	for i, want := range []string{"nhấn c ở Tác vụ", "nhấn c ở Tác vụ", "nhấn x ở Tác vụ"} {
		got := res.Choices[i].TUI
		if !strings.Contains(got, want) || !strings.Contains(got, "chọn phiếu "+hintTaskID) {
			t.Errorf("lựa chọn %d: tui = %q, muốn chứa %q và phiếu", i, got, want)
		}
	}
	if a, f := res.Choices[0].TUI, res.Choices[1].TUI; !strings.Contains(a, "Chấp nhận kết quả") || !strings.Contains(f, "Sửa thêm một vòng") || a == f {
		t.Errorf("ô form của --accept/--fix-round phải khác nhau: %q | %q", a, f)
	}
	if strings.Contains(res.Choices[2].TUI, "[ô") {
		t.Errorf("huỷ không có ô form: %q", res.Choices[2].TUI)
	}
	if len(res.TUIHints) != 0 {
		t.Errorf("lệnh đã là lựa chọn không lặp ở tui_hints: %+v", res.TUIHints)
	}
}

// Driver session viết `bint run next <id> --resume …`: gợi ý như `bint run resume`, nhưng lệnh giữ nguyên dạng của driver.
func TestTUIHintSessionResumeAndSlice(t *testing.T) {
	cfg := hintCfg(t)
	a := &workflow.SessionAction{Action: workflow.ActionBlocked, TaskID: hintTaskID, Status: task.StatusBlocked, Choices: []workflow.Choice{
		{Label: "chấp nhận", Command: "bint run next " + hintTaskID + " --resume --accept"},
		{Label: "giữ lát", Command: "bint run next " + hintTaskID + " --resume --slice keep"},
	}}
	annotateSessionTUI(cfg, a)
	if got := a.Choices[0].TUI; !strings.Contains(got, "nhấn c ở Tác vụ") || !strings.Contains(got, "Chấp nhận kết quả") {
		t.Errorf("--accept: %q", got)
	}
	if got := a.Choices[1].TUI; !strings.Contains(got, "= keep") {
		t.Errorf("--slice keep phải nêu giá trị: %q", got)
	}
	if a.Choices[0].Command != "bint run next "+hintTaskID+" --resume --accept" {
		t.Errorf("lệnh gốc bị đổi: %q", a.Choices[0].Command)
	}
}

// Lệnh người phải chạy nhắc trong reason (task approve, task land --3way, restore-green) có gợi ý; lệnh không có hành động TUI
// (giao thức của phiên điều phối) thì không.
func TestTUIHintExtraCommands(t *testing.T) {
	cfg := hintCfg(t)
	a := &workflow.SessionAction{Action: workflow.ActionBlocked, TaskID: hintTaskID, Status: task.StatusBlocked,
		Reason: "thay đổi chờ duyệt: `bint task approve " + hintTaskID + "`; đưa về cây gốc bằng `bint task land " + hintTaskID + " --3way`; " +
			"sau đó gọi lại `bint run next " + hintTaskID + " --json`",
		LastGreen: &workflow.GreenInfo{Pinned: true, ChangedSince: []string{"a.go"}}}
	annotateSessionTUI(cfg, a)
	got := map[string]string{}
	for _, h := range a.TUIHints {
		got[h.Command] = h.TUI
	}
	if tui := got["bint task approve "+hintTaskID]; !strings.Contains(tui, "nhấn a ở Tác vụ") {
		t.Errorf("task approve: %q (%+v)", tui, a.TUIHints)
	}
	if tui := got["bint task land "+hintTaskID+" --3way"]; !strings.Contains(tui, "nhấn o ở Tác vụ") {
		t.Errorf("task land --3way: %q (%+v)", tui, a.TUIHints)
	}
	if tui := got["bint task restore-green "+hintTaskID]; !strings.Contains(tui, "bảng lệnh (:)") {
		t.Errorf("restore-green không có phím, phải qua bảng lệnh: %q (%+v)", tui, a.TUIHints)
	}
	for cmd := range got {
		if strings.HasPrefix(cmd, "bint run next") || cmd == "bint run" {
			t.Errorf("run next không có hành động TUI, không được có gợi ý: %q", cmd)
		}
	}
	if len(got) != 3 {
		t.Errorf("muốn đúng 3 gợi ý, có %+v", a.TUIHints)
	}
}

// Không đổi gì khi tác vụ không dừng chờ người, và không bịa gợi ý cho lệnh không có hành động TUI.
func TestTUIHintNoneWhenNotStoppedOrNoAction(t *testing.T) {
	cfg := hintCfg(t)
	done := &workflow.Result{TaskID: hintTaskID, Status: task.StatusDone, Reason: "`bint task approve " + hintTaskID + "`",
		Choices: []workflow.Choice{{Label: "x", Command: "bint task cancel " + hintTaskID}}}
	annotateResultTUI(cfg, done)
	if done.Choices[0].TUI != "" || len(done.TUIHints) != 0 {
		t.Errorf("tác vụ done không có gợi ý: %+v", done)
	}
	blocked := &workflow.Result{TaskID: hintTaskID, Status: task.StatusBlocked, Choices: []workflow.Choice{
		{Label: "chạy kiểm tra", Command: "go test ./..."},
		{Label: "bước kế", Command: "bint run next " + hintTaskID + " --json"},
	}}
	annotateResultTUI(cfg, blocked)
	for _, c := range blocked.Choices {
		if c.TUI != "" {
			t.Errorf("%q không có hành động TUI nhưng có gợi ý %q", c.Command, c.TUI)
		}
	}
}

// JSON giữ nguyên label/command (tương thích ngược), thêm tui và tui_hints; bản văn bản in dòng "Trong TUI:".
func TestTUIHintJSONAndText(t *testing.T) {
	cfg := hintCfg(t)
	res := &workflow.Result{TaskID: hintTaskID, Status: task.StatusBlocked, Reason: "cần duyệt `bint task approve " + hintTaskID + "`",
		Choices: []workflow.Choice{{Label: "huỷ", Command: "bint task cancel " + hintTaskID}}}
	annotateResultTUI(cfg, res)
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Choices  []map[string]string `json:"choices"`
		TUIHints []map[string]string `json:"tui_hints"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if c := back.Choices[0]; c["label"] != "huỷ" || c["command"] != "bint task cancel "+hintTaskID || c["tui"] == "" {
		t.Errorf("choices: %v", back.Choices)
	}
	if len(back.TUIHints) != 1 || back.TUIHints[0]["command"] != "bint task approve "+hintTaskID || back.TUIHints[0]["tui"] == "" {
		t.Errorf("tui_hints: %v", back.TUIHints)
	}
	var buf bytes.Buffer
	printChoices(&buf, res.Choices)
	printTUIHints(&buf, res.TUIHints)
	if out := buf.String(); strings.Count(out, "Trong TUI: ") != 2 {
		t.Errorf("bản văn bản thiếu dòng Trong TUI:\n%s", out)
	}
	// Không có gợi ý: JSON không thêm khoá, đầu ra văn bản như cũ.
	plain := workflow.Choice{Label: "a", Command: "b"}
	if b, _ := json.Marshal(plain); strings.Contains(string(b), "tui") {
		t.Errorf("tui rỗng phải bị bỏ: %s", b)
	}
}

func hintsOf(t *testing.T, reason string) map[string]string {
	t.Helper()
	a := &workflow.SessionAction{Action: workflow.ActionBlocked, TaskID: hintTaskID, Status: task.StatusBlocked, Reason: reason}
	annotateSessionTUI(hintCfg(t), a)
	got := map[string]string{}
	for _, h := range a.TUIHints {
		got[h.Command] = h.TUI
	}
	return got
}

// "bint run" dùng như danh từ không thành lệnh; chỉ lệnh thật (bint run abort) có gợi ý, và lệnh trần được gắn phiếu đang dừng.
func TestTUIHintIgnoresNounBintRun(t *testing.T) {
	got := hintsOf(t, "đang được tiến trình bint run (pid 123) điều phối: chờ nó dừng hoặc `bint run abort`; "+
		"tác vụ đang được `bint run` điều phối (lượt x)")
	if len(got) != 1 {
		t.Fatalf("muốn đúng một gợi ý (run abort), có %v", got)
	}
	if tui := got["bint run abort"]; !strings.Contains(tui, "chọn phiếu "+hintTaskID) {
		t.Errorf("lệnh trần phải gắn phiếu đang dừng: %q", tui)
	}
}

// Lệnh trần không ID ("bint task approve") nhắm phiếu đang dừng.
func TestTUIHintBareCommandSelectsStoppedTask(t *testing.T) {
	got := hintsOf(t, "thay đổi chạm đường dẫn bảo vệ chưa được duyệt: a.go (bint task approve)")
	if tui := got["bint task approve"]; !strings.Contains(tui, "chọn phiếu "+hintTaskID+", nhấn a ở Tác vụ") {
		t.Errorf("task approve trần: %v", got)
	}
}

// `--slice keep|discard|more` là bản liệt kê, không phải giá trị đã chọn.
func TestTUIHintSliceEnumerationHasNoValue(t *testing.T) {
	got := hintsOf(t, "xử lý (`bint run resume "+hintTaskID+" --slice keep|discard|more`, hoặc tắt chia lát) rồi tiếp tục")
	if len(got) != 1 {
		t.Fatalf("hints: %v", got)
	}
	for _, tui := range got {
		if strings.Contains(tui, "= keep") || strings.Contains(tui, " = ") {
			t.Errorf("không được nêu giá trị: %q", tui)
		}
	}
	if v := sliceValue("bint run resume X --slice keep"); v != "keep" {
		t.Errorf("--slice keep: %q", v)
	}
}

// `bint run b-feat --task <id>`: nêu workflow (đối số vị trí) và bỏ ô Tác vụ vì đã chọn phiếu.
func TestTUIHintRunWorkflowTask(t *testing.T) {
	got := hintsOf(t, "chạy `bint run b-feat --task "+hintTaskID+"` (hoặc b-do) để triển khai")
	tui := got["bint run b-feat --task "+hintTaskID]
	if !strings.Contains(tui, "chọn phiếu "+hintTaskID) || !strings.Contains(tui, "nhấn r ở Tác vụ") || !strings.Contains(tui, "(ô Workflow = b-feat)") {
		t.Errorf("run b-feat: %q", tui)
	}
	if strings.Contains(tui, "[ô") {
		t.Errorf("ô Tác vụ thừa: %q", tui)
	}
}

// tui_hints chỉ giữ lệnh có tác dụng ghi hoặc người phải làm: lệnh chỉ đọc (task show, task diff) bị lọc.
func TestTUIHintDropsReadOnly(t *testing.T) {
	got := hintsOf(t, "xem `bint task show "+hintTaskID+"` và `bint task diff "+hintTaskID+"`, rồi `bint task cancel "+hintTaskID+"`")
	if len(got) != 1 || got["bint task cancel "+hintTaskID] == "" {
		t.Errorf("chỉ cancel được giữ: %v", got)
	}
}

// Đầu ra chữ thật của `bint run next|resume` có dòng "Trong TUI:" cho lựa chọn và lệnh khác.
func TestTUIHintRealTextOutput(t *testing.T) {
	cfg := hintCfg(t)
	a := &workflow.SessionAction{Action: workflow.ActionBlocked, TaskID: hintTaskID, Status: task.StatusBlocked,
		Reason:  "thay đổi chờ duyệt (bint task approve)",
		Choices: []workflow.Choice{{Label: "chấp nhận", Command: "bint run next " + hintTaskID + " --resume --accept"}}}
	annotateSessionTUI(cfg, a)
	var buf bytes.Buffer
	printSessionAction(&buf, a)
	out := buf.String()
	for _, want := range []string{"Lựa chọn:", "bint run next " + hintTaskID + " --resume --accept", "Trong TUI: chọn phiếu " + hintTaskID + ", nhấn c ở Tác vụ",
		"Lệnh khác, cách làm trong TUI (bint tui):", "bint task approve", "nhấn a ở Tác vụ"} {
		if !strings.Contains(out, want) {
			t.Errorf("đầu ra chữ thiếu %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "Trong TUI: "); n != 2 {
		t.Errorf("muốn 2 dòng Trong TUI:, có %d:\n%s", n, out)
	}
}
