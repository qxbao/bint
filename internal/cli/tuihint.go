package cli

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"bint/internal/config"
	"bint/internal/i18n"
	"bint/internal/task"
	"bint/internal/tui"
	"bint/internal/tui/ui"
	"bint/internal/workflow"
)

// Gợi ý TUI cho tác vụ dừng chờ người: mỗi lựa chọn (và lệnh người phải chạy nhắc trong reason/notes/questions) kèm cách làm tương đương
// trong TUI. Không có bảng phím riêng: dùng bảng ánh xạ lệnh CLI → hành động của actions.cliRefs qua ui.Rewriter.Refs, cùng danh mục
// chuỗi (ngôn ngữ: BINT_LANG > ui.language > LANG) với TUI. Dựng ở tầng CLI vì workflow/app không được import tui. Lệnh không có hành
// động TUI thì không có gợi ý (không bịa).

// tuiHinter dựng gợi ý cho một tác vụ; nil (không nạp được danh mục) thì mọi phương thức là không-làm-gì.
type tuiHinter struct {
	rw     ui.Rewriter
	cat    *i18n.Catalog
	taskID string
}

func newTUIHinter(cfg config.Config, taskID string) *tuiHinter {
	cat, err := i18n.Load(tui.ResolveLang("", cfg.UI.Language, os.Getenv))
	if err != nil {
		return nil
	}
	return &tuiHinter{rw: ui.Rewriter{Cat: cat, SelectedTask: taskID != ""}, cat: cat, taskID: taskID}
}

var (
	// `bint run next <id> --resume …` (driver session) làm cùng việc với `bint run resume <id> …` trong TUI; `run next` cố ý không có
	// hàng trong bảng ánh xạ (giao thức của phiên điều phối), nên đổi dạng trước khi tra.
	sessionResumeRE = regexp.MustCompile(`bint run next (\S+) --resume\b`)
	sliceValueRE    = regexp.MustCompile(`--slice[= ](keep|discard|more)\b`)
	// Workflow là đối số vị trí của `bint run`, không phải cờ nên ô form của nó không có trong tham chiếu.
	runWorkflowRE = regexp.MustCompile(`^bint run (b-[a-z-]+)\b`)
	ulidRE        = regexp.MustCompile(`\b[0-9A-Z]{26}\b`)
	// Lệnh của nhóm task/run làm việc trên phiếu đang chọn, trừ các lệnh con không nhắm một phiếu có sẵn.
	notOnSelectedTask = map[string]bool{"new": true, "list": true, "sync": true, "transitions": true}
)

// taskIDFor trả mã phiếu cần chọn trước khi thao tác ("" = lệnh không nhắm một phiếu): mã trong lệnh nếu có, ngược lại phiếu đang dừng
// đối với lệnh nhóm task/run/findings trần ("bint task approve").
func (h *tuiHinter) taskIDFor(cmd string) string {
	f := strings.Fields(cmd)
	group := len(f) >= 3 && (f[1] == "task" && !notOnSelectedTask[f[2]] || f[1] == "findings" ||
		f[1] == "run" && (f[2] == "resume" || f[2] == "abort" || strings.Contains(cmd, " --task")))
	if id := ulidRE.FindString(cmd); id != "" && (group || id == h.taskID) {
		return id
	}
	if group {
		return h.taskID
	}
	return ""
}

// sliceValue trả giá trị của `--slice <keep|discard|more>`; bản liệt kê `--slice keep|discard|more` không có giá trị đã chọn.
func sliceValue(cmd string) string {
	m := sliceValueRE.FindStringSubmatchIndex(cmd)
	if m == nil || strings.HasPrefix(cmd[m[1]:], "|") {
		return ""
	}
	return cmd[m[2]:m[3]]
}

// refs tra các lệnh trong text; Command giữ dạng driver session nếu text viết theo dạng đó.
func (h *tuiHinter) refs(text string) []ui.CmdRef {
	refs := h.rw.Refs(sessionResumeRE.ReplaceAllString(text, "bint run resume $1"))
	for i := range refs {
		if rest, ok := strings.CutPrefix(refs[i].Command, "bint run resume "); ok {
			id, flags, _ := strings.Cut(rest, " ")
			if strings.Contains(text, "bint run next "+id+" --resume") {
				refs[i].Command = strings.TrimSpace("bint run next " + id + " --resume " + flags)
			}
		}
	}
	return refs
}

