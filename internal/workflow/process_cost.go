package workflow

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"time"

	"bint/internal/eval"
	"bint/internal/harness/claude"
	"bint/internal/harness/codex"
	"bint/internal/iso"
	"bint/internal/pricing"
	"bint/internal/runlog"
	"bint/internal/task"
)

// Chi phí và dấu vết phiên của bước driver process chạy bằng Claude/Codex (docs/step-continuation-plan.md giai đoạn 3).
//
// Ngữ nghĩa chi phí sau `claude -p --resume` / `codex exec resume` KHÔNG được dựa vào số harness báo trong kết quả lần chạy
// đó: `total_cost_usd` của Claude có thể là chi phí cả phiên hoặc chỉ của tiến trình tuỳ phiên bản, và `turn.completed.usage` của
// Codex lấy từ bộ đếm thread nên có thể cộng dồn sau resume. Bint đọc tệp phiên do chính harness ghi (transcript JSONL của Claude,
// rollout của Codex) — usage trong đó cộng dồn theo cả đời phiên — rồi trừ mốc chụp lúc bước dừng (task.StepStop.Usage):
//
//   - Claude: usage cộng từ message.usage của transcript (claude.SubagentUsage, khử trùng lặp theo message.id), quy USD theo bảng giá
//     như chi phí subagent; phần của lần nối tiếp = usageSince(mốc), chỉ khi cùng transcript. Khác tệp (`--resume` báo session_id
//     mới) thì unknown kèm ghi chú: tệp mới có thể chép lại lịch sử cũ (tính cả tệp thì trùng) hoặc không (trừ mốc thì thiếu), chưa đo
//     được nên không đoán (NT-RESUME-CLAUDE).
//   - Codex: bộ đếm total_token_usage của thread (codex.ReadRollout) trừ mốc. Codex không báo USD: Bint quy từng lượt gọi API sau
//     mốc ra USD theo bảng giá OpenRouter (internal/pricing, bậc theo độ dài prompt), cả ở bước thường; thiếu giá ⇒ unknown.
//
// Token của bước thường (không nối tiếp) giữ nguyên số harness báo; harness không báo (tiến trình bị huỷ hay chết trước khi in kết
// quả) thì lấy từ tệp phiên, Claude khi đó quy cả chi phí từ transcript. Không đọc được tệp phiên ⇒ unknown (nil), không đoán.
//
// Mọi lần chạy agent của một bước đi đúng hai cửa: settleProcessUsage (quy chi phí/token từ tệp phiên; driver session dùng
// fillSubagentUsage) rồi chargeStep (cộng vào limits, ghi vào workflow.finished). TestAgentRunPathsAreAccounted canh danh sách
// hàm được gọi harness.

// settleProcessUsage chụp mốc usage cộng dồn của phiên (sr.usage, dùng cho lần nối tiếp sau), ghi nhận phiên có tồn tại trên đĩa
// (sr.noSession khác rỗng ⇒ bước không nối tiếp được) và, nếu bước này là bước nối tiếp (resumed), thay chi phí/token/lượt của
// kết quả bằng phần vượt mốc trước. Chỉ áp cho harness claude/codex; handle là phiên của bước (kết quả harness hoặc UUID Bint cấp).
func (r *Runner) settleProcessUsage(rs *runState, sr *stepRun, res *eval.AgentResult, handle string, resumed bool) {
	switch sr.harness {
	case "claude":
		r.settleClaudeUsage(rs, sr, res, handle, resumed)
	case "codex":
		r.settleCodexUsage(rs, sr, res, handle, resumed)
	}
}

// chargeStep là cửa duy nhất tính một bước đã đóng vào ngân sách: cộng chi phí/số lượt vào lượt điều phối (limits) và ghi chi
// phí/token vào payload workflow.finished của bước. Bước chạy kiểu tiến trình của tác vụ đang có lượt cha driver session (role gán
// harness khác Claude: `bint run … --task`) còn được cộng vào ngân sách của lượt cha đó, để `bint run next` sau thấy.
func (r *Runner) chargeStep(rs *runState, res eval.AgentResult, payload map[string]any) {
	if res.CostUSD != nil {
		rs.spent += *res.CostUSD
		rs.costKnown = true
		payload["cost_usd"] = *res.CostUSD
		payload["cost_source"] = costSourceOf(res)
		rs.costEstimated = rs.costEstimated || res.CostEstimated
	} else {
		rs.costMissing = true
	}
	if res.NumTurns != nil {
		rs.turns += *res.NumTurns
	}
	if res.InputTokens != nil {
		payload["input_tokens"] = *res.InputTokens
	}
	if res.OutputTokens != nil {
		payload["output_tokens"] = *res.OutputTokens
	}
	if rs.session || rs.t.State.SessionRun == "" {
		return // driver session tự lưu bằng saveSessionSpend
	}
	t, err := r.Tasks.Update(rs.t.State.ID, r.now(), func(t *task.Task) error {
		run := t.State.SessionRun
		if run == "" {
			return nil
		}
		sp := task.SessionSpend{RunID: run, SourceKnown: true}
		if old := t.State.SessionSpend; old != nil && old.RunID == run {
			sp = *old
		}
		if res.CostUSD != nil {
			sp.Cost += *res.CostUSD
			sp.CostEstimated = sp.CostEstimated || res.CostEstimated
		} else {
			sp.CostUnknown = true
		}
		if res.NumTurns != nil {
			sp.Turns += *res.NumTurns
		}
		t.State.SessionSpend = &sp
		return nil
	})
	if err != nil {
		rs.res.Notes = append(rs.res.Notes, "không cộng được chi phí của bước vào ngân sách lượt session: "+err.Error())
		return
	}
	rs.t = t
}

