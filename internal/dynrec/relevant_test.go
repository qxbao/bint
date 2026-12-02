package dynrec

import (
	"strings"
	"testing"
	"time"

	"github.com/qxbao/bgraph"
)

// status dựng trạng thái mà mọi bản ghi thuộc môi trường hiện tại và không bản nào chưa đủ.
func status(eco string, records, units, testUnits, usable int) EcoStatus {
	return statusIncomplete(eco, records, units, testUnits, usable, 0)
}

// statusIncomplete như status, kèm incomplete bản ghi chưa đủ (lý do "incomplete record" của bgraph).
func statusIncomplete(eco string, records, units, testUnits, usable, incomplete int) EcoStatus {
	st := EcoStatus{DynamicStatus: bgraph.DynamicStatus{Eco: eco, Records: records, Units: units, TestUnits: testUnits, Usable: usable,
		CurrentEnv: records, Unusable: map[string]int{}}}
	if incomplete > 0 {
		st.Unusable[unusableIncomplete] = incomplete
	}
	if n := records - incomplete - usable; n > 0 {
		st.Unusable[unusableStale] = n // phần đầy đủ còn lại là bản ghi cũ
	}
	st.Stale = isStale(st.DynamicStatus)
	return st
}

// TestStaleIgnoresIncompleteRecords: bản ghi chưa đủ (test chạy git...) không làm bản ghi thành "cũ"; số liệu thật của bint ngày
// 2026-12-02: 2583 bản ghi, 1564 chưa đủ, 946 hàm test (cộng danh sách hàm của gói) dùng được.
func TestStaleIgnoresIncompleteRecords(t *testing.T) {
	cases := []struct {
		name string
		st   EcoStatus
		want bool
	}{
		{"bint thật", statusIncomplete("go", 2583, 2583, 73, 1019, 1564), false},
		// Go ghi tiếp được: một bản ghi đầy đủ cũ là đủ để làm mới (chỉ chạy lại hàm đó); hệ khác vẫn theo ngưỡng một nửa.
		{"go một bản cũ", statusIncomplete("go", 2583, 2583, 73, 1018, 1564), true},
		{"python một bản cũ", status("python", 100, 100, 100, 99), false},
		{"python cũ quá nửa", status("python", 100, 100, 100, 40), true},
		{"phần đầy đủ cũ quá nửa", statusIncomplete("go", 2583, 2583, 73, 400, 1564), true},
		{"toàn bản chưa đủ", statusIncomplete("go", 100, 100, 5, 0, 100), false},
		{"chưa có bản ghi", status("go", 0, 0, 5, 0), true},
		{"môi trường khác", EcoStatus{DynamicStatus: bgraph.DynamicStatus{Eco: "go", Records: 50, Units: 50, TestUnits: 5}}, true},
	}
	for _, c := range cases {
		if got := isStale(c.st.DynamicStatus); got != c.want {
			t.Errorf("%s: isStale = %v, muốn %v", c.name, got, c.want)
		}
	}
}

func ecos(sts []EcoStatus) string {
	var out []string
	for _, s := range sts {
		out = append(out, s.Eco)
	}
	return strings.Join(out, ",")
}

func TestRelevantByMode(t *testing.T) {
	sts := []EcoStatus{status("go", 479, 340, 20, 31), status("python", 0, 0, 5, 0), status("node", 0, 0, 0, 0)}
	for mode, want := range map[string]string{"off": "", "on": "go,python", "auto": "go", "": "go"} {
		if got := ecos(Relevant(mode, sts)); got != want {
			t.Errorf("mode %q: %q, muốn %q", mode, got, want)
		}
	}
}

