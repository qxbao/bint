package app

import (
	"context"
	"errors"
	"sync"

	tea "charm.land/bubbletea/v2"

	bintapp "bint/internal/app"
	"bint/internal/tui/actions"
)

// Chế độ cơ bản / nâng cao (Options.Basic, phím M, actions/basic.go). Cơ bản chỉ ẩn khỏi danh sách: thanh tab, chân phím, trợ giúp và bảng lệnh
// khi chưa gõ tìm. Phím tắt của phần ẩn (kể cả phím 5, 6, 8 mở tab ẩn) vẫn chạy, bảng lệnh vẫn tìm ra mọi hành động, và tab ẩn đang mở hiện
// tạm ở thanh tab cùng hành động của chính nó.

// modeSavedMsg là kết quả ghi ui.advanced. sessionOnly: không có chỗ để ghi (worktree phụ, repository chưa init): chế độ chỉ áp dụng trong phiên
// này, báo bằng thông báo thường chứ không phải lỗi. err: lỗi ghi thật, hiện thành thông báo lỗi.
type modeSavedMsg struct {
	err         error
	sessionOnly bool
}

// modeSaver tuần tự hoá việc ghi ui.advanced: mỗi lệnh ghi giá trị MỚI NHẤT người dùng chọn, nên bấm M liên tiếp không để lại giá trị cũ.
type modeSaver struct {
	mu   sync.Mutex
	want bool // ui.advanced mong muốn; đọc/ghi dưới mu
}

func (s *modeSaver) set(advanced bool) {
	s.mu.Lock()
	s.want = advanced
	s.mu.Unlock()
}

func (s *modeSaver) write(ctx context.Context, dir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := bintapp.SetUIAdvanced(ctx, dir, s.want)
	return err
}

// tabShown cho biết tab i hiện ở thanh tab: mọi tab ở chế độ nâng cao; chế độ cơ bản chỉ tab cơ bản và tab đang mở.
func (m *Model) tabShown(i int) bool {
	return !m.opts.Basic || i == m.tab || m.reg.BasicTab(actions.Screens[i])
}

// shownTabs là chỉ số (trong actions.Screens) của các tab hiện ở thanh tab, theo thứ tự.
func (m *Model) shownTabs() []int {
	var out []int
	for i := range actions.Screens {
		if m.tabShown(i) {
			out = append(out, i)
		}
	}
	return out
}

// stepTab trả chỉ số tab kế (d = 1) hoặc trước (d = -1) trong các tab cơ bản khi ở chế độ cơ bản, vòng quanh; xuất phát từ một tab ẩn thì
// tới tab cơ bản gần nhất theo chiều đó.
func (m *Model) stepTab(d int) int {
	n := len(actions.Screens)
	for k := 1; k <= n; k++ {
		i := ((m.tab+d*k)%n + n) % n
		if !m.opts.Basic || m.reg.BasicTab(actions.Screens[i]) {
			return i
		}
	}
	return m.tab
}

// listed cho biết hành động được liệt kê (chân phím, trợ giúp, bảng lệnh khi chưa gõ tìm) ở chế độ hiện tại. Đang ở một tab ẩn (mở bằng phím)
// thì hành động của chính màn đó cũng được liệt kê: người dùng đã chủ động vào đó, ẩn phím của nó chỉ làm màn hình khó dùng.
func (m *Model) listed(a actions.Action) bool {
	if a.Listed(m.mode()) {
		return true
	}
	return a.Screen != actions.Global && a.Screen == m.Screen() && !m.reg.BasicTab(a.Screen)
}

// actionShown là ui.Env.Allowed: chân phím trong khung của màn hình hiện hành động id khi dùng được (chỉ đọc, phiên agent) và, ở chế độ cơ bản,
// không phải phím nâng cao đã bị bỏ khỏi chân phím chính (hành động Footer không Basic: vd. S quét, I nạp ở Lượt chạy). Phím riêng của thẻ phụ
// (Footer = false) vẫn hiện: người dùng đã chủ động vào thẻ đó, giấu phím của nó chỉ làm họ kẹt giữa chừng.
func (m *Model) actionShown(id string) bool {
	if !m.actionAllowed(id) {
		return false
	}
	a, ok := m.reg.ByID(id)
	return !ok || !a.Footer || m.listed(a)
}

// modeToast là thông báo của chế độ hiện tại; note: ghi chú nhẹ nối sau (rỗng = không).
func (m *Model) modeToast(note bool) string {
	key := "ui.mode.to_advanced"
	if m.opts.Basic {
		key = "ui.mode.to_basic"
	}
	s := m.cat.T(key)
	if note {
		s += " " + m.cat.T("ui.mode.session_only")
	}
	return s
}

// toggleMode đổi giữa cơ bản và nâng cao, báo bằng thông báo và lưu ui.advanced vào .bint/local.yml (không ghi ở chế độ chỉ đọc hay phiên agent).
func (m *Model) toggleMode() tea.Cmd {
	m.opts.Basic = !m.opts.Basic
	m.setToast(m.modeToast(false), false)
	if m.opts.ReadOnly || m.opts.Agent {
		return nil
	}
	m.modeSave.set(!m.opts.Basic)
	ctx, dir, s := context.Background(), m.opts.Dir, m.modeSave
	return func() tea.Msg {
		err := s.write(ctx, dir)
		var linked bintapp.LinkedWorktreeError
		if errors.As(err, &linked) || errors.Is(err, bintapp.ErrNotInitialized) {
			return modeSavedMsg{sessionOnly: true}
		}
		return modeSavedMsg{err: err}
	}
}
