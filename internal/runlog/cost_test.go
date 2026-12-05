package runlog

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"bint/internal/spool"
	"bint/internal/store"
)

// priceEstimator là bộ ước tính giả: 1 USD cho mỗi triệu token input, 10 cho output; model "lạ" không có giá. Ghi lại các lần gọi.
func priceEstimator() (CostEstimator, *[]CostInput) {
	var calls []CostInput
	return func(in CostInput) (float64, bool) {
		calls = append(calls, in)
		var usd float64
		for _, m := range in.Usage {
			if m.Model == "lạ" {
				return 0, false
			}
			usd += float64(m.Input)/1e6 + float64(m.Output)*10/1e6
		}
		return usd, true
	}, &calls
}

func ingestWith(t *testing.T, s *store.Store, sp string, est CostEstimator, now time.Time, batches ...[]spool.Event) {
	t.Helper()
	for _, b := range batches {
		if _, err := spool.Write(sp, b...); err != nil {
			t.Fatal(err)
		}
		if _, err := IngestWith(context.Background(), s, sp, now, 0, est); err != nil {
			t.Fatal(err)
		}
	}
}

type costRow struct {
	cost   sql.NullFloat64
	source sql.NullString
}

func costOf(t *testing.T, s *store.Store, run string) costRow {
	t.Helper()
	var r costRow
	if err := s.DB.QueryRow(`SELECT cost_usd, cost_source FROM runs WHERE run_id = ?`, run).Scan(&r.cost, &r.source); err != nil {
		t.Fatal(err)
	}
	return r
}

func usageModels(ms ...map[string]any) []any {
	var out []any
	for _, m := range ms {
		out = append(out, m)
	}
	return out
}

