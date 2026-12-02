// Package pricing là bảng giá model lấy từ danh mục công khai của OpenRouter (GET /api/v1/models, không cần khoá), dùng để
// quy token ra USD cho harness không báo chi phí (Codex). Bint tự tải bảng, lưu cache dùng chung cho cả máy ở
// <state>/pricing/openrouter.json và làm mới khi cache quá một ngày; tải lỗi thì thử lại theo lịch giãn dần (5 phút, 10, 20…, tối đa
// một ngày) và trong lúc đó vẫn dùng bảng cũ. Chưa từng tải được thì không có giá (chi phí unknown), không đoán.
//
// Chỉ gửi đi một yêu cầu GET tới URL danh mục; không có dữ liệu nào của người dùng hay repository trong yêu cầu.
package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bint/internal/config"
	"bint/internal/fsafe"
	"bint/internal/fslock"
	"bint/internal/state"
)

const (
	// DefaultURL là danh mục model công khai của OpenRouter.
	DefaultURL = "https://openrouter.ai/api/v1/models"
	// EnvURL ghi đè URL danh mục; "off" tắt hẳn việc tải (chỉ dùng cache đã có). testutil.Isolate đặt "off"; binary kiểm thử
	// mặc định cũng là "off".
	EnvURL = "BINT_PRICING_URL"
	// TTL: tuổi tối đa của bảng trước khi Bint tải lại.
	TTL = 24 * time.Hour
	// FetchTimeout: trần thời gian một lần tải (chạy đồng bộ lúc tính chi phí bước, tối đa một lần mỗi ngày).
	FetchTimeout = 15 * time.Second
	// retryBase, retryMax: lịch thử lại sau lần tải lỗi thứ n là retryBase·2^(n-1), không quá retryMax.
	retryBase = 5 * time.Minute
	retryMax  = 24 * time.Hour
	// maxBody: trần kích thước phản hồi (danh mục hiện ~1 MB).
	maxBody = 64 << 20
)

// Tier là giá áp khi prompt của một lượt gọi API (mọi token input kể cả phần đọc/ghi bộ nhớ đệm) từ MinPromptTokens trở lên.
type Tier struct {
	MinPromptTokens int64             `json:"min_prompt_tokens"`
	Price           config.ModelPrice `json:"price"`
}

// Model là giá của một model theo bậc prompt, Tiers tăng dần theo MinPromptTokens, bậc đầu có MinPromptTokens = 0.
type Model struct {
	Tiers []Tier `json:"tiers"`
}

// For trả giá của bậc áp cho một lượt gọi có prompt tokens prompt.
func (m Model) For(prompt int64) config.ModelPrice {
	var p config.ModelPrice
	for _, t := range m.Tiers {
		if prompt >= t.MinPromptTokens {
			p = t.Price
		}
	}
	return p
}

