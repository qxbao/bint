package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"bint/internal/i18n"
	"bint/internal/tui/ui"
)

// Kiểm kê literal nhắc lệnh CLI của tầng dịch vụ (docs/tui-plan.md mục 9, yêu cầu bổ sung): mọi literal chuỗi (go/ast, bỏ chú thích
// và tệp _test) trong các gói dưới đây (cùng internal/app/evolvesvc) nhắc "bint <lệnh>" HOẶC mang token --cờ đứng rời phải hoặc được
// Rewriter.Rewrite của gói ui đổi hết thành tham chiếu TUI (kết quả không còn "bint" kèm đường lệnh của CLI, không còn --cờ rời), hoặc
// nằm trong danh sách loại trừ kèm lý do. Thêm một literal nhắc lệnh mà hàm viết lại không xử lý được, hoặc một cờ rời mới (kể cả khi
// chuỗi không có chữ "bint"), thì test đỏ.
var inventoryDirs = []string{"../app", "../app/evolvesvc", "../knowledge", "../task", "../workflow", "../eval", "../evolve"}

type lit struct {
	file string // tương đối so với internal/, dùng dấu /
	line int
	text string
}

// exclusion: literal của file có chứa contains được bỏ qua khi hàm viết lại không xử lý hết; reason bắt buộc.
type exclusion struct{ file, contains, reason string }

const (
	rAgent     = "prompt gửi cho agent (không hiện ở TUI; agent cần đúng lệnh CLI)"
	rFile      = "nội dung tệp do Bint sinh ra (người dùng và agent đọc như tệp; TUI không viết lại nội dung tệp)"
	rCLI       = "chuỗi chỉ CLI in ra (hoặc ghi nhận vận hành), không hiện trong TUI"
	rUsage     = "lỗi kiểm tra đối số của dịch vụ (giá trị hoặc tổ hợp cờ sai): form TUI dựng từ cờ của lệnh nên tên cờ trùng tên ô, và ô chọn/số/công tắc đã ngăn phần lớn giá trị sai; chưa có cụm TUI riêng cho từng ô (lệch còn lại ghi ở docs/tui-plan.md mục 12.10)"
	rExtTool   = "cờ của công cụ ngoài (git, claude, codex): không phải cờ của lệnh bint nên không có ô form tương ứng"
	rNotMsg    = "không phải thông điệp: mẫu biểu thức chính quy dùng để so khớp đầu ra của git diff"
	rSplit     = "mảnh của chuỗi nối (\"…`bint evolve evaluate <id>\" + \" --regression --yes`\"): thông điệp đầy đủ được viết lại lúc chạy, cờ nằm trong lệnh bint được đổi thành tham chiếu TUI"
	rAgentGate = "lỗi chỉ trả cho phiên agent (cổng chỉ-dành-cho-người); TUI luôn chạy với người nên không bao giờ hiện"
	rCLIOnly   = "chỉ có ở chế độ không tương tác của CLI; TUI luôn tương tác (xác nhận bằng hộp thoại)"
	// rTestRecord: `bint test record` nằm trong Excluded của bảng phủ TUI (internal/tui/actions/coverage.go): không có hành động để chỉ tới.
	rTestRecord = "lệnh bint test record không có hành động trong sổ TUI (Excluded của bảng phủ: công cụ dòng lệnh, chạy cỡ cả bộ test); gợi ý giữ tên lệnh CLI"
	rSession    = "thông điệp của giao thức driver session (bint run next/complete) gửi cho phiên điều phối qua CLI/JSON: hai lệnh đó nằm trong Excluded của TUI (không phải thao tác của người) nên không có hành động để chỉ tới"
)

