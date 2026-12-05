package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	bintapp "bint/internal/app"
	"bint/internal/config"
	"bint/internal/testutil"
	"bint/internal/tui/actions"
	"bint/internal/tui/theme"
)

// basicModel dựng mô hình ở chế độ cơ bản (newModel mặc định nâng cao nên các golden cũ không đổi).
func basicModel(t *testing.T, w, h int) *Model {
	t.Helper()
	return newModel(t, Options{Mode: theme.Mono, Lang: "en", Basic: true}, sampleData(), w, h)
}

func tabBar(m *Model) string { return strings.Split(plain(m.Render()), "\n")[0] }

func hintKeys(m *Model) map[string]bool {
	out := map[string]bool{}
	for _, h := range m.Hints() {
		out[h.Key] = true
	}
	return out
}

// Chế độ cơ bản: thanh tab có đúng năm tab hằng ngày; Đánh giá, Tiến hoá và MCP ẩn nhưng phím 5, 6, 8 vẫn mở được và tab đang mở hiện tạm.
func TestBasicTabBarHidesAdvancedTabsButKeysOpenThem(t *testing.T) {
	m := basicModel(t, 160, 40)
	bar := tabBar(m)
	for _, s := range []actions.Screen{actions.Overview, actions.Knowledge, actions.Tasks, actions.Runs, actions.System} {
		if !strings.Contains(bar, m.cat.T("tab."+string(s))) {
			t.Errorf("tab cơ bản %s phải hiện:\n%s", s, bar)
		}
	}
	for _, s := range []actions.Screen{actions.Eval, actions.Evolve, actions.MCP} {
		if strings.Contains(bar, m.cat.T("tab."+string(s))) {
			t.Errorf("tab nâng cao %s không được hiện ở chế độ cơ bản:\n%s", s, bar)
		}
	}
	if got := len(m.shownTabs()); got != 5 {
		t.Errorf("thanh tab cơ bản có %d tab, muốn 5", got)
	}
	for key, want := range map[string]actions.Screen{"5": actions.Eval, "6": actions.Evolve, "8": actions.MCP} {
		press(t, m, key)
		if m.Screen() != want {
			t.Fatalf("phím %s phải mở %s, nhận %s", key, want, m.Screen())
		}
		if bar := tabBar(m); !strings.Contains(bar, m.cat.T("tab."+string(want))) || len(m.shownTabs()) != 6 {
			t.Errorf("tab ẩn %s đang mở phải hiện tạm ở thanh tab (có %d tab):\n%s", want, len(m.shownTabs()), bar)
		}
		press(t, m, "1")
		if bar := tabBar(m); strings.Contains(bar, m.cat.T("tab."+string(want))) {
			t.Errorf("rời tab %s thì nó phải ẩn lại:\n%s", want, bar)
		}
	}
	// Bấm chuột vào tab dùng vị trí trên thanh tab, không phải chỉ số trong Screens: tab thứ năm là Hệ thống.
	m.Render()
	shown := m.shownTabs()
	if actions.Screens[shown[4]] != actions.System {
		t.Fatalf("tab thứ năm phải là Hệ thống: %v", shown)
	}
}

// ] và [ chỉ đi qua các tab cơ bản; từ tab ẩn đang mở thì sang tab cơ bản gần nhất theo chiều đó. Chế độ nâng cao đi qua cả tám tab.
func TestBasicNextPrevTabSkipHidden(t *testing.T) {
	m := basicModel(t, 160, 40)
	press(t, m, "7", "]")
	if m.Screen() != actions.Overview {
		t.Errorf("] từ Hệ thống phải về Tổng quan (bỏ qua MCP ẩn), nhận %s", m.Screen())
	}
	press(t, m, "[")
	if m.Screen() != actions.System {
		t.Errorf("[ từ Tổng quan phải sang Hệ thống (bỏ qua MCP ẩn), nhận %s", m.Screen())
	}
	press(t, m, "5", "]")
	if m.Screen() != actions.System {
		t.Errorf("] từ Đánh giá (ẩn) phải sang Hệ thống, nhận %s", m.Screen())
	}
	press(t, m, "5", "[")
	if m.Screen() != actions.Runs {
		t.Errorf("[ từ Đánh giá (ẩn) phải sang Lượt chạy, nhận %s", m.Screen())
	}
	adv := newModel(t, Options{Mode: theme.Mono, Lang: "en"}, sampleData(), 160, 40)
	press(t, adv, "4", "]")
	if adv.Screen() != actions.Eval {
		t.Errorf("chế độ nâng cao: ] từ Lượt chạy phải sang Đánh giá, nhận %s", adv.Screen())
	}
}

