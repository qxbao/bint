package pricing

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"bint/internal/fslock"
)

// catalogJSON: trích danh mục OpenRouter thật (2026-12-02) — gpt-6.2-sol có bậc prompt ≥272K, model giá động (-1) bị bỏ.
const catalogJSON = `{"data":[
 {"id":"openai/gpt-6.2-sol","pricing":{"prompt":"0.000002","completion":"0.00001","web_search":"0.01","input_cache_read":"0.0000001",
  "input_cache_write":"0.0000025","overrides":[{"min_prompt_tokens":272000,"prompt":"0.000004","completion":"0.000015","input_cache_read":"0.0000002","input_cache_write":"0.000005"}]}},
 {"id":"anthropic/claude-sonnet-5.5","pricing":{"prompt":"0.000002","completion":"0.00001"}},
 {"id":"openrouter/auto","pricing":{"prompt":"-1","completion":"-1"}}
]}`

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestParseTiers(t *testing.T) {
	m, err := Parse([]byte(catalogJSON))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["openrouter/auto"]; ok {
		t.Fatal("model giá động phải bị bỏ")
	}
	sol := m["openai/gpt-6.2-sol"]
	if len(sol.Tiers) != 2 {
		t.Fatalf("tiers: %+v", sol.Tiers)
	}
	short, long := sol.For(271_999), sol.For(272_000)
	if !near(short.InputUSDPerMTok, 2) || !near(short.OutputUSDPerMTok, 10) || !near(short.CacheReadUSDPerMTok, 0.1) {
		t.Fatalf("bậc thường: %+v", short)
	}
	if !near(long.InputUSDPerMTok, 4) || !near(long.OutputUSDPerMTok, 15) || !near(long.CacheReadUSDPerMTok, 0.2) {
		t.Fatalf("bậc ≥272K: %+v", long)
	}
	// Thiếu giá cache ⇒ bằng giá input (không có giảm giá).
	if s := m["anthropic/claude-sonnet-5.5"].For(0); !near(s.CacheReadUSDPerMTok, 2) || !near(s.CacheWriteUSDPerMTok, 2) {
		t.Fatalf("cache mặc định: %+v", s)
	}
	if _, err := Parse([]byte(`{"data":[]}`)); err == nil {
		t.Fatal("danh mục rỗng phải lỗi")
	}
}

func TestCatalogCodexName(t *testing.T) {
	m, _ := Parse([]byte(catalogJSON))
	c := &Catalog{Models: m}
	if _, ok := c.Codex("gpt-6.2-sol"); !ok {
		t.Fatal("tên Codex không tiền tố phải tra openai/<tên>")
	}
	if _, ok := c.Codex("openai/gpt-6.2-sol"); !ok {
		t.Fatal("tên có tiền tố tra nguyên")
	}
	if _, ok := c.Codex("gpt-khong-co"); ok {
		t.Fatal("model lạ không có giá")
	}
	var nilCat *Catalog
	if _, ok := nilCat.Codex("gpt-6.2-sol"); ok {
		t.Fatal("catalog nil không có giá")
	}
}

func TestBackoffGrowsAndCaps(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute}
	for i, w := range want {
		if got := Backoff(i + 1); got != w {
			t.Fatalf("Backoff(%d) = %v, muốn %v", i+1, got, w)
		}
	}
	if Backoff(50) != 24*time.Hour {
		t.Fatalf("trần: %v", Backoff(50))
	}
}

