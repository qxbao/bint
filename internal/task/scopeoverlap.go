package task

import (
	"path"
	"strings"

	"bint/internal/pathglob"
)

// ScopeOverlap cho biết hai mẫu scope.allow có thể cùng chạm một tệp (xấp xỉ bảo thủ: thà báo thừa còn hơn sót;
// chỉ dùng để cảnh báo, không chặn):
//   - hai đường dẫn cụ thể có thư mục (có '/', không glob): trùng nhau, hoặc cái này là thư mục chứa cái kia;
//   - đường dẫn cụ thể có thư mục với mẫu khác: mẫu đó khớp đường dẫn, hoặc phần thư mục tĩnh của nó nằm trong đường dẫn (thư mục);
//   - còn lại là mẫu glob, kể cả tên không có '/' (Makefile, go.mod: mẫu theo tên tệp, khớp ở mọi thư mục, đúng pathglob):
//     phần thư mục tĩnh phía trước ký tự glob đầu tiên lồng nhau (bằng nhau hoặc cái này chứa cái kia; mẫu theo tên tệp không có
//     thư mục tĩnh), và đoạn tên tệp cuối của hai mẫu không loại trừ nhau (tiền tố/hậu tố literal cùng tương thích).
func ScopeOverlap(a, b string) bool {
	a, b = cleanScope(a), cleanScope(b)
	if a == "" || b == "" {
		return false
	}
	pa, pb := isDirPath(a), isDirPath(b)
	switch {
	case pa && pb:
		return a == b || scopeUnder(a, b) || scopeUnder(b, a)
	case pa:
		return globCovers(b, a)
	case pb:
		return globCovers(a, b)
	}
	if !scopeNested(staticDir(a), staticDir(b)) {
		return false
	}
	return segmentsMayOverlap(lastSegment(a), lastSegment(b))
}

// isDirPath: đường dẫn cụ thể có thư mục (có '/', không ký tự glob).
func isDirPath(p string) bool { return strings.Contains(p, "/") && !pathglob.HasMeta(p) }

// ScopeOverlaps trả các cặp mẫu chồng nhau giữa hai danh sách scope.allow, dạng "mẫu" (hai mẫu giống nhau) hoặc "a ~ b",
// tối đa limit cặp (limit <= 0: không giới hạn).
func ScopeOverlaps(a, b []string, limit int) []string {
	var out []string
	for _, x := range a {
		for _, y := range b {
			if !ScopeOverlap(x, y) {
				continue
			}
			s := x
			if x != y {
				s = x + " ~ " + y
			}
			out = append(out, s)
			if limit > 0 && len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func cleanScope(p string) string {
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	return strings.TrimSuffix(p, "/")
}

// scopeUnder: p nằm dưới thư mục dir (p != dir).
func scopeUnder(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }

// scopeNested: hai thư mục tĩnh bằng nhau hoặc cái này chứa cái kia ("" là gốc repository: chứa mọi thứ).
func scopeNested(x, y string) bool {
	return x == "" || y == "" || x == y || scopeUnder(x, y) || scopeUnder(y, x)
}

// staticDir là thư mục tĩnh trước ký tự glob đầu tiên (cắt tới dấu / cuối): "internal/cli/task_*.go" → "internal/cli".
// Mẫu không có '/' là mẫu theo tên tệp (khớp ở mọi thư mục) nên không có thư mục tĩnh.
func staticDir(p string) string {
	if !strings.Contains(p, "/") {
		return ""
	}
	if i := strings.IndexAny(p, "*?"); i >= 0 {
		p = p[:i]
	}
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}

func lastSegment(p string) string { return path.Base(p) }

// globCovers: glob g có thể chạm đường dẫn cụ thể l (tệp mà g khớp, hoặc thư mục l chứa vùng của g).
func globCovers(g, l string) bool {
	if pathglob.Compile(g).Match(l) {
		return true
	}
	d := staticDir(g)
	return d != "" && (d == l || scopeUnder(d, l))
}

// segmentsMayOverlap: hai đoạn tên (có thể chứa * ?) có thể khớp cùng một chuỗi, xấp xỉ bằng tiền tố và hậu tố literal.
func segmentsMayOverlap(x, y string) bool {
	if x == "**" || y == "**" {
		return true
	}
	px, sx := literalEnds(x)
	py, sy := literalEnds(y)
	if !strings.HasPrefix(px, py) && !strings.HasPrefix(py, px) {
		return false
	}
	return strings.HasSuffix(sx, sy) || strings.HasSuffix(sy, sx)
}

// literalEnds trả phần literal đầu (trước ký tự glob đầu tiên) và cuối (sau ký tự glob cuối cùng); đoạn không có glob
// thì cả hai là chính nó.
func literalEnds(s string) (prefix, suffix string) {
	i := strings.IndexAny(s, "*?")
	if i < 0 {
		return s, s
	}
	return s[:i], s[strings.LastIndexAny(s, "*?")+1:]
}