// Chân phím: chế độ cơ bản bỏ hành động nâng cao và hiện phím M; chế độ nâng cao giữ nguyên chân phím đầy đủ. Phím của hành động ẩn vẫn chạy.
func TestBasicFooterListsOnlyBasicActionsButHiddenKeysRun(t *testing.T) {
	m := basicModel(t, 160, 40)
	press(t, m, "4") // Lượt chạy: S (quét), I (nhập), +/- (ghi điểm) là nâng cao
	keys := hintKeys(m)
	for _, k := range []string{"S", "I", "+/-"} {
		if keys[k] {
			t.Errorf("chế độ cơ bản không được liệt kê phím %q ở chân phím: %v", k, keys)
		}
	}
	for _, k := range []string{"M", "Enter", "q", "?", "L"} {
		if !keys[k] {
			t.Errorf("chế độ cơ bản phải liệt kê phím %q: %v", k, keys)
		}
	}
	press(t, m, "S")
	if !m.rn.Capturing() {
		t.Errorf("phím S của hành động ẩn vẫn phải chạy (mở form quét):\n%s", plain(m.Render()))
	}

	adv := newModel(t, Options{Mode: theme.Mono, Lang: "en"}, sampleData(), 160, 40)
	press(t, adv, "4")
	keys = hintKeys(adv)
	if !keys["S"] || !keys["I"] || keys["M"] {
		t.Errorf("chế độ nâng cao: chân phím đầy đủ (S, I) và không thêm phím M: %v", keys)
	}
}

// Bảng lệnh: khi chưa gõ tìm chỉ liệt kê hành động cơ bản; gõ tìm thì thấy mọi hành động, kể cả của tab ẩn.
func TestBasicPaletteSearchStillFindsEverything(t *testing.T) {
	m := basicModel(t, 160, 40)
	has := func(id string) bool {
		for _, mt := range m.pal.Matches() {
			if mt.Item.ID == id {
				return true
			}
		}
		return false
	}
	press(t, m, ":")
	if m.pal == nil || !has("tasks.approve") || !has(actions.AdvancedID) {
		t.Fatalf("bảng lệnh trống phải có hành động cơ bản")
	}
	if has("eval.run") || has("nav.eval") || has("mcp.add") || has("tasks.lint") {
		t.Errorf("bảng lệnh trống không được liệt kê hành động nâng cao")
	}
	for _, r := range "eval run" {
		press(t, m, string(r))
	}
	if !has("eval.run") {
		t.Errorf("gõ tìm phải ra eval.run dù ẩn ở chế độ cơ bản")
	}
	press(t, m, "esc")

	adv := newModel(t, Options{Mode: theme.Mono, Lang: "en"}, sampleData(), 160, 40)
	press(t, adv, ":")
	found := false
	for _, mt := range adv.pal.Matches() {
		found = found || mt.Item.ID == "eval.run"
	}
	if !found {
		t.Error("chế độ nâng cao: bảng lệnh trống liệt kê cả eval.run")
	}
}