var baseExclusions = []exclusion{
	{"workflow/ops_findings.go", "bint findings set fixed", "ghi chú của lượt chạy gợi ý lệnh chỉ dành cho người (findings set nằm trong Excluded của bảng phủ TUI: không có hành động để chỉ tới), nên giữ tên lệnh CLI"},
	{"app/findings_svc.go", "bint findings set", rAgentGate + ": cổng chỉ-dành-cho-người của findings set"},
	{"app/hook.go", "bint hook: ", rCLI + ": lỗi của lệnh bint hook (ghi vào hook-errors.log)"},
	{"app/init.go", "bint mcp serve", "lệnh không có hành động trong sổ (máy chủ MCP qua stdio, không có giao diện)"},
	{"app/task_svc.go", "bint task status --force", "tham chiếu TUI của lệnh là ô form “Ép (--force)”: tên ô giữ cờ CLI để người dùng đối chiếu (nhãn do i18n, không phải thông điệp dịch vụ)"},
	{"workflow/run.go", " --verify-command '…' rồi ", "mảnh của chuỗi nối (+ lệnh tiếp tục theo driver): thông điệp đầy đủ được viết lại lúc chạy (TestRewriteTable ca \"nhiều lệnh một câu\")"},
	{"workflow/run.go", " --rerun", "mảnh của chuỗi nối (lệnh tiếp tục theo driver + cờ --rerun của bint run resume / bint run next --resume)"},
	{"task/task.go", " --resume", rSession + " (lệnh tiếp tục của driver session: State.ResumeCommand)"},
	{"app/task_diff.go", "(--all để xem toàn bộ)", "ghi chú kết quả bint task diff: ô form “Cả tệp ngoài tác vụ” (form.tasks.diff.all) ứng với cờ --all; tên cờ giữ để người dùng CLI đối chiếu"},
	{"app/iso_sync.go", "bint iso sync", "lệnh của máy (profile tài khoản ngoài repo) chưa có màn TUI: gợi ý trust lại hook dự án sau khi trust ở máy thật giữ tên lệnh CLI"},
	{"app/iso_import.go", "bint iso import", "lệnh của máy (profile tài khoản ngoài repo) chưa có màn TUI: tên lệnh trong thông báo lỗi chặn phiên agent giữ tên lệnh CLI"},
	{"app/doctor_iso.go", "bint iso gc", "lệnh của máy (profile tài khoản ngoài repo) chưa có màn TUI: gợi ý dọn trong dòng iso của doctor giữ tên lệnh CLI"},
	{"app/doctor.go", "làm mới: bint test record (thêm --allow-dirty", rTestRecord + ": gợi ý làm mới trong dòng dynamic của doctor"},
	{"app/doctor_fix.go", "(bint test record --if-stale)", rTestRecord + ": mô tả kế hoạch của doctor fix dynamic-record (TUI chạy cùng việc đó bằng nút sửa của thẻ Doctor)"},
	{"app/doctor_fix.go", "`bint test record --allow-dirty`", rTestRecord + ": lỗi cây bẩn của doctor fix; câu đã nêu lối của TUI (ô ghi cả khi cây đang sửa) trước lệnh CLI"},
	{"workflow/dynnote.go", "Làm mới bản ghi: `bint test record`", rTestRecord + ": ghi chú lượt chạy khi lớp dynamic không thu hẹp được (bint doctor trong cùng câu vẫn có thẻ Doctor)"},
	{"app/doctor.go", "chưa xác minh cite_knowledge", "hướng dẫn sửa cấu hình Codex bằng tay; lệnh init --mcp được viết lại, phần còn lại là tên khoá cấu hình"},
	{"workflow/run.go", "Bạn đang chạy dưới", rAgent},
	{"workflow/bprime_goal.go", " --step b-feat --question", rAgent + " (đề bài b-feat B′: lối thoát khi thước đo có vẻ sai)"},
	{"workflow/bprime_goal.go", " --drop-goal`).", rAgent + " (đề bài b-feat B′: lệnh người dùng gỡ thước đo)"},
	{"workflow/run.go", "bint task criteria <id>", rAgent},
	{"workflow/bprime.go", "bint task check", rAgent + " (đề bài b-feat B′: kiểm hẹp theo mốc)"},
	{"workflow/bprime.go", "bint knowledge cite <id>", rAgent + " (đề bài review B′: báo trích dẫn tri thức)"},
	{"workflow/check.go", " --step b-feat \"<lỗi môi trường checkout sạch>\"", rAgent + " (ghi chú của bint task check: lỗi môi trường của kiểm nền)"},
	{"knowledge/render.go", "bint bootstrap publish", rFile + ": khối AGENTS.md"},
	{"knowledge/render.go", "bint knowledge add", rFile + ": khối AGENTS.md"},
	{"knowledge/render.go", "bint test affected", rFile + ": khối AGENTS.md"},
	{"task/task.go", "Phiếu tác vụ Bint", rFile + ": chú thích đầu task.yml"},
	{"task/task.go", "verify.command chỉ được Bint chạy", rFile + ": chú thích đầu task.yml"},
	{"eval/case.go", "Ứng viên tác vụ đánh giá", rFile + ": chú thích của tệp ứng viên đánh giá"},
	{"eval/case.go", "Tác vụ đánh giá đã duyệt", rFile + ": chú thích của tệp tác vụ đánh giá"},
	{"workflow/gate.go", "bint task check", rAgent + " (đề bài vòng sửa lõi B′: kiểm hẹp cổng lõi đỏ)"},
	{"workflow/fastpath.go", "Gửi bằng `bint task review %s -`", rAgent + " (đề bài vòng review xác nhận sau vòng sửa duy nhất)"},
	{"workflow/gate.go", "(thêm `--name-only` hoặc `--stat`)", rAgent + " (đề bài bước review: diff vượt ngưỡng)"},
	{"workflow/gate.go", "`--stat` để định hướng, `--name-only`", rAgent + " (đề bài bước review)"},
	{"workflow/gate.go", " --accept", rSplit + " (lệnh tiếp tục theo driver + cờ --accept: ba lựa chọn khi hết vòng sửa review)"},
	{"workflow/gate.go", " --fix-round", rSplit + " (lệnh tiếp tục theo driver + cờ --fix-round)"},
	{"workflow/gate.go", " --answer", rSplit + " (lệnh tiếp tục theo driver + cờ --answer)"},
	{"workflow/gate.go", " --slice keep", rSplit + " (lệnh tiếp tục theo driver + cờ --slice: ba lựa chọn khi lát mỏng dừng chờ người)"},
	{"workflow/gate.go", " --slice discard", rSplit + " (lệnh tiếp tục theo driver + cờ --slice)"},
	{"workflow/gate.go", " --slice more", rSplit + " (lệnh tiếp tục theo driver + cờ --slice)"},
	{"workflow/slice.go", "%s --slice keep`", rSplit + " (lệnh tiếp tục theo driver + cờ --slice trong lý do lát dừng chờ người)"},
	{"workflow/slice.go", "%s --slice more`", rSplit + " (lệnh tiếp tục theo driver + cờ --slice trong lý do lát dừng chờ người)"},
	{"workflow/run.go", "%s --slice keep|discard|more", rSplit + " (lệnh tiếp tục theo driver + cờ --slice khi finalize còn lát chưa chốt)"},
	{"workflow/gate.go", "--answer \"<nội dung>\"", rSplit + " (cờ truyền cho resumeWith)"},
	{"workflow/gate.go", "tiếp tục (bint run next --resume)", rSession},
	{"workflow/gate.go", "(--accept)", "lý do ghi vào lịch sử chuyển trạng thái của tác vụ (bint task transitions), không phải thông điệp hiển thị"},
	{"workflow/gate.go", "(--fix-round)", "lý do ghi vào lịch sử chuyển trạng thái của tác vụ (bint task transitions), không phải thông điệp hiển thị"},
	{"workflow/gate.go", "(--answer): chạy lại bước implement", "lý do ghi vào lịch sử chuyển trạng thái của tác vụ (bint task transitions), không phải thông điệp hiển thị"},
	{"workflow/run.go", "`bint task error <id> --step b-feat ", rAgent + " (đề bài b-feat chạy bằng Codex: giới hạn sandbox, cách báo dependency cần cài)"},
	{"workflow/run.go", "--question \"<cần cài: lệnh cài chính xác>\"", rAgent + " (mảnh của đề bài b-feat chạy bằng Codex: giới hạn sandbox)"},
	{"workflow/run.go", "Không có biến BINT_TASK_ID/BINT_RUN_ID", rAgent},
	{"workflow/run.go", "driver session: tiếp bằng `bint run next ", rSession},
	{"workflow/run.go", " --json`", rSession + " (mảnh của chuỗi nối với mã tác vụ)"},
	{"workflow/run.go", " --resume", rSession + " (lý do blocked của bước chỉ đọc bị giữ, driver session)"},
	{"workflow/session.go", " --resume", rSession},
	{"workflow/session.go", " --task ", rSession},
	{"workflow/session.go", " --step ", rSession},
	{"workflow/session.go", " --json", rSession},
	{"workflow/session.go", " --run ", rSession},
	{"workflow/session.go", " --fresh", rSession},
	{"workflow/session.go", " --agent-id ", rSession},
	{"workflow/session.go", "--fresh: bước ", rSession + " (ghi chú bước nối tiếp phiên: next --fresh)"},
	{"workflow/continuation.go", "--fresh: không nối tiếp", rSession + " (lý do không nối tiếp phiên của next --fresh)"},
	{"workflow/continuation.go", "mọi lệnh `bint task …`", rAgent + " (lời nhắn nối tiếp gửi tới subagent)"},
	{"workflow/session.go", "%w: --run %q (%s)", rSession},
	{"workflow/session.go", "thiếu --agent-id", rSession},
	{"workflow/session_cost.go", "thiếu --agent-id", rSession},
	{"workflow/session_isolation.go", "thiếu --agent-id", rSession},
}

