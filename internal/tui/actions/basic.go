package actions

// Chế độ cơ bản / nâng cao của TUI. Mặc định (cơ bản) chỉ LIỆT KÊ — ở thanh tab, chân phím, trợ giúp và bảng lệnh khi chưa gõ tìm —
// các hành động hay dùng trong luồng hằng ngày; chế độ nâng cao liệt kê tất cả. Ẩn chỉ là không liệt kê: phím tắt của hành động
// không Basic vẫn chạy (Rewriter nhắc "bấm phím X" không bao giờ gãy), bảng lệnh vẫn tìm ra nó khi gõ, và Check (chỉ đọc, phiên
// agent) không đổi.
//
// Danh sách là whitelist ở đây (ít hơn danh sách ẩn) thay vì một cờ trên từng hành động: muốn một hành động hiện ở chế độ cơ bản thì
// thêm ID vào basicIDs. Quy tắc: mọi hành động mà blocker của tác vụ có thể trỏ tới (run resume với --accept/--fix-round/--slice/
// --answer/--drop-goal/--refreeze-goal, task approve, land, restore-green, cancel, set, write, findings set) và mọi điều hướng tới tab
// cơ bản phải nằm ở đây (TestBasicCoversBlockerTargets).
var basicIDs = map[string]bool{
	// Toàn cục và điều hướng: năm tab cơ bản (Tổng quan, Tri thức, Tác vụ, Lượt chạy, Hệ thống). Eval, Evolve, MCP ẩn khỏi thanh tab
	// (phím 5, 6, 8 vẫn mở được; tab đang mở luôn hiện).
	"app.quit": true, "app.help": true, "app.palette": true, "app.find": true, "app.notifications": true,
	"app.next_tab": true, "app.prev_tab": true, AdvancedID: true, "app.language": true,
	"nav.overview": true, "nav.knowledge": true, "nav.tasks": true, "nav.runs": true, "nav.system": true,

	// Tổng quan và trình hướng dẫn init (cả luồng là cơ bản).
	"overview.refresh": true, "overview.doctor": true,
	"init.run": true, "init.plan": true, "init.continue": true, "init.recheck": true,

	// Tri thức: duyệt tri thức chờ, thêm/sửa, xem và lọc.
	"knowledge.approve": true, "knowledge.approve_refresh": true, "knowledge.reject": true, "knowledge.deprecate": true,
	"knowledge.approve_batch": true, "knowledge.reject_batch": true, "knowledge.edit": true, "knowledge.add": true,
	"knowledge.show": true, "knowledge.list": true, "knowledge.filter": true, "knowledge.select": true,
	"knowledge.next_view": true, "knowledge.prev_view": true,

	// Tác vụ: tạo/chạy/tiếp tục/huỷ phiếu, duyệt, đưa về cây gốc, khôi phục xanh, phát hiện review, đặt lệnh kiểm chứng, xem chi tiết.
	"tasks.status": true, "tasks.edit_doc": true, "tasks.error": true, "tasks.criteria": true, "tasks.review_edit": true, "tasks.sync": true,
	"tasks.run": true, "tasks.resume": true, "tasks.approve": true, "tasks.new": true, "tasks.verify": true, "tasks.set": true,
	"tasks.write": true, "tasks.land": true, "tasks.cancel": true, "tasks.abort": true, "tasks.findings_set": true,
	"tasks.restore_green": true, "tasks.diff": true, "tasks.findings": true, "tasks.show": true, "tasks.list": true,
	"tasks.filter": true, "tasks.next_view": true, "tasks.prev_view": true,

	// Lượt chạy: xem và lọc (ghi điểm, quét, nhập sự kiện là nâng cao).
	"runs.show": true, "runs.filter": true, "runs.next_view": true, "runs.prev_view": true,

	// Hệ thống: doctor, đồng bộ, init/nâng cấp cấu hình, sửa cấu hình, cập nhật.
	"system.doctor": true, "system.doctor_fix": true, "system.sync": true, "system.sync_plan": true, "system.repo_state": true,
	"system.repo_plan": true, "system.repo_apply": true, "system.config_edit": true, "system.config_check": true,
	"system.config_save": true, "system.config_view": true, "system.config_upgrade_plan": true, "system.config_upgrade": true,
	"system.update": true, "system.restart": true, "system.filter": true, "system.next_view": true, "system.prev_view": true,
}

// AdvancedID là hành động bật/tắt chế độ nâng cao (phím M).
const AdvancedID = "app.advanced"

// BasicTab cho biết tab của màn s hiện ở thanh tab ở chế độ cơ bản (hành động điều hướng của nó thuộc Basic).
func (r *Registry) BasicTab(s Screen) bool {
	a, ok := r.ByID(NavID(s))
	return !ok || a.Basic
}

// markBasic đặt Basic theo basicIDs (không hạ cờ đã đặt tay).
func markBasic(list []Action) {
	for i := range list {
		if basicIDs[list[i].ID] {
			list[i].Basic = true
		}
	}
}