// unknownUsage đặt chi phí/token/lượt của bước nối tiếp thành unknown (không đo được phần mới) kèm ghi chú.
func unknownUsage(rs *runState, res *eval.AgentResult, step, why string) {
	res.CostUSD, res.CostEstimated, res.InputTokens, res.OutputTokens, res.NumTurns = nil, false, nil, nil, nil
	rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("%s: chi phí của lần nối tiếp unknown — %s (max_cost_usd chỉ là chỉ dẫn)", step, why))
}

// stepConfigDir là thư mục cấu hình của harness mà bước chạy ghi tệp phiên vào: của profile `bint iso` khi bước chạy trong
// profile (CODEX_HOME/CLAUDE_CONFIG_DIR của tiến trình Bint không phải chỗ đó), không thì của máy thật (iso.RealCodexHome/
// RealClaudeDir: bước không có profile chạy bằng iso.RealEnv nên không theo profile của phiên chủ). "" nếu không xác định được
// (hàm đọc tệp phiên rơi về mặc định của chúng).
func stepConfigDir(harness string, prof *iso.Profile) string {
	if prof != nil {
		return prof.ConfigDir()
	}
	var dir string
	switch harness {
	case "claude":
		dir, _ = iso.RealClaudeDir(os.Environ())
	case "codex":
		dir, _ = iso.RealCodexHome(os.Environ())
	}
	return dir
}

func (r *Runner) settleClaudeUsage(rs *runState, sr *stepRun, res *eval.AgentResult, handle string, resumed bool) {
	path := sr.transcript
	if path == "" {
		path = claude.SessionTranscriptPath(stepConfigDir("claude", sr.prof), r.Root, handle)
	}
	if path == "" {
		sr.noSession = fmt.Sprintf("phiên %s chưa được Claude ghi vào thư mục dự án của %s (tiến trình dừng trước khi ghi phiên)", shortID(handle), r.Root)
		if resumed {
			unknownUsage(rs, res, sr.step, "không có transcript của phiên")
		}
		return
	}
	u := claude.SubagentUsage(path)
	if u == nil {
		// Tệp có nhưng chưa có dòng usage: phiên nối tiếp được, mốc rỗng (mọi thứ sau đó đều là phần mới).
		sr.usage = &task.UsageMark{Transcript: path}
		if resumed {
			unknownUsage(rs, res, sr.step, "transcript "+path+" không có dòng usage")
		}
		return
	}
	sr.usage = usageMark(u, path)
	if !resumed {
		// Tiến trình bị huỷ/chết trước khi in kết quả: cả transcript là của lần chạy này.
		if res.CostUSD == nil && res.InputTokens == nil && res.OutputTokens == nil && (res.NoResult || res.TimedOut || res.ExitCode != 0) {
			r.claudeUsageCost(rs, sr, res, u)
		}
		return
	}
	base := sr.usageBase
	if base == nil {
		unknownUsage(rs, res, sr.step, "không có mốc usage lúc bước trước dừng")
		return
	}
	if base.Transcript != path {
		unknownUsage(rs, res, sr.step, "lần nối tiếp ghi sang transcript khác ("+path+"), chưa rõ tệp mới có chép lại phần đã tính hay không")
		return
	}
	r.claudeUsageCost(rs, sr, res, usageSince(u, base))
}