var litsrUsage = []struct{ file, contains string }{
	{"app/update.go", "--release và --version không dùng cùng --source hay --pull"},
	{"app/update.go", "--version %q không hợp lệ"},
	{"app/eval_cases.go", "--from-tasks không đi cùng --rev"},
	{"app/doctor_version.go", "cập nhật bint (`bint update --pull`)"},
	{"app/doctor_version.go", "chạy `bint update --pull`; đừng"},
	{"app/findings_svc.go", "fixed cần --commit"},
	{"app/run_svc.go", "--fresh chỉ dùng cùng --task"},
	{"app/task_svc.go", "--fast chỉ dùng với workflow b-do"},
	{"app/task_svc.go", "--fast không đi cùng --plan/--no-plan"},
	{"app/task_svc.go", "--fast không đi cùng --depth"},
	{"workflow/fastpath.go", "--fast chỉ dùng với workflow b-do"},
	{"workflow/fastpath.go", "--fast không đi cùng --plan/--no-plan"},
	{"workflow/fastpath.go", "--fast không đi cùng --depth"},
	{"workflow/fastpath.go", "chỉ định đường nhanh (--fast)"},
	{"workflow/run.go", "--fast chỉ nhận khi tác vụ còn created"},
	{"app/run_svc.go", "--accept và --fix-round loại trừ nhau"},
	{"app/run_svc.go", "--answer/--accept/--fix-round chỉ dùng cùng --resume"},
	{"app/task_svc.go", "cần nội dung lỗi hoặc --question"},
	{"workflow/gate.go", "--accept và --fix-round loại trừ nhau"},
	{"workflow/gate.go", "--accept/--fix-round chỉ dùng khi tác vụ"},
	{"workflow/gate.go", "--answer chỉ dùng khi tác vụ"},
	{"workflow/gate.go", "đang chờ người quyết định sau khi hết vòng sửa review"},
	{"workflow/gate.go", "(sửa thêm một vòng rồi review lại) — chỉ người dùng chạy được"},
	{"workflow/ops.go", "--answer rỗng"},
	{"workflow/gate.go", "--answer không đi cùng --accept"},
	{"workflow/gate.go", "--answer: tác vụ %s đã hết vòng sửa"},
	{"workflow/gate.go", "--answer: tác vụ %s đang giữ một lát"},
	{"workflow/gate.go", "--answer: tác vụ %s đã qua cổng hoàn thành"},
	{"workflow/run.go", "--answer/--accept/--fix-round/--drop-goal/--refreeze-goal chỉ dùng khi tiếp tục tác vụ"},
	{"app/task_svc.go", "--variant phải là %s"},
	{"app/task_svc.go", "--variant chỉ chọn lúc lập phiếu"},
	{"workflow/ops.go", "--variant %q không hợp lệ"},
	{"workflow/bprime_goal.go", "--drop-goal chỉ dùng cho tác vụ luồng B"},
	{"workflow/bprime_goal.go", "--drop-goal: tác vụ "},
	{"workflow/bprime_goal.go", "gỡ thước đo thăm dò đóng băng (--drop-goal)"},
	{"workflow/goalfreeze.go", "--refreeze-goal và --drop-goal loại trừ nhau"},
	{"app/task_svc.go", "--criteria-from-requirement không đi cùng --criteria/--clear-criteria"},
	{"workflow/ops.go", "--criteria-from-requirement không đi cùng --criteria/--clear-criteria"},
	{"workflow/ops.go", "hoặc thêm --drop-requirement-only nếu muốn bỏ hẳn"},
	{"workflow/goalfreeze.go", "--refreeze-goal: tác vụ "},
	{"workflow/goalfreeze.go", "--refreeze-goal: các tệp đóng băng"},
	{"workflow/goalfreeze.go", "kiểm tra mục tiêu (--refreeze-goal)"},
	{"workflow/bprime_goal.go", " --drop-goal` (thôi đóng băng); "},
	{"workflow/bprime_goal.go", " --refreeze-goal` (sau khi sửa tệp test) hoặc `bint run resume "},
	{"workflow/bprime_goal.go", " --refreeze-goal` (sau khi sửa tệp test); cờ này chỉ dành cho người dùng"},
	{"workflow/run.go", "--slice chỉ dùng khi tiếp tục tác vụ"},
	{"app/run_svc.go", "--slice %q không hợp lệ"},
	{"workflow/slice.go", "--slice %q không hợp lệ"},
	{"workflow/slice.go", "--slice chỉ dùng khi tác vụ"},
	{"workflow/slice.go", "mà không có --slice: chạy lại lát"},
	{"workflow/slice.go", "(--slice keep): %v"},
	{"workflow/slice.go", "(--slice discard); chọn --slice keep hoặc more"},
	{"workflow/slice.go", "(--slice discard): %v"},
	{"app/task_svc.go", "--parent %q: %v"},
	{"app/task_svc.go", "--force cần --reason: lý do bỏ qua điều chặn về bằng chứng"},
	{"app/task_svc.go", "--reason chỉ dùng cùng --force"},
	{"workflow/land.go", "land --force cần --reason"},
	{"workflow/ops.go", "--parent %q: %v"},
	{"workflow/ops_findings.go", "fixed cần --commit"},
	{"workflow/ops_findings.go", "--commit %q không phải commit"},
	{"app/test_affected.go", "--base %q không phải commit hoặc ref hợp lệ"},
	{"app/mcp_svc.go", "--url loại trừ --command/--arg"},
	{"app/mcp_svc.go", "--url chỉ dùng cho service http"},
	{"app/mcp_svc.go", "--url %q không phải địa chỉ http(s)"},
	{"app/mcp_svc.go", "--command/--arg chỉ dùng cho service stdio"},
	{"app/mcp_svc.go", "--arg cần đi cùng --command"},
	{"app/mcp_svc.go", "--env-name chỉ nhận TÊN biến"},
	{"app/mcp_svc.go", "--env-name không dùng được cho service http"},
	{"app/mcp_svc.go", "--role không được chỉ gồm khoảng trắng"},
	{"app/mcp_gateway_svc.go", "--lines phải trong khoảng"},
	{"app/knowledge_import.go", "--profile chỉ dùng với"},
	{"app/knowledge_import.go", "--profile: %v"},
	{"app/knowledge_import.go", "--profile %s là profile của"},
	{"app/bootstrap.go", "cần mô tả tác vụ hoặc --paths"},
	{"app/eval_cases.go", "--all không đi cùng danh sách ID"},
	{"app/eval_cases.go", "cần ID tác vụ hoặc --all"},
	{"app/eval_run.go", "--repeats phải >= 1"},
	{"app/eval_run.go", "--leakage-mode phải là strict | economy"},
	{"app/eval_run.go", "--bare chỉ dùng với harness claude"},
	{"app/evolvesvc/evaluate.go", "--delivery phải là bint | minimal"},
	{"app/evolvesvc/evaluate.go", "--leakage-mode phải là strict | economy"},
	{"app/evolvesvc/evaluate.go", "--split phải là validation | test (tập build dùng để xây đề xuất, mục 12.2)"},
	{"app/evolvesvc/evaluate.go", "--repeats phải >= 1"},
	{"app/evolvesvc/evaluate.go", "--regression chỉ dùng cho đề xuất đã áp dụng (đề xuất %s: %s)"},
	{"app/evolvesvc/evaluate.go", "--regression chưa hỗ trợ cho đề xuất quy trình"},
	{"app/harness_components.go", "--kind %q: cần guidance, guardrail, script hoặc strategy"},
	{"app/harness_components.go", "--template loại trừ --kind và --file"},
	{"app/harness_components.go", "cần --template hoặc --file"},
	{"app/harness_components.go", "--file cần --kind %s"},
	{"app/harness_components.go", "cần --kind guidance|guardrail|script|strategy, nhận %q"},
	{"app/harness_components.go", "--status %q: cần candidate, verified hoặc deprecated"},
	{"app/init.go", "--git: phải là %s (nhận %q)"},
	{"app/init.go", "--harness khác harnesses.enabled trong cấu hình (%s); Bint không sửa cấu hình đã có — hãy chỉnh tay"},
	{"app/init_svc.go", "--hooks và --no-hooks loại trừ nhau"},
	{"app/init_svc.go", "--mcp và --no-mcp loại trừ nhau"},
	{"app/init_svc.go", "--hooks-scope: %v"},
	{"app/init_svc.go", "--git: phải là %s (nhận %q)"},
	{"app/init_svc.go", "--harness: harness không hỗ trợ %q (hỗ trợ: %s)"},
	{"app/knowledge.go", "thiếu nội dung (đối số, '-' cho stdin, hoặc --body-file)"},
	{"app/knowledge.go", "--type phải là một trong: %s"},
	{"app/knowledge.go", "--from-review chỉ tạo mục warning hoặc lesson"},
	{"app/knowledge.go", "--origin phải là human hoặc agent"},
	{"app/knowledge_import.go", "--type phải là một trong: %s"},
	{"app/revalidate.go", "--budget không được âm"},
	{"app/knowledge_verdict.go", "--path/--lines/--symbol chỉ dùng với fix-evidence"},
	{"app/knowledge_verdict.go", "--verdict phải là valid, outdated, fix-evidence hoặc unsure"},
	{"app/knowledge_verdict.go", "fix-evidence cần bằng chứng đề xuất (--path/--lines/--symbol)"},
	{"app/review.go", "--status: %q không hợp lệ (%s)"},
	{"app/run_svc.go", "--plan và --no-plan loại trừ nhau"},
	{"app/run_svc.go", "--worktree và --shared loại trừ nhau"},
	{"app/run_svc.go", "--worktree/--shared chỉ chọn lúc lập phiếu"},
	{"app/run_svc.go", "--driver chỉ chọn lúc lập phiếu"},
	{"app/run_svc.go", "--no-commit chỉ chọn lúc lập phiếu"},
	{"app/run_svc.go", "thiếu --run <run_id>"},
	{"app/run_svc.go", "--step chỉ dùng với --task"},
	{"app/run_svc.go", "--step chỉ dùng với flow tuỳ biến"},
	{"workflow/run.go", "--step chỉ dùng với --task và flow tuỳ biến"},
	{"workflow/run.go", "--step %s: bước kế tiếp của tác vụ %s là %s"},
	{"workflow/ops.go", "có bước plan bắt buộc: không đi cùng --no-plan"},
	{"workflow/run.go", "--driver chỉ chọn lúc lập phiếu"},
	{"workflow/run.go", "--no-commit chỉ chọn lúc lập phiếu"},
	{"workflow/run.go", "và lập lại bằng --worktree"},
	{"workflow/run.go", "--rerun chỉ dùng khi tiếp tục tác vụ"},
	{"workflow/run.go", "--rerun: tác vụ %s không có bước chỉ đọc"},
	{"app/run_svc.go", "--rerun: tác vụ %s không có bước chỉ đọc"},
	{"app/run_svc.go", "--rerun chỉ dùng cùng --resume"},
	{"app/task_svc.go", "--worktree và --shared loại trừ nhau"},
	{"workflow/run.go", "--worktree/--shared chỉ chọn lúc lập phiếu"},
	{"app/skills_svc.go", "--from/--to phải ≥ 0"},
	{"app/skilltest_svc.go", "--arm phải là both | without | with"},
	{"app/skilltest_svc.go", "--reps phải trong khoảng"},
	{"app/skilltest_svc.go", "--agent-command không đi cùng --harness"},
	{"app/skilltest_svc.go", "--cost-per-run không được âm"},
	{"app/skilltest_svc.go", "sửa theo `bint skill lint %s`, hoặc dùng --arm without"},
	{"app/task_diff.go", "--stat và --name-only loại trừ nhau"},
	{"app/task_svc.go", "--depth standard|deep hàm ý có b-req: không đi cùng --no-plan"},
	{"app/task_svc.go", "--depth chỉ dùng với workflow b-do hoặc b-req (không dùng với %s)"},
	{"app/task_svc.go", "--plan và --no-plan loại trừ nhau"},
	{"app/task_svc.go", "--harness: harness không hỗ trợ %q (%s)"},
	{"app/task_svc.go", "--agent-command không đi cùng --harness/--role"},
	{"task/ticket.go", "--depth: giá trị %q không hợp lệ (auto | standard | deep)"},
	{"workflow/ops.go", "--depth chỉ dùng với workflow b-do hoặc b-req (không dùng với %s)"},
	{"workflow/ops.go", "--depth standard|deep hàm ý có b-req: không đi cùng --no-plan"},
	{"workflow/ops.go", "--path cần tên tệp cụ thể trong repository, không phải glob: %q"},
	{"workflow/run.go", "--depth chỉ dùng với workflow b-do hoặc b-req (không dùng với %s)"},
	{"workflow/run.go", "--depth standard|deep hàm ý có b-req: không đi cùng --no-plan"},
	{"workflow/run.go", "không đổi được độ sâu phân tích khi tác vụ đang %s: --depth chỉ nhận khi tác vụ còn created, "},
}

