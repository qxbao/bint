package hookcore

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/qxbao/bgraph/agent"
)

// GuardrailWideTestNudge là id của lời nhắc dựng sẵn khi agent ngoài tác vụ sắp chạy cả bộ test: trỏ tới `bint test affected --run`. Chỉ
// nhắc, không chặn; trong tác vụ B′ đang b-feat thì wideTestDenial chặn thay (widetest_guard.go).
const GuardrailWideTestNudge = "wide-test-nudge"

// WideTestNudge là câu chèn vào ngữ cảnh. Câu nêu sự thật, không ra lệnh: agent tự quyết (cùng tinh thần agent.Nudge của bgraph).
const WideTestNudge = "Bint: lệnh này chạy cả bộ test. `bint test affected --run` chỉ chạy các test mà thay đổi chưa commit có thể " +
	"ảnh hưởng (bgraph chọn theo đồ thị phụ thuộc; không thu hẹp được thì chạy cả bộ); `--base <ref>` để so với commit khác. " +
	"CI vẫn là lần kiểm cuối."

// wideTestNudge trả true khi nên nhắc: lệnh chạy cả bộ test (agent.IsFullSuiteCommand của bgraph), lần gọi không thuộc tác vụ Bint,
// và là lần đầu của phiên (tệp dấu cạnh trạng thái phiên sessionPath). Thuộc tác vụ là tiến trình có BINT_TASK_ID (lượt `bint run`) hoặc
// công cụ của subagent bint-* (driver session không đặt BINT_TASK_ID): ở đó đã có `bint task check` và kiểm chứng của Bint. Lỗi ghi dấu
// thì không nhắc: thiếu một lời nhắc không gây hại, nhắc lặp mỗi lệnh thì có.
func wideTestNudge(sessionPath, agentType, command string) bool {
	if strings.TrimSpace(os.Getenv("BINT_TASK_ID")) != "" || strings.HasPrefix(agentType, "bint-") || sessionPath == "" ||
		!agent.IsFullSuiteCommand(withoutBintSegments(command)) {
		return false
	}
	marker := sessionPath + ".widetest-nudge"
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		return false
	}
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return false // đã nhắc trong phiên này, hoặc không ghi được dấu
	}
	_ = f.Close()
	return true
}

// withoutBintSegments bỏ các đoạn lệnh (tách theo && || ; | và xuống dòng, không tách trong dấu nháy) mà từ đầu là `bint`/`bint.exe`
// (kể cả có đường dẫn, sau tiền tố biến môi trường VAR=giá_trị): lệnh bint là chính Bint chạy test nên không nhắc. agent.IsFullSuiteCommand
// của bgraph đã tự bỏ qua đoạn bắt đầu bằng `bint` đứng trần; phần thêm ở đây là tách có xét dấu nháy: toán tử nằm trong nháy của đối số
// bint (`bint task new 'sửa; go test ./...'`) không còn bị bgraph tách thô thành một lệnh test rộng. Đoạn còn lại nối bằng " ; " để bgraph
// xét như lệnh thường (`bint status && go test ./...` vẫn bị nhắc); không có đoạn bint thì giữ nguyên chuỗi.
func withoutBintSegments(command string) string {
	var keep []string
	dropped := false
	for _, seg := range splitShellSegments(command) {
		if isBintSegment(seg) {
			dropped = true
		} else {
			keep = append(keep, seg)
		}
	}
	if !dropped {
		return command // không có đoạn bint: giữ nguyên chuỗi (vd. `2>&1` không bị tách nhầm)
	}
	return strings.Join(keep, " ; ")
}

// splitShellSegments tách theo toán tử nối lệnh của shell, bỏ qua toán tử nằm trong nháy đơn/kép. Giống POSIX: trong nháy kép `\"` và
// `\\` không đóng nháy/không thoát; ngoài nháy `\x` là một ký tự thường (`\;` không tách, `\"` không mở nháy); nháy đơn không có thoát.
// Nháy không đóng thì phần còn lại thuộc đoạn hiện tại (không tách thêm, không panic). Nội dung đoạn giữ nguyên.
func splitShellSegments(s string) []string {
	var segs []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			segs = append(segs, t)
		}
		cur.Reset()
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && quote != '\'' && i+1 < len(rs) && (quote == 0 || rs[i+1] == '"' || rs[i+1] == '\\'):
			cur.WriteRune(c)
			i++
			cur.WriteRune(rs[i])
		case quote != 0:
			if c == quote {
				quote = 0
			}
			cur.WriteRune(c)
		case c == '\'' || c == '"':
			quote = c
			cur.WriteRune(c)
		case c == '&' || c == '|' || c == ';' || c == '\n' || c == '\r':
			flush()
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return segs
}

// isBintSegment: từ đầu của đoạn (sau các VAR=giá_trị, giá trị có thể trong nháy) là tệp thực thi tên bint hoặc bint.exe.
func isBintSegment(seg string) bool {
	for rest := seg; ; {
		var w string
		if w, rest = nextShellWord(rest); w == "" {
			return false
		}
		if name, _, ok := strings.Cut(w, "="); ok && name != "" && !strings.ContainsAny(name, `/\"' `) {
			continue // tiền tố biến môi trường
		}
		w = strings.Trim(w, `"'`)
		base := w[strings.LastIndexAny(w, `/\`)+1:]
		return strings.EqualFold(base, "bint") || strings.EqualFold(base, "bint.exe")
	}
}

// nextShellWord lấy từ đầu của s (khoảng trắng trong nháy hoặc sau `\` không tách từ; cùng quy tắc thoát với splitShellSegments) và phần còn lại.
func nextShellWord(s string) (word, rest string) {
	s = strings.TrimLeft(s, " \t")
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quote != '\'' && i+1 < len(s) && (quote == 0 || s[i+1] == '"' || s[i+1] == '\\'):
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t':
			return s[:i], s[i:]
		}
	}
	return s, ""
}
