package dynrec

import (
	"strings"
	"testing"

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

func TestDescribe(t *testing.T) {
	cases := []struct {
		st   EcoStatus
		want string
	}{
		{status("go", 479, 340, 20, 31), "bản ghi cũ: 31/479"},
		{status("go", 0, 0, 20, 0), "chưa có bản ghi cho 20"},
		{status("go", 10, 10, 20, 9), "bản ghi dùng được: 9/10"},
		{statusIncomplete("go", 2583, 2583, 73, 1019, 1564), "1564 chưa đủ"},
		{statusIncomplete("go", 2583, 2583, 73, 400, 1564), "bản ghi cũ: 400/1019"},
		{EcoStatus{DynamicStatus: bgraph.DynamicStatus{Eco: "go", Records: 50, Units: 50, TestUnits: 5}, Stale: true}, "môi trường khác"},
	}
	for _, c := range cases {
		if got := c.st.Describe(); !strings.Contains(got, c.want) {
			t.Errorf("Describe() = %q, muốn chứa %q", got, c.want)
		}
	}
}