var litsrExtTool = []struct{ file, contains string }{
	{"app/mcp_svc.go", "Dừng daemon cũ rồi chạy lại check: `codegraph daemon` (xem --help)"},
	{"app/doctor.go", "phiên bản %s; cần >= 2.31 (rev-parse --path-format)"},
	{"app/update.go", "git pull --ff-only trong %s: %w"},
	{"workflow/land.go", " worktree remove --force "},
	{"workflow/worktree.go", "dọn tay: git -C %q worktree remove --force %q"},
	{"eval/agent.go", "--disallowedTools Edit,Write,… + Bint kiểm tra cây làm việc"},
	{"eval/agent_harness.go", "Codex eval cô lập không dùng --ignore-user-config vì cờ đó bỏ cấu hình chặn user skill"},
	{"eval/agent_harness.go", "--mode plan + Bint kiểm tra cây làm việc"},
}

var litsrNotMsg = []struct{ file, contains string }{
	{"eval/statement.go", "^(diff --git |index [0-9a-f]+\\.\\.|@@ |\\+\\+\\+ |--- a/)"},
}

var litsrSplit = []struct{ file, contains string }{
	{"evolve/skill_apply.go", " --regression --yes`"},
}

var litsrAgentGate = []struct{ file, contains string }{
	{"app/task_svc.go", " --autonomy auto"},
	{"app/task_svc.go", "bint task restore-green"},
	{"workflow/ops.go", "%w: --force"},
	{"workflow/ops.go", "%w: --discard"},
}

