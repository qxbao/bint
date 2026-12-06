// Package overview là màn Tổng quan: trạng thái repository (status), hộp thư "Việc cần bạn", kết quả
// doctor rút gọn. Đây là màn mẫu để chủ dự án duyệt phong cách trước khi làm các màn khác.
package overview

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"bint/internal/app"
	"bint/internal/i18n"
	"bint/internal/knowledge"
	"bint/internal/runlog"
	"bint/internal/tui/actions"
	"bint/internal/tui/components/frame"
	"bint/internal/tui/components/list"
	"bint/internal/tui/components/logo"
	"bint/internal/tui/components/meter"
	"bint/internal/tui/components/text"
	"bint/internal/tui/components/zone"
	"bint/internal/tui/theme"
	"bint/internal/tui/ui"
)

// Data là dữ liệu của màn Tổng quan.
type Data struct {
	Status *app.StatusReport // nil nếu chưa init
	// Doctor là báo cáo doctor đầy đủ (để đếm); Pending là mọi việc đang chờ người (hộp thư).
	Doctor  *app.DoctorReport
	Pending *app.PendingWorkReport
	// Candidates là số mục tri thức chờ duyệt (candidate + stale): số trên tab Tri thức.
	Candidates int
	// NotInit: repository chưa `bint init` (hiện màn khởi tạo thay cho bảng điều khiển).
	NotInit bool
	// Binary và Revision là bản Bint đang chạy (mô hình gốc điền sau khi nạp: tầng nạp không biết phiên bản binary);
	// LockVersion là bint_version trong core.lock; ConfigOutdated: cấu hình theo mẫu cũ (ConfigAdded là các khoá còn thiếu).
	Binary, Revision string
	LockVersion      string
	ConfigOutdated   bool
	ConfigAdded      []string
	// DoctorPending: Doctor đang chạy ở nền (LoadFast); hộp thư và tóm tắt Doctor bổ sung khi DoctorMsg về.
	DoctorPending bool
}

// LockMismatch: core.lock ghi phiên bản khác binary đang chạy (skill xuất bản bằng bản Bint khác → bint sync).
func (d Data) LockMismatch() bool {
	return d.Binary != "" && d.LockVersion != "" && d.LockVersion != d.Binary
}

// Inbox là một dòng của hộp thư "Việc cần bạn".
type Inbox struct {
	Level  string // "info" | "warn" | "fail"
	Key    string // khoá i18n
	Count  int
	Detail string
	Target actions.Screen
	// Filter: bộ lọc đặt sẵn ở màn Tri thức (chỉ với Target = Knowledge).
	Filter *knowledge.Filter
	// TaskID: tác vụ cần chọn ở màn Tác vụ (chỉ với Target = Tasks và dòng của một tác vụ).
	TaskID string
	// ProposalID: đề xuất cần chọn ở màn Tiến hoá (chỉ với Target = Evolve và dòng của một đề xuất).
	ProposalID string
	// EvalCaseID: ứng viên đánh giá cần chọn ở màn Đánh giá (chỉ với Target = Eval và dòng của một ứng viên).
	EvalCaseID string
	// ComponentID/ComponentKind: thành phần harness candidate cần mở ở màn Hệ thống (dòng của một thành phần).
	ComponentID, ComponentKind string
	// SystemTab: thẻ con của màn Hệ thống cần mở (vd. "doctor" cho dòng cảnh báo doctor).
	SystemTab string
	// ConfigUpgrade: mở thẳng hộp nâng cấu hình (dòng doctor báo cấu hình theo mẫu cũ).
	ConfigUpgrade bool
	// Commands là lệnh CLI xử lý từng việc của dòng.
	Commands []string
}

// shortID rút ID dài thành 10 ký tự cuối (phần phân biệt của ULID); ID ngắn hơn giữ nguyên.
func shortID(id string) string {
	if r := []rune(id); len(r) > 10 {
		return string(r[len(r)-10:])
	}
	return id
}

// sourceTarget là tab xử lý lỗi đọc của từng nguồn.
var sourceTarget = map[string]actions.Screen{
	app.PendingSrcKnowledge: actions.Knowledge, app.PendingSrcComponents: actions.System, app.PendingSrcTasks: actions.Tasks,
	app.PendingSrcProposals: actions.Evolve, app.PendingSrcEval: actions.Eval, app.PendingSrcDoctor: actions.System,
}

