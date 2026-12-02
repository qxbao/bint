package workflow

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bint/internal/eval"
	"bint/internal/pricing"
)

// pricingServer phục vụ danh mục giá kiểu OpenRouter và trỏ BINT_PRICING_URL vào đó (cache nằm trong BINT_STATE_DIR tạm của
// testutil.Isolate). gpt-6.2-sol: $2/$10, đọc cache $0,10; prompt ≥272K: $4/$15, đọc cache $0,20.
func pricingServer(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"id":"openai/gpt-6.2-sol","pricing":{"prompt":"0.000002","completion":"0.00001","input_cache_read":"0.0000001",
"overrides":[{"min_prompt_tokens":272000,"prompt":"0.000004","completion":"0.000015","input_cache_read":"0.0000002"}]}}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(pricing.EnvURL, srv.URL)
}

// writeRolloutLines ghi rollout của thread (thư mục CODEX_HOME) với các dòng cho sẵn.
func writeRolloutLines(t *testing.T, thread string, lines ...string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2026", "12", "02")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"turn_context","payload":{"model":"gpt-6.2-sol"}}` + "\n"
	for _, l := range lines {
		body += l + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-12-02T09-00-00-"+thread+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tokenLine(totalIn, totalCached, totalOut, lastIn int) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d},"last_token_usage":{"input_tokens":%d}}}}`,
		totalIn, totalCached, totalOut, lastIn)
}

func featStep(t *testing.T, res *Result) *StepResult {
	t.Helper()
	var got *StepResult
	for i := range res.Steps {
		if res.Steps[i].Step == StepFeat {
			got = &res.Steps[i]
		}
	}
	if got == nil {
		t.Fatalf("không có bước b-feat: %+v", res.Steps)
	}
	return got
}

// Bước Codex: chi phí quy từ từng lượt gọi trong rollout theo bảng giá OpenRouter, mỗi lượt chọn bậc theo prompt của nó; lần nối
// tiếp chỉ tính các lượt sau mốc.
func TestProcessCodexCostFromPricing(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	pricingServer(t)
	h.agentName = "codex"
	const thread = "01a23100-0000-7000-8000-000000000001"
	h.mutateReq = func(req eval.AgentRequest, step string, res *eval.AgentResult) {
		if step != StepFeat {
			return
		}
		res.SessionID = thread
		first := []string{
			tokenLine(100_000, 90_000, 1_000, 100_000),  // 10k·2 + 90k·0,1 + 1k·10 = 0,039
			tokenLine(400_000, 380_000, 2_000, 300_000), // ≥272K: 10k·4 + 290k·0,2 + 1k·15 = 0,113
		}
		if req.ResumeSessionID == "" {
			writeRolloutLines(t, thread, first...)
			externalFail(res)
			return
		}
		// Lần nối tiếp: một lượt mới 50k (5k·2 + 45k·0,1 + 500·10 = 0,0195).
		writeRolloutLines(t, thread, append(first, tokenLine(450_000, 425_000, 2_500, 50_000))...)
	}
	res, id := startDo(t, h)
	if got := featStep(t, res); got.CostUSD == nil || math.Abs(*got.CostUSD-0.152) > 1e-9 {
		t.Fatalf("chi phí bước đầu: %+v (notes %v)", got.CostUSD, res.Notes)
	}
	res = resumeDo(t, h, id, nil)
	if got := featStep(t, res); got.CostUSD == nil || math.Abs(*got.CostUSD-0.0195) > 1e-9 {
		t.Fatalf("chi phí lần nối tiếp chỉ gồm lượt sau mốc: %+v (notes %v)", got.CostUSD, res.Notes)
	}
}

// Không có bảng giá (BINT_PRICING_URL=off của testutil.Isolate, cache trống): chi phí unknown kèm ghi chú, không đoán.
func TestProcessCodexCostUnknownWithoutPricing(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	h.agentName = "codex"
	const thread = "01a23100-0000-7000-8000-000000000002"
	h.mutateReq = func(req eval.AgentRequest, step string, res *eval.AgentResult) {
		if step == StepFeat {
			res.SessionID = thread
			writeRolloutLines(t, thread, tokenLine(100_000, 90_000, 1_000, 100_000))
		}
	}
	res, _ := startDo(t, h)
	if got := featStep(t, res); got.CostUSD != nil {
		t.Fatalf("không có giá ⇒ unknown: %v", *got.CostUSD)
	}
	if !hasNote(res.Notes, "chi phí Codex unknown") {
		t.Fatalf("notes: %v", res.Notes)
	}
}