// auto: hệ bật trong [dynamic_layer] mà chưa có bản ghi vẫn liên quan (doctor phải báo thiếu); hệ không bật và chưa ghi thì bỏ qua; đã có bản ghi
// thì như cũ.
func TestRelevantAutoFollowsDynamicLayer(t *testing.T) {
	enabled := func(st EcoStatus) EcoStatus { st.Enabled = true; return st }
	cases := []struct {
		name string
		sts  []EcoStatus
		want string
	}{
		{"[dynamic_layer] go, 0 bản ghi", []EcoStatus{enabled(status("go", 0, 0, 24, 0)), status("python", 0, 0, 2, 0)}, "go"},
		{"không có [dynamic_layer], 0 bản ghi", []EcoStatus{status("go", 0, 0, 24, 0), status("dotnet", 0, 0, 7, 0)}, ""},
		{"đã có bản ghi", []EcoStatus{status("go", 525, 400, 24, 300), status("python", 0, 0, 2, 0)}, "go"},
		{"bật mà không có đơn vị test", []EcoStatus{enabled(status("python", 0, 0, 0, 0))}, ""},
	}
	for _, c := range cases {
		for _, mode := range []string{"auto", ""} {
			if got := ecos(Relevant(mode, c.sts)); got != c.want {
				t.Errorf("%s (mode %q): %q, muốn %q", c.name, mode, got, c.want)
			}
		}
	}
}

func TestDescribe(t *testing.T) {
	cases := []struct {
		st   EcoStatus
		want string
	}{
		{status("go", 479, 340, 20, 31), "bản ghi cũ: 31/479"},
		{status("go", 0, 0, 20, 0), "chưa có bản ghi cho 20"},
		{status("python", 10, 10, 20, 9), "bản ghi dùng được: 9/10"},
		{status("go", 10, 10, 20, 9), "1 cần ghi lại"},
		{statusIncomplete("go", 2583, 2583, 73, 1019, 1564), "1564 chưa đủ"},
		{statusIncomplete("go", 2583, 2583, 73, 400, 1564), "bản ghi cũ: 400/1019"},
		{statusIncomplete("go", 2583, 2583, 73, 400, 1564), "619 cần ghi lại"},
		{status("python", 100, 100, 100, 40), "cần từ một nửa"},
		{EcoStatus{DynamicStatus: bgraph.DynamicStatus{Eco: "go", Records: 50, Units: 50, TestUnits: 5}, Stale: true}, "môi trường khác"},
	}
	for _, c := range cases {
		if got := c.st.Describe(); !strings.Contains(got, c.want) {
			t.Errorf("Describe() = %q, muốn chứa %q", got, c.want)
		}
	}
}

// TestDue: HEAD đổi sau lượt ok/fresh thì làm mới sớm (sau CooldownMoved), không chờ hết CooldownOK; lượt lỗi/cây bẩn giữ cooldown của nó.
func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	ok := func(ago time.Duration, head string) marker {
		return marker{LastRun: now.Add(-ago), RetryAfter: now.Add(-ago + CooldownOK), Result: "ok", Head: head}
	}
	cases := []struct {
		name string
		m    marker
		head string
		want bool
	}{
		{"chưa có marker", marker{}, "a", true},
		{"cùng HEAD, trong cooldown", ok(time.Hour, "a"), "a", false},
		{"cùng HEAD, hết cooldown", ok(7*time.Hour, "a"), "a", true},
		{"HEAD đổi", ok(time.Hour, "a"), "b", true},
		{"HEAD đổi nhưng vừa chạy", ok(time.Minute, "a"), "b", false},
		{"HEAD không biết", ok(time.Hour, "a"), "", false},
		{"marker cũ không có head", ok(time.Hour, ""), "b", true},
		{"fresh, HEAD đổi", marker{LastRun: now.Add(-time.Hour), RetryAfter: now.Add(5 * time.Hour), Result: "fresh", Head: "a"}, "b", true},
		{"lỗi, HEAD đổi", marker{LastRun: now.Add(-20 * time.Minute), RetryAfter: now.Add(40 * time.Minute), Result: "error: x", Head: "a"}, "b", false},
		{"đang chạy", marker{LastRun: now.Add(-20 * time.Minute), RetryAfter: now.Add(40 * time.Minute), Result: "started"}, "b", false},
	}
	for _, c := range cases {
		if got := due(c.m, c.head, now); got != c.want {
			t.Errorf("%s: due = %v, muốn %v", c.name, got, c.want)
		}
	}
}