// Inbox dựng danh sách việc cần người xử lý từ các nguồn của mục 4.3.1, xếp theo mức nghiêm trọng (lỗi, cảnh
// báo, thông tin; cùng mức giữ thứ tự nguồn). Mỗi loại có từ 2 mục thành một dòng có số đếm (điều hướng tới
// màn đích để chọn mục cụ thể); loại chỉ có một mục giữ dòng chi tiết.
func (d Data) Inbox() []Inbox {
	p := d.Pending
	if p == nil {
		return nil
	}
	var out []Inbox
	pend := []string{knowledge.StatusCandidate, knowledge.StatusStale}

	// Tri thức: lỗi thời (✗), dời dòng (!), chờ duyệt (◌).
	if p.KnowledgeStale > 0 {
		out = append(out, Inbox{Level: "fail", Key: "overview.inbox.knowledge_stale", Count: p.KnowledgeStale, Target: actions.Knowledge,
			Commands: []string{"bint knowledge verify"}})
	}
	if p.KnowledgeRelocated > 0 {
		out = append(out, Inbox{Level: "warn", Key: "overview.inbox.knowledge_relocated", Count: p.KnowledgeRelocated, Target: actions.Knowledge,
			Commands: []string{"bint knowledge verify --apply"}})
	}
	if p.KnowledgeOutdatedProposed > 0 {
		out = append(out, Inbox{Level: "warn", Key: "overview.inbox.knowledge_outdated_proposed", Count: p.KnowledgeOutdatedProposed, Target: actions.Knowledge,
			Commands: []string{"bint knowledge verdicts"}})
	}
	kRows := len(p.KnowledgeBatches)
	if p.KnowledgeOther > 0 {
		kRows++
	}
	if kRows >= 2 {
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.knowledge_many", Count: p.KnowledgeTotal(), Target: actions.Knowledge,
			Filter: &knowledge.Filter{Statuses: pend}})
	} else {
		for _, b := range p.KnowledgeBatches {
			out = append(out, Inbox{Level: "info", Key: "overview.inbox.batch", Count: b.Count(), Detail: b.Tag, Target: actions.Knowledge,
				Filter: &knowledge.Filter{Statuses: pend, Batch: b.Tag}})
		}
		if p.KnowledgeOther > 0 {
			out = append(out, Inbox{Level: "info", Key: "overview.inbox.knowledge", Count: p.KnowledgeOther, Target: actions.Knowledge,
				Filter: &knowledge.Filter{Statuses: pend, NoBatch: true}})
		}
	}

	// Thành phần harness candidate.
	if n := len(p.Components); n >= 2 {
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.components_many", Count: n, Target: actions.System,
			SystemTab: "components", Commands: []string{"bint harness component list --status candidate"}})
	} else if n == 1 {
		c := p.Components[0]
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.component", Detail: strings.TrimSpace(c.Kind + " " + c.ID), Target: actions.System,
			ComponentID: c.ID, ComponentKind: c.Kind, Commands: []string{"bint harness component approve " + c.ID}})
	}

	// Tác vụ blocked.
	if n := len(p.BlockedTasks); n >= 2 {
		out = append(out, Inbox{Level: "warn", Key: "overview.inbox.tasks_many", Count: n, Target: actions.Tasks, Commands: []string{"bint task list"}})
	} else if n == 1 {
		t := p.BlockedTasks[0]
		detail := t.Goal
		if detail == "" {
			detail = t.ID
		}
		out = append(out, Inbox{Level: "warn", Key: "overview.inbox.task", Detail: detail, Target: actions.Tasks, TaskID: t.ID,
			Commands: []string{"bint task show " + t.ID}})
	}

	// Đề xuất tiến hoá.
	if n := len(p.Proposals); n >= 2 {
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.proposals_many", Count: n, Target: actions.Evolve, Commands: []string{"bint evolve list"}})
	} else if n == 1 {
		e := p.Proposals[0]
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.proposal", Detail: strings.TrimSpace(e.Action + " " + shortID(e.ID)), Target: actions.Evolve,
			ProposalID: e.ID, Commands: []string{"bint evolve show " + e.ID}})
	}

	// Ứng viên đánh giá.
	if n := len(p.EvalCandidates); n >= 2 {
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.eval_many", Count: n, Target: actions.Eval, Commands: []string{"bint eval list"}})
	} else if n == 1 {
		id := p.EvalCandidates[0]
		out = append(out, Inbox{Level: "info", Key: "overview.inbox.eval", Detail: shortID(id), Target: actions.Eval, EvalCaseID: id,
			Commands: []string{"bint eval show " + id}})
	}

	if d.LockMismatch() {
		out = append(out, Inbox{Level: "warn", Key: "overview.inbox.version_skew", Detail: d.LockVersion + " ≠ " + d.Binary, Target: actions.System,
			SystemTab: "skills", Commands: []string{"bint sync"}})
	}

	// Doctor: cấu hình mẫu cũ giữ riêng (có hành động riêng); lỗi và cảnh báo còn lại gộp theo mức khi từ 2 mục.
	var dFail, dWarn []app.Check
	for _, c := range p.Doctor {
		if c.Name == app.CheckConfigTemplate {
			in := Inbox{Level: "warn", Key: "overview.inbox.doctor_warn", Detail: c.Name + ": " + c.Detail, Target: actions.System, ConfigUpgrade: true,
				Commands: []string{"bint doctor"}}
			if c.Level == app.LevelFail {
				in.Level, in.Key = "fail", "overview.inbox.doctor_fail"
			}
			if strings.Contains(c.Detail, "init --update") {
				in.Commands = append(in.Commands, "bint init --update")
			}
			out = append(out, in)
			continue
		}
		if c.Level == app.LevelFail {
			dFail = append(dFail, c)
		} else {
			dWarn = append(dWarn, c)
		}
	}
	doctorRows := func(cs []app.Check, level, key, manyKey string) {
		switch {
		case len(cs) >= 2:
			out = append(out, Inbox{Level: level, Key: manyKey, Count: len(cs), Target: actions.System, SystemTab: "doctor", Commands: []string{"bint doctor"}})
		case len(cs) == 1:
			c := cs[0]
			in := Inbox{Level: level, Key: key, Detail: c.Name + ": " + c.Detail, Target: actions.System, SystemTab: "doctor", Commands: []string{"bint doctor"}}
			if strings.Contains(c.Detail, "init --update") {
				in.Commands = append(in.Commands, "bint init --update")
			}
			out = append(out, in)
		}
	}
	doctorRows(dFail, "fail", "overview.inbox.doctor_fail", "overview.inbox.doctor_fail_many")
	doctorRows(dWarn, "warn", "overview.inbox.doctor_warn", "overview.inbox.doctor_warn_many")

	for _, e := range p.Errors {
		out = append(out, Inbox{Level: "fail", Key: "overview.inbox.source_error", Detail: e.Source + ": " + e.Err.Error(),
			Target: sourceTarget[e.Source], Commands: []string{"bint doctor"}})
	}
	rank := map[string]int{"fail": 0, "warn": 1, "info": 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] < rank[out[j].Level] })
	return out
}

