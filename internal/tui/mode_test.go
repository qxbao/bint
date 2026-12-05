package tui

import (
	"testing"

	"bint/internal/config"
)

// Mặc định là chế độ cơ bản; ui.advanced hoặc cờ --advanced mở nâng cao.
func TestBasicModeResolution(t *testing.T) {
	cases := []struct {
		flag  bool
		ui    config.UI
		basic bool
	}{
		{false, config.UI{}, true},
		{false, config.UI{Advanced: true}, false},
		{true, config.UI{}, false},
		{true, config.UI{Advanced: true}, false},
	}
	for _, c := range cases {
		if got := BasicMode(c.flag, c.ui); got != c.basic {
			t.Errorf("BasicMode(%v, %+v) = %v, muốn %v", c.flag, c.ui, got, c.basic)
		}
	}
	if config.Default().UI.Advanced {
		t.Error("cấu hình mặc định phải ở chế độ cơ bản (ui.advanced=false)")
	}
}
