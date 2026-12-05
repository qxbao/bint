package app

import (
	"strings"
	"testing"
)

func TestEventDetail(t *testing.T) {
	cases := map[string]string{
		`{"path":"internal/a.go"}`:                       "internal/a.go",
		`{"paths":["a.go","b.go","c.go"]}`:               "a.go (+2)",
		`{"paths":["a.go"]}`:                             "a.go",
		`{"command":"go test\n  ./internal/x"}`:          "go test ./internal/x",
		`{"skill":"b-feat"}`:                             "b-feat",
		`{"ok":true}`:                                    "",
		`không phải JSON`:                                "",
		`{"command":"` + strings.Repeat("x", 300) + `"}`: strings.Repeat("x", 99) + "…",
	}
	for in, want := range cases {
		if got := EventDetail(in); got != want {
			t.Errorf("EventDetail(%q) = %q, muốn %q", in, got, want)
		}
	}
}

func TestRunningRowsSkipsOrchestratorParent(t *testing.T) {
	rows := []TaskRunRow{
		{RunID: "P", Status: "running"},
		{RunID: "F", Parent: "P", Status: "running"},
		{RunID: "D", Parent: "P", Status: "completed"},
		{RunID: "S", Status: "running"},
	}
	got := RunningRows(rows)
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("RunningRows = %v, muốn [1 3]", got)
	}
}
