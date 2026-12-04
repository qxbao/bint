package dynrec

// Checkout đổi giữa chừng không làm hỏng mọi bản ghi: blob OID trong Deps lấy từ ảnh chụp đầu lượt, nên bản ghi mà không phụ thuộc nào
// bị đụng tới suốt lượt thì test đã chạy đúng nội dung bản ghi khai. Giữ chúng để repo nhận commit dày vẫn tích được bản ghi.

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"strings"

	"github.com/qxbao/bgraph"
)

// salvageable: hệ sinh thái mà bản ghi chỉ phụ thuộc những gì test đã nạp/đọc (Go: thêm thư mục của build closure). jvm, dotnet, ruby, php
// dựng cả bộ hay gộp bản ghi theo danh sách nên không lọc theo từng bản ghi được.
func salvageable(eco string) bool { return eco == "go" || eco == "python" || eco == "node" }

// globalFile: tệp cấu hình/manifest có thể đổi hành vi test mà không nằm trong Deps.
func globalFile(p string) bool {
	b := strings.ToLower(path.Base(p))
	switch b {
	case "go.mod", "go.sum", "go.work", "go.work.sum", "modules.txt", "package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml",
		"pnpm-workspace.yaml", "pyproject.toml", "setup.py", "setup.cfg", "pytest.ini", "tox.ini", "conftest.py", "poetry.lock", "uv.lock",
		"pipfile", "pipfile.lock", "bgraph.toml":
		return true
	}
	return strings.HasPrefix(b, ".") || strings.Contains(b, ".config.") ||
		(strings.HasPrefix(b, "tsconfig") || strings.HasPrefix(b, "requirements")) && (strings.HasSuffix(b, ".json") || strings.HasSuffix(b, ".txt"))
}

// untouched trả các dòng JSONL của staging (không có trong seed) của bản ghi đầy đủ, đã qua, không chạm tệp nào trong changed
// (đường dẫn → true nếu tệp được thêm/xoá), và hệ sinh thái của chúng.
func untouched(seed, staging []byte, changed map[string]bool) (out []byte, n int, ecos []string) {
	listing := map[string]bool{} // thư mục có tệp được thêm/xoá
	dirs := map[string]bool{}    // thư mục có tệp đổi bất kỳ
	for p, addedOrRemoved := range changed {
		if globalFile(p) {
			return nil, 0, nil
		}
		dirs[path.Dir(p)] = true
		if addedOrRemoved {
			listing[path.Dir(p)] = true
		}
	}
	old := map[string]bool{}
	for _, l := range bytes.Split(seed, []byte("\n")) {
		old[string(bytes.TrimSpace(l))] = true
	}
	seen := map[string]bool{}
next:
	for _, l := range bytes.Split(staging, []byte("\n")) {
		l = bytes.TrimSpace(l)
		var r bgraph.DynamicRecord
		if len(l) == 0 || old[string(l)] || json.Unmarshal(l, &r) != nil || !salvageable(r.Eco) || !r.Complete || !r.Pass || len(r.Deps) == 0 {
			continue
		}
		if _, ok := changed[r.Unit]; ok {
			continue
		}
		for dep := range r.Deps {
			if _, ok := changed[dep]; ok || listing[path.Dir(dep)] {
				continue next
			}
		}
		for _, d := range r.Dirs {
			if dirs[d] {
				continue next
			}
		}
		out = append(append(out, l...), '\n')
		n++
		if !seen[r.Eco] {
			seen[r.Eco] = true
			ecos = append(ecos, r.Eco)
		}
	}
	return out, n, ecos
}

// salvage nhập vào kho phần bản ghi không chạm tệp đã đổi và trả tóm tắt của phần đó.
func salvage(ix *bgraph.Index, staging string, seed []byte, changed map[string]bool) (sum bgraph.RecordSummary, err error) {
	b, err := os.ReadFile(staging)
	if err != nil {
		return sum, nil // bgraph không ghi gì
	}
	keep, n, ecos := untouched(seed, b, changed)
	if n == 0 {
		return sum, nil
	}
	if err := os.WriteFile(staging, keep, 0o644); err != nil {
		return sum, err
	}
	if _, warn, err := ix.ImportRecords(staging); err != nil {
		return sum, err
	} else {
		sum.Warnings = warn
	}
	sum.Ecos, sum.Recorded, sum.Complete = ecos, n, n
	return sum, nil
}