// LoadedMsg là kết quả nạp dữ liệu.
type LoadedMsg struct {
	Data Data
	Err  error
	// Soft: lần nạp do thăm dò dữ liệu tự kích hoạt; lỗi không được thay dữ liệu đang hiện bằng trang lỗi.
	Soft bool
}

// Load đọc dữ liệu của Tổng quan ở repository chứa dir. Repository chưa init cho Data.NotInit = true
// (không phải lỗi). Chạy ngoài vòng Update (trong tea.Cmd).
func Load(ctx context.Context, dir string) (Data, error) { return load(ctx, dir, true, false) }

// LoadNoIngest như Load nhưng không nạp spool vào cơ sở dữ liệu (chế độ chỉ đọc, mục 7.4).
func LoadNoIngest(ctx context.Context, dir string) (Data, error) { return load(ctx, dir, false, false) }

// LoadFast như Load nhưng chưa chạy Doctor (nguồn chậm nhất): Data.DoctorPending = true; mô hình gốc chạy LoadDoctor song song và
// gửi DoctorMsg để bổ sung. ingest=false: không nạp spool (chế độ chỉ đọc).
func LoadFast(ingest bool) func(ctx context.Context, dir string) (Data, error) {
	return func(ctx context.Context, dir string) (Data, error) { return load(ctx, dir, ingest, true) }
}

// DoctorMsg mang báo cáo doctor chạy ở nền (sau LoadFast).
type DoctorMsg struct{ Report *app.DoctorReport }

// LoadDoctor chạy doctor ở nền cho Tổng quan.
func LoadDoctor(ctx context.Context, dir string) tea.Cmd {
	return func() tea.Msg { return DoctorMsg{Report: app.Doctor(ctx, dir)} }
}

