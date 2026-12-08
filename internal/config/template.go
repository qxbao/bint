package config

import (
	"fmt"
	"strconv"
	"strings"
)

// InitParams là các giá trị `bint init` điền vào tệp cấu hình mới.
type InitParams struct {
	ProjectName           string
	Harnesses             []string
	DefaultHarness        string
	SuggestedTestCommand  string
	SuggestedSetupCommand string
	// KeepGenericModel: harness → khoá model chung đã đặt tay; khối models của harness đó
	// được để trống (chỉ dùng khi nâng cấu hình cũ, Upgrade).
	KeepGenericModel map[string]string
}

// Render sinh nội dung .bint/config.yml có chú thích. Kết quả luôn giải mã được
// bằng Decode và qua Validate (được kiểm thử).
func Render(p InitParams) string {
	if len(p.Harnesses) == 0 {
		p.Harnesses = []string{"claude"}
	}
	if p.DefaultHarness == "" {
		p.DefaultHarness = p.Harnesses[0]
	}
	h := p.DefaultHarness
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# Cấu hình Bint — schema v%d. Tệp này được commit; giá trị riêng của máy\n", SchemaVersion)
	w("# đặt trong .bint/local.yml (không commit). Xem `bint doctor` để kiểm tra.\n")
	w("version: %d\n\n", SchemaVersion)
	w("project:\n  name: %s\n  root: auto\n\n", quote(p.ProjectName))
	w("state:\n  dir: auto                 # mặc định: ${XDG_STATE_HOME}/bint/<repo-id>, nằm ngoài repository\n\n")
	w("harnesses:\n  enabled:\n")
	for _, e := range p.Harnesses {
		w("    - %s\n", e)
	}
	w("  default: %s\n", h)
	w("  # models: model của từng role khi role chạy trên harness đó (bint run, /b-do, bint evolve).\n")
	w("  # Ưu tiên: --model > harnesses.<h>.models.<role> > model chung > mặc định của harness; \"\" = bỏ qua.\n")
	w("  # Role tuỳ biến của flow (.bint/flows): thêm khoá cùng cấp dưới models, ví dụ test-writer: \"sonnet\"; role chưa đặt dùng model của role gốc theo kind của bước.\n")
	w("  # efforts: mức suy luận (reasoning effort) theo role, cùng cú pháp models; rỗng/{} = Bint không truyền, harness tự quyết (vd. model_reasoning_effort của ~/.codex/config.toml).\n")
	w("  # claude/antigravity: low|medium|high|xhigh|max (--effort); codex: minimal|low|medium|high|xhigh (-c model_reasoning_effort; tuỳ model, máy chủ có thể từ chối mức model không hỗ trợ); omp: chưa hỗ trợ. Ví dụ hạ riêng b-goal: efforts: { goal: medium }\n")
	w("  claude:                   # Claude Code: quyền/công cụ đặt ở workflow.agent và eval.agent\n")
	writeModels(&b, p, "claude")
	w("    pricing: {}             # giá model ghi đè bảng dựng sẵn khi tính chi phí bước chạy bằng subagent (USD/triệu token); ví dụ:\n")
	w("                            #   claude-sonnet-5-5: { input_usd_per_mtok: 2, output_usd_per_mtok: 10, cache_write_usd_per_mtok: 2.5, cache_read_usd_per_mtok: 0.1 }\n")
	w("                            # cache để 0 = suy từ giá input (ghi 1,25 lần, đọc 0,1 lần); model không có giá thì chi phí là unknown\n")
	w("    profile: \"\"             # tên profile bint iso (bint iso create claude --name <tên>); rỗng = tài khoản thật. Nên đặt ở .bint/local.yml hoặc cấu hình toàn cục (tên là của máy)\n")
	w(`  codex:                    # bint run / bint eval với Codex (codex exec --json, sandbox workspace-write)
    binary: ""              # rỗng = tìm trong PATH
    model: null             # model chung khi role không đặt model riêng
    extra_args: []
`)
	writeModels(&b, p, "codex")
	w(`    profile: ""             # tên profile bint iso (bint iso create codex --name <tên>); rỗng = tài khoản thật. Nên đặt ở .bint/local.yml hoặc cấu hình toàn cục
`)
	w(`  antigravity:              # bint run / bint eval với Antigravity CLI (agy -p --output-format json)
    binary: ""
    model: null
    extra_args: []          # ví dụ ["--sandbox"]; Bint không tự thêm --dangerously-skip-permissions
`)
	writeModels(&b, p, "antigravity")
	w(`  omp:                      # bint run / bint eval với omp (omp -p --mode json; chi phí thật, --max-cost)
    binary: ""
    model: null             # null = model mặc định của omp (modelRoles.default); nhận provider/model, ví dụ "anthropic/claude-sonnet-5-5"
    extra_args: []          # ví dụ ["--thinking", "low"]
`)
	writeModels(&b, p, "omp")
	w("\n")
	w("roles:                      # harness chạy mỗi role; model lấy từ harnesses.<harness>.models.<role>\n")
	w("  # role tuỳ biến của flow (.bint/flows): thêm khoá cùng cấp, ví dụ test-writer: codex; role chưa đặt đi theo role gốc theo kind của bước (plan: planner, implement: implementer, review: reviewer)\n")
	w("  planner: %s     # b-req\n  implementer: %s # b-feat\n  reviewer: %s    # b-review\n  evolver: %s     # bint evolve propose\n  reflector: %s   # bint evolve propose (bài học từ thất bại)\n\n",
		pad(h, 11), pad(h, 11), pad(h, 11), pad(h, 11), pad(h, 11))
	w(`context:
  max_tokens: 6000
  interfaces:
    mcp: true
    path_hooks: true
    cli: true
  retrieval:
    lexical: true
    structural: true
    semantic: false
  freshness:
    verify_changed_sources: true
    fingerprint: symbol     # symbol | hunk | file
  path_max_items: 5         # số mục tối đa chèn cho một tệp (hook theo đường dẫn)
  path_hook_timeout_ms: 1500   # hook quá hạn thì bỏ qua, không chặn agent
  lessons:                  # bài học từ thất bại (bint experience show)
    global_k: 3             # số bài học chung luôn chèn mỗi lượt (0 = không chèn)
    max_tokens: 600         # ngân sách token của phần bài học, tách khỏi tri thức (0 = tắt)
  history:                  # công cụ MCP lịch sử theo tệp: history_for_paths, run_get (không áp cho đánh giá)
    enabled: false          # true = bint mcp serve thêm hai công cụ chỉ đọc
    max_runs: 10            # số lượt chạy mặc định history_for_paths trả về (1..50)

knowledge:
  require_human_approval_for: [rule]   # luôn chứa rule: chỉ người mới duyệt được quy tắc bắt buộc
  agents_md_max_items: 15              # số mục tối đa trong khối Bint của AGENTS.md
  stale_deprecate_days: 30             # stale quá hạn → đề xuất deprecated (không tự chuyển)

memory:
  enabled: true
  scope: project
  retention_days: 90

eval:
  # Bint không chạy lệnh nào cho tới khi bạn xác nhận bằng cách điền hai khoá dưới.
  test_command: null
  setup_command: null
`)
	if p.SuggestedTestCommand != "" {
		w("  suggested_test_command: %s   # phát hiện khi init, chưa xác nhận\n", quote(p.SuggestedTestCommand))
	}
	if p.SuggestedSetupCommand != "" {
		w("  suggested_setup_command: %s  # phát hiện khi init, chưa xác nhận\n", quote(p.SuggestedSetupCommand))
	}
	w(`  repeats: 3
  arms: [none, minimal, bint]
  leakage_mode: strict      # strict | economy
  budget_usd: null          # bắt buộc đặt trước khi chạy tự động
  keep_bases: false         # true = giữ kho đệm commit gốc giữa các đợt (nhanh hơn, tốn đĩa)
  base_cache_max_mb: 0      # khi keep_bases: trần dung lượng kho đệm, xoá kho dùng lâu nhất trước (0 = không giới hạn)
  base_depth: 0             # 0 = nạp đầy đủ lịch sử tới commit gốc; N > 0 = nạp nông (giữ 0 để so sánh với số liệu cũ)
  min_free_mb: 1024         # dừng nếu sau khi tạo kho đệm đĩa còn ít hơn mức này (MB)
  prior_run_usd: 0.5        # chi phí tiên nghiệm mỗi lượt khi chưa có lịch sử; lượt không bắt đầu nếu ngân sách còn lại nhỏ hơn mức này (0 = tắt)
  harness: claude           # claude | codex | antigravity | omp
  timeout_minutes: 30       # mỗi lượt chạy tác nhân
  minimal_source: knowledge   # nhánh "minimal": knowledge = AGENTS.md dựng từ tri thức; file = minimal_context
  minimal_context: .bint/evals/minimal.md   # AGENTS.md viết tay khi minimal_source: file
  minimal_include_candidates: false         # đưa cả mục chưa duyệt vào nhánh minimal
  agent:
    model: null             # null = mặc định của harness
    permission_mode: acceptEdits
    allowed_tools: [Read, Edit, Write, Glob, Grep, Bash]
    setting_sources: "project,local"   # không nạp hook/cấu hình cấp người dùng
    extra_args: []
  mine:                     # tiêu chí chọn commit làm tác vụ (bint eval mine)
    max_commits: 2000
    min_source_lines: 3
    max_source_lines: 400
    max_files: 12
    min_message_chars: 20
    test_patterns: []       # rỗng = mẫu dựng sẵn (_test.go, test_*.py, *.spec.ts, ...)
    ignore_patterns: []

evolution:
  enabled: true
  mode: propose
  execution: manual         # manual | deferred (mục 13.4): deferred = Bint đánh dấu yêu cầu tiến hoá khi đủ
                            # bằng chứng mới và xử lý ở lần gọi CLI phù hợp tiếp theo (bint status, bint evolve process)
  deferred:
    max_per_run: 2          # số yêu cầu xử lý tối đa mỗi lần gọi CLI
    budget_usd: null        # ngân sách agent evolver khi xử lý tự động; null = chỉ yêu cầu không cần mô hình
  trigger:
    min_similar_runs: 3
    min_new_evidence: 2
  evaluation:               # bint evolve evaluate (đối chiếu base/candidate, mục 11.2)
    enabled: true
    max_candidates: 2       # số đề xuất tối đa mỗi lần bint evolve propose
    metric: pass_rate       # thước đo chính chọn trước: pass_rate | cost_usd | turns
    min_effect: 0.15        # mức cải thiện tỷ lệ đạt muốn phát hiện (ước tính cỡ mẫu); +10 điểm %% không phát hiện được với tác vụ của một repository
    non_inferiority_margin: 0.10   # tỷ lệ đạt được phép giảm tối đa khi loại bỏ tri thức
    repeats: 0              # số lần lặp mỗi nhánh; 0 = bộ lập kế hoạch Probe chọn R (1..max_repeats), > 0 = cố định R
    max_repeats: 8          # R tối đa mà bộ lập kế hoạch được chọn
    effect_sd: 0.15         # σ_b: độ lệch chuẩn giữa các tác vụ của hiệu ứng thật (khi lịch sử không đủ để đo)
    budget_usd: null        # ngân sách đã duyệt cho một lần đối chiếu; null = chưa duyệt
    delivery: bint          # cách đưa tri thức ở cả hai nhánh: bint | minimal
    leakage_mode: economy   # strict | economy (mục 12.3)
  adoption:
    auto_low_risk: false    # bint evolve cycle tự áp dụng đề xuất rủi ro thấp chỉ tạo mục mới (candidate) đã supported độc lập trên test
    bind_to_model_version: true

tasks:
  ledger: git               # nơi lưu phiếu tác vụ: git (bản chiếu bền ở .bint/tasks/<ID>/ trong cây làm việc, commit cùng mã, tự nhập sau git pull; Bint không tự commit) | local (chỉ thư mục trạng thái cục bộ)

workflow:                   # workflow gốc do Bint điều phối (bint run)
  max_review_rounds: 2      # số vòng sửa tối đa sau review của b-do (n vòng sửa = tối đa n+1 vòng review); hết vòng thì người chọn chấp nhận / sửa thêm một vòng / huỷ; review còn giảm số phát hiện nghiêm trọng thì sửa tiếp tới trần 2 lần số này, không giảm thì dừng
  fast_path: false          # true = Bint tự chọn đường nhanh của b-do cho yêu cầu ngắn, mơ hồ, rủi ro thấp (bỏ b-req, một phiên b-feat, cổng kiểm chứng, một vòng review, tối đa một vòng sửa); false = Classify quyết như thường (yêu cầu mơ hồ vào b-req; việc nhỏ hoặc yêu cầu ngắn nêu rõ chỗ sửa có thể bỏ b-req), đường nhanh chỉ chạy khi người dùng chọn (bint run b-do --fast, /b-do-fast)
  small_plan_max_files: 5   # kế hoạch b-req là nhỏ (b-feat chạy ngay, không dừng chờ người) khi số tệp và số nhóm bề mặt trong plan không quá ngưỡng này và các điều kiện khác đạt (không giai đoạn hoãn, có kiểm tra mục tiêu, không chạm đường dẫn bảo vệ); 0 = mọi kế hoạch dừng chờ người
  timeout_minutes: 60       # mỗi bước agent
  slice_timeout_minutes: 30    # kế hoạch lớn của b-do chạy theo lát mỏng (mỗi nhóm bề mặt một b-feat, tối đa số phút này; lát không giảm ô đỏ của kiểm tra mục tiêu hoặc làm đỏ test cũ thì được giữ cây và dừng blocked chờ người: resume --slice keep|discard|more); 0 = tắt, chạy một b-feat
  slicing: auto                # khi nào chia kế hoạch lớn thành lát mỏng: auto (theo dòng "Chia lát" trong mục Chiến lược thực thi của plan.md) | off (không bao giờ) | always (như cũ, không cần plan chọn); cần slice_timeout_minutes > 0
  goal_check: auto             # khi nào chạy b-goal (kiểm tra mục tiêu độc lập): auto (theo dòng "Kiểm tra mục tiêu độc lập" trong plan.md) | off | always; --fast bỏ cả hai
  # variant: bprime           # luồng b-do của tác vụ MỚI, chốt một lần lúc lập phiếu: bprime (mặc định, luồng B′: b-req chỉ hỏi khi thiếu đặc tả và chỉ ghi danh sách "xong là gì" ngắn) | classic (luồng cũ)
  # probe_catalog: ""         # (luồng B′) tệp danh mục loại đầu vào, đường dẫn tương đối gốc repo (ví dụ danh sách quy tắc gitleaks/detect-secrets): thăm dò phải phủ mỗi mục hoặc ghi lý do loại trừ; rỗng = không dùng
  # probe_confirm: false      # (luồng B′) true = sau khi thăm dò đóng băng, dừng chờ người xem danh sách loại đầu vào và bổ sung loại còn thiếu (bint run resume <id> --answer "…")
  # budget_minutes: 0         # (luồng B′) trần tổng thời gian của các lượt b-feat trong một lần chạy b-do; Bint giữ sẵn review_reserve_minutes cho review và một vòng sửa; 0 = tắt
  # review_reserve_minutes: 0  # (luồng B′) phần của budget_minutes giữ cho review và một vòng sửa; 0 = 25 phút
  max_diff_lines: 0           # trần số dòng thêm+xoá (bỏ tệp kiểm tra mục tiêu đóng băng) của mỗi lát so với điểm xanh, hoặc của phần b-feat đã làm khi không chia lát; vượt thì coi như kiểm chứng không qua (lát được giữ cây chờ người / vào vòng sửa); 0 = tắt
  verify_timeout_minutes: 15   # lệnh kiểm chứng của phiếu tác vụ
  # idle_timeout_minutes: 0   # dừng bước agent khi harness im lặng quá số phút này (treo), resume nối tiếp được; 0 = 30 phút, -1 = tắt
  # idle_timeout_role_minutes: {}   # trần im lặng riêng theo role của bước workflow (vd. { goal: 25 }), thắng idle_timeout_minutes cho role đó; 0 = dùng trần chung, -1 = tắt cho role đó. Không đặt: role goal (b-goal) dừng sau 20 phút im lặng khi idle_timeout_minutes còn mặc định (đo: lượt b-goal bình thường im tối đa ~8 phút), role khác theo idle_timeout_minutes; không áp cho evolver, reflector, skill-tester
  external_retry: ["30s", "2m", "5m"]   # lịch chờ giữa các lần Bint tự nối tiếp phiên cũ khi bước dừng vì lỗi ngoại cảnh (5xx/529 quá tải, hạn mức, mất kết nối, harness chết); số phần tử = số lần thử tối đa; hạn mức có giờ reset trong thông báo thì chờ tới giờ đó (tối đa 6h, không đổi bởi khoá này); [] = tắt
  isolation: auto           # nơi tác vụ chạy, chọn một lần lúc lập phiếu: auto (sửa thẳng trên cây đang làm, vào worktree riêng khi cây đó đang có tác vụ khác chưa xong) | shared | worktree
  # preexisting_red: ask     # (bật tay) cổng done gặp test đỏ sẵn ở mốc tác vụ (vẫn đỏ khi chạy lại tuần tự lúc máy rảnh): ask = chờ người quyết | accept = cho done khi tác vụ không đổi gói của các test đó
  driver: process           # ai chạy các bước của tác vụ mới: process (bint run tự gọi harness) | session (phiên đang mở chạy bước bằng subagent: bint run next → Agent → bint run complete)
  commit: auto              # Bint có tự commit các tệp của tác vụ khi tác vụ done không, chọn một lần lúc lập phiếu: auto (commit riêng các tệp của tác vụ; bỏ qua có ghi chú khi lẫn thay đổi của người dùng, hook pre-commit lỗi hay repo đang merge/rebase) | off (để chưa commit); cờ --no-commit thắng khoá này
  verify:                   # mọi lần chạy test của tác vụ chạy các test bị ảnh hưởng do bgraph chọn; verify.command của phiếu chỉ chạy khi bgraph đòi chạy cả bộ
    affected_command: ""    # lệnh chạy một danh sách tệp test, có {test_files} hoặc {test_dirs}; chỉ dùng khi bgraph không dựng được lệnh cho các tệp đó (vd. kiểm tra mục tiêu viết bằng shell); rỗng = verify.command
    bint_config_full: true  # true = thay đổi trong .bint/** là thay đổi như mọi tệp khác; false = bỏ .bint/** khỏi tập thay đổi
    # dynamic: auto         # (bật tay) lớp dynamic của bgraph (bản ghi theo từng test do bgraph record ghi, thu hẹp thêm đơn vị bị nới): auto = theo [dynamic_layer] của bgraph.toml | on = bật mọi hệ sinh thái có lớp dynamic | off = tắt kể cả khi bgraph.toml bật
    # dynamic_record: auto  # (bật tay) tự ghi/làm mới bản ghi của lớp dynamic ngầm khi dynamic bật mà bản ghi thiếu/cũ (chỉ khi cây chính sạch; mỗi khi HEAD đổi, không thì vài giờ một lần): auto | off = chỉ ghi tay bằng "bint test record"
    # runner_args: {}       # (bật tay; mẫu chỉ ghi chú thích để binary cũ vẫn nạp được config) tham số thêm vào lệnh test do bgraph dựng, theo runner, vd. {go: ["-timeout=30m"], jest: ["--runInBand"], pytest: ["-n", "auto"]}; go không có khoá thì chép cờ của verify.command khi đó là go test thuần; go: [] = tắt; monorepo: khoá <runner>@<thư mục project> (vd. go@server: ["-tags=dev"]) chỉ áp cho project đó và thắng khoá <runner>
    # runner_env: {}        # (bật tay) biến môi trường KEY=VALUE cho lệnh test do bgraph dựng, cùng khoá với runner_args, vd. {go: ["CGO_ENABLED=0"]}; cả hai được chuyển cho bgraph để lớp dynamic ghi và dùng bản ghi đúng với chúng
`)
	w(`  perf:                     # cổng hồi quy hiệu năng (tuỳ chọn): đo mốc trước b-feat đầu tiên và đo lại sau mỗi b-feat (nhỏ nhất của 3 lần, giây)
    command: ""             # lệnh đo, ví dụ "go test -run xxx -bench Hot ./..."; rỗng = tắt; chỉ chạy khi lệnh kiểm chứng đã được xác nhận
    max_slowdown: 1.5       # chậm hơn mốc quá số lần này (và quá sàn nhiễu 0,1 giây) hoặc lệnh thoát khác 0 thì coi như kiểm chứng không qua
  # ui_preview:             # (bật tay; mẫu chỉ ghi chú thích để binary cũ vẫn nạp được config, mặc định dưới đây vẫn có hiệu lực) Bint chụp giao diện sau b-feat khi tác vụ sửa tệp giao diện: ảnh toàn trang vào đề bài b-review và vòng sửa; tràn ngang coi như kiểm chứng không qua
  #   mode: auto            # auto = chụp khi có cách chụp (tệp .html tác vụ sửa, hoặc url bên dưới) | off = không chụp
  #   command: ""           # lệnh chạy app trước khi chụp, ví dụ "npm run dev" (tắt sau khi chụp; chỉ chạy khi lệnh kiểm chứng đã được xác nhận); rỗng = không chạy gì
  #   url: ""               # gốc của app, ví dụ "http://localhost:5173"; rỗng = chỉ chụp tệp .html tác vụ đã sửa qua file://
  #   routes: ["/"]         # đường dẫn chụp khi có url
  #   widths: [375, 1280]   # độ rộng khung nhìn (px), mỗi độ rộng một ảnh toàn trang
  #   browser: ""           # đường dẫn Chrome/Edge/Chromium; rỗng = tìm trên máy (không có thì bỏ bước chụp, không chặn)
  worktree:                # chỉ dùng khi tác vụ chạy trong worktree riêng
    copy: []                # glob (tương đối với gốc repo) của tệp bị gitignore cần chép vào worktree, ví dụ [".env", "config/*.local.json"]
    setup_command: ""       # chạy trong worktree mới tạo, ví dụ "npm ci"; lỗi thì tác vụ failed
    # regenerate: []        # (bật tay) tệp sinh tự động + lệnh sinh lại, vd. [{paths: ["gen/**", "testdata/golden.json"], command: "make gen"}]: đưa về mà xung đột chỉ còn ở các tệp này thì giữ bản cây gốc, đưa phần còn lại về rồi chạy lệnh ở cây gốc (chỉ khi security.require_approval_for_commands: false; bật thì chỉ nhắc lệnh)
  agent:
    model: null
    permission_mode: acceptEdits
    allowed_tools: [Read, Edit, Write, NotebookEdit, Glob, Grep, Bash, Monitor, TaskStop, WebSearch, "mcp__bint__*"]   # bước có quyền ghi (b-feat); Monitor/TaskStop: theo dõi và dừng lệnh chạy nền
    readonly_tools: [Read, Glob, Grep, "Bash(bint:*)", "Bash(git diff:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git status:*)", "Bash(grep:*)", "Bash(git grep:*)", "Bash(git ls-files:*)", WebSearch, "mcp__bint__*"]   # b-req, b-review
    setting_sources: ""     # rỗng = mặc định của harness (gồm hook ghi nhận)
    extra_args: []

limits:
  per_run:
    max_cost_usd: null
    max_turns: null
  workflows: {}             # ví dụ: {b-do: {max_cost_usd: 5}, b-feat: {max_turns: 60}}; khoá cũng nhận tên flow tuỳ biến (tổng cả flow) hoặc id một bước của flow
  protected_paths:
    - "migrations/**"
    - ".github/workflows/**"

security:
  allow_external_agents: false
  allow_network_in_evals: false
  require_approval_for_commands: true

mcp:                        # MCP dự án dùng và cấp cho agent (bint mcp list/grants); đăng ký trên máy: bint mcp add
  services: {}              # ví dụ: {codegraph: {}, specmatic: {required: false, options: {specs: "api/**/*.yaml"}}}; service thuộc danh mục của Bint
  grants: {}                # role (tên tự do) → [<service>.<nhóm> | <service>.*]; ví dụ: {planner: [codegraph.explore], interactive: [deepwiki.read]}

ui:
  language: auto            # giao diện TUI: auto | vi | en (auto: theo BINT_LANG, LANG; mặc định vi)
  layout: {}                # tỉ lệ pane trái theo màn (20–80 phần trăm), vd {knowledge: 55}; TUI tự ghi vào .bint/local.yml khi đổi
  advanced: false           # TUI: true = chế độ nâng cao (hiện đủ tab và thao tác); false = cơ bản; phím M trong TUI đổi và tự ghi vào .bint/local.yml

iso:                        # profile tài khoản của harness (bint iso); cài đặt của máy: nên đặt ở cấu hình toàn cục hoặc .bint/local.yml
  home: auto                # auto = <thư mục dữ liệu người dùng>/bint/iso, hoặc đường dẫn tuyệt đối; BINT_ISO_HOME ghi đè
  cache: shared             # shared (dùng chung cache thật của máy) | private (giữ cache trong profile, dọn theo cache_ttl)
  share: [cache, npm, pnpm-store, uv-data, go-mod, cargo-registry, bun]   # mục chia sẻ khi cache: shared
  cache_ttl: 720h           # tuổi tối đa của cache riêng (chỉ khi cache: private)
  sessions_ttl: 2160h       # tuổi tối đa của lịch sử phiên trong profile (90 ngày); 0 = không dọn
  gc_interval: 6h           # chu kỳ dọn nhẹ tự động khi chạy profile
  tmp_ttl: 24h              # tuổi tối đa của mục trong thư mục tạm khi profile còn daemon sống
  pass_env: []              # biến môi trường giữ lại cho harness dù iso gỡ theo mặc định (vd credential)
  drop_env: []              # biến môi trường gỡ thêm
`)
	return b.String()
}

// writeModels ghi khối "models:" (thụt 4) cho một harness.
func writeModels(b *strings.Builder, p InitParams, harness string) {
	b.WriteString("    models:\n")
	m, comment := DefaultRoleModels(harness), ""
	if g := p.KeepGenericModel[harness]; g != "" {
		m, comment = RoleModels{}, "   # trống = "+g
	}
	for _, role := range RoleNames {
		fmt.Fprintf(b, "      %s %s%s\n", pad(role+":", 13), quote(m.For(role)), comment)
	}
	// efforts: không đặt mặc định nào (harness tự quyết); chú thích nêu các mức harness nhận.
	levels := "chưa hỗ trợ, bint doctor cảnh báo nếu đặt"
	if l := EffortLevels[harness]; len(l) > 0 {
		levels = strings.Join(l, "|")
	}
	fmt.Fprintf(b, "    efforts: {}             # mức suy luận theo role, ví dụ { goal: medium }; {} = harness tự quyết. Mức: %s\n", levels)
}

// pad thêm khoảng trắng bên phải cho thẳng cột chú thích.
func pad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

// quote trả về chuỗi YAML an toàn (dạng JSON string, hợp lệ trong YAML).
func quote(s string) string { return strconv.Quote(s) }
