package workflow

import (
	"context"
	"strings"
	"testing"

	"bint/internal/affected"
	"bint/internal/dynrec"
)

func TestDynamicNote(t *testing.T) {
	cmds := []affected.Command{{Runner: "go", Argv: []string{"go", "test", "./a"}}}
	warn := []affected.Widening{{Reason: "dynamic_skipped", Detail: "go: no records (run `bgraph record --eco go`)"}}
	ctx := context.Background()

	if got := dynamicNote(ctx, "off", "", "", affected.Selection{Commands: cmds, Warnings: warn}, dynrec.Runners{}); got != "" {
		t.Errorf("dynamic=off phải im lặng: %q", got)
	}
	if got := dynamicNote(ctx, "on", "", "", affected.Selection{Warnings: warn}, dynrec.Runners{}); got != "" {
		t.Errorf("không có lệnh thu hẹp (full/none) thì không có gì để giải thích: %q", got)
	}
	if got := dynamicNote(ctx, "on", "", "", affected.Selection{Commands: cmds}, dynrec.Runners{}); got != "" {
		t.Errorf("không cảnh báo và không đọc được trạng thái thì im lặng: %q", got)
	}
	got := dynamicNote(ctx, "on", "", "", affected.Selection{Commands: cmds, Warnings: warn}, dynrec.Runners{})
	for _, want := range []string{"workflow.verify.dynamic", "go: no records", "bint test record"} {
		if !strings.Contains(got, want) {
			t.Errorf("ghi chú thiếu %q: %s", want, got)
		}
	}
}
