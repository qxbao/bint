package codex

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"bint/internal/config"
	"bint/internal/pricing"
)

func TestRolloutUsageCumulative(t *testing.T) {
	before := RolloutUsage(filepath.Join("testdata", "rollout-before-resume.jsonl"))
	after := RolloutUsage(filepath.Join("testdata", "rollout-resume.jsonl"))
	if before == nil || *before != (TokenUsage{Input: 55000, CachedInput: 20000, Output: 900}) {
		t.Fatalf("before: %+v", before)
	}
	// Bộ đếm là tổng cộng dồn của thread: phần của lần nối tiếp = sau − trước (không phải số `last_token_usage`).
	if after == nil || *after != (TokenUsage{Input: 61000, CachedInput: 41000, Output: 1100}) {
		t.Fatalf("after: %+v", after)
	}
}

func TestRolloutUsageMissing(t *testing.T) {
	if RolloutUsage(filepath.Join(t.TempDir(), "none.jsonl")) != nil {
		t.Fatal("không có tệp phải nil")
	}
	p := filepath.Join(t.TempDir(), "r.jsonl")
	os.WriteFile(p, []byte(`{"type":"session_meta","payload":{}}`+"\n"+`{"type":"event_msg","payload":{"type":"token_count","info":null}}`+"\n"), 0o600)
	if RolloutUsage(p) != nil {
		t.Fatal("chưa có total_token_usage phải nil (không biết, không phải 0)")
	}
}

func TestRolloutPath(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "16")
	os.MkdirAll(dir, 0o755)
	const id = "01a17179-5784-7152-8335-f0af387ce18a"
	older := filepath.Join(dir, "rollout-2026-11-16T09-00-00-"+id+".jsonl")
	newer := filepath.Join(dir, "rollout-2026-11-16T10-00-00-"+id+".jsonl")
	other := filepath.Join(dir, "rollout-2026-11-16T11-00-00-01a17179-ffff-7152-8335-f0af387ce18a.jsonl")
	for _, p := range []string{older, newer, other} {
		os.WriteFile(p, nil, 0o600)
	}
	if got := RolloutPath(home, id); got != newer {
		t.Fatalf("lấy tệp mới nhất của đúng thread: %s", got)
	}
	if RolloutPath(home, "khong-co") != "" || RolloutPath(home, "*") != "" || RolloutPath(home, "") != "" {
		t.Fatal("thread không có / id lạ phải trả rỗng")
	}
	t.Setenv("CODEX_HOME", home)
	if RolloutPath("", id) != newer {
		t.Fatal("codexHome rỗng dùng CODEX_HOME")
	}
}

// ev là một dòng token_count với bộ đếm cộng dồn (total) và phần của lượt cuối (last).
func ev(totalIn, totalCached, totalOut, lastIn int64) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d},"last_token_usage":{"input_tokens":%d}}}}`+"\n",
		totalIn, totalCached, totalOut, lastIn)
}

func TestReadRolloutRequestsSinceMark(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	body := `{"type":"turn_context","payload":{"model":"gpt-6.2-sol"}}` + "\n" +
		ev(100_000, 90_000, 500, 100_000) +
		ev(100_000, 90_000, 500, 100_000) + // lặp lại (cập nhật rate limit): chỉ tính một lần
		ev(400_000, 380_000, 900, 300_000) +
		ev(700_000, 670_000, 1_000, 300_000)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all := ReadRollout(p, nil)
	if all.Model != "gpt-6.2-sol" || len(all.Requests) != 3 || *all.Total != (TokenUsage{Input: 700_000, CachedInput: 670_000, Output: 1_000}) {
		t.Fatalf("đọc cả thread: %+v %+v", all, all.Total)
	}
	if all.Requests[1] != (Request{Prompt: 300_000, Input: 300_000, CachedInput: 290_000, Output: 400}) {
		t.Fatalf("lượt 2 = phần tăng của bộ đếm, prompt từ last_token_usage: %+v", all.Requests[1])
	}
	since := ReadRollout(p, &TokenUsage{Input: 100_000, CachedInput: 90_000, Output: 500})
	if len(since.Requests) != 2 || since.Requests[0].Input != 300_000 {
		t.Fatalf("sau mốc chỉ còn hai lượt: %+v", since.Requests)
	}
}

func TestReadRolloutNewFileCarriesThreadTotal(t *testing.T) {
	// Thread được ghi sang rollout mới: sự kiện đầu của tệp mới mang bộ đếm cả thread; trừ mốc nên không tính trùng.
	p := filepath.Join(t.TempDir(), "r.jsonl")
	os.WriteFile(p, []byte(ev(5_000_000, 4_900_000, 20_000, 120_000)), 0o600)
	r := ReadRollout(p, &TokenUsage{Input: 4_880_000, CachedInput: 4_790_000, Output: 19_000})
	if len(r.Requests) != 1 || r.Requests[0] != (Request{Prompt: 120_000, Input: 120_000, CachedInput: 110_000, Output: 1_000}) {
		t.Fatalf("%+v", r.Requests)
	}
}

func TestCostUsesPromptTier(t *testing.T) {
	m := pricing.Model{Tiers: []pricing.Tier{
		{Price: config.ModelPrice{InputUSDPerMTok: 2, OutputUSDPerMTok: 10, CacheReadUSDPerMTok: 0.1}},
		{MinPromptTokens: 272_000, Price: config.ModelPrice{InputUSDPerMTok: 4, OutputUSDPerMTok: 15, CacheReadUSDPerMTok: 0.2}},
	}}
	reqs := []Request{
		{Prompt: 100_000, Input: 100_000, CachedInput: 90_000, Output: 1_000},  // 10k·2 + 90k·0,1 + 1k·10 = 0,039
		{Prompt: 300_000, Input: 300_000, CachedInput: 290_000, Output: 1_000}, // 10k·4 + 290k·0,2 + 1k·15 = 0,113
	}
	if got := Cost(reqs, m); math.Abs(got-0.152) > 1e-9 {
		t.Fatalf("cost = %v", got)
	}
}
