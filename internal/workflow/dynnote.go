package workflow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"bint/internal/affected"
	"bint/internal/dynrec"
)

// dynamicNote giải thích vì sao lớp dynamic của bgraph không thu hẹp lần chọn test này, để người đọc log không phải đoán từ lệnh chạy cả gói. Rỗng khi
// dynamic=off, khi lần chọn không có lệnh thu hẹp (full/none), hoặc khi không có lý do nào để nói. Hai nguồn: cảnh báo dynamic_skipped của chính bgraph
// (miễn phí, đi theo Selection) và trạng thái bản ghi của hệ sinh thái của các lệnh được dựng (dynrec.StatusCached: bản ghi cũ thì bgraph vẫn chạy
// mà không thu hẹp và không cảnh báo). root là cây chứa chỉ mục; tasksDir để suy ra thư mục bgraph; rỗng thì chỉ dùng cảnh báo của bgraph.
func dynamicNote(ctx context.Context, mode, root, tasksDir string, sel affected.Selection, rn dynrec.Runners) string {
	if mode == "off" || len(sel.Commands) == 0 {
		return ""
	}
	var parts []string
	skipped := map[string]bool{}
	for _, w := range sel.Warnings {
		if w.Reason != "dynamic_skipped" {
			continue
		}
		parts = append(parts, "bgraph bỏ lớp dynamic: "+w.Detail)
		if eco, _, ok := strings.Cut(w.Detail, ": "); ok {
			skipped[eco] = true
		}
	}
	stateDir := BgraphDir(tasksDir)
	if stateDir != "" && root != "" {
		ecos := commandEcos(sel)
		if len(ecos) > 0 {
			if sts, err := dynrec.StatusCached(ctx, root, stateDir, ecos, rn); err == nil || len(sts) > 0 {
				for _, st := range dynrec.Relevant(mode, sts) {
					if skipped[st.Eco] || (!st.Stale && st.Records > 0 && st.EnvError == "") {
						continue
					}
					parts = append(parts, fmt.Sprintf("%s: %s", st.Eco, st.Describe()))
				}
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "lớp dynamic (workflow.verify.dynamic) không thu hẹp theo hàm test nên chạy cả gói: " + strings.Join(parts, "; ") +
		". Làm mới bản ghi: `bint test record`; xem trạng thái: `bint test record --status`, `bint doctor`."
}

// commandEcos là các hệ sinh thái có lớp dynamic ứng với runner của các lệnh bgraph dựng (go → go; tên runner trùng tên hệ sinh thái thì giữ nguyên).
func commandEcos(sel affected.Selection) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range sel.Commands {
		eco := c.Runner
		if !slices.Contains(dynrec.Ecos, eco) || seen[eco] {
			continue
		}
		seen[eco] = true
		out = append(out, eco)
	}
	return out
}