var litsrCLIOnly = []struct{ file, contains string }{
	{"app/service.go", "cần --yes khi chạy không tương tác"},
}

// inventoryExclusions: loại trừ theo nhóm lý do cộng các loại trừ riêng lẻ ở trên.
var inventoryExclusions = func() []exclusion {
	out := append([]exclusion(nil), baseExclusions...)
	for reason, group := range map[string][]struct{ file, contains string }{
		rUsage: litsrUsage, rExtTool: litsrExtTool, rNotMsg: litsrNotMsg, rSplit: litsrSplit, rAgentGate: litsrAgentGate, rCLIOnly: litsrCLIOnly,
	} {
		for _, g := range group {
			out = append(out, exclusion{g.file, g.contains, reason})
		}
	}
	return out
}()

var topWordsRE = func() *regexp.Regexp {
	ls := leaves(NewRoot(IO{}))
	seen := map[string]bool{}
	var words []string
	for p := range ls {
		if w := strings.Fields(p)[0]; !seen[w] {
			seen[w] = true
			words = append(words, regexp.QuoteMeta(w))
		}
	}
	sort.Strings(words)
	return regexp.MustCompile(`\bbint (?:` + strings.Join(words, "|") + `)\b`)
}()

var anyBintRE = regexp.MustCompile(`\bbint [a-z]`)

