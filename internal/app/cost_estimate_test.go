package app

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bint/internal/config"
	"bint/internal/runlog"
	"bint/internal/spool"
	"bint/internal/store"
)

func TestClaudeCostEstimator(t *testing.T) {
	est := claudeCostEstimator(config.Default())
	// claude-sonnet-5-5: 2 / 10 / ghi cache 2,5 / đọc cache 0,10 USD mỗi triệu token ⇒ 2 + 1 + 1 + 0,2.
	sonnet := runlog.ModelUsage{Model: "claude-sonnet-5-5", Input: 1000000, Output: 100000, CacheWrite: 400000, CacheRead: 2000000}
	usd, ok := est(runlog.CostInput{Harness: "claude", Usage: []runlog.ModelUsage{sonnet}})
	if !ok || math.Abs(usd-4.2) > 1e-9 {
		t.Fatalf("usd = %v ok = %v", usd, ok)
	}
	// Nhiều model: cộng từng model theo giá của nó (haiku-4-5: 1 / 5 / 1,25 / 0,10).
	haiku := runlog.ModelUsage{Model: "claude-haiku-4-5", Input: 1000000, Output: 1000000}
	usd, ok = est(runlog.CostInput{Harness: "claude", Usage: []runlog.ModelUsage{sonnet, haiku}})
	if !ok || math.Abs(usd-(4.2+6)) > 1e-9 {
		t.Fatalf("nhiều model: usd = %v ok = %v", usd, ok)
	}
	// Một model không có giá ⇒ cả lượt để trống (không cộng phần đã biết, không đoán).
	if _, ok := est(runlog.CostInput{Harness: "claude", Usage: []runlog.ModelUsage{sonnet, {Model: "model-la", Input: 1}}}); ok {
		t.Fatal("model không có giá phải để trống")
	}
	if _, ok := est(runlog.CostInput{Harness: "claude"}); ok {
		t.Fatal("không có usage phải để trống")
	}
	if _, ok := est(runlog.CostInput{Harness: "codex", Usage: []runlog.ModelUsage{sonnet}}); ok {
		t.Fatal("harness khác Claude không dùng bảng giá Claude")
	}
	// harnesses.claude.pricing ghi đè được: model lạ có giá cấu hình thì quy được.
	cfg := config.Default()
	cfg.Harnesses.Claude.Pricing = map[string]config.ModelPrice{"model-la": {InputUSDPerMTok: 1, OutputUSDPerMTok: 1, CacheWriteUSDPerMTok: 1, CacheReadUSDPerMTok: 1}}
	usd, ok = claudeCostEstimator(cfg)(runlog.CostInput{Harness: "claude", Usage: []runlog.ModelUsage{{Model: "model-la", Input: 1000000, Output: 500000}}})
	if !ok || math.Abs(usd-1.5) > 1e-9 {
		t.Fatalf("override: usd = %v ok = %v", usd, ok)
	}
}

func openIngestStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	sp := filepath.Join(dir, "spool")
	if err := os.MkdirAll(sp, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, sp
}

