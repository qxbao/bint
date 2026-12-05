package workflow

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"bint/internal/eval"
	"bint/internal/task"
)

func TestParseQuotaReset(t *testing.T) {
	utc := time.UTC
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, utc)
	hcm := time.FixedZone("ICT", 7*3600)
	cases := []struct {
		name string
		msg  string
		ok   bool
		want time.Time
	}{
		{"epoch giây", "Claude AI usage limit reached|1796551200", true, time.Unix(1796551200, 0)},
		{"epoch mili giây", "Claude AI usage limit reached|1796551200000", true, time.Unix(1796551200, 0)},
		{"1am: ngày kế", "You've hit your 5-hour limit · resets 1am", true, time.Date(2026, 12, 7, 1, 0, 0, 0, utc)},
		{"3pm cùng ngày", "You've hit your limit · resets 3pm", true, time.Date(2026, 12, 6, 15, 0, 0, 0, utc)},
		{"giờ đã qua: ngày kế", "resets 9am", true, time.Date(2026, 12, 7, 9, 0, 0, 0, utc)},
		{"có múi giờ IANA", "You've hit your limit · resets 3pm (Asia/Ho_Chi_Minh)", true, time.Date(2026, 12, 7, 15, 0, 0, 0, hcm)},
		{"phút và pm có khoảng trắng", "limit will reset at 3:30 pm", true, time.Date(2026, 12, 6, 15, 30, 0, 0, utc)},
		{"24 giờ có dấu hai chấm", "resets 15:00", true, time.Date(2026, 12, 6, 15, 0, 0, 0, utc)},
		{"12am là nửa đêm", "resets 12am", true, time.Date(2026, 12, 7, 0, 0, 0, 0, utc)},
		{"12pm là trưa", "resets 12pm", true, time.Date(2026, 12, 6, 12, 0, 0, 0, utc)},
		{"tháng ngày", "You've hit your weekly limit · resets Dec 8, 3pm", true, time.Date(2026, 12, 8, 15, 0, 0, 0, utc)},
		{"UTC trần sau giờ", "resets 3pm UTC", true, time.Date(2026, 12, 6, 15, 0, 0, 0, utc)},
		{"GMT+7 sau giờ 24h", "resets 15:00 GMT+7", true, time.Date(2026, 12, 7, 15, 0, 0, 0, hcm)},
		{"UTC-05:00 trong ngoặc", "resets 3pm (UTC-05:00)", true, time.Date(2026, 12, 6, 15, 0, 0, 0, time.FixedZone("x", -5*3600))},
		{"GMT+05:30 trong ngoặc", "resets 4pm (GMT+05:30)", true, time.Date(2026, 12, 6, 16, 0, 0, 0, time.FixedZone("x", 5*3600+1800))},
		{"múi lạ: không đoán", "resets 3pm (Mars/Olympus)", false, time.Time{}},
		{"múi viết tắt: không đoán", "resets 3pm (PST)", false, time.Time{}},
		{"độ lệch ngoài khoảng", "resets 3pm (GMT+25)", false, time.Time{}},
		{"am nối chữ khác", "resets 4 amount", false, time.Time{}},
		{"3 attempts không phải thời lượng", "retry in 3 attempts", false, time.Time{}},
		{"3 months không phải thời lượng", "retry in 3 months of work", false, time.Time{}},
		{"epoch quá khứ vẫn đọc được", "usage limit reached|1700000000", true, time.Unix(1700000000, 0)},
		{"Retry-After rất lớn bị kẹp", "Retry-After: 99999999999999", true, now.Add(maxParsedWait)},
		{"thời lượng rất lớn bị kẹp", "try again in 99999999999 days", true, now.Add(maxParsedWait)},
		{"try again in 5m", "Rate limited, try again in 5m", true, now.Add(5 * time.Minute)},
		{"retry after seconds", "429: please retry after 120 seconds", true, now.Add(2 * time.Minute)},
		{"giờ và phút", "try again in 1h 30m", true, now.Add(90 * time.Minute)},
		{"hours and minutes", "Try again in 2 hours and 5 minutes.", true, now.Add(125 * time.Minute)},
		{"số thập phân", "please retry after 1.5s", true, now.Add(1500 * time.Millisecond)},
		{"tiêu đề Retry-After", `{"error":"rate_limit_error"} Retry-After: 45`, true, now.Add(45 * time.Second)},
		{"resets in", "limit hit, resets in 20 minutes", true, now.Add(20 * time.Minute)},
		{"không có giờ", "API Error: 529 overloaded", false, time.Time{}},
		{"giờ trần mơ hồ", "the counter resets 15 times", false, time.Time{}},
		{"giờ ngoài khoảng", "resets 13pm", false, time.Time{}},
		{"phút ngoài khoảng", "resets 3:75pm", false, time.Time{}},
		{"rỗng", "", false, time.Time{}},
	}
	_, tzErr := time.LoadLocation("Asia/Ho_Chi_Minh")
	for _, tc := range cases {
		if tc.name == "có múi giờ IANA" && tzErr != nil {
			continue // máy không có cơ sở dữ liệu múi giờ
		}
		got, ok := parseQuotaReset(tc.msg, now)
		if ok != tc.ok {
			t.Errorf("%s: ok = %v, muốn %v (%v)", tc.name, ok, tc.ok, got)
			continue
		}
		if ok && !got.Equal(tc.want) {
			t.Errorf("%s: %v, muốn %v", tc.name, got, tc.want)
		}
	}
}