func load(ctx context.Context, dir string, ingest, noDoctor bool) (Data, error) {
	var d Data
	status := app.Status
	if !ingest {
		status = app.StatusNoIngest
	}
	st, err := status(ctx, dir)
	switch {
	case errors.Is(err, app.ErrNotInitialized):
		d.NotInit = true
		d.Doctor = app.Doctor(ctx, dir)
		return d, nil
	case err != nil:
		d.Doctor = app.Doctor(ctx, dir)
		return d, err
	}
	d.Status = st
	// Hộp thư đọc sáu nguồn, mỗi nguồn lỗi riêng; chỉ lỗi mở repository mới làm hỏng cả lần nạp.
	p, err := app.PendingWorkWith(ctx, dir, app.PendingOptions{NoDoctor: noDoctor})
	switch {
	case errors.Is(err, app.ErrNotInitialized):
		d.NotInit, d.Status = true, nil
		return d, nil
	case err != nil:
		return d, err
	}
	d.Pending, d.Doctor, d.DoctorPending = p, p.DoctorAll, noDoctor
	d.Candidates = p.KnowledgeTotal()
	if vs, err := app.VersionInfo(ctx, dir, ""); err == nil {
		d.LockVersion, d.ConfigOutdated, d.ConfigAdded = vs.LockVersion, vs.ConfigOutdated, vs.ConfigAdded
	}
	return d, nil
}

// LoadCmd là tea.Cmd nạp dữ liệu.
func LoadCmd(ctx context.Context, dir string) tea.Cmd {
	return func() tea.Msg {
		d, err := Load(ctx, dir)
		return LoadedMsg{Data: d, Err: err}
	}
}

// NavMsg yêu cầu chuyển sang một tab; Filter (nếu có) là bộ lọc đặt sẵn cho màn Tri thức, TaskID là tác vụ cần
// chọn ở màn Tác vụ, ProposalID là đề xuất cần chọn ở màn Tiến hoá, EvalCaseID là ứng viên cần chọn ở màn Đánh giá.
type NavMsg struct {
	Screen     actions.Screen
	Filter     *knowledge.Filter
	TaskID     string
	ProposalID string
	EvalCaseID string
	// ComponentID/ComponentKind là thành phần cần chọn ở màn Hệ thống; SystemTab là thẻ con cần mở.
	ComponentID, ComponentKind string
	SystemTab                  string
	// KnowledgeSub: thẻ phụ của màn Tri thức cần mở (tên thẻ, ví dụ "import").
	KnowledgeSub string
	// ConfigUpgrade: mở hộp nâng cấu hình của màn Hệ thống.
	ConfigUpgrade bool
	// ConfigEdit: mở luồng sửa cấu hình (system.config_edit) của màn Hệ thống; màn MCP gửi khi người dùng bấm sửa cấu hình quyền.
	ConfigEdit bool
}

// Model là trạng thái màn Tổng quan.
type Model struct {
	Data    Data
	Loaded  bool
	Loading bool
	Err     error
	Cursor  int // dòng đang chọn trong hộp thư
	// doctor là báo cáo doctor gần nhất (DoctorMsg): lần nạp nhanh sau dùng tạm tới khi doctor mới về.
	doctor *app.DoctorReport
}

// Update xử lý thông điệp của màn hình.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case LoadedMsg:
		m.Loading = false
		if msg.Soft && msg.Err != nil && m.Loaded {
			break // nạp nền lỗi: giữ dữ liệu đang hiện (như các màn chuyên biệt)
		}
		m.Err = msg.Err
		if msg.Err == nil {
			m.Data, m.Loaded = msg.Data, true
			if m.Data.DoctorPending && m.doctor != nil { // doctor của lần trước dùng tạm (không làm hộp thư nhấp nháy)
				m.attachDoctor(m.doctor, true)
			}
			m.Cursor = min(m.Cursor, max(len(m.Data.Inbox())-1, 0))
		}
	case DoctorMsg:
		m.doctor = msg.Report
		if m.Loaded {
			m.attachDoctor(msg.Report, false)
			m.Cursor = min(m.Cursor, max(len(m.Data.Inbox())-1, 0))
		}
	case tea.KeyPressMsg:
		n := len(m.Data.Inbox())
		switch msg.String() {
		case "j", "down":
			if n > 0 {
				m.Cursor = (m.Cursor + 1) % n
			}
		case "k", "up":
			if n > 0 {
				m.Cursor = (m.Cursor - 1 + n) % n
			}
		case "enter":
			if in := m.Data.Inbox(); m.Cursor < len(in) {
				cur := in[m.Cursor]
				nav := NavMsg{Screen: cur.Target, Filter: cur.Filter, TaskID: cur.TaskID, ProposalID: cur.ProposalID, EvalCaseID: cur.EvalCaseID,
					ComponentID: cur.ComponentID, ComponentKind: cur.ComponentKind, SystemTab: cur.SystemTab, ConfigUpgrade: cur.ConfigUpgrade}
				return m, func() tea.Msg { return nav }
			}
		}
	}
	return m, nil
}