// Trợ giúp: chế độ cơ bản bỏ hành động nâng cao của các màn khác; đang ở tab ẩn thì hành động của chính tab đó hiện lại.
func TestBasicHelpAndHiddenTabShowsItsOwnActions(t *testing.T) {
	titles := func(m *Model) string {
		var sb strings.Builder
		for _, g := range m.helpGroups() {
			for _, r := range g.Rows {
				sb.WriteString(r.Title + "\n")
			}
		}
		return sb.String()
	}
	m := basicModel(t, 160, 40)
	evalRun := m.cat.T("action.eval.run.title")
	tasksLint := m.cat.T("action.tasks.lint.title")
	press(t, m, "3")
	if h := titles(m); strings.Contains(h, evalRun) || strings.Contains(h, tasksLint) || !strings.Contains(h, m.cat.T("action.app.advanced.title")) {
		t.Errorf("trợ giúp cơ bản không được liệt kê hành động nâng cao và phải có phím M:\n%s", h)
	}
	press(t, m, "5") // tab ẩn đang mở: hành động của nó hiện đủ ở chân phím và trợ giúp
	if h := titles(m); !strings.Contains(h, evalRun) {
		t.Errorf("tab ẩn đang mở phải liệt kê hành động của chính nó:\n%s", h)
	}
	if keys := hintKeys(m); !keys["r"] {
		t.Errorf("tab ẩn đang mở phải hiện phím riêng ở chân phím: %v", keys)
	}
}

// Phím M đổi chế độ ngay trong phiên: thanh tab, chân phím và chỉ báo [CƠ BẢN] đổi theo.
func TestAdvancedKeyTogglesMode(t *testing.T) {
	m := basicModel(t, 160, 40)
	if out := plain(m.Render()); !strings.Contains(out, "["+m.cat.T("ui.mode.basic")+"]") {
		t.Errorf("chế độ cơ bản phải có chỉ báo ở thanh trên:\n%s", out)
	}
	press(t, m, "M")
	if m.opts.Basic || len(m.shownTabs()) != 8 {
		t.Fatalf("M phải chuyển sang nâng cao đủ tám tab: Basic=%v, %d tab", m.opts.Basic, len(m.shownTabs()))
	}
	if out := plain(m.Render()); strings.Contains(out, "["+m.cat.T("ui.mode.basic")+"]") {
		t.Errorf("nâng cao: không còn chỉ báo cơ bản:\n%s", out)
	}
	// Thông báo chuyển chế độ (chỉ đọc: không ghi nên không bị thông báo lỗi ghi đè).
	ro := newModel(t, Options{Mode: theme.Mono, Lang: "en", Basic: true, ReadOnly: true}, sampleData(), 160, 40)
	press(t, ro, "M")
	if ro.toast != ro.cat.T("ui.mode.to_advanced") {
		t.Errorf("thông báo sau M: %q", ro.toast)
	}
	press(t, m, "M")
	if !m.opts.Basic || len(m.shownTabs()) != 5 {
		t.Errorf("M lần nữa phải về cơ bản: Basic=%v, %d tab", m.opts.Basic, len(m.shownTabs()))
	}
	// Tab ẩn đang mở không biến mất khi về cơ bản.
	press(t, m, "5", "M", "M")
	if m.Screen() != actions.Eval || len(m.shownTabs()) != 6 {
		t.Errorf("đang ở tab ẩn thì tab đó phải còn ở thanh tab: %s, %d tab", m.Screen(), len(m.shownTabs()))
	}
}

// Chế độ lưu qua lần mở sau: M ghi ui.advanced vào .bint/local.yml (lớp cục bộ) và cấu hình hiệu lực đọc lại được; chỉ đọc thì không ghi.
func TestAdvancedModeIsSavedToLocalConfig(t *testing.T) {
	testutil.Isolate(t)
	asHuman(t)
	ctx := context.Background()
	root := testutil.NewRepo(t, map[string]string{"go.mod": "module demo\n", "a.go": "package a\n"})
	if _, err := bintapp.Init(ctx, bintapp.InitOptions{Dir: root, BintPath: "bint"}); err != nil {
		t.Fatal(err)
	}
	effective := func() bool {
		ws, err := bintapp.OpenWorkspace(ctx, root, false)
		if err != nil {
			t.Fatal(err)
		}
		return ws.Config.UI.Advanced
	}
	m := newModel(t, Options{Dir: root, Mode: theme.Mono, Lang: "en", Basic: true}, sampleData(), 140, 40)
	press(t, m, "M")
	if !effective() {
		t.Fatalf("sau M (nâng cao) cấu hình hiệu lực phải có ui.advanced=true")
	}
	local, _ := os.ReadFile(config.LayerPath(root, config.LayerLocal))
	if !strings.Contains(string(local), "advanced: true") {
		t.Errorf("local.yml thiếu ui.advanced: true:\n%s", local)
	}
	press(t, m, "M")
	if effective() {
		t.Errorf("sau M lần nữa (cơ bản) ui.advanced phải về false")
	}

	// Chế độ chỉ đọc: đổi trong phiên nhưng không ghi tệp.
	ro := newModel(t, Options{Dir: root, Mode: theme.Mono, Lang: "en", Basic: true, ReadOnly: true}, sampleData(), 140, 40)
	press(t, ro, "M")
	if ro.opts.Basic || effective() {
		t.Errorf("chỉ đọc: đổi được trong phiên (Basic=%v) nhưng không được ghi cấu hình (ui.advanced=%v)", ro.opts.Basic, effective())
	}
}