// server trả danh mục; fail=true thì trả 503. Đếm số lần được gọi.
func server(t *testing.T, fail *atomic.Bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(catalogJSON))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestLoadCachesForADayAndRetriesWithBackoff(t *testing.T) {
	var fail atomic.Bool
	srv, calls := server(t, &fail)
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	s := &Source{URL: srv.URL, Path: filepath.Join(t.TempDir(), "pricing", "openrouter.json"), Now: func() time.Time { return now }}
	ctx := context.Background()

	if _, ok := s.Load(ctx).Codex("gpt-6.2-sol"); !ok || calls.Load() != 1 {
		t.Fatalf("lần đầu phải tải: calls=%d", calls.Load())
	}
	now = now.Add(23 * time.Hour)
	if _, ok := s.Load(ctx).Codex("gpt-6.2-sol"); !ok || calls.Load() != 1 {
		t.Fatalf("cache dưới một ngày không tải lại: calls=%d", calls.Load())
	}

	// Quá một ngày mà máy chủ lỗi: vẫn dùng bảng cũ, ghi lịch thử lại 5 phút.
	now = now.Add(2 * time.Hour)
	fail.Store(true)
	if _, ok := s.Load(ctx).Codex("gpt-6.2-sol"); !ok || calls.Load() != 2 {
		t.Fatalf("lỗi tải vẫn dùng bảng cũ: calls=%d", calls.Load())
	}
	c := readCache(s.Path)
	if c.Failures != 1 || !c.NextAttempt.Equal(now.Add(5*time.Minute)) || c.LastError == "" || len(c.Models) == 0 {
		t.Fatalf("trạng thái sau lỗi: %+v", c)
	}
	now = now.Add(4 * time.Minute)
	s.Load(ctx)
	if calls.Load() != 2 {
		t.Fatal("chưa tới lịch thử lại thì không tải")
	}
	now = now.Add(time.Minute)
	s.Load(ctx)
	if c := readCache(s.Path); calls.Load() != 3 || c.Failures != 2 || !c.NextAttempt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("lỗi lần hai giãn lịch gấp đôi: calls=%d %+v", calls.Load(), c)
	}

	// Máy chủ hồi phục: tải lại, xoá bộ đếm lỗi.
	fail.Store(false)
	now = now.Add(10 * time.Minute)
	cat := s.Load(ctx)
	if c := readCache(s.Path); calls.Load() != 4 || c.Failures != 0 || !c.NextAttempt.IsZero() || !cat.FetchedAt.Equal(now) {
		t.Fatalf("hồi phục: calls=%d %+v", calls.Load(), c)
	}
}

func TestLoadNeverFetchedHasNoPrice(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv, _ := server(t, &fail)
	s := &Source{URL: srv.URL, Path: filepath.Join(t.TempDir(), "openrouter.json")}
	if _, ok := s.Load(context.Background()).Codex("gpt-6.2-sol"); ok {
		t.Fatal("chưa từng tải được ⇒ không có giá, không đoán")
	}
}

func TestLoadOffUsesCacheOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "openrouter.json")
	m, _ := Parse([]byte(catalogJSON))
	old := time.Now().Add(-48 * time.Hour)
	b, _ := json.Marshal(&Cache{FetchedAt: old, Models: m})
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Source{URL: "off", Path: p}
	if _, ok := s.Load(context.Background()).Codex("gpt-6.2-sol"); !ok {
		t.Fatal("off vẫn dùng cache đã có, kể cả cũ")
	}
}

func TestLoadSkipsFetchWhileAnotherProcessHoldsLock(t *testing.T) {
	var fail atomic.Bool
	srv, calls := server(t, &fail)
	p := filepath.Join(t.TempDir(), "openrouter.json")
	lf, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	// Khoá giữ trên một handle khác cũng loại trừ trong cùng tiến trình (flock/LockFileEx theo handle).
	if busy, err := fslock.Try(lf, true); err != nil || busy {
		t.Fatalf("không giữ được khoá: busy=%v err=%v", busy, err)
	}
	s := &Source{URL: srv.URL, Path: p}
	if _, ok := s.Load(context.Background()).Codex("gpt-6.2-sol"); ok || calls.Load() != 0 {
		t.Fatalf("khoá bận thì không tải: calls=%d", calls.Load())
	}
}

func TestGetUsesEnv(t *testing.T) {
	var fail atomic.Bool
	srv, calls := server(t, &fail)
	t.Setenv("BINT_STATE_DIR", t.TempDir())
	t.Setenv(EnvURL, srv.URL)
	if _, ok := Get(context.Background()).Codex("gpt-6.2-sol"); !ok {
		t.Fatal("Get phải tải từ BINT_PRICING_URL")
	}
	Get(context.Background())
	if calls.Load() != 1 {
		t.Fatalf("bảng trong bộ nhớ còn mới thì không đọc lại mạng: %d", calls.Load())
	}
	t.Setenv(EnvURL, "off")
	t.Setenv("BINT_STATE_DIR", t.TempDir())
	if _, ok := Get(context.Background()).Codex("gpt-6.2-sol"); ok {
		t.Fatal("off và cache trống ⇒ không có giá")
	}
}
