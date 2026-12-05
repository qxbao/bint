package task

import "slices"

// Mã lý do dừng (State.ReasonCode, Result.ReasonCode, SessionAction.ReasonCode; JSON `reason_code`).
//
// Mã là chuỗi snake_case tiếng Anh, ổn định, ĐI KÈM `reason` (chữ của `reason` không đổi theo mã và có thể đổi ngôn ngữ):
// skill điều phối (b-do, b-ypass…) khớp mã, không khớp câu chữ. Mã được ghi cùng lý do khi tác vụ chuyển blocked/failed/interrupted
// (workflow.Runner.block/fail/interrupt), nên `bint run status`, `resume`, `next` sau đó vẫn đọc lại được; phiếu cũ không có mã thì rỗng.
// Dừng chờ người hay dừng hẳn mà không phân loại được thì `other`. Thêm mã mới: thêm hằng ở đây VÀ vào ReasonCodes (kèm mô tả).
const (
	// Dừng chờ người, có lối ra riêng trong b-do (Step 3).
	CodeLandConflict           = "land_conflict"              // đưa về cây gốc xung đột (tác vụ worktree): người gỡ rồi resume, hoặc `land --3way`
	CodeLandConflictUnresolved = "land_conflict_unresolved"   // sau `land --3way` cây gốc còn dấu xung đột: người gỡ tay rồi resume/land
	CodeLargePlan              = "large_plan"                 // kế hoạch vượt ngưỡng cỡ kế hoạch: người xem kế hoạch rồi mới cho chạy b-feat
	CodeOpenQuestions          = "open_questions"             // requirement.md còn câu hỏi mở của b-req
	CodePlanningIssues         = "planning_issues"            // artifact b-req lỗi cấu trúc (planning_issues)
	CodeFeatQuestion           = "feat_question"              // b-feat (bước implement) hỏi người dùng bằng `bint task error --question`
	CodeFeatNoChanges          = "feat_no_changes"            // bước implement cuối kết thúc mà không đổi tệp nào
	CodeGoalFrozenModified     = "goal_frozen_modified"       // tệp kiểm tra mục tiêu đóng băng bị sửa/xoá/đổi tên (--refreeze-goal khi bản sửa là chủ ý)
	CodeGoalNoTest             = "goal_no_test"               // b-goal kết thúc mà không có tệp kiểm tra nào để đóng băng
	CodeReviewRoundsExhausted  = "review_rounds_exhausted"    // hết vòng sửa sau review (chấp nhận / sửa thêm một vòng / huỷ)
	CodeReviewNotConverging    = "review_not_converging"      // review dừng sớm vì số phát hiện nghiêm trọng không giảm (cùng ba lựa chọn)
	CodeFinalVerifyFailed      = "final_verify_failed"        // kiểm chứng cuối hoặc cổng mục tiêu không qua; có lúc kèm ba lựa chọn như review_rounds_exhausted
	CodeVerifyStale            = "verify_stale"               // bằng chứng kiểm chứng thiếu hoặc cũ (chưa chạy, lệnh/mã đổi sau lần chạy, bộ chọn cũ, quá giờ)
	CodeCriteriaUnmet          = "criteria_unmet"             // tiêu chí chấp nhận chưa đạt hoặc chưa đối chiếu
	CodeSlicePaused            = "slice_paused"               // lát mỏng của kế hoạch lớn dừng chờ người (--slice keep|discard|more)
	CodeSliceError             = "slice_error"                // lát không chốt/quay về được (không ghim được cây, thiếu điểm xanh); không có lựa chọn --slice riêng
	CodeSlicesUnfinished       = "slices_unfinished"          // còn lát chưa chốt khi tới finalize
	CodeVerifyCommandMissing   = "verify_command_missing"     // phiếu chưa có lệnh kiểm chứng mà bước cần (rủi ro cao, cổng đỏ, không có bằng chứng nào)
	CodeVerifyCommandUnconf    = "verify_command_unconfirmed" // lệnh kiểm chứng chưa được người xác nhận (`bint task approve`)
	CodeSetupUnconfirmed       = "setup_command_unconfirmed"  // workflow.worktree.setup_command chưa được người xác nhận
	CodeReproGate              = "repro_gate"                 // cổng đỏ của bước `expect: fail` không đạt (test chưa tái hiện lỗi, không chạy được, quá giờ)
	CodeProtectedPaths         = "protected_paths"            // thay đổi chạm đường dẫn bảo vệ / deny / ngoài phạm vi / chồng lấn với tác vụ khác, chờ `bint task approve`
	CodeApprovalRequired       = "approval_required"          // autonomy ask_always: chờ người cho phép bước
	CodeBudgetExhausted        = "budget_exhausted"           // hết ngân sách limits (workflow, bước) hoặc chạm trần chi phí của bước
	CodeDiffBudget             = "diff_budget_exceeded"       // ngân sách diff đỏ ở finalize (workflow.diff_budget)
	CodePerfRegression         = "perf_regression"            // cổng hiệu năng đỏ ở finalize
	CodeUICheckFailed          = "ui_check_failed"            // kiểm tra giao diện (ảnh) đỏ ở finalize
	CodeLandRequired           = "land_required"              // chưa đưa thay đổi về cây gốc (tác vụ worktree) nên chưa done được
	CodeReadonlyChanged        = "readonly_changed"           // cây làm việc đổi trong lúc bước chỉ đọc chạy (kết quả bước được giữ)
	CodeIsolationLeak          = "isolation_leak"             // agent ghi ngoài worktree của tác vụ: người xem cây gốc trước
	CodeSharedTreeBusy         = "shared_tree_busy"           // cây chung còn tác vụ khác chưa kết thúc
	CodeLockBusy               = "lock_busy"                  // khoá worktree bị giữ (--no-wait) hoặc chờ quá workflow.timeout_minutes
	CodeFlowChanged            = "flow_changed"               // flow của tác vụ đã đổi hoặc không còn dùng được
	CodeStepPending            = "step_pending"               // bước subagent còn hạn khi tác vụ đã dừng: chạy `bint run complete` để đóng bước (không chạy lại subagent)
	CodeConfigSkew             = "config_skew"                // binary cũ hơn cấu hình: build lại rồi resume
	CodeHumanPaused            = "human_paused"               // người tự đặt blocked bằng `bint task status` (không do workflow)

	// Dừng hẳn hoặc gián đoạn.
	CodeExternalError  = "external_error"  // lỗi ngoại cảnh (mạng, quá tải, hạ tầng) còn lại sau khi hết lần tự thử lại; action wait cũng mang mã này
	CodeQuota          = "quota"           // hết hạn mức / rate limit của harness (kể cả action wait chờ giờ reset)
	CodeStepTimeout    = "step_timeout"    // bước quá giờ hoặc im lặng quá workflow.idle_timeout_minutes
	CodeStepFailed     = "step_failed"     // bước agent lỗi hoặc thoát mã khác 0
	CodeNoOutput       = "no_output"       // bước kết thúc mà không ghi kết quả (b-req không ghi tài liệu, b-review không ghi vòng review)
	CodeLandFailed     = "land_failed"     // đưa về cây gốc lỗi (không phải xung đột)
	CodeWorktreeFailed = "worktree_failed" // không tạo được worktree, hoặc thư mục làm việc của tác vụ không còn
	CodeInternalError  = "internal_error"  // Bint lỗi khi ghi trạng thái/chạy kiểm chứng/đọc tệp của chính nó
	CodeUserCancelled  = "user_cancelled"  // người huỷ (Ctrl-C, ngắt tiến trình) giữa chừng
	CodeAborted        = "aborted"         // `bint run abort`
	CodeRunnerDied     = "runner_died"     // tiến trình điều phối chết giữa chừng (phát hiện lúc nhận lại phiếu)

	// CodeOther là blocker không phân loại được.
	CodeOther = "other"
)