// Không có chỗ để lưu (repository chưa init, worktree phụ): vẫn đổi chế độ trong phiên, thông báo thường kèm ghi chú "chỉ áp dụng trong
// phiên này", không phải lỗi. Lỗi ghi thật (thư mục không phải repository git) vẫn hiện thành thông báo lỗi.
func TestAdvancedModeSaveOutcomes(t *testing.T) {
	testutil.Isolate(t)
	asHuman(t)
	ctx := context.Background()
	notInit := testutil.NewRepo(t, map[string]string{"go.mod": "module demo\n", "a.go": "package a\n"})
	main := testutil.NewRepo(t, map[string]string{"go.mod": "module demo\n", "a.go": "package a\n"})
	testutil.Git(t, main, "config", "user.name", "Rev")
	testutil.Git(t, main, "config", "user.email", "rev@example.com")
	if _, err := bintapp.Init(ctx, bintapp.InitOptions{Dir: main, BintPath: "bint"}); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "wt")
	testutil.Git(t, main, "worktree", "add", "-b", "side", linked)
	note := "this session only"
	for name, dir := range map[string]string{"repo chưa init": notInit, "worktree phụ": linked} {
		m := newModel(t, Options{Dir: dir, Mode: theme.Mono, Lang: "en", Basic: true}, sampleData(), 140, 40)
		press(t, m, "M")
		if m.opts.Basic {
			t.Errorf("%s: vẫn phải chuyển sang nâng cao trong phiên", name)
		}
		if m.toastErr || !strings.Contains(m.toast, m.cat.T("ui.mode.to_advanced")) || !strings.Contains(m.toast, note) {
			t.Errorf("%s: muốn thông báo thường kèm ghi chú phiên, nhận %q (lỗi=%v)", name, m.toast, m.toastErr)
		}
		press(t, m, "M")
		if !m.opts.Basic || m.toastErr || !strings.Contains(m.toast, m.cat.T("ui.mode.to_basic")) || !strings.Contains(m.toast, note) {
			t.Errorf("%s: chiều về cơ bản: %q (lỗi=%v, Basic=%v)", name, m.toast, m.toastErr, m.opts.Basic)
		}
	}
	if _, err := os.Stat(filepath.Join(linked, ".bint", "local.yml")); err == nil {
		t.Error("worktree phụ không được ghi local.yml")
	}

	// Lỗi ghi thật: thư mục không phải repository git.
	m := newModel(t, Options{Dir: t.TempDir(), Mode: theme.Mono, Lang: "en", Basic: true}, sampleData(), 140, 40)
	press(t, m, "M") // drive chạy lệnh ghi và đưa kết quả lỗi vào Update ngay
	if !m.toastErr || !strings.HasPrefix(m.toast, "Could not save the mode") {
		t.Errorf("lỗi ghi thật phải hiện thành toast lỗi: %q (lỗi=%v)", m.toast, m.toastErr)
	}
	if m.opts.Basic {
		t.Error("lỗi ghi không được hoàn tác việc đổi chế độ trong phiên")
	}
}

