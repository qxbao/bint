package workflow

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Chờ tới giờ reset hạn mức: khi lý do dừng của bước nêu thời điểm hạn mức được làm mới (Claude "usage limit reached|<epoch>",
// "resets 3pm (Asia/Ho_Chi_Minh)", "try again in 5m", "retry after 120 seconds"), lần tự thử lại (autoretry.go) chờ tới lúc đó thay vì
// theo lịch workflow.external_retry (30s/2m/5m, hết trước khi hạn mức reset). Không tách được giờ reset thì giữ nguyên lịch cũ.

const (
	// maxQuotaResetWait là thời gian chờ tối đa cho một lần tự thử. Giờ reset xa hơn (hạn mức tuần, hạn mức tháng) không chờ trong tiến
	// trình: giữ lịch cũ để tác vụ dừng sớm và người quyết định.
	maxQuotaResetWait = 6 * time.Hour
	// quotaResetMargin cộng thêm sau giờ reset để máy chủ kịp làm mới (đồng hồ lệch, làm tròn phút).
	quotaResetMargin = 30 * time.Second
	// maxParsedWait kẹp giá trị đọc được từ thông báo trước khi nhân với đơn vị (tránh tràn số); vượt trần chờ thì dù sao cũng "quá trần".
	maxParsedWait = 365 * 24 * time.Hour
)

var (
	// "Claude AI usage limit reached|1760000000" (giây hoặc mili giây).
	quotaEpochRe = regexp.MustCompile(`(?i)limit reached\s*\|\s*(\d{9,13})\b`)
	// "resets 1am", "resets at 3:30 pm (Asia/Ho_Chi_Minh)", "resets Dec 8, 3pm", "resets 15:00 UTC+7". Nhóm 6: múi trong ngoặc; nhóm 7:
	// UTC/GMT (kèm độ lệch) đứng liền sau giờ. "am"/"pm" phải kết thúc ở biên từ để "resets 4 amount" không thành 4am.
	quotaResetsRe = regexp.MustCompile(`(?i)\bresets?\s+(?:at\s+)?(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(?:at\s+)?)?(\d{1,2})(?::(\d{2}))?\s*([ap]\.?m\b\.?)?(?:\s*\(([^)]{1,64})\)|\s*((?:utc|gmt)(?:\s?[+-]\d{1,2}(?::?\d{2})?)?)\b)?`)
	// "UTC", "GMT+7", "UTC-05:00", "GMT+0530".
	quotaOffsetRe = regexp.MustCompile(`(?i)^(?:utc|gmt)(?:\s?([+-])(\d{1,2})(?::?(\d{2}))?)?$`)
	// "try again in 5m", "retry after 120 seconds", "resets in 1h 30m".
	quotaRelRe = regexp.MustCompile(`(?i)\b(?:try again|retry|available again|resets?)\s+(?:in|after)\s+((?:\d+(?:\.\d+)?\s*[a-z]+[\s,]*(?:and\s+)?)+)`)
	// Tiêu đề HTTP Retry-After (giây) lọt vào thông báo lỗi.
	quotaRetryAfterRe = regexp.MustCompile(`(?i)retry-after["']?\s*[:=]\s*"?(\d+)\b`)
	quotaUnitRe       = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*([a-z]+)`)
)

var quotaMonths = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

// parseQuotaReset là hàm thuần tách thời điểm hạn mức reset từ thông báo lỗi; now là đồng hồ tham chiếu (và múi giờ mặc định khi
// thông báo không nêu múi). ok=false khi không có dạng nào nhận ra. Thời điểm trả về có thể đã qua (người gọi tự xử lý).
func parseQuotaReset(msg string, now time.Time) (time.Time, bool) {
	if m := quotaEpochRe.FindStringSubmatch(msg); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		if n >= 1e11 { // mili giây
			return time.UnixMilli(n).In(now.Location()), true
		}
		return time.Unix(n, 0).In(now.Location()), true
	}
	if m := quotaRelRe.FindStringSubmatch(msg); m != nil {
		if d, ok := parseRelativeDuration(m[1]); ok {
			return now.Add(d), true
		}
	}
	if m := quotaRetryAfterRe.FindStringSubmatch(msg); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n > 0 {
			return now.Add(time.Duration(min(n, int64(maxParsedWait/time.Second))) * time.Second), true
		}
	}
	for _, m := range quotaResetsRe.FindAllStringSubmatch(msg, -1) {
		if at, ok := absoluteReset(m, now); ok {
			return at, true
		}
	}
	return time.Time{}, false
}

// parseRelativeDuration cộng các cặp "<số><đơn vị>" ("1h 30m", "2 hours and 5 minutes"); false nếu không có cặp nào.
func parseRelativeDuration(s string) (time.Duration, bool) {
	var total float64
	found := false
	for _, m := range quotaUnitRe.FindAllStringSubmatch(s, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, false
		}
		var unit time.Duration
		switch strings.ToLower(m[2]) {
		case "ms", "millisecond", "milliseconds":
			unit = time.Millisecond
		case "s", "sec", "secs", "second", "seconds":
			unit = time.Second
		case "m", "min", "mins", "minute", "minutes":
			unit = time.Minute
		case "h", "hr", "hrs", "hour", "hours":
			unit = time.Hour
		case "d", "day", "days":
			unit = 24 * time.Hour
		default:
			return 0, false // "3 attempts", "3 months": không phải thời lượng đã biết, không đoán
		}
		total = min(total+v*float64(unit), float64(maxParsedWait))
		found = true
	}
	if !found || total <= 0 {
		return 0, false
	}
	return time.Duration(total), true
}

// absoluteReset dựng thời điểm từ khớp của quotaResetsRe: [1]=tháng [2]=ngày [3]=giờ [4]=phút [5]=am/pm [6]=múi trong ngoặc [7]=UTC/GMT trần.
// Giờ trần không có am/pm lẫn dấu hai chấm ("resets 15") bị bỏ vì mơ hồ. Không nêu múi thì dùng múi của now (Claude in múi giờ của máy
// người dùng); nêu múi mà không đọc được (viết tắt PST/ICT, máy thiếu cơ sở dữ liệu múi giờ) thì không đoán: false, giữ lịch cũ.
func absoluteReset(m []string, now time.Time) (time.Time, bool) {
	hour, err := strconv.Atoi(m[3])
	if err != nil {
		return time.Time{}, false
	}
	mins := 0
	if m[4] != "" {
		if mins, err = strconv.Atoi(m[4]); err != nil || mins > 59 {
			return time.Time{}, false
		}
	}
	if ap := strings.ToLower(strings.ReplaceAll(m[5], ".", "")); ap != "" {
		if hour < 1 || hour > 12 {
			return time.Time{}, false
		}
		hour %= 12
		if ap == "pm" {
			hour += 12
		}
	} else if m[4] == "" || hour > 23 {
		return time.Time{}, false
	}
	loc := now.Location()
	if tz := strings.TrimSpace(m[6] + m[7]); tz != "" {
		l, ok := parseZone(tz)
		if !ok {
			return time.Time{}, false
		}
		loc = l
	}
	n := now.In(loc)
	if m[1] != "" {
		day, err := strconv.Atoi(m[2])
		if err != nil || day < 1 || day > 31 {
			return time.Time{}, false
		}
		at := time.Date(n.Year(), quotaMonths[strings.ToLower(m[1])], day, hour, mins, 0, 0, loc)
		if !at.After(n) {
			at = at.AddDate(1, 0, 0)
		}
		return at, true
	}
	at := time.Date(n.Year(), n.Month(), n.Day(), hour, mins, 0, 0, loc)
	if !at.After(n) {
		at = at.AddDate(0, 0, 1)
	}
	return at, true
}

// parseZone đọc tên múi: độ lệch UTC/GMT (`UTC`, `GMT+7`, `UTC-05:00`) hoặc tên IANA (`Asia/Ho_Chi_Minh`). Không import time/tzdata nên
// tên IANA chỉ đọc được khi máy có cơ sở dữ liệu múi giờ.
func parseZone(tz string) (*time.Location, bool) {
	if m := quotaOffsetRe.FindStringSubmatch(tz); m != nil {
		if m[1] == "" {
			return time.UTC, true
		}
		h, _ := strconv.Atoi(m[2])
		mm := 0
		if m[3] != "" {
			mm, _ = strconv.Atoi(m[3])
		}
		if h > 14 || mm > 59 {
			return nil, false
		}
		off := h*3600 + mm*60
		if m[1] == "-" {
			off = -off
		}
		return time.FixedZone(strings.ToUpper(tz), off), true
	}
	if strings.EqualFold(tz, "local") {
		return nil, false // time.LoadLocation("Local") là múi máy, không phải múi khai báo
	}
	l, err := time.LoadLocation(tz)
	return l, err == nil
}

// quotaResetWait trả thời gian chờ trước lần tự thử: tới giờ reset (+ quotaResetMargin) nếu lý do nêu giờ reset trong vòng
// maxQuotaResetWait, không ngắn hơn base (lịch workflow.external_retry) và không bao giờ dài hơn maxQuotaResetWait (kể cả biên). note rỗng
// khi không tách được giờ reset hoặc giờ đó đã qua (wait = base); ngược lại là câu cho người dùng biết đang chờ tới mấy giờ, hoặc vì sao
// không chờ.
func quotaResetWait(reason string, now time.Time, base time.Duration) (wait time.Duration, note string) {
	at, ok := parseQuotaReset(reason, now)
	if !ok {
		return base, ""
	}
	until := at.Sub(now)
	if until <= 0 {
		return base, "" // giờ reset đã qua: không có gì để chờ thêm, theo lịch
	}
	when := at.Format("15:04 02/01")
	if until > maxQuotaResetWait {
		return base, fmt.Sprintf("hạn mức reset lúc %s (sau %s), quá trần chờ %s nên chỉ theo lịch workflow.external_retry", when, until.Round(time.Minute), maxQuotaResetWait)
	}
	wait = min(max(until+quotaResetMargin, base), maxQuotaResetWait)
	return wait, fmt.Sprintf("chờ tới giờ reset hạn mức %s (sau %s)", when, wait.Round(time.Second))
}