func TestQuotaResetWait(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	base := time.Minute
	cases := []struct {
		name     string
		reason   string
		wait     time.Duration
		noteHas  string
		noteNone bool
	}{
		{"không có giờ: giữ lịch", "API Error: 529 overloaded", base, "", true},
		{"cộng biên sau giờ reset", "hit your limit · resets 11am", time.Hour + quotaResetMargin, "chờ tới giờ reset", false},
		{"giờ reset gần hơn lịch: không ngắn hơn lịch", "try again in 1s", base, "chờ tới giờ reset", false},
		{"đúng trần: biên không vượt trần", "try again in 6h", maxQuotaResetWait, "chờ tới giờ reset", false},
		{"sát trần: biên bị kẹp", "try again in 5h59m50s", maxQuotaResetWait, "chờ tới giờ reset", false},
		{"giờ reset đã qua: giữ lịch, không ghi chú", fmt.Sprintf("usage limit reached|%d", now.Add(-time.Hour).Unix()), base, "", true},
		{"Retry-After rất lớn: quá trần", "Retry-After: 99999999999999", base, "quá trần", false},
		{"múi viết tắt: giữ lịch", "resets 3pm (PST)", base, "", true},
		{"quá trần: giữ lịch", "hit your weekly limit · resets Dec 9, 3pm", base, "quá trần", false},
	}
	for _, tc := range cases {
		wait, note := quotaResetWait(tc.reason, now, base)
		if wait != tc.wait {
			t.Errorf("%s: wait = %v, muốn %v", tc.name, wait, tc.wait)
		}
		if tc.noteNone != (note == "") || !strings.Contains(note, tc.noteHas) {
			t.Errorf("%s: note = %q", tc.name, note)
		}
	}
}

// Quota báo giờ reset: lần tự thử chờ tới giờ đó (đồng hồ và RetrySleep giả, không ngủ thật), ghi giờ vào notes rồi nối tiếp phiên cũ.
func TestAutoRetryWaitsUntilQuotaReset(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	h.cfg.Workflow.ExternalRetry = []string{"30s", "2m"}
	clock := time.Unix(time.Now().Unix(), 0)
	reset := clock.Add(2 * time.Hour)
	h.claudeLike(func(req eval.AgentRequest, step string, n int, res *eval.AgentResult) {
		if step == StepFeat && n == 1 {
			externalFail(res)
			res.Error = fmt.Sprintf("agent báo lỗi: Claude AI usage limit reached|%d", reset.Unix())
		}
	})
	r := h.runner()
	r.Env.Now = func() time.Time { return clock }
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Thêm tính năng phiên bản v2 cho app.txt", Plan: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != task.StatusDone {
		t.Fatalf("status = %s (%s), muốn done sau một lần chờ reset", res.Status, res.Reason)
	}
	if want := 2*time.Hour + quotaResetMargin; len(h.waits) != 1 || h.waits[0] != want {
		t.Fatalf("lần chờ = %v, muốn [%v]", h.waits, want)
	}
	if notes := strings.Join(res.Notes, "\n"); !strings.Contains(notes, "chờ tới giờ reset hạn mức "+reset.Format("15:04 02/01")) {
		t.Fatalf("notes thiếu giờ reset: %v", res.Notes)
	}
}

// Giờ reset quá trần (hạn mức tuần): không chờ lâu, giữ lịch workflow.external_retry như cũ.
func TestAutoRetryQuotaResetBeyondCapKeepsSchedule(t *testing.T) {
	procSetup(t)
	h := newHarness(t)
	h.cfg.Workflow.ExternalRetry = []string{"30s"}
	clock := time.Unix(time.Now().Unix(), 0)
	reset := clock.Add(48 * time.Hour)
	h.claudeLike(func(req eval.AgentRequest, step string, n int, res *eval.AgentResult) {
		if step == StepFeat && n == 1 {
			externalFail(res)
			res.Error = fmt.Sprintf("agent báo lỗi: Claude AI usage limit reached|%d", reset.Unix())
		}
	})
	r := h.runner()
	r.Env.Now = func() time.Time { return clock }
	res, err := r.Run(context.Background(), RunOptions{Workflow: StepDo, Request: "Thêm tính năng phiên bản v2 cho app.txt", Plan: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.waits) != 1 || h.waits[0] != 30*time.Second {
		t.Fatalf("lần chờ = %v, muốn [30s] (quá trần giữ lịch)", h.waits)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "quá trần") {
		t.Fatalf("notes thiếu lý do không chờ: %v", res.Notes)
	}
}

// Tháng-ngày đã qua trong năm nay thì là năm sau ("Jan 2" khi now 31/12).
func TestParseQuotaResetNextYear(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	got, ok := parseQuotaReset("You've hit your weekly limit · resets Jan 2, 3pm", now)
	if want := time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC); !ok || !got.Equal(want) {
		t.Fatalf("%v %v, muốn %v", got, ok, want)
	}
}
