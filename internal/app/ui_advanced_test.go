package app

import (
	"context"
	"os"
	"strings"
	"testing"

	"bint/internal/config"
)

// ui.advanced ghi vào .bint/local.yml (không đụng cấu hình dự án) và đọc lại được qua cấu hình hiệu lực.
func TestSetUIAdvancedPersistsInLocalLayer(t *testing.T) {
	_, root, _ := taskRepo(t)
	ctx := context.Background()
	effective := func() bool {
		ws, err := OpenWorkspace(ctx, root, false)
		if err != nil {
			t.Fatal(err)
		}
		return ws.Config.UI.Advanced
	}
	if effective() {
		t.Fatal("mặc định phải là chế độ cơ bản")
	}
	if changed, err := SetUIAdvanced(ctx, root, true); err != nil || !changed {
		t.Fatalf("bật: changed=%v err=%v", changed, err)
	}
	if !effective() {
		t.Error("ui.advanced=true phải có hiệu lực ở lần mở sau")
	}
	local, _ := os.ReadFile(config.LayerPath(root, config.LayerLocal))
	if !strings.Contains(string(local), "advanced: true") {
		t.Errorf("local.yml thiếu ui.advanced:\n%s", local)
	}
	if changed, err := SetUIAdvanced(ctx, root, true); err != nil || changed {
		t.Errorf("giá trị đã đúng phải không ghi lại: changed=%v err=%v", changed, err)
	}
	if _, err := SetUIAdvanced(ctx, root, false); err != nil || effective() {
		t.Errorf("tắt lại phải về cơ bản: %v", err)
	}
}