// looseFlagRE: cờ CLI đứng rời trong thông điệp ("hoặc dùng --unverified", "(--git local)"): sau khi viết lại không được còn (trừ loại trừ có lý do).
//
// Bộ quét lấy MỌI literal nhắc "bint <lệnh>" hoặc mang token --cờ đứng rời (không chỉ cụm đã biết), nên cờ rời mới thêm vào thông điệp
// dịch vụ làm test đỏ cho tới khi được viết lại (phraseRE của gói ui) hoặc nằm trong loại trừ có lý do.
var looseFlagRE = regexp.MustCompile(`(?:^|[\s(` + "`" + `'"])--[a-z][a-z-]*`)

// argvTokenRE: literal chỉ là MỘT token đối số của lệnh ngoài ("--name-only", "--format=%H") truyền cho git/claude/codex, không phải
// thông điệp cho người đọc; bỏ qua theo cấu trúc, không cần liệt kê từng cờ.
var argvTokenRE = regexp.MustCompile(`^--?[A-Za-z][A-Za-z0-9-]*(?:=.*)?$`)

// inventoried: literal s có thuộc phạm vi kiểm kê không (nhắc "bint <lệnh>", hoặc có cờ --x đứng rời và không chỉ là một token argv).
func inventoried(s string) bool {
	if anyBintRE.MatchString(s) {
		return true
	}
	return looseFlagRE.MatchString(s) && !argvTokenRE.MatchString(s)
}