// Cache là nội dung tệp cache: bảng giá cùng trạng thái lần tải (để mọi tiến trình bint dùng chung lịch thử lại).
type Cache struct {
	Source    string           `json:"source"`
	FetchedAt time.Time        `json:"fetched_at,omitzero"`
	Models    map[string]Model `json:"models,omitempty"`
	// Failures: số lần tải lỗi liên tiếp kể từ lần thành công gần nhất; NextAttempt: chưa tới mốc này thì không tải lại.
	Failures    int       `json:"failures,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
	NextAttempt time.Time `json:"next_attempt,omitzero"`
}

// Catalog là bảng giá đã nạp. Nil hoặc rỗng: không có giá.
type Catalog struct {
	FetchedAt time.Time
	Models    map[string]Model
}

// Lookup tra giá theo id OpenRouter (ví dụ openai/gpt-6.2-sol).
func (c *Catalog) Lookup(id string) (Model, bool) {
	if c == nil {
		return Model{}, false
	}
	m, ok := c.Models[id]
	return m, ok && len(m.Tiers) > 0
}

// Codex tra giá của model Codex: tên không có tiền tố nhà cung cấp được hiểu là của OpenAI (gpt-6.2-sol ⇒ openai/gpt-6.2-sol).
func (c *Catalog) Codex(model string) (Model, bool) {
	model = strings.TrimSpace(model)
	if model == "" {
		return Model{}, false
	}
	if strings.Contains(model, "/") {
		return c.Lookup(model)
	}
	return c.Lookup("openai/" + model)
}

// Source nạp và làm mới bảng giá. Các trường rỗng lấy mặc định (Default).
type Source struct {
	URL    string // "off" = không tải
	Path   string // tệp cache
	Client *http.Client
	Now    func() time.Time
}

// Default dựng Source theo môi trường: URL từ BINT_PRICING_URL (mặc định OpenRouter), cache ở <state.BaseDir>/pricing.
func Default() (*Source, error) {
	base, err := state.BaseDir()
	if err != nil {
		return nil, err
	}
	url := DefaultURL
	if testing.Testing() {
		url = "off" // binary kiểm thử không bao giờ gọi mạng thật trừ khi test tự đặt BINT_PRICING_URL
	}
	if v, ok := os.LookupEnv(EnvURL); ok {
		url = strings.TrimSpace(v)
	}
	return &Source{URL: url, Path: filepath.Join(base, "pricing", "openrouter.json")}, nil
}

var (
	memoMu  sync.Mutex
	memo    *Catalog
	memoKey string
)

// Get trả bảng giá dùng trong tiến trình: cache còn mới thì dùng luôn, cũ thì tải lại (nếu tới lịch), lỗi thì dùng bảng cũ.
// Không bao giờ trả lỗi: không có giá ⇒ Catalog rỗng (Lookup ok=false). Giữ bảng trong bộ nhớ tới khi quá TTL.
func Get(ctx context.Context) *Catalog {
	s, err := Default()
	if err != nil {
		return &Catalog{}
	}
	memoMu.Lock()
	defer memoMu.Unlock()
	key := s.URL + "\x00" + s.Path
	if memo != nil && memoKey == key && len(memo.Models) > 0 && s.now().Sub(memo.FetchedAt) < TTL {
		return memo
	}
	memo, memoKey = s.Load(ctx), key
	return memo
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Load đọc cache; nếu cache thiếu hoặc quá TTL và đã tới lịch thử, tải lại dưới khoá tệp (tiến trình khác đang tải thì dùng
// cache hiện có). Tải thành công thì ghi cache mới; lỗi thì ghi lịch thử lại và giữ bảng cũ.
func (s *Source) Load(ctx context.Context) *Catalog {
	c := readCache(s.Path)
	now := s.now()
	if !s.due(c, now) {
		return c.catalog()
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return c.catalog()
	}
	lf, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return c.catalog()
	}
	defer lf.Close() // nhả khoá bằng cách đóng handle, giữ nguyên tệp khoá
	if busy, err := fslock.Try(lf, true); err != nil || busy {
		return c.catalog()
	}
	// Đọc lại dưới khoá: tiến trình khác có thể vừa tải xong hoặc vừa ghi lịch thử lại.
	c = readCache(s.Path)
	if !s.due(c, now) {
		return c.catalog()
	}
	models, ferr := s.fetch(ctx)
	if ferr != nil {
		c.Failures++
		c.LastError = ferr.Error()
		c.NextAttempt = now.Add(Backoff(c.Failures))
	} else {
		c = &Cache{FetchedAt: now, Models: models}
	}
	c.Source = s.URL
	if b, err := json.MarshalIndent(c, "", " "); err == nil {
		_ = fsafe.WriteAtomic(s.Path, b, 0o644)
	}
	return c.catalog()
}

// due: cần tải (cache thiếu hoặc cũ) và được phép tải (URL bật, đã qua lịch thử lại).
func (s *Source) due(c *Cache, now time.Time) bool {
	if s.URL == "" || s.URL == "off" {
		return false
	}
	if len(c.Models) > 0 && now.Sub(c.FetchedAt) < TTL {
		return false
	}
	return c.NextAttempt.IsZero() || !now.Before(c.NextAttempt)
}

// Backoff là thời gian chờ trước lần thử tiếp theo sau n lần tải lỗi liên tiếp (n ≥ 1).
func Backoff(n int) time.Duration {
	d := retryBase
	for i := 1; i < n && d < retryMax; i++ {
		d *= 2
	}
	return min(d, retryMax)
}

func readCache(path string) *Cache {
	c := &Cache{}
	if b, err := fsafe.ReadFile(path); err == nil {
		if json.Unmarshal(b, c) != nil {
			c = &Cache{}
		}
	}
	return c
}

func (c *Cache) catalog() *Catalog { return &Catalog{FetchedAt: c.FetchedAt, Models: c.Models} }

func (s *Source) fetch(ctx context.Context) (map[string]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "bint")
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", s.URL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	return Parse(body)
}

// rawPrice là một bậc giá trong danh mục OpenRouter (USD mỗi token, dạng chuỗi).
type rawPrice struct {
	MinPromptTokens int64  `json:"min_prompt_tokens"`
	Prompt          string `json:"prompt"`
	Completion      string `json:"completion"`
	CacheRead       string `json:"input_cache_read"`
	CacheWrite      string `json:"input_cache_write"`
}

// Parse đọc phản hồi danh mục của OpenRouter. Giá trong danh mục là USD mỗi token dạng chuỗi; bậc prompt dài nằm ở
// pricing.overrides[].min_prompt_tokens. Model có giá âm (giá động, ví dụ router tự chọn) hoặc thiếu giá input/output bị bỏ.
func Parse(body []byte) (map[string]Model, error) {
	var doc struct {
		Data []struct {
			ID      string `json:"id"`
			Pricing struct {
				rawPrice
				Overrides []rawPrice `json:"overrides"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("danh mục giá không phải JSON hợp lệ: %w", err)
	}
	out := map[string]Model{}
	for _, d := range doc.Data {
		base, ok := convert(d.Pricing.rawPrice, nil)
		if d.ID == "" || !ok {
			continue
		}
		m := Model{Tiers: []Tier{{Price: base}}}
		for _, o := range d.Pricing.Overrides {
			if o.MinPromptTokens <= 0 {
				continue
			}
			if p, ok := convert(o, &base); ok {
				m.Tiers = append(m.Tiers, Tier{MinPromptTokens: o.MinPromptTokens, Price: p})
			}
		}
		sort.SliceStable(m.Tiers, func(i, j int) bool { return m.Tiers[i].MinPromptTokens < m.Tiers[j].MinPromptTokens })
		out[d.ID] = m
	}
	if len(out) == 0 {
		return nil, errors.New("danh mục giá không có model nào có giá")
	}
	return out, nil
}