// Ảnh chụp chế độ cơ bản (mặc định của TUI thật): thanh tab năm tab và chỉ báo [CƠ BẢN], chân phím chỉ có phím hằng ngày và M; tab ẩn đang mở
// (Đánh giá) hiện tạm với chân phím đầy đủ của nó. Chế độ nâng cao đã có golden của các màn chính (giữ nguyên giao diện cũ).
func TestGoldenBasicMode(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {140, 40}} {
		for name, keys := range map[string][]string{"overview": nil, "knowledge": {"2"}, "tasks": {"3"}, "runs": {"4"}, "system": {"7"}, "eval_hidden_tab": {"5"}} {
			m := newModel(t, Options{Mode: theme.Mono, Lang: "vi", Basic: true}, sampleData(), sz[0], sz[1])
			press(t, m, keys...)
			checkGolden(t, "basic_"+name+"_"+itoa(sz[0])+"x"+itoa(sz[1])+"_vi.txt", plain(m.Render())+"\n")
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// Bấm chuột vào tab ở chế độ cơ bản dùng đúng tab theo tên (vùng bấm đánh số theo vị trí trên thanh tab, không theo chỉ số trong Screens),
// kể cả khi đang mở tab ẩn (Đánh giá): bấm "Hệ thống" hay "Lượt chạy" khi đó vẫn tới đúng màn.
func TestBasicTabBarMouseClicks(t *testing.T) {
	m := newModel(t, Options{Mode: theme.Mono, Lang: "vi", Basic: true}, sampleData(), 160, 40)
	for _, c := range []struct {
		click string
		want  actions.Screen
	}{{"Hệ thống", actions.System}, {"Lượt chạy", actions.Runs}, {"Tri thức", actions.Knowledge}, {"Tác vụ", actions.Tasks}, {"Tổng quan", actions.Overview}} {
		clickText(t, m, c.click)
		if m.Screen() != c.want {
			t.Errorf("bấm tab %q phải tới %s, nhận %s", c.click, c.want, m.Screen())
		}
	}
	// Đang ở tab ẩn: tab đó nằm giữa thanh tab (vị trí 5 trong 6 tab), các tab cơ bản sau nó lệch vị trí so với chỉ số Screens.
	for _, c := range []struct {
		click string
		want  actions.Screen
	}{{"Hệ thống", actions.System}, {"Lượt chạy", actions.Runs}, {"Tác vụ", actions.Tasks}} {
		press(t, m, "5")
		if m.Screen() != actions.Eval {
			t.Fatalf("phím 5 phải mở Đánh giá, nhận %s", m.Screen())
		}
		clickText(t, m, c.click)
		if m.Screen() != c.want {
			t.Errorf("đang ở tab ẩn, bấm tab %q phải tới %s, nhận %s", c.click, c.want, m.Screen())
		}
		if bar := tabBar(m); strings.Contains(bar, "Đánh giá") {
			t.Errorf("rời tab ẩn thì nó phải biến khỏi thanh tab:\n%s", bar)
		}
	}
}

// Ở chế độ cơ bản, chữ M hoa gõ vào ô nhập (ô lọc Tác vụ, biểu mẫu thêm tri thức) là chữ, không đổi chế độ: màn hình đang nhận phím
// (Capturing) được xử lý trước phím toàn cục.
func TestUppercaseMTypesIntoInputsInsteadOfTogglingMode(t *testing.T) {
	m := basicModel(t, 160, 40)
	press(t, m, "3", "/")
	if !m.tk.Capturing() {
		t.Fatalf("phím / phải mở ô lọc Tác vụ:\n%s", plain(m.Render()))
	}
	press(t, m, "M")
	if !m.opts.Basic {
		t.Fatal("gõ M vào ô lọc không được đổi chế độ")
	}
	if out := plain(m.Render()); !strings.Contains(out, "M▏") && !strings.Contains(out, "M ") {
		t.Errorf("chữ M phải vào ô lọc:\n%s", out)
	}
	press(t, m, "esc")

	press(t, m, "2", "n")
	if !m.kn.Capturing() {
		t.Fatalf("phím n phải mở biểu mẫu thêm tri thức:\n%s", plain(m.Render()))
	}
	press(t, m, "tab", "M") // ô đầu là nút chọn loại; sang ô Tiêu đề rồi gõ
	if !m.opts.Basic {
		t.Fatal("gõ M vào biểu mẫu không được đổi chế độ")
	}
	if out := plain(m.Render()); !strings.Contains(out, "Title        M") {
		t.Errorf("chữ M phải vào ô của biểu mẫu:\n%s", out)
	}
}
