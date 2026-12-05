package workflow

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"bint/internal/eval"
	"bint/internal/flow"
	"bint/internal/task"
)

// criteriaNudge là cổng nhắc ghi tiêu chí (docs/b-ui-plan.md mục 7): bước implement cuối kết thúc bình thường mà phiếu không có lệnh
// kiểm chứng và còn tiêu chí chưa đối chiếu (task.BlockCriterionUnchecked sẽ chặn ở finalize) thì Bint nối tiếp ĐÚNG phiên đó một
// lần với lời nhắc ngắn: chỉ ghi `met|unmet` cho tiêu chí còn thiếu, không sửa mã. Nhắc xong vẫn thiếu thì đi tiếp như cũ (kiểm
// phạm vi, review, finalize chặn chờ người); không có vòng lặp.
//
// Đo ở đợt thử b-ui: b-feat haiku đã làm và kiểm (xem ảnh chụp) nhưng quên `bint task criteria` cho tiêu chí cuối 2/2 lần, khiến tác
// vụ dừng ở finalize và phải chạy lại cả bước b-feat. Lượt nhắc dùng ngữ cảnh phiên còn nguyên nên chỉ tốn vài lượt.
//
// Không nhắc khi: lượt hỏng/quá giờ/ngoại cảnh, harness không nối tiếp được, bước chưa phải implement cuối (flow nhiều bước, bước
// ExpectsFail), đang chạy lát (tiêu chí ghi ở lát cuối), b-feat vừa hỏi người, hoặc phiếu có lệnh kiểm chứng (tiêu chí không chặn).
// Chi phí và token của lượt nhắc được cộng vào kết quả của bước (đo phần mới trên transcript như mọi lần nối tiếp).
func (r *Runner) criteriaNudge(ctx context.Context, rs *runState, sr *stepRun, res *eval.AgentResult,
	run func(prompt, sessionID, resume string) eval.AgentResult) {
	if sr.kind != flow.KindImplement || ctx.Err() != nil || res.ExitCode != 0 || res.TimedOut || res.Infra != "" || res.NoResult {
		return
	}
	if sr.harness == ViaSubagent || !resumableVia(sr.harness) {
		return
	}
	handle := cmp.Or(res.SessionID, sr.sessionID)
	if handle == "" || rs.activeSlice() != nil {
		return
	}
	if sd, _ := rs.flow.StepByID(sr.step); sd.ExpectsFail() {
		return
	}
	if next, ok := rs.stepAfter(sr.step); ok && next.Kind == flow.KindImplement {
		return
	}
	t, err := r.Tasks.Load(rs.t.State.ID)
	if err != nil {
		return
	}
	rs.t = t
	if strings.TrimSpace(t.Ticket.Verify.Command) != "" || len(t.State.OpenQuestions(sr.step)) > 0 {
		return
	}
	missing := uncheckedCriteria(t)
	if len(missing) == 0 {
		return
	}
	nums := make([]string, len(missing))
	for i, m := range missing {
		nums[i] = fmt.Sprint(m.n)
	}
	msg := fmt.Sprintf("%s kết thúc mà chưa ghi tiêu chí %s: nối tiếp phiên %s một lần để ghi met|unmet", sr.step, strings.Join(nums, ", "), shortID(handle))
	r.logf("↻ %s", msg)
	rs.res.Notes = append(rs.res.Notes, msg)

	base := sr.usageBase
	sr.usageBase = sr.usage // mốc là lúc lượt chính vừa xong: chi phí của lượt nhắc là phần mới sau mốc
	n := run(criteriaNudgePrompt(t.State.ID, sr.step, sr.child, missing), "", handle)
	if n.ResumeMissing {
		sr.usageBase = base
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("không nhắc được: harness không còn phiên %s", shortID(handle)))
		return
	}
	r.settleProcessUsage(rs, sr, &n, handle, true)
	sr.usageBase = base
	res.Duration += n.Duration
	res.CostUSD = addCost(res.CostUSD, n.CostUSD)
	res.CostEstimated = res.CostEstimated || n.CostEstimated
	res.InputTokens = addCount(res.InputTokens, n.InputTokens)
	res.OutputTokens = addCount(res.OutputTokens, n.OutputTokens)
	res.NumTurns = addCount(res.NumTurns, n.NumTurns)
	if n.ExitCode != 0 || n.TimedOut || n.Infra != "" {
		rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("lượt nhắc ghi tiêu chí không xong (%s): giữ kết quả của lượt chính",
			cmp.Or(n.Infra, n.Error, fmt.Sprintf("mã thoát %d", n.ExitCode))))
	}
	if t, err := r.Tasks.Load(rs.t.State.ID); err == nil {
		rs.t = t
		if left := uncheckedCriteria(t); len(left) > 0 {
			rs.res.Notes = append(rs.res.Notes, fmt.Sprintf("sau lượt nhắc vẫn còn %d tiêu chí chưa ghi: finalize sẽ chặn chờ người", len(left)))
		}
	}
}

type criterionRef struct {
	n    int
	text string
}

// uncheckedCriteria trả tiêu chí của phiếu chưa có kết quả đối chiếu nào (met hay unmet).
func uncheckedCriteria(t *task.Task) []criterionRef {
	var out []criterionRef
	for i, c := range t.Ticket.Verify.Criteria {
		if t.State.CriterionStatus(i+1) == nil {
			out = append(out, criterionRef{i + 1, c})
		}
	}
	return out
}

// criteriaNudgePrompt là lời nhắn nối tiếp của lượt nhắc: dòng đầu theo mẫu của continuationPrompt (agent và test nhận ra bước).
func criteriaNudgePrompt(id, step, run string, missing []criterionRef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Tiếp tục bước %s của tác vụ %s (lượt mới %s): bước đã kết thúc nhưng chưa ghi kết quả cho các tiêu chí chấp nhận sau.\n\n", step, id, run)
	for _, m := range missing {
		fmt.Fprintf(&b, "%d. %s\n", m.n, m.text)
	}
	fmt.Fprintf(&b, "\nGhi từng tiêu chí bằng `bint task criteria %s <số> met|unmet --evidence \"…\"`, dựa trên việc đã làm và đã kiểm trong phiên này "+
		"(lệnh đã chạy, tệp:dòng, đầu ra thật). Chưa kiểm được thì ghi unmet và nói vì sao. Lượt này chỉ ghi tiêu chí: không sửa tệp nào, "+
		"không chạy lại việc đã làm. Ghi xong thì dừng.\n", id)
	return b.String()
}

func addCost(a, b *float64) *float64 {
	if a == nil || b == nil {
		return a
	}
	s := *a + *b
	return &s
}

func addCount(a, b *int64) *int64 {
	if a == nil || b == nil {
		return a
	}
	s := *a + *b
	return &s
}