// convert đổi giá USD/token sang USD/triệu token. Bậc ghi đè thiếu trường nào thì lấy của bậc gốc (fallback); giá cache thiếu
// thì bằng giá input (không có giảm giá cache).
func convert(p rawPrice, fallback *config.ModelPrice) (config.ModelPrice, bool) {
	var fb config.ModelPrice
	if fallback != nil {
		fb = *fallback
	}
	in, okIn := perMTok(p.Prompt, fb.InputUSDPerMTok, fallback != nil)
	out, okOut := perMTok(p.Completion, fb.OutputUSDPerMTok, fallback != nil)
	if !okIn || !okOut {
		return config.ModelPrice{}, false
	}
	cr, okCR := perMTok(p.CacheRead, fb.CacheReadUSDPerMTok, fallback != nil)
	if !okCR {
		cr = in
	}
	cw, okCW := perMTok(p.CacheWrite, fb.CacheWriteUSDPerMTok, fallback != nil)
	if !okCW {
		cw = in
	}
	return config.ModelPrice{InputUSDPerMTok: in, OutputUSDPerMTok: out, CacheReadUSDPerMTok: cr, CacheWriteUSDPerMTok: cw}, true
}

func perMTok(s string, fb float64, hasFB bool) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return fb, hasFB
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v * 1e6, true
}