// View vẽ nội dung màn hình trong vùng env.W × env.H (không gồm khung ngoài).
func (m Model) View(env ui.Env) string {
	th := env.Th
	switch {
	case m.Err != nil:
		return strings.Join([]string{
			"", th.S(theme.Err, "✗ ") + env.T("overview.error"),
			strings.Join(text.WrapHang(m.Err.Error(), max(env.W-4, 10), "  ", "  "), "\n"),
			"", th.S(theme.Muted, env.T("overview.error.hint")),
		}, "\n")
	case !m.Loaded:
		return "\n  " + th.S(theme.Accent, env.Spin) + " " + th.S(theme.Muted, env.T("ui.loading"))
	}
	out, windowed := m.body(env, true)
	if len(out) > env.H || windowed { // thiếu chỗ (cửa sổ thấp) hoặc hộp thư bị cuộn: bỏ chữ "bint." và khẩu hiệu trang trí để nhường chỗ cho thông tin và hộp thư
		out, _ = m.body(env, false)
	}
	if len(out) > env.H {
		out = out[:env.H]
	}
	return strings.Join(centerVertically(out, env.H), "\n")
}

// centerVertically đặt khối lines vào giữa chiều cao h khi còn thừa nhiều chỗ (từ minSpare dòng); thừa ít thì chỉ chừa một dòng trống
// dưới thanh tab.
func centerVertically(lines []string, h int) []string {
	const minSpare = 4
	spare := h - len(lines)
	switch {
	case spare >= minSpare:
		return append(make([]string, spare/2), lines...)
	case spare > 0:
		return append([]string{""}, lines...)
	}
	return lines
}

// body dựng các dòng của màn Tổng quan; decor = có chữ "bint." (hoặc logo) và khẩu hiệu ở đầu.
func (m Model) body(env ui.Env, decor bool) (lines []string, windowed bool) {
	th := env.Th

	add := func(l ...string) { lines = append(lines, l...) }
	center := func(l []string) []string {
		out := make([]string, len(l))
		for i, s := range l {
			out[i] = text.Center(s, env.W)
		}
		return out
	}

	// Logo (nếu đủ chỗ) và khẩu hiệu.
	if decor {
		if logo.Fits(env.W, env.H+2) { // đủ cao (tính cả thanh tab và chân phím): logo điểm ảnh và khẩu hiệu
			add(center(logo.Render(th, true))...)
			add("") // logo và khẩu hiệu cách một dòng
			add(text.Center(th.S(theme.Muted, env.T("app.tagline")), env.W))
		} else { // thấp hơn: một dòng "bint.  khẩu hiệu"
			add(text.Center(strings.Join(logo.Render(th, false), "")+th.S(theme.Muted, "  "+env.T("app.tagline")), env.W))
		}
		add("")
	}

	// Hộp thông tin đặt giữa, rộng theo nội dung.
	add(center(m.infoBox(env))...)
	add("")

	// Hộp thư "Việc cần bạn": cửa sổ cuộn quanh dòng đang chọn khi nhiều hơn chỗ trống (còn chỗ cho dòng doctor).
	inbox := m.Data.Inbox()
	head := th.Bold(env.T("overview.inbox.title"))
	if len(inbox) > 0 {
		head += th.S(theme.Key, fmt.Sprintf(" (%d)", len(inbox)))
	}
	add(" " + head)
	if len(inbox) == 0 {
		add("  " + th.S(theme.OK, "✓ ") + th.S(theme.Muted, env.T("overview.inbox.empty")))
	}
	// Hàng đang chọn bị rút gọn (có …) thì hiện nguyên văn ngắt dòng ngay dưới danh sách (tối đa 3 dòng), để không mất nội dung.
	var fullLines []string
	if m.Cursor < len(inbox) {
		in := inbox[m.Cursor]
		b := env.N(in.Key, in.Count, map[string]any{"detail": env.Rewriter().Rewrite(in.Detail)})
		if text.Width(b) > max(env.W-4-text.Width("→ "+env.T("tab."+string(in.Target)))-2, 8) {
			fullLines = text.Wrap(b, max(env.W-6, 10))
			if len(fullLines) > 3 {
				fullLines = append(fullLines[:2], text.Truncate(fullLines[2]+"…", max(env.W-6, 10)))
			}
		}
	}
	room := max(env.H-len(lines)-3-len(fullLines), map[bool]int{true: 3, false: 2}[decor]) // chừa dòng trống, dòng doctor, một dòng báo "còn n dòng" và nguyên văn hàng đang chọn
	from := 0
	if len(inbox) > room {
		from = max(0, min(m.Cursor-room/2, len(inbox)-room))
	}
	to := min(from+room, len(inbox))
	for i := from; i < to; i++ {
		in := inbox[i]
		icon, role := "◌", theme.Accent
		switch in.Level {
		case "warn":
			icon, role = "!", theme.Warn
		case "fail":
			icon, role = "✗", theme.Err
		}
		body := env.N(in.Key, in.Count, map[string]any{"detail": env.Rewriter().Rewrite(in.Detail)})
		right := "→ " + env.T("tab."+string(in.Target))
		avail := env.W - 4 - text.Width(right) - 2
		body = text.Truncate(body, max(avail, 8))
		gap := strings.Repeat(" ", max(env.W-4-text.Width(body)-text.Width(right), 1))
		row := "  " + th.S(role, icon) + " " + body + gap + th.S(theme.Muted, right)
		if i == m.Cursor {
			row = "▸ " + th.S(role, icon) + " " + th.Selected(body) + gap + th.S(theme.Muted, right)
		}
		// Hàng bấm được (cả dòng) và nằm trong khung "inbox" để bánh xe cuộn đúng hộp thư.
		add(zone.Mark("p:inbox", zone.Mark(list.RowZone(i), text.Pad(row, env.W))))
	}
	for _, l := range fullLines {
		add("    " + th.S(theme.Muted, l))
	}
	if len(inbox) > to-from {
		add("  " + th.S(theme.Muted, env.T("overview.inbox.window", map[string]any{"from": from + 1, "to": to, "total": len(inbox)})))
	}
	add("")

	// Doctor rút gọn: chỉ số đếm. Mọi cảnh báo/lỗi doctor đã nằm trong hộp thư ở trên (Inbox), nên không
	// liệt kê lại chi tiết ở đây.
	add(" " + th.Bold(env.T("overview.doctor.title")) + "  " + m.doctorSummary(env))
	return lines, len(inbox) > to-from
}

