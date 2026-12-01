package dynrec

import (
	"strings"
	"testing"

	"github.com/qxbao/bgraph"
)

func status(eco string, records, units, testUnits, usable int) EcoStatus {
	st := EcoStatus{DynamicStatus: bgraph.DynamicStatus{Eco: eco, Records: records, Units: units, TestUnits: testUnits, Usable: usable}}
	st.Stale = isStale(st.DynamicStatus)
	return st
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
		{status("go", 479, 340, 20, 31), "bản ghi cũ: 31/340"},
		{status("go", 0, 0, 20, 0), "chưa có bản ghi cho 20"},
		{status("go", 10, 10, 20, 9), "bản ghi dùng được: 9/10"},
	}
	for _, c := range cases {
		if got := c.st.Describe(); !strings.Contains(got, c.want) {
			t.Errorf("Describe() = %q, muốn chứa %q", got, c.want)
		}
	}
}
