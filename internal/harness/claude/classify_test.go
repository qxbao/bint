package claude

import (
	"testing"

	"bint/internal/harness/hookcore"
)

func TestClassifyMonitorIsBackgroundShell(t *testing.T) {
	got := Classify("Monitor", map[string]any{"command": "go test ./...", "description": "d"})
	if got.Kind != hookcore.ToolShell || got.Command != "go test ./..." || !got.Background {
		t.Fatalf("Monitor: %+v", got)
	}
	if got := Classify("Bash", map[string]any{"command": "ls"}); got.Kind != hookcore.ToolShell || got.Background {
		t.Fatalf("Bash: %+v", got)
	}
}
