package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCostMarksEstimated(t *testing.T) {
	v := 0.12345
	for _, tc := range []struct{ src, cell, text string }{
		{"", "0.1235", "0.1235 USD"},
		{"reported", "0.1235", "0.1235 USD"},
		{"estimated", "≈0.1235", "≈0.1235 USD (ước tính)"},
	} {
		if got := costCell(&v, tc.src); got != tc.cell {
			t.Errorf("costCell(%q) = %q, muốn %q", tc.src, got, tc.cell)
		}
		if got := costText(v, tc.src); got != tc.text {
			t.Errorf("costText(%q) = %q, muốn %q", tc.src, got, tc.text)
		}
	}
	if costCell(nil, "estimated") != "-" {
		t.Error("không có chi phí phải là -")
	}
}

func TestRunWaitSummaryCostSource(t *testing.T) {
	v := 1.5
	var b bytes.Buffer
	printWaitSummary(&b, runWaitResult{TaskID: "T", Status: "done", Outcome: waitDone, CostUSD: &v, CostPartial: true, CostSource: "estimated"})
	if s := b.String(); !strings.Contains(s, "Chi phí các lượt con: ≈1.5000 USD (ước tính) (chưa đủ: có lượt không báo chi phí)") {
		t.Fatalf("estimated: %q", s)
	}
	b.Reset()
	printWaitSummary(&b, runWaitResult{TaskID: "T", Status: "done", Outcome: waitDone, CostUSD: &v, CostSource: "reported"})
	if s := b.String(); !strings.Contains(s, "Chi phí các lượt con: 1.5000 USD\n") || strings.Contains(s, "≈") {
		t.Fatalf("reported: %q", s)
	}
	j, _ := json.Marshal(runWaitResult{TaskID: "T", CostUSD: &v, CostSource: "estimated"})
	if !strings.Contains(string(j), `"cost_source":"estimated"`) {
		t.Fatalf("json: %s", j)
	}
	j, _ = json.Marshal(runWaitResult{TaskID: "T"})
	if strings.Contains(string(j), "cost_source") {
		t.Fatalf("không có chi phí thì không có cost_source: %s", j)
	}
}