// Đường đầy đủ: sự kiện hook ghi usage theo model (không có cost, không có đường dẫn tệp) ⇒ nạp spool bằng bộ ước tính của app ⇒
// runs.cost_usd có giá trị, cost_source = estimated. Tệp transcript không tồn tại: bước nạp không đọc tệp.
func TestIngestSessionRunCostFromUsageModels(t *testing.T) {
	ctx := context.Background()
	s, sp := openIngestStore(t)
	t0 := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	mk := func(id, typ string, ts time.Time, p map[string]any) spool.Event {
		return spool.Event{SchemaVersion: 1, EventID: id, Type: typ, Source: "hook:claude", Timestamp: ts, Harness: "claude", SessionID: "S", Payload: p}
	}
	if _, err := spool.Write(sp,
		mk("e1", spool.SessionStarted, t0, map[string]any{"model": "claude-sonnet-5-5"}),
		mk("e2", spool.SessionEnded, t0.Add(time.Minute), map[string]any{"reason": "other", "input_tokens": 3400000, "output_tokens": 100000,
			"transcript_path": filepath.Join(t.TempDir(), "khong-ton-tai.jsonl"),
			"usage_models": []any{map[string]any{"model": "claude-sonnet-5-5", "input_tokens": 1000000, "output_tokens": 100000,
				"cache_creation_input_tokens": 400000, "cache_read_input_tokens": 2000000}}})); err != nil {
		t.Fatal(err)
	}
	if _, err := runlog.IngestWith(ctx, s, sp, t0.Add(time.Hour), 0, claudeCostEstimator(config.Default())); err != nil {
		t.Fatal(err)
	}
	runs, err := runlog.ListRuns(ctx, s.DB, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %v %v", runs, err)
	}
	m, err := runlog.GetRunMeta(ctx, s.DB, runs[0].RunID)
	if err != nil || !m.CostUSD.Valid || math.Abs(m.CostUSD.Float64-4.2) > 1e-9 || m.CostSource.String != runlog.CostEstimated {
		t.Fatalf("meta = %+v %v", m, err)
	}
}

func TestTotalCostSource(t *testing.T) {
	c := func(v float64, src string) TaskRunRow { return TaskRunRow{Parent: "P", CostUSD: &v, CostSource: src} }
	cases := []struct {
		name string
		rows []TaskRunRow
		want string
	}{
		{"rỗng", nil, ""},
		{"toàn reported", []TaskRunRow{c(1, "reported"), c(2, "reported")}, "reported"},
		{"có estimated", []TaskRunRow{c(1, "reported"), c(2, "estimated")}, "estimated"},
		{"hàng cũ chưa rõ nguồn", []TaskRunRow{c(1, "reported"), c(2, "")}, ""},
		{"cha không tính", []TaskRunRow{{CostUSD: f64(9), CostSource: "estimated"}, c(1, "reported")}, "reported"},
		{"lượt không chi phí bỏ qua", []TaskRunRow{{Parent: "P", Status: "failed"}, c(1, "reported")}, "reported"},
	}
	for _, tc := range cases {
		if got := totalCostSource(tc.rows); got != tc.want {
			t.Errorf("%s: %q, muốn %q", tc.name, got, tc.want)
		}
	}
	// StepCosts đánh dấu bước có lượt estimated.
	rows := []TaskRunRow{c(1, "reported"), c(2, "estimated")}
	rows[0].Workflow, rows[1].Workflow = "b-feat", "b-review"
	steps, total, _ := StepCosts(rows, []string{"b-feat", "b-review"})
	if steps[0].CostEstimated || !steps[1].CostEstimated || total == nil || *total != 3 {
		t.Fatalf("steps = %+v total = %v", steps, total)
	}
}

// Tổng của TaskRuns chỉ cộng lượt con của bước: lượt cha (b-do) và lượt session ghi nhận từ hook, dù có chi phí ước tính, không
// được cộng vào (không đếm đôi).
func TestStepCostsIgnoreParentAndSessionRuns(t *testing.T) {
	rows := []TaskRunRow{
		{RunID: "D", Workflow: "b-do", Status: "completed", CostUSD: f64(5), CostSource: "estimated"},
		{RunID: "S", Workflow: "session", Status: "completed", CostUSD: f64(7), CostSource: "estimated"},
		{RunID: "1", Workflow: "b-feat", Parent: "D", Status: "completed", CostUSD: f64(1), CostSource: "reported"},
		{RunID: "2", Workflow: "b-review", Parent: "D", Status: "completed", CostUSD: f64(2), CostSource: "estimated"},
	}
	steps, total, partial := StepCosts(rows, []string{"b-feat", "b-review"})
	if total == nil || *total != 3 || partial || len(steps) != 2 {
		t.Fatalf("total = %v partial = %v steps = %+v", total, partial, steps)
	}
	if got := totalCostSource(rows); got != runlog.CostEstimated {
		t.Fatalf("nguồn tổng = %q", got)
	}
}