// phrase dựng câu gợi ý: "chọn phiếu <id>, rồi nhấn c ở Tác vụ [ô Chấp nhận]". Cờ nhận giá trị cố định (--slice) ghi thêm giá trị vì ô
// form chỉ nêu tên ô.
func (h *tuiHinter) phrase(r ui.CmdRef) string {
	ref := r.TUI
	if v := sliceValue(r.Command); v != "" {
		ref += " = " + v
	}
	if m := runWorkflowRE.FindStringSubmatch(r.Command); m != nil {
		ref += " " + h.cat.T("cliref.hint.value", i18n.A{"field": h.cat.T("form.tasks.run.workflow"), "value": m[1]})
	}
	if id := h.taskIDFor(r.Command); id != "" {
		return h.cat.T("cliref.hint.task", i18n.A{"id": id, "ref": ref})
	}
	return ref
}

// choices điền Choice.TUI cho từng lựa chọn có hành động TUI.
func (h *tuiHinter) choices(cs []workflow.Choice) {
	if h == nil {
		return
	}
	for i := range cs {
		if rs := h.refs(cs[i].Command); len(rs) > 0 {
			cs[i].TUI = h.phrase(rs[0])
		}
	}
}

// extra gom lệnh người phải chạy nhắc trong texts (reason, ghi chú, câu hỏi) và lệnh quay về điểm xanh (khi có gì để quay), bỏ lệnh đã là
// một lựa chọn hay trùng nhau.
func (h *tuiHinter) extra(cs []workflow.Choice, g *workflow.GreenInfo, texts ...string) []workflow.TUIHint {
	if h == nil {
		return nil
	}
	if g != nil && g.Pinned && len(g.ChangedSince) > 0 {
		texts = append(texts, "bint task restore-green "+h.taskID)
	}
	seen := map[string]bool{}
	for _, c := range cs {
		seen[c.Command] = true
	}
	var out []workflow.TUIHint
	for _, r := range h.refs(strings.Join(texts, "\n")) {
		if seen[r.Command] || !r.Writes && !r.HumanOnly { // chỉ giữ việc có tác dụng ghi hoặc người phải làm
			continue
		}
		seen[r.Command] = true
		out = append(out, workflow.TUIHint{Command: r.Command, TUI: h.phrase(r)})
	}
	return out
}

// stoppedForHuman: trạng thái tác vụ dừng chờ người xử lý.
func stoppedForHuman(status string) bool {
	switch status {
	case task.StatusBlocked, task.StatusFailed, task.StatusInterrupted:
		return true
	}
	return false
}

// annotateResultTUI điền gợi ý TUI vào kết quả `bint run` / `bint run resume` khi tác vụ dừng.
func annotateResultTUI(cfg config.Config, res *workflow.Result) {
	if res == nil || !stoppedForHuman(res.Status) {
		return
	}
	h := newTUIHinter(cfg, res.TaskID)
	h.choices(res.Choices)
	res.TUIHints = h.extra(res.Choices, res.LastGreen, joinTexts(res.Reason, res.Questions, res.Notes)...)
}

// annotateSessionTUI như annotateResultTUI cho `bint run next|complete`.
func annotateSessionTUI(cfg config.Config, a *workflow.SessionAction) {
	if a == nil || a.Action != workflow.ActionBlocked && a.Action != workflow.ActionFailed {
		return
	}
	h := newTUIHinter(cfg, a.TaskID)
	h.choices(a.Choices)
	a.TUIHints = h.extra(a.Choices, a.LastGreen, joinTexts(a.Reason, a.Questions, a.Notes)...)
}

// printTUIHints in các lệnh khác kèm cách làm trong TUI (sau khối "Lựa chọn:").
func printTUIHints(w io.Writer, hs []workflow.TUIHint) {
	if len(hs) == 0 {
		return
	}
	fmt.Fprintln(w, "Lệnh khác, cách làm trong TUI (bint tui):")
	for _, h := range hs {
		fmt.Fprintf(w, "  %s\n     Trong TUI: %s\n", h.Command, h.TUI)
	}
}

// joinTexts gom reason, câu hỏi và ghi chú thành một danh sách chuỗi mới (không đụng mảng gốc).
func joinTexts(reason string, qs, notes []string) []string {
	out := make([]string, 0, 1+len(qs)+len(notes))
	out = append(out, reason)
	out = append(out, qs...)
	return append(out, notes...)
}