func scanLiterals(t *testing.T, dirs []string) []lit {
	t.Helper()
	var out []lit
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			t.Fatalf("đọc %s: %v", d, err)
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(d, e.Name())
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0) // 0: bỏ chú thích
			if err != nil {
				t.Fatalf("đọc %s: %v", path, err)
			}
			rel := strings.TrimPrefix(filepath.ToSlash(path), "../")
			ast.Inspect(f, func(n ast.Node) bool {
				bl, ok := n.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(bl.Value); err == nil && inventoried(s) {
					out = append(out, lit{rel, fset.Position(bl.Pos()).Line, s})
				}
				return true
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		return out[i].line < out[j].line
	})
	return out
}

// checkInventory trả các vấn đề của kiểm kê (rỗng = đạt).
func checkInventory(cat *i18n.Catalog, lits []lit, excl []exclusion) []string {
	var problems []string
	used := make([]bool, len(excl))
	for _, l := range lits {
		matched := false
		for i, e := range excl {
			if e.reason == "" {
				problems = append(problems, "loại trừ thiếu lý do: "+e.file+" / "+e.contains)
			}
			if e.file == l.file && strings.Contains(l.text, e.contains) {
				used[i], matched = true, true
			}
		}
		if matched {
			continue
		}
		after := (ui.Rewriter{Cat: cat}).Rewrite(l.text)
		if topWordsRE.MatchString(after) {
			problems = append(problems, l.file+":"+strconv.Itoa(l.line)+": literal nhắc lệnh bint mà hàm viết lại không đổi hết (thêm đường lệnh vào bảng cliRefs của actions, hoặc vào danh sách loại trừ kèm lý do): "+strconv.Quote(l.text))
		} else if looseFlagRE.MatchString(after) {
			problems = append(problems, l.file+":"+strconv.Itoa(l.line)+": literal còn cờ CLI rời sau khi viết lại (thêm cụm vào phraseRE của gói ui, hoặc vào danh sách loại trừ kèm lý do): "+strconv.Quote(l.text))
		}
	}
	for i, e := range excl {
		if !used[i] {
			problems = append(problems, "loại trừ thừa (không còn literal nào khớp): "+e.file+" / "+e.contains)
		}
	}
	return problems
}

func TestServiceMessageCLIInventory(t *testing.T) {
	cat := i18n.MustLoad("vi")
	lits := scanLiterals(t, inventoryDirs)
	if len(lits) < 100 {
		t.Fatalf("quét được quá ít literal (%d): bộ quét hỏng?", len(lits))
	}
	if p := checkInventory(cat, lits, inventoryExclusions); len(p) > 0 {
		t.Fatalf("kiểm kê literal nhắc lệnh bint chưa đạt:\n  %s", strings.Join(p, "\n  "))
	}
	// Bản trước/sau của từng literal bị đổi, để người duyệt đọc (go test -v).
	changed := 0
	for _, l := range lits {
		if after := (ui.Rewriter{Cat: cat}).Rewrite(l.text); after != l.text {
			changed++
			t.Logf("%s:%d\n    trước: %s\n    sau:   %s", l.file, l.line, l.text, after)
		}
	}
	t.Logf("%d literal nhắc lệnh bint; %d bị viết lại; %d loại trừ", len(lits), changed, len(inventoryExclusions))
}

