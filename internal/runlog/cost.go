package runlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"bint/internal/spool"
)

// Nguồn của runs.cost_usd (cột cost_source, migration 0011).
const (
	// CostReported: harness báo (vd. total_cost_usd của Claude), hoặc tổng của các lượt con đều do harness báo.
	CostReported = "reported"
	// CostEstimated: Bint quy từ token theo bảng giá (usage của subagent/Codex trong workflow, lượt ghi nhận từ hook).
	CostEstimated = "estimated"
)

// costSourceOf đọc cost_source của payload workflow.finished; giá trị lạ bị bỏ (cột chỉ nhận hai giá trị trên).
func costSourceOf(p map[string]any) string {
	switch s := str(p, "cost_source"); s {
	case CostReported, CostEstimated:
		return s
	}
	return ""
}

// ModelUsage là token của một model (một bậc giá) trong payload session.ended (usage_models, do hook ghi). Input không gồm cache.
type ModelUsage struct {
	Model      string `json:"model"`
	Long       bool   `json:"long,omitempty"`
	Input      int64  `json:"input_tokens"`
	Output     int64  `json:"output_tokens"`
	CacheWrite int64  `json:"cache_creation_input_tokens"`
	CacheRead  int64  `json:"cache_read_input_tokens"`
}

// CostInput là thông tin của một lượt chạy mà bộ ước tính cần để quy token ra USD. Chỉ gồm dữ liệu đã nằm trong DB: bước nạp không
// đọc tệp ngoài (transcript) nào.
type CostInput struct {
	RunID   string
	Harness string
	Model   string
	Usage   []ModelUsage
}

// CostEstimator quy chi phí USD từ usage theo model. ok=false: không quy được (model không có trong bảng giá): runs.cost_usd giữ
// nguyên (NULL), không đoán. Hàm thuần, không I/O.
type CostEstimator func(CostInput) (usd float64, ok bool)

// estimateSessionCost điền runs.cost_usd (cost_source = estimated) cho lượt session (workflow = 'session': phiên do hook ghi nhận)
// đã kết thúc, từ usage_models của session.ended mới nhất. Chạy ở bước nạp trong tiến trình bint, không ở hook.
//
//   - Không đè chi phí do harness báo (cost_source = reported hoặc hàng cũ có cost_usd mà không rõ nguồn); chi phí estimated của
//     chính lượt session được tính lại mỗi lần phiên kết thúc (resume: transcript cộng dồn).
//   - Chỉ lượt session. Lượt con của bước (process hoặc subagent) lấy chi phí từ workflow.finished: workflow đọc usage lúc đóng bước
//     và tự đánh dấu cost_source; không có nguồn nào khác ngoài transcript nên ở đây để trống thay vì đọc tệp. Lượt điều phối cha là
//     tổng các lượt con nên cũng không bao giờ được ước tính ở đây (tránh cộng đôi).
func estimateSessionCost(ctx context.Context, tx *sql.Tx, runID string, est CostEstimator) error {
	var (
		harness, model, workflow, source sql.NullString
		cost                             sql.NullFloat64
		finished                         sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT harness, model, workflow, cost_usd, cost_source, finished_at FROM runs WHERE run_id = ?`, runID).
		Scan(&harness, &model, &workflow, &cost, &source, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || !finished.Valid || workflow.String != "session" {
		return err
	}
	if cost.Valid && source.String != CostEstimated {
		return nil // có chi phí do harness báo (hoặc không rõ nguồn): giữ nguyên
	}
	var raw sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT json_extract(payload, '$.usage_models') FROM events
		WHERE run_id = ?1 AND event_type = ?2 ORDER BY timestamp DESC, event_id DESC LIMIT 1`, runID, spool.SessionEnded).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw.String == "" {
		return nil
	}
	if err != nil {
		return err
	}
	var usage []ModelUsage
	if json.Unmarshal([]byte(raw.String), &usage) != nil || len(usage) == 0 {
		return nil
	}
	usd, ok := est(CostInput{RunID: runID, Harness: harness.String, Model: model.String, Usage: usage})
	if !ok {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE runs SET cost_usd = ?1, cost_source = ?2 WHERE run_id = ?3`, usd, CostEstimated, runID)
	return err
}