// ReasonCodeInfo mô tả một mã (dùng cho tài liệu và kiểm thử).
type ReasonCodeInfo struct{ Code, Desc string }

// ReasonCodes liệt kê mọi mã lý do dừng kèm mô tả một dòng (nguồn của bảng trong docs/workflows.md).
var ReasonCodes = []ReasonCodeInfo{
	{CodeLandConflict, "đưa về cây gốc xung đột (tác vụ worktree)"},
	{CodeLandConflictUnresolved, "sau land --3way cây gốc còn dấu xung đột: người gỡ tay rồi resume/land"},
	{CodeLargePlan, "kế hoạch lớn: người xem rồi mới cho chạy b-feat"},
	{CodeOpenQuestions, "requirement.md còn câu hỏi mở của b-req"},
	{CodePlanningIssues, "artifact b-req lỗi cấu trúc (planning_issues)"},
	{CodeFeatQuestion, "b-feat hỏi người dùng (bint task error --question)"},
	{CodeFeatNoChanges, "bước implement kết thúc mà không đổi tệp nào"},
	{CodeGoalFrozenModified, "tệp kiểm tra mục tiêu đóng băng bị sửa/xoá"},
	{CodeGoalNoTest, "b-goal không tạo tệp kiểm tra nào"},
	{CodeReviewRoundsExhausted, "hết vòng sửa sau review"},
	{CodeReviewNotConverging, "review không hội tụ (số phát hiện nghiêm trọng không giảm)"},
	{CodeFinalVerifyFailed, "kiểm chứng cuối hoặc cổng mục tiêu không qua"},
	{CodeVerifyStale, "bằng chứng kiểm chứng thiếu hoặc cũ"},
	{CodeCriteriaUnmet, "tiêu chí chấp nhận chưa đạt hoặc chưa đối chiếu"},
	{CodeSlicePaused, "lát mỏng dừng chờ người chọn giữ, bỏ hay chạy lại lát"},
	{CodeSliceError, "lát không chốt hoặc quay về được"},
	{CodeSlicesUnfinished, "còn lát chưa chốt khi finalize"},
	{CodeVerifyCommandMissing, "chưa có lệnh kiểm chứng"},
	{CodeVerifyCommandUnconf, "lệnh kiểm chứng chưa được người xác nhận"},
	{CodeSetupUnconfirmed, "setup_command của worktree chưa được xác nhận"},
	{CodeReproGate, "cổng đỏ (expect: fail) không đạt"},
	{CodeProtectedPaths, "thay đổi chạm đường dẫn bảo vệ/deny/ngoài phạm vi, chờ duyệt"},
	{CodeApprovalRequired, "autonomy ask_always: chờ người cho phép bước"},
	{CodeBudgetExhausted, "hết ngân sách limits hoặc chạm trần chi phí của bước"},
	{CodeDiffBudget, "ngân sách diff đỏ ở finalize"},
	{CodePerfRegression, "cổng hiệu năng đỏ ở finalize"},
	{CodeUICheckFailed, "kiểm tra giao diện đỏ ở finalize"},
	{CodeLandRequired, "chưa đưa thay đổi về cây gốc"},
	{CodeReadonlyChanged, "cây đổi trong lúc bước chỉ đọc chạy"},
	{CodeIsolationLeak, "agent ghi ngoài worktree của tác vụ"},
	{CodeSharedTreeBusy, "cây chung còn tác vụ khác chưa kết thúc"},
	{CodeLockBusy, "khoá worktree bị giữ"},
	{CodeFlowChanged, "flow của tác vụ đã đổi hoặc không dùng được"},
	{CodeStepPending, "bước subagent còn hạn: đóng bằng bint run complete"},
	{CodeConfigSkew, "binary cũ hơn cấu hình"},
	{CodeHumanPaused, "người tự đặt blocked bằng bint task status"},
	{CodeExternalError, "lỗi ngoại cảnh (mạng, quá tải, hạ tầng)"},
	{CodeQuota, "hết hạn mức / rate limit"},
	{CodeStepTimeout, "bước quá giờ hoặc im lặng quá hạn"},
	{CodeStepFailed, "bước agent lỗi"},
	{CodeNoOutput, "bước kết thúc mà không ghi kết quả"},
	{CodeLandFailed, "đưa về cây gốc lỗi (không phải xung đột)"},
	{CodeWorktreeFailed, "không tạo được worktree hoặc thư mục làm việc mất"},
	{CodeInternalError, "Bint lỗi nội bộ"},
	{CodeUserCancelled, "người huỷ giữa chừng"},
	{CodeAborted, "bint run abort"},
	{CodeRunnerDied, "tiến trình điều phối chết giữa chừng"},
	{CodeOther, "không phân loại được"},
}

// ValidReasonCode cho biết code có trong ReasonCodes không.
func ValidReasonCode(code string) bool {
	return slices.ContainsFunc(ReasonCodes, func(i ReasonCodeInfo) bool { return i.Code == code })
}