// Ca ngược: literal nhắc lệnh mới mà không xử lý thì đỏ; loại trừ thiếu lý do hoặc thừa cũng đỏ.
func TestServiceMessageCLIInventoryCatchesGaps(t *testing.T) {
	cat := i18n.MustLoad("vi")
	known := lit{"app/fake.go", 1, "chạy `bint knowledge verify --apply` để cập nhật"}
	if p := checkInventory(cat, []lit{known}, nil); len(p) != 0 {
		t.Fatalf("lệnh đã có trong bảng phải được xử lý: %v", p)
	}
	// Lệnh CLI thật nhưng chưa có hành động trong sổ (bint hook) → đỏ.
	unknown := lit{"app/fake.go", 2, "xem `bint hook claude` để biết thêm"}
	if p := checkInventory(cat, []lit{unknown}, nil); len(p) != 1 || !strings.Contains(p[0], "không đổi hết") {
		t.Fatalf("literal mới chưa xử lý phải đỏ: %v", p)
	}
	// Cờ CLI rời mà hàm viết lại không đổi → đỏ (.12); cụm cờ đã có khoá cliref.flag.* thì xanh.
	loose := lit{"app/fake.go", 3, "chạy `bint doctor` rồi thêm --xyz"}
	if p := checkInventory(cat, []lit{loose}, nil); len(p) != 1 || !strings.Contains(p[0], "cờ CLI rời") {
		t.Fatalf("cờ rời chưa xử lý phải đỏ: %v", p)
	}
	handled := lit{"app/fake.go", 4, "xem `bint task show X`; người có thể --force, hoặc dùng --unverified"}
	if p := checkInventory(cat, []lit{handled}, nil); len(p) != 0 {
		t.Fatalf("cụm cờ rời đã có khoá phải được viết lại: %v", p)
	}
	// Review .3: literal chỉ có cờ rời MỚI, không kèm "bint" và không thuộc cụm nào đã biết, phải vào phạm vi quét và làm test đỏ.
	frob := lit{"app/fake.go", 5, "dùng --frobnicate nếu muốn"}
	if !inventoried(frob.text) {
		t.Fatalf("literal chỉ có cờ rời mới phải vào phạm vi kiểm kê: %q", frob.text)
	}
	if p := checkInventory(cat, []lit{frob}, nil); len(p) != 1 || !strings.Contains(p[0], "cờ CLI rời") {
		t.Fatalf("cờ rời mới chưa xử lý phải đỏ: %v", p)
	}
	// Cờ rời có cụm (cliref.flag.*) thì xanh dù không có "bint"; loại trừ có lý do cũng xanh.
	if p := checkInventory(cat, []lit{{"app/fake.go", 6, "dùng --force nếu vẫn muốn duyệt"}}, nil); len(p) != 0 {
		t.Fatalf("cụm cờ rời đã có khoá phải được viết lại: %v", p)
	}
	if p := checkInventory(cat, []lit{frob}, []exclusion{{"app/fake.go", "--frobnicate", rUsage}}); len(p) != 0 {
		t.Fatalf("loại trừ có lý do phải xanh: %v", p)
	}
	// Một token argv của lệnh ngoài (--x hoặc --x=giá trị, đứng một mình) được bỏ qua theo cấu trúc; câu có cờ rời thì không.
	for lit, want := range map[string]bool{
		"--name-only": false, "--format=%H": false, "-n": false, "--git-dir=": false,
		"dùng --frobnicate nếu muốn": true, "--name-only rồi tiếp": true, "(--git local)": true, "chạy `bint doctor`": true, "không có gì": false,
	} {
		if got := inventoried(lit); got != want {
			t.Errorf("inventoried(%q) = %v, muốn %v", lit, got, want)
		}
	}
	// Đưa vào loại trừ (có lý do) thì xanh; loại trừ không khớp literal nào thì đỏ; thiếu lý do thì đỏ.
	ok := []exclusion{{"app/fake.go", "bint hook claude", rCLI}}
	if p := checkInventory(cat, []lit{unknown}, ok); len(p) != 0 {
		t.Fatalf("loại trừ có lý do phải xanh: %v", p)
	}
	if p := checkInventory(cat, []lit{known}, ok); len(p) != 1 || !strings.Contains(p[0], "thừa") {
		t.Fatalf("loại trừ thừa phải đỏ: %v", p)
	}
	if p := checkInventory(cat, []lit{unknown}, []exclusion{{"app/fake.go", "bint hook claude", ""}}); len(p) == 0 {
		t.Fatal("loại trừ thiếu lý do phải đỏ")
	}
}