func mu(model string, in, out int64) map[string]any {
	return map[string]any{"model": model, "input_tokens": in, "output_tokens": out, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
}

// Lượt session ghi nhận từ hook chỉ có token: bước nạp quy cost_usd từ usage_models của session.ended (nhiều model cộng lại) và đánh
// dấu estimated; resume (session.ended lần hai, usage cộng dồn) tính lại chứ không cộng thêm.
func TestIngestEstimatesSessionRunCostFromPayload(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	est, calls := priceEstimator()
	ingestWith(t, s, sp, est, t0,
		[]spool.Event{ev("a1", spool.SessionStarted, "S", t0, map[string]any{"model": "claude-sonnet-5-5"})},
		[]spool.Event{ev("a2", spool.SessionEnded, "S", t0.Add(time.Minute), map[string]any{"reason": "other", "input_tokens": 3000000, "output_tokens": 150000,
			"usage_models": usageModels(mu("m-a", 1000000, 100000), mu("m-b", 2000000, 50000))})})
	run := runOfEvent(t, s, "a1")
	// m-a: 1 + 1; m-b: 2 + 0,5.
	if c := costOf(t, s, run); !c.cost.Valid || c.cost.Float64 != 4.5 || c.source.String != CostEstimated {
		t.Fatalf("cost = %+v", c)
	}
	if len(*calls) != 1 || len((*calls)[0].Usage) != 2 || (*calls)[0].Harness != "claude" || (*calls)[0].Model != "claude-sonnet-5-5" {
		t.Fatalf("calls = %+v", *calls)
	}
	ingestWith(t, s, sp, est, t0,
		[]spool.Event{ev("a3", spool.SessionStarted, "S", t0.Add(2*time.Minute), nil)},
		[]spool.Event{ev("a4", spool.SessionEnded, "S", t0.Add(3*time.Minute), map[string]any{"usage_models": usageModels(mu("m-a", 4000000, 0))})})
	if c := costOf(t, s, run); c.cost.Float64 != 4 || c.source.String != CostEstimated {
		t.Fatalf("sau resume cost = %+v", c)
	}
}

// Model không có giá, hook cũ không có usage_models, hoặc usage_models rỗng: cost_usd để trống (không đoán).
func TestIngestLeavesCostEmptyWhenUnpriced(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	est, _ := priceEstimator()
	ingestWith(t, s, sp, est, t0,
		[]spool.Event{ev("a1", spool.SessionStarted, "S", t0, nil)},
		[]spool.Event{ev("a2", spool.SessionEnded, "S", t0.Add(time.Minute), map[string]any{"usage_models": usageModels(mu("lạ", 10, 5))})},
		[]spool.Event{ev("b1", spool.SessionStarted, "S2", t0, nil)},
		[]spool.Event{ev("b2", spool.SessionEnded, "S2", t0.Add(time.Minute), map[string]any{"input_tokens": 10, "output_tokens": 5})},
		[]spool.Event{ev("c1", spool.SessionStarted, "S3", t0, nil)},
		[]spool.Event{ev("c2", spool.SessionEnded, "S3", t0.Add(time.Minute), map[string]any{"usage_models": []any{}})})
	for _, id := range []string{"a1", "b1", "c1"} {
		if c := costOf(t, s, runOfEvent(t, s, id)); c.cost.Valid || c.source.Valid {
			t.Fatalf("%s: cost = %+v, phải trống", id, c)
		}
	}
}

// Ước tính không đè chi phí đã có của lượt session (harness báo hoặc hàng cũ chưa rõ nguồn).
func TestIngestDoesNotOverwriteExistingSessionCost(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	est, calls := priceEstimator()
	ingestWith(t, s, sp, est, t0, []spool.Event{ev("a1", spool.SessionStarted, "S", t0, nil)})
	run := runOfEvent(t, s, "a1")
	if _, err := s.DB.Exec(`UPDATE runs SET cost_usd = 9, cost_source = 'reported' WHERE run_id = ?`, run); err != nil {
		t.Fatal(err)
	}
	ingestWith(t, s, sp, est, t0, []spool.Event{ev("a2", spool.SessionEnded, "S", t0.Add(time.Minute), map[string]any{"usage_models": usageModels(mu("m-a", 1000000, 0))})})
	if c := costOf(t, s, run); c.cost.Float64 != 9 || c.source.String != CostReported || len(*calls) != 0 {
		t.Fatalf("reported bị đè: %+v calls=%v", c, *calls)
	}
	if _, err := s.DB.Exec(`UPDATE runs SET cost_source = NULL WHERE run_id = ?`, run); err != nil {
		t.Fatal(err)
	}
	ingestWith(t, s, sp, est, t0, []spool.Event{ev("a3", spool.SessionEnded, "S", t0.Add(2*time.Minute), map[string]any{"usage_models": usageModels(mu("m-a", 2000000, 0))})})
	if c := costOf(t, s, run); c.cost.Float64 != 9 || c.source.Valid {
		t.Fatalf("hàng cũ chưa rõ nguồn bị đè: %+v", c)
	}
}

// Lượt con của bước không bao giờ được ước tính ở bước nạp (kể cả khi có sự kiện subagent.stopped với transcript_path): chi phí
// của nó đến từ workflow.finished cùng cost_source; không có thì để trống. Lượt con và lượt cha không có usage_models nên không có
// gì để đọc: bước nạp không đụng tới tệp ngoài DB.
func TestIngestNeverEstimatesChildRuns(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	est, calls := priceEstimator()
	fin := func(id, run, agent string, ts time.Time, extra map[string]any) spool.Event {
		e := finishedEv(id, run, agent, ts)
		for k, v := range extra {
			e.Payload[k] = v
		}
		return e
	}
	const (
		reported  = "01CHILDRUN00000000000000R1"
		legacy    = "01CHILDRUN00000000000000L1"
		estimated = "01CHILDRUN00000000000000E1"
		missing   = "01CHILDRUN00000000000000M1"
	)
	ingestWith(t, s, sp, est, t0,
		[]spool.Event{hookEv("s1", spool.SessionStarted, "S", t0, nil)},
		[]spool.Event{
			hookEv("st1", spool.SubagentStopped, "S", t0.Add(time.Second), map[string]any{"agent_id": "ag-m", "agent_transcript_path": "/x/T.jsonl",
				"usage_models": usageModels(mu("m-a", 1000000, 0))}),
			fin("w1", reported, "ag-r", t0.Add(2*time.Second), map[string]any{"cost_usd": 0.1, "cost_source": CostReported}),
			fin("w2", legacy, "ag-l", t0.Add(2*time.Second), map[string]any{"cost_usd": 0.2}),
			fin("w3", estimated, "ag-e", t0.Add(2*time.Second), map[string]any{"cost_usd": 0.3, "cost_source": CostEstimated}),
			fin("w4", missing, "ag-m", t0.Add(2*time.Second), nil),
		})
	if c := costOf(t, s, reported); c.cost.Float64 != 0.1 || c.source.String != CostReported {
		t.Fatalf("reported: %+v", c)
	}
	if c := costOf(t, s, legacy); c.cost.Float64 != 0.2 || c.source.Valid {
		t.Fatalf("legacy: %+v", c)
	}
	if c := costOf(t, s, estimated); c.cost.Float64 != 0.3 || c.source.String != CostEstimated {
		t.Fatalf("estimated: %+v", c)
	}
	if c := costOf(t, s, missing); c.cost.Valid || c.source.Valid {
		t.Fatalf("lượt con không có chi phí phải để trống: %+v", c)
	}
	if len(*calls) != 0 {
		t.Fatalf("không được gọi bộ ước tính cho lượt con: %+v", *calls)
	}
}

// Ingest không bộ ước tính (đường cũ) không đổi hành vi: cost_usd NULL.
func TestIngestWithoutEstimatorKeepsCostNull(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	ingestWith(t, s, sp, nil, t0,
		[]spool.Event{ev("a1", spool.SessionStarted, "S", t0, nil)},
		[]spool.Event{ev("a2", spool.SessionEnded, "S", t0.Add(time.Minute), map[string]any{"usage_models": usageModels(mu("m-a", 1000000, 0))})})
	if c := costOf(t, s, runOfEvent(t, s, "a1")); c.cost.Valid {
		t.Fatalf("cost = %+v", c)
	}
}

// workflow.finished ghi cost_source cùng cost_usd; cost_source lạ bị bỏ; không có cost_usd thì không đổi nguồn.
func TestWorkflowFinishedRecordsCostSource(t *testing.T) {
	s, sp := setup(t)
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	mk := func(id, run string, p map[string]any) spool.Event {
		p["status"] = "completed"
		e := ev(id, spool.WorkflowFinished, "", t0.Add(time.Second), p)
		e.Source, e.Harness, e.SessionID, e.RunID = "bint-run", "", "", run
		return e
	}
	ingestWith(t, s, sp, nil, t0, []spool.Event{
		mk("w1", "R1", map[string]any{"cost_usd": 1.0, "cost_source": "estimated"}),
		mk("w2", "R2", map[string]any{"cost_usd": 2.0, "cost_source": "bậy"}),
		mk("w3", "R3", map[string]any{"cost_source": "estimated"}),
	})
	if c := costOf(t, s, "R1"); c.source.String != CostEstimated || c.cost.Float64 != 1 {
		t.Fatalf("R1 %+v", c)
	}
	if c := costOf(t, s, "R2"); c.source.Valid || c.cost.Float64 != 2 {
		t.Fatalf("R2 %+v", c)
	}
	if c := costOf(t, s, "R3"); c.source.Valid || c.cost.Valid {
		t.Fatalf("R3 %+v", c)
	}
	m, err := GetRunMeta(context.Background(), s.DB, "R1")
	if err != nil || m.CostSource.String != CostEstimated {
		t.Fatalf("GetRunMeta %+v %v", m, err)
	}
}

// DB cũ (trước migration 0011, không có cột cost_source) mở được, hàng cũ giữ nguyên và cost_source = NULL.
func TestMigrationAddsCostSourceToOldDB(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "old.sqlite")
	s, err := store.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE runs DROP COLUMN cost_source`,
		`DELETE FROM schema_migrations WHERE version >= 11`,
		`INSERT INTO runs (run_id, status, cost_usd) VALUES ('OLD', 'completed', 0.5)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	s, err = store.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c := costOf(t, s, "OLD"); c.cost.Float64 != 0.5 || c.source.Valid {
		t.Fatalf("hàng cũ: %+v", c)
	}
	m, err := GetRunMeta(ctx, s.DB, "OLD")
	if err != nil || m.CostSource.Valid || !m.CostUSD.Valid {
		t.Fatalf("GetRunMeta %+v %v", m, err)
	}
}
