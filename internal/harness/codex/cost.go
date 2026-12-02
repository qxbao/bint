package codex

import "bint/internal/pricing"

// Cost quy các lượt gọi ra USD theo bảng giá có bậc theo độ dài prompt (pricing.Model): mỗi lượt chọn bậc theo Prompt của chính
// nó, phần input không đọc từ bộ nhớ đệm tính giá input, phần đọc bộ nhớ đệm tính giá đọc cache, output (đã gồm token suy luận:
// total_tokens = input + output) tính giá output. Codex không báo USD nên đây là chi phí quy theo giá API, không phải số tiền
// thuê bao thực trả.
func Cost(reqs []Request, m pricing.Model) float64 {
	var usd float64
	for _, r := range reqs {
		p := m.For(r.Prompt)
		usd += (float64(r.Input-r.CachedInput)*p.InputUSDPerMTok + float64(r.CachedInput)*p.CacheReadUSDPerMTok +
			float64(r.Output)*p.OutputUSDPerMTok) / 1e6
	}
	return usd
}