// attachDoctor gắn báo cáo doctor d vào dữ liệu đang hiện; pending: vẫn còn lượt doctor mới đang chạy.
func (m *Model) attachDoctor(d *app.DoctorReport, pending bool) {
	if m.Data.Pending != nil {
		m.Data.Pending.SetDoctor(d)
	}
	m.Data.Doctor, m.Data.DoctorPending = d, pending
}

func (m Model) doctorSummary(env ui.Env) string {
	th := env.Th
	var ok, warn, fail int
	if m.Data.Doctor != nil {
		for _, c := range m.Data.Doctor.Checks {
			switch c.Level {
			case app.LevelOK, app.LevelInfo:
				ok++
			case app.LevelWarn:
				warn++
			case app.LevelFail:
				fail++
			}
		}
	}
	out := th.S(theme.OK, fmt.Sprintf("✓ %d", ok)) + "  " + th.S(theme.Warn, fmt.Sprintf("! %d", warn)) + "  " + th.S(theme.Err, fmt.Sprintf("✗ %d", fail))
	if m.Data.DoctorPending {
		if m.Data.Doctor == nil {
			return th.S(theme.Muted, env.T("overview.doctor.checking"))
		}
		out += th.S(theme.Muted, "  "+env.T("overview.doctor.checking"))
	}
	return out
}

