package actions

import (
	"strings"
	"testing"
)

// Mọi ID trong whitelist cơ bản phải có trong sổ (gõ nhầm ID sẽ lặng lẽ làm mất một hành động khỏi chế độ cơ bản).
func TestBasicIDsExistInRegistry(t *testing.T) {
	r := Default()
	for id := range basicIDs {
		a, ok := r.ByID(id)
		if !ok {
			t.Errorf("basicIDs có ID không tồn tại: %s", id)
			continue
		}
		if !a.Basic {
			t.Errorf("%s nằm trong basicIDs nhưng Basic=false", id)
		}
	}
}

// Năm tab cơ bản hiện ở thanh tab; Đánh giá, Tiến hoá và MCP ẩn (phím 5, 6, 8 vẫn mở được: nav.* vẫn có phím).
func TestBasicTabs(t *testing.T) {
	r := Default()
	want := map[Screen]bool{Overview: true, Knowledge: true, Tasks: true, Runs: true, System: true, Eval: false, Evolve: false, MCP: false}
	if len(want) != len(Screens) {
		t.Fatalf("bảng kỳ vọng %d tab, sổ có %d", len(want), len(Screens))
	}
	for s, basic := range want {
		if got := r.BasicTab(s); got != basic {
			t.Errorf("BasicTab(%s) = %v, muốn %v", s, got, basic)
		}
		if a, _ := r.ByID(NavID(s)); a.Key == "" {
			t.Errorf("nav.%s phải có phím dù ẩn", s)
		}
	}
}

// Mọi hành động mà blocker của tác vụ có thể trỏ tới phải thuộc chế độ cơ bản (gợi ý "bấm phím X" phải thấy được ở chân phím).
func TestBasicCoversBlockerTargets(t *testing.T) {
	r := Default()
	for _, id := range []string{
		"tasks.resume", // run resume --accept/--fix-round/--slice/--answer/--drop-goal/--refreeze-goal
		"tasks.approve", "tasks.land", "tasks.restore_green", "tasks.cancel", "tasks.set", "tasks.write", "tasks.findings_set",
		"tasks.run", "tasks.verify", "tasks.new", "tasks.show", "tasks.diff", "tasks.findings", "tasks.abort",
		"knowledge.approve", "knowledge.reject", "system.doctor", "system.sync", "system.config_upgrade", "overview.doctor",
		"app.quit", "app.help", "app.palette", "app.find", "app.next_tab", "app.prev_tab", AdvancedID,
	} {
		if a, ok := r.ByID(id); !ok || !a.Basic {
			t.Errorf("%s phải thuộc chế độ cơ bản", id)
		}
	}
}

// Duyệt toàn bộ bảng ánh xạ lệnh CLI → hành động (cliRefs): mọi đích (id và writeID) của các lệnh nhóm task, run, findings mà hành động ghi hoặc
// chỉ dành cho người đều phải thuộc chế độ cơ bản, vì blocker của tác vụ nhắc đúng các lệnh này và Rewriter đổi chúng thành "bấm phím X".
func TestBasicCoversEveryTaskRunFindingsTarget(t *testing.T) {
	r := Default()
	n := 0
	for _, row := range cliRefs {
		group, _, _ := strings.Cut(row.path, " ")
		if group != "task" && group != "run" && group != "findings" {
			continue
		}
		for _, id := range []string{row.id, row.writeID} {
			if id == "" {
				continue
			}
			a, ok := r.ByID(id)
			if !ok {
				t.Errorf("%q trỏ tới hành động không có trong sổ: %s", row.path, id)
				continue
			}
			n++
			if (a.Writes || a.HumanOnly) && !a.Basic {
				t.Errorf("bint %s -> %s ghi hoặc chỉ dành cho người nhưng không thuộc chế độ cơ bản", row.path, id)
			}
		}
	}
	if n < 20 {
		t.Fatalf("quét thiếu bảng ánh xạ: %d đích", n)
	}
}

// Ở chế độ cơ bản bản liệt kê ngắn hơn rõ rệt, còn Visible (bảng lệnh khi tìm, chạy phím) giữ đủ; chế độ nâng cao liệt kê tất cả.
func TestListedByMode(t *testing.T) {
	r := Default()
	adv, basic := r.Listed(Mode{}), r.Listed(Mode{Basic: true})
	if len(adv) != len(r.Visible(Mode{})) {
		t.Errorf("nâng cao phải liệt kê mọi hành động: %d / %d", len(adv), len(r.Visible(Mode{})))
	}
	if len(basic) == 0 || len(basic)*2 > len(adv) {
		t.Errorf("chế độ cơ bản phải liệt kê ít hơn một nửa: %d / %d", len(basic), len(adv))
	}
	for _, a := range basic {
		if !a.Basic {
			t.Errorf("%s không Basic mà vẫn được liệt kê ở chế độ cơ bản", a.ID)
		}
	}
	// Ẩn không chặn: Check không đổi theo Basic.
	for _, a := range r.All() {
		if a.Check(Mode{Basic: true}) != a.Check(Mode{}) {
			t.Errorf("%s: Basic không được đổi Check", a.ID)
		}
	}
	// Hành động không Basic vẫn nằm trong Visible để bảng lệnh tìm ra và phím chạy.
	found := false
	for _, a := range r.Visible(Mode{Basic: true}) {
		found = found || a.ID == "eval.run"
	}
	if !found {
		t.Error("Visible phải còn eval.run ở chế độ cơ bản")
	}
}

// Phím chuyển chế độ (M, hoa; m thường của màn hình không liên quan, như L và l) không trùng phím nào khác trong sổ.
func TestAdvancedKeyIsFree(t *testing.T) {
	r := Default()
	a, ok := r.ByID(AdvancedID)
	if !ok || a.Key != "M" || a.Screen != Global || !a.Footer || a.Writes {
		t.Fatalf("app.advanced: %+v", a)
	}
	for _, o := range r.All() {
		if o.ID != AdvancedID && o.Key == a.Key {
			t.Errorf("phím %q của %s trùng %s", a.Key, AdvancedID, o.ID)
		}
	}
}
