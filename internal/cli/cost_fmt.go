package cli

import (
	"fmt"

	"bint/internal/runlog"
)

// Chi phí Bint quy từ token (runs.cost_source = estimated) khác chi phí harness báo: bảng/dòng chi phí đánh "≈" trước số và dòng
// văn xuôi thêm "(ước tính)". JSON giữ cost_usd là số và thêm trường cost_source riêng, không đổi kiểu của trường cũ.

// costCell là ô chi phí của bảng: "-" khi không có, "0.1234" khi harness báo (hoặc chưa rõ nguồn), "≈0.1234" khi ước tính.
func costCell(c *float64, source string) string {
	if c == nil {
		return "-"
	}
	if source == runlog.CostEstimated {
		return fmt.Sprintf("≈%.4f", *c)
	}
	return fmt.Sprintf("%.4f", *c)
}

// costText là chi phí trong câu: "0.1234 USD" hoặc "≈0.1234 USD (ước tính)".
func costText(c float64, source string) string {
	if source == runlog.CostEstimated {
		return fmt.Sprintf("≈%.4f USD (ước tính)", c)
	}
	return fmt.Sprintf("%.4f USD", c)
}