// infoBox là hộp thông tin repository, rộng vừa nội dung.
func (m Model) infoBox(env ui.Env) []string {
	th := env.Th
	st := m.Data.Status
	if st == nil {
		return nil
	}
	rows := [][2]string{
		{env.T("overview.repo"), ""},
		{env.T("overview.state"), ""},
		{env.T("overview.harness"), strings.Join(st.Harnesses, ", ")},
		{env.T("overview.schema"), fmt.Sprintf("v%d", st.Schema)},
		{env.T("overview.runs"), ""},
		{env.T("overview.activity"), ""},
		{env.T("overview.knowledge"), ""},
	}
	lw := 0
	for _, r := range rows {
		lw = max(lw, text.Width(r[0]))
	}
	// Đường dẫn rút gọn (~, bỏ phần đầu bằng …) để hộp không tràn ngang: khung rộng tối đa W-2, trừ
	// viền + đệm (4) và cột nhãn cùng hai ô đệm.
	pathW := max(env.W-2-4-lw-2, 12)
	rows[0][1] = text.Path(st.Repo, pathW)
	rows[1][1] = text.Path(st.StateDir, pathW)
	// Giá trị dài (như thống kê lượt chạy) ngắt dòng thay vì bị cắt: dòng tiếp thụt theo cột giá trị.
	vw := max(env.W-2-4-lw-2, 12)
	rows[4][1] = runsLine(env, st.TotalRuns, st.Runs, vw)
	rows[5][1] = activityLine(env, st.Daily)
	rows[6][1] = m.knowledgeLine(env)
	var body []string
	roomy := env.H >= 30 // đủ cao: tách nhóm "nơi chứa" (thư mục…schema) và nhóm "hoạt động" (lượt chạy…tri thức) bằng một dòng trống
	for ri, r := range rows {
		if ri == 4 && roomy {
			body = append(body, "")
		}
		vals := text.WrapHang(r[1], vw, "", "")
		if len(vals) == 0 {
			vals = []string{""}
		}
		for i, v := range vals {
			label := strings.Repeat(" ", lw)
			if i == 0 {
				label = th.S(theme.Accent, text.Pad(r[0], lw))
			}
			body = append(body, label+"  "+v)
		}
	}
	// Phiên bản binary, mẫu cấu hình và core.lock nằm trên viền dưới của hộp (không thêm dòng khi vừa: cửa sổ 80×24 còn đủ chỗ cho hộp
	// thư). Không vừa thì phần thừa chuyển thành dòng trong hộp (core.lock trước, rồi mẫu cấu hình, rồi phiên bản) thay vì bị cắt.
	ver, tpl, lock := m.versionText(th, env), m.templateOnly(th, env), m.lockText(th, env)
	room := max(env.W-2, 20) - 4
	mk := func(parts ...string) string {
		if len(parts) == 0 {
			return ""
		}
		return " " + strings.Join(parts, th.S(theme.Muted, " · ")) + " "
	}
	verSeg, tplSeg, lockSeg := env.T("overview.version")+" "+ver, tpl, th.S(theme.Muted, "core.lock ")+lock
	foot := mk(verSeg, tplSeg, lockSeg)
	switch {
	case text.Width(foot) <= room:
	case text.Width(mk(verSeg, tplSeg)) <= room:
		foot = mk(verSeg, tplSeg)
		body = append(body, th.S(theme.Accent, "core.lock")+"  "+lock)
	case text.Width(mk(verSeg)) <= room:
		foot = mk(verSeg)
		body = append(body, th.S(theme.Accent, env.T("overview.template.label"))+"  "+tpl, th.S(theme.Accent, "core.lock")+"  "+lock)
	default:
		foot = ""
		body = append(body, th.S(theme.Accent, env.T("overview.version"))+"  "+ver, th.S(theme.Accent, env.T("overview.template.label"))+"  "+tpl,
			th.S(theme.Accent, "core.lock")+"  "+lock)
	}
	cw := text.MaxWidth(body)
	w := min(max(cw+4, text.Width(foot)+4), max(env.W-2, 20))
	h := len(body) + 2
	return strings.Split(frame.Box{Title: env.T("overview.info.title"), TitleAt: frame.Left, Bottom: foot, BottomAt: frame.Left}.Render(th, w, h, strings.Join(body, "\n")), "\n")
}

// versionText: phiên bản binary kèm revision (nếu có).
func (m Model) versionText(th theme.Theme, env ui.Env) string {
	d := m.Data
	v := d.Binary
	if v == "" {
		v = env.T("overview.version.unknown")
	}
	if d.Revision != "" {
		v += " " + th.S(theme.Muted, "("+d.Revision+")")
	}
	return v
}

// templateOnly: mẫu cấu hình (✓ hay cũ).
func (m Model) templateOnly(th theme.Theme, env ui.Env) string {
	if m.Data.ConfigOutdated {
		return th.S(theme.Warn, "! "+env.T("overview.template.old"))
	}
	return th.S(theme.OK, "✓ "+env.T("overview.template.ok"))
}

// lockText: bint_version của core.lock (cảnh báo khi khác binary).
func (m Model) lockText(th theme.Theme, env ui.Env) string {
	d := m.Data
	lock := env.T("overview.lock.none")
	if d.LockVersion != "" {
		lock = d.LockVersion
	}
	if d.LockMismatch() {
		lock = th.S(theme.Warn, lock+" ≠ "+d.Binary)
	}
	return lock
}

// runStatusOrder là thứ tự hiển thị các trạng thái lượt chạy đã biết; trạng thái lạ xếp sau, theo tên.
var runStatusOrder = []string{"completed", "failed", "cancelled", "interrupted", "running"}

// runParts dịch số lượt chạy theo trạng thái thành các cụm ngắn ("55 xong", "5 lỗi"...); bỏ trạng thái
// có số 0. Tên trạng thái lạ (chưa có trong danh mục) hiện nguyên dạng.
func runParts(env ui.Env, runs map[string]int) []string {
	var parts []string
	for _, k := range runKeys(runs) {
		parts = append(parts, runPart(env, k, runs[k]))
	}
	return parts
}

