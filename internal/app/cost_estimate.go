package app

import (
	"bint/internal/config"
	"bint/internal/harness/claude"
	"bint/internal/runlog"
)

// claudeCostEstimator quy chi phí của lượt Claude từ usage theo model (payload session.ended do hook ghi) theo bảng giá dựng sẵn
// (ghi đè bằng harnesses.claude.pricing): cùng đường tính với chi phí subagent của workflow (claude.Usage.Cost), tách theo model và
// bậc prompt dài. Hàm thuần, không I/O: bước nạp không đọc transcript. Harness khác hoặc model không có giá thì ok=false (chi phí để
// trống như cũ, không đoán).
func claudeCostEstimator(cfg config.Config) runlog.CostEstimator {
	return func(in runlog.CostInput) (float64, bool) {
		if len(in.Usage) == 0 || in.Harness != "" && in.Harness != "claude" {
			return 0, false
		}
		u := claude.Usage{}
		for _, m := range in.Usage {
			u.Models = append(u.Models, claude.ModelUsage(m))
		}
		usd := u.Cost(cfg.Harnesses.Claude.Pricing)
		if usd == nil {
			return 0, false
		}
		return *usd, true
	}
}
