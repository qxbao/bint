package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Rollout là tệp phiên của Codex: <CODEX_HOME|~/.codex>/sessions/YYYY/MM/DD/rollout-<thời điểm>-<thread id>.jsonl. Codex ghi
// vào đó mọi sự kiện của thread, kể cả `event_msg` loại `token_count` mang bộ đếm token CỘNG DỒN của thread
// (payload.info.total_token_usage) — nguồn để tính token của một lần nối tiếp (`codex exec resume`) mà không cộng trùng phần của
// các lần chạy trước (đối chiếu trên codex-cli 0.167, xem testdata/rollout-resume.jsonl).

// threadIDRe: thread id hợp lệ để ghép vào mẫu glob (chữ, số, gạch ngang); id lạ bị từ chối thay vì thành ký tự đặc biệt của glob.
var threadIDRe = regexp.MustCompile(`^[0-9A-Za-z-]+$`)

// HomeDir là thư mục cấu hình của Codex: CODEX_HOME, không có thì ~/.codex ("" nếu không xác định được nhà).
func HomeDir() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

// RolloutPath tìm rollout của thread (codexHome rỗng thì HomeDir()). Có nhiều tệp (thread bị ghi sang tệp mới) thì lấy tệp có tên
// lớn nhất (thời điểm mới nhất). Trả "" nếu không có.
func RolloutPath(codexHome, thread string) string {
	if !threadIDRe.MatchString(thread) {
		return ""
	}
	if codexHome == "" {
		codexHome = HomeDir()
	}
	if codexHome == "" {
		return ""
	}
	matches, err := filepath.Glob(filepath.Join(codexHome, "sessions", "*", "*", "*", "rollout-*-"+thread+".jsonl"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	sort.Strings(matches)
	return matches[len(matches)-1]
}

// TokenUsage là bộ đếm token cộng dồn của thread (total_token_usage). CachedInput là phần của Input được phục vụ từ bộ nhớ đệm
// (đã nằm trong Input, không cộng thêm).
type TokenUsage struct {
	Input, CachedInput, Output int64
}

// Request là phần token của một lượt gọi API trong rollout (một sự kiện token_count). Prompt là input_tokens của chính lượt đó
// (last_token_usage, để chọn bậc giá theo độ dài prompt); Input/CachedInput/Output là phần tăng của bộ đếm cộng dồn so với sự kiện
// trước, nên tổng các Request khớp total_token_usage kể cả khi thread được ghi sang rollout mới (sự kiện đầu của tệp mới mang cả
// phần cũ: phần đó bị trừ nhờ mốc). Token ghi bộ nhớ đệm (cache_write_input_tokens, hiện luôn 0 với OpenAI) vẫn nằm trong Input.
type Request struct {
	Prompt, Input, CachedInput, Output int64
}

// Rollout là kết quả đọc bộ đếm token của một rollout.
type Rollout struct {
	// Total: bộ đếm cộng dồn cuối cùng (nil = chưa có dòng token_count nào có total_token_usage: không biết, không phải 0).
	Total *TokenUsage
	// Requests: các lượt gọi sau mốc since của ReadRollout, theo thứ tự.
	Requests []Request
	// Model: model của turn_context cuối cùng ("" nếu không có).
	Model string
}

// RolloutUsage đọc bộ đếm cộng dồn cuối cùng của rollout. nil nếu không đọc được tệp hoặc chưa có dòng nào.
func RolloutUsage(path string) *TokenUsage { return ReadRollout(path, nil).Total }

// ReadRollout đọc các sự kiện `token_count` (và model của `turn_context`) trong rollout. since là bộ đếm cộng dồn lúc bước trước
// dừng (nil = từ đầu thread): lượt gọi có bộ đếm input không vượt since.Input thuộc phần đã tính và bị bỏ. Sự kiện lặp lại cùng
// bộ đếm (Codex phát lại khi cập nhật rate limit) chỉ tính một lần. Dòng rollout có thể rất dài (trạng thái thế giới, ảnh): đọc
// theo dòng không giới hạn độ dài và chỉ giải mã dòng có chữ "token_count" hoặc "turn_context".
func ReadRollout(path string, since *TokenUsage) Rollout {
	var out Rollout
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	var prev TokenUsage
	if since != nil {
		prev = *since
	}
	br := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		switch {
		case bytes.Contains(line, []byte(`"token_count"`)):
			total, last := tokenCount(line)
			if total == nil || (out.Total != nil && *total == *out.Total) {
				break
			}
			out.Total = total
			if since != nil && total.Input <= since.Input {
				prev = *total
				break
			}
			r := Request{Input: total.Input - prev.Input, CachedInput: total.CachedInput - prev.CachedInput, Output: total.Output - prev.Output}
			r.Prompt = r.Input
			if last != nil && last.Input > 0 {
				r.Prompt = last.Input
			}
			r.Input, r.CachedInput, r.Output = max(r.Input, 0), max(min(r.CachedInput, r.Input), 0), max(r.Output, 0)
			out.Requests = append(out.Requests, r)
			prev = *total
		case bytes.Contains(line, []byte(`"turn_context"`)):
			var ev struct {
				Type    string `json:"type"`
				Payload struct {
					Model string `json:"model"`
				} `json:"payload"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &ev) == nil && ev.Type == "turn_context" && ev.Payload.Model != "" {
				out.Model = ev.Payload.Model
			}
		}
		if err != nil { // io.EOF hoặc lỗi đọc: giữ phần đọc được tới đó
			return out
		}
	}
}

// tokenCount giải mã một dòng event_msg token_count: bộ đếm cộng dồn và phần của lượt cuối (nil nếu thiếu).
func tokenCount(line []byte) (total, last *TokenUsage) {
	type usage struct {
		Input  int64 `json:"input_tokens"`
		Cached int64 `json:"cached_input_tokens"`
		Output int64 `json:"output_tokens"`
	}
	var ev struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
			Info *struct {
				Total *usage `json:"total_token_usage"`
				Last  *usage `json:"last_token_usage"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil || ev.Type != "event_msg" || ev.Payload.Type != "token_count" ||
		ev.Payload.Info == nil || ev.Payload.Info.Total == nil {
		return nil, nil
	}
	t := ev.Payload.Info.Total
	total = &TokenUsage{Input: t.Input, CachedInput: t.Cached, Output: t.Output}
	if l := ev.Payload.Info.Last; l != nil {
		last = &TokenUsage{Input: l.Input, CachedInput: l.Cached, Output: l.Output}
	}
	return total, last
}