// claudeUsageCost điền token/lượt/model/chi phí của kết quả từ phần usage delta của transcript.
func (r *Runner) claudeUsageCost(rs *runState, sr *stepRun, res *eval.AgentResult, delta *claude.Usage) {
	in, out := delta.Totals()
	turns := int64(delta.Turns)
	res.InputTokens, res.OutputTokens, res.NumTurns = &in, &out, &turns
	if m := delta.Model(); m != "" {
		res.Model = m
	}
	if len(delta.Models) == 0 {
		zero := 0.0 // không phát sinh lượt gọi API nào (lần nối tiếp: sau mốc)
		res.CostUSD, res.CostEstimated = &zero, true
		return
	}
	res.CostUSD, res.CostEstimated = delta.Cost(r.Cfg.Harnesses.Claude.Pricing), true
	if res.CostUSD == nil {
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("%s: model %q của lần nối tiếp không có giá nên chi phí unknown — đặt harnesses.claude.pricing để tính", sr.step, delta.Model()))
	}
}

func (r *Runner) settleCodexUsage(rs *runState, sr *stepRun, res *eval.AgentResult, handle string, resumed bool) {
	path := codex.RolloutPath(stepConfigDir("codex", sr.prof), handle)
	if path == "" {
		sr.noSession = fmt.Sprintf("thread %s chưa có rollout của Codex (tiến trình dừng trước khi ghi phiên)", shortID(handle))
		if resumed {
			unknownUsage(rs, res, sr.step, "không có rollout của thread")
		}
		return
	}
	// Usage JSONL của lần nối tiếp có thể cộng dồn theo thread nên khi nối tiếp được thay bằng bộ đếm rollout trừ mốc. Codex không
	// báo USD: chi phí quy từ các lượt gọi sau mốc (codexCost).
	var since *codex.TokenUsage
	if b := sr.usageBase; resumed && b != nil && len(b.Models) == 1 {
		since = &codex.TokenUsage{Input: b.Models[0].Input, CachedInput: b.Models[0].CacheRead, Output: b.Models[0].Output}
	}
	ro := codex.ReadRollout(path, since)
	tu := ro.Total
	if tu == nil {
		sr.usage = &task.UsageMark{Transcript: path}
		if resumed {
			unknownUsage(rs, res, sr.step, "rollout "+path+" chưa có bộ đếm total_token_usage")
		}
		return
	}
	sr.usage = &task.UsageMark{Transcript: path, Models: []task.UsageModel{{Model: cmp.Or(res.Model, sr.reqModel), Input: tu.Input, Output: tu.Output,
		CacheRead: tu.CachedInput}}}
	if resumed {
		if since == nil {
			unknownUsage(rs, res, sr.step, "không có mốc token lúc bước trước dừng")
			return
		}
		// Bộ đếm là của cả thread (kể cả khi Codex ghi sang rollout mới): trừ mốc bất kể tệp, sàn 0.
		in, out := max(tu.Input-since.Input, 0), max(tu.Output-since.Output, 0)
		res.InputTokens, res.OutputTokens, res.NumTurns = &in, &out, nil
	} else if res.InputTokens == nil && res.OutputTokens == nil {
		in, out := tu.Input, tu.Output // không có turn.completed (bị huỷ/quá giờ): rollout vẫn có bộ đếm của thread
		res.InputTokens, res.OutputTokens = &in, &out
	}
	res.CostUSD, res.CostEstimated = codexCost(rs, sr.step, ro.Requests, cmp.Or(ro.Model, res.Model, sr.reqModel)), true
}

// codexCost quy các lượt gọi của bước ra USD theo bảng giá OpenRouter (pricing.Get: cache một ngày, tự tải lại). Không có lượt
// gọi nào ⇒ 0; không có giá của model ⇒ nil (unknown) kèm ghi chú.
func codexCost(rs *runState, step string, reqs []codex.Request, model string) *float64 {
	if len(reqs) == 0 {
		zero := 0.0
		return &zero
	}
	cat := pricing.Get(context.Background())
	m, ok := cat.Codex(model)
	if !ok {
		why := "chưa tải được bảng giá OpenRouter"
		if len(cat.Models) > 0 {
			why = "bảng giá OpenRouter ngày " + cat.FetchedAt.Format(time.DateOnly) + " không có model này"
		}
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("%s: chi phí Codex unknown — model %q: %s", step, model, why))
		return nil
	}
	usd := codex.Cost(reqs, m)
	return &usd
}

// shortID rút gọn handle phiên khi đưa vào thông báo.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:8] + "…"
	}
	return id
}

// costSourceOf là nguồn chi phí của kết quả bước: estimated khi Bint quy từ token (transcript, bảng giá), reported khi harness báo;
// rỗng khi không có chi phí (unknown).
func costSourceOf(res eval.AgentResult) string {
	switch {
	case res.CostUSD == nil:
		return ""
	case res.CostEstimated:
		return runlog.CostEstimated
	}
	return runlog.CostReported
}
