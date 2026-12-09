package task

import (
	"regexp"
	"strconv"
	"strings"
)

// Số đo của kế hoạch gọn (luồng B′) trên tài liệu: plan.md vài dòng và tasks.md không có mục `## Cỡ kế hoạch`, nên cổng cỡ kế hoạch
// (workflow/plansize.go) đếm việc và tệp trực tiếp trên hai tệp này.

var (
	// measureTSKRe: ID việc ở đầu nội dung một dòng checkbox của tasks.md.
	measureTSKRe = regexp.MustCompile(`^TSK-(\d+)\b`)
	// measureExtRe: phần mở rộng trông như của tệp (2–5 ký tự chữ thường/số): `app.txt`, `x.yml`; loại `rs.t`, `fmt.Println`, `t.State`.
	measureExtRe = regexp.MustCompile(`^[a-z0-9]{2,5}$`)
	// measureLineSuffixRe: hậu tố số dòng của đường dẫn kiểu `run.go:2681` hoặc `run.go:10-20`.
	measureLineSuffixRe = regexp.MustCompile(`:\d+(?:-\d+)?$`)
	// measureIDRefRe: tham chiếu ID (`AC-1`, `TSK-2`, `AC-1/AC-2`), không phải đường dẫn.
	measureIDRefRe = regexp.MustCompile(`^(?:AC|TSK|G|Q)-\d+(?:/(?:AC|TSK|G|Q)-\d+)*$`)
)

// TaskCount đếm số việc riêng biệt của tasks.md: số TSK-ID khác nhau trên các dòng checkbox `- [ ] TSK-N …` (ngoài code fence).
// Dòng không có ID TSK-N không tính (cùng luật với lint); ID lặp tính một lần.
func TaskCount(tasks string) int {
	seen := map[int]bool{}
	scanLines(tasks, func(_ string, line string) {
		cb := lintCheckboxRe.FindStringSubmatch(line)
		if cb == nil {
			return
		}
		if m := measureTSKRe.FindStringSubmatch(cb[2]); m != nil {
			n, _ := strconv.Atoi(m[1])
			seen[n] = true
		}
	})
	return len(seen)
}

// PlanFileRefs trả các đường dẫn tệp riêng biệt (giữ thứ tự xuất hiện) mà các tài liệu nêu trong backtick, ngoài code fence. Một token
// được tính là đường dẫn khi không có khoảng trắng (nên lệnh như `go test ./...` bị loại) và hoặc có "/" hoặc có phần mở rộng tệp
// (measureExtRe). Loại cờ (`--flag`), URL, tham chiếu ID (`AC-1`), glob chỉ gồm dấu chấm (`./...`) và token có ký tự của biểu thức/lệnh.
// Bỏ "./" ở đầu và hậu tố số dòng trước khi bỏ trùng.
func PlanFileRefs(texts ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, text := range texts {
		scanLines(text, func(_ string, line string) {
			for _, m := range planFileRe.FindAllStringSubmatch(line, -1) {
				p, ok := normalizeFileRef(m[1])
				if !ok || seen[p] {
					continue
				}
				seen[p] = true
				out = append(out, p)
			}
		})
	}
	return out
}

// normalizeFileRef chuẩn hoá một token trong backtick; ok=false khi nó không trông như đường dẫn tệp.
func normalizeFileRef(tok string) (string, bool) {
	tok = strings.ReplaceAll(tok, "\\", "/")
	tok = measureLineSuffixRe.ReplaceAllString(tok, "")
	tok = strings.TrimPrefix(tok, "./")
	tok = strings.TrimRight(tok, ".,;:)")
	if tok == "" || strings.HasPrefix(tok, "-") || strings.Contains(tok, "://") || strings.Contains(tok, "...") ||
		strings.ContainsAny(tok, "(){}<>=|&$,;") || measureIDRefRe.MatchString(tok) {
		return "", false
	}
	if strings.Contains(tok, "/") {
		return tok, true
	}
	i := strings.LastIndex(tok, ".")
	if i < 0 || !measureExtRe.MatchString(tok[i+1:]) {
		return "", false
	}
	return tok, true
}