// runKeys là các trạng thái có số lớn hơn 0, theo thứ tự hiển thị.
func runKeys(runs map[string]int) []string {
	seen := map[string]bool{}
	var keys []string
	for _, k := range runStatusOrder {
		seen[k] = true
		if runs[k] > 0 {
			keys = append(keys, k)
		}
	}
	var extra []string
	for k, n := range runs {
		if !seen[k] && n > 0 {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return append(keys, extra...)
}

func runPart(env ui.Env, k string, n int) string {
	key := "overview.runstatus." + k
	if env.Cat.Has(key) {
		return env.T(key, map[string]any{"count": n})
	}
	return env.T("overview.runstatus.other", map[string]any{"count": n, "name": k})
}

// runSeg là vai trò màu và ký hiệu riêng của từng trạng thái (ký hiệu khác nhau để đơn sắc vẫn phân biệt được).
func runSeg(k string) (theme.Role, string) {
	switch k {
	case "completed":
		return theme.OK, "█"
	case "failed":
		return theme.Err, "▓"
	case "cancelled":
		return theme.Muted, "▒"
	case "interrupted":
		return theme.Warn, "▚"
	case "running":
		return theme.Accent, "▞"
	}
	return theme.Key, "▪"
}

// runsLine là giá trị của dòng Lượt chạy: tổng, thanh xếp chồng theo trạng thái (rộng min(16, vw/4)) rồi chú giải có
// ký hiệu khớp thanh.
func runsLine(env ui.Env, total int, runs map[string]int, vw int) string {
	th := env.Th
	out := fmt.Sprintf("%d", total)
	keys := runKeys(runs)
	if len(keys) == 0 {
		return out
	}
	var segs []meter.Seg
	var legend, plain []string
	for _, k := range keys {
		role, glyph := runSeg(k)
		segs = append(segs, meter.Seg{N: runs[k], Role: role, Glyph: glyph})
		part := runPart(env, k, runs[k])
		legend = append(legend, th.S(role, glyph)+" "+th.S(theme.Muted, part))
		plain = append(plain, part)
	}
	sep := th.S(theme.Muted, " · ")
	// Giữ trên một dòng (không thêm dòng ở cửa sổ 80×24): thanh co lại theo chỗ còn, hết chỗ thì bỏ thanh, hết chỗ cho
	// ký hiệu thì chú giải trở về dạng chữ.
	legW := text.Width(strings.Join(plain, " · ")) + 2*len(plain)
	room := vw - text.Width(out) - 2
	if bw := min(16, vw/4, room-1-legW); bw >= 4 {
		return out + " " + meter.Stacked(th, segs, bw) + "  " + strings.Join(legend, sep)
	}
	if room >= legW {
		return out + "  " + strings.Join(legend, sep)
	}
	return out + "  " + th.S(theme.Muted, strings.Join(plain, " · "))
}

// activityLine là sparkline số lượt chạy theo ngày (ngày có lượt hỏng tô màu lỗi) kèm tổng và tỉ lệ hỏng của cả cửa sổ.
func activityLine(env ui.Env, days []runlog.Day) string {
	th := env.Th
	if len(days) == 0 {
		return th.S(theme.Muted, "-")
	}
	vals := make([]int, len(days))
	total, failed := 0, 0
	for i, d := range days {
		vals[i] = d.Total
		total += d.Total
		failed += d.Failed
	}
	spark := meter.Spark(th, vals, theme.Accent, theme.Err, func(i int) bool { return days[i].Failed > 0 })
	rate := 0
	if total > 0 {
		rate = (failed*100 + total/2) / total
	}
	return spark + "  " + env.T("overview.activity.sum", i18n.A{"days": len(days), "runs": total, "rate": rate})
}

// knowledgeLine tóm tắt sức khoẻ tri thức: lỗi thời, dời dòng, chờ duyệt (✓ khi không có gì).
func (m Model) knowledgeLine(env ui.Env) string {
	th := env.Th
	var stale, moved int
	if p := m.Data.Pending; p != nil {
		stale, moved = p.KnowledgeStale, p.KnowledgeRelocated
	}
	var parts []string
	if stale > 0 {
		parts = append(parts, th.S(theme.Err, "✗ ")+env.T("overview.kn.stale", i18n.A{"count": stale}))
	}
	if moved > 0 {
		parts = append(parts, th.S(theme.Warn, "! ")+env.T("overview.kn.moved", i18n.A{"count": moved}))
	}
	if n := m.Data.Candidates; n > 0 {
		parts = append(parts, th.S(theme.Muted, "◌ ")+env.T("overview.kn.pending", i18n.A{"count": n}))
	}
	if len(parts) == 0 {
		return th.S(theme.OK, "✓ ") + env.T("overview.kn.ok")
	}
	return strings.Join(parts, th.S(theme.Muted, " · "))
}
