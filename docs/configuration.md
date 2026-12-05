# Cấu hình Bint

Bint dùng cấu hình YAML (`version: 1`). Mẫu đầy đủ kèm chú thích nằm ở
[`internal/config/template.go`](../internal/config/template.go); định nghĩa struct, giá trị mặc định
và điều kiện kiểm tra nằm ở [`internal/config/config.go`](../internal/config/config.go).

## Tạo, nạp và nâng cấp

```sh
bint init --harness claude,codex --hooks   # tạo .bint/config.yml nếu chưa có
bint init --update                         # bổ sung khoá mới vào .bint/config.yml đã có (có sao lưu)
bint doctor                                # kiểm tra tính hợp lệ của cấu hình và môi trường
```

**Thứ tự nạp theo lớp** (lớp sau ghi đè trường có mặt ở lớp trước; danh sách YAML thay thế toàn bộ
danh sách của lớp trước):
1. Giá trị mặc định tích hợp (`config.Default()`).
2. Cấu hình người dùng: `<UserConfigDir>/bint/config.yml` (`BINT_CONFIG_HOME` ghi đè thư mục gốc).
3. Cấu hình dự án: `.bint/config.yml` (commit để dùng chung trong nhóm).
4. Cấu hình cục bộ theo máy: `.bint/local.yml` (được `bint init` thêm vào `.gitignore` / `exclude`).

Ngoài ra, tệp `.bint/harness/strategy.yml` ở trạng thái `verified` ghi đè một tập con `context.*`
(`max_tokens`, `path_max_items`, `lessons.global_k|max_tokens`, `interfaces.mcp|path_hooks`) và được chèn
**giữa lớp 3 và lớp 4**, nên `.bint/local.yml` vẫn ghi đè được. Tệp `candidate`/`deprecated` không có
hiệu lực; tệp `verified` bị hỏng bị bỏ qua và `bint doctor` cảnh báo lý do. Xem
[harness-components.md](harness-components.md).

Bộ đọc YAML bật `KnownFields(true)` nên mọi khoá lạ hoặc gõ sai tên đều báo lỗi ngay khi nạp.
`bint init` không ghi đè `.bint/config.yml` đã có; khi nâng cấp Bint (`bint update` chỉ build lại và cài
binary), chạy `bint init --update` để chèn các khoá mới kèm chú thích mà vẫn giữ nguyên giá trị hiện tại
và sao lưu tệp cũ vào `<state>/backups/` (xem trước diff ở thẻ Cấu hình của TUI, phím `U`). Skill `b-config`
sửa cấu hình thay người dùng rồi kiểm lại bằng `bint doctor`. Nếu cấu hình cũ đã đặt mô hình chung nhưng chưa có bảng `models`
theo role, `init --update` để trống các khoá mô hình theo role mới nhằm giữ nguyên hành vi chọn mô
hình trước đó.

## Dự án và thư mục trạng thái

| Khoá | Mặc định | Ý nghĩa |
|---|---|---|
| `version` | `1` | Phiên bản schema cấu hình (bắt buộc bằng `1`). |
| `project.name` | `""` (`init` điền tên thư mục) | Tên dự án. |
| `project.root` | `"auto"` | Trường dự phòng trong schema; gốc repository luôn xác định qua Git. |
| `state.dir` | `"auto"` | Đường dẫn tuyệt đối tới thư mục trạng thái của repository (ngoài repository), hoặc `"auto"`. |

Với `state.dir: auto`, thư mục trạng thái là `<gốc>/<repo-id>` (trong đó `<repo-id>` tính từ
`git-common-dir` nên mọi worktree của cùng một repository dùng chung trạng thái). Thứ tự chọn `<gốc>`:
`BINT_STATE_DIR` → `$XDG_STATE_HOME/bint` → mặc định theo hệ điều hành (`~/.local/state/bint` trên
Linux, `~/Library/Application Support/bint/state` trên macOS, `%LOCALAPPDATA%\bint\state` trên Windows).
Nếu đặt `state.dir` là đường dẫn tuyệt đối (thường trong `.bint/local.yml`), Bint dùng thẳng đường dẫn
đó mà không nối thêm `<repo-id>`.

## Harness, role và mô hình

`harnesses.enabled` mặc định là `[claude]` (nhận các giá trị `claude`, `codex`, `antigravity`, `omp`);
`harnesses.default` mặc định là `claude` và phải nằm trong `harnesses.enabled`.

| Role | Vai trò | Mô hình mặc định (`claude` / `codex` / `antigravity`) |
|---|---|---|
| `roles.planner` | Lập kế hoạch (`b-req`) | `opus` / `gpt-6-astra` / `gemini-4-argon-high` |
| `roles.implementer` | Thực thi (`b-feat`) | `sonnet` / `gpt-6-luna` / `gemini-3.8-flash-medium` |
| `roles.goal` | Viết kiểm tra mục tiêu độc lập (`b-goal`, chỉ trong `b-do`); đặt qua khoá cùng cấp như role tuỳ biến. Chưa đặt thì theo `planner`, kể cả harness/model `planner` đã chụp khi resume phiếu cũ; chỉ được kiểm (harness đã bật) khi b-goal còn chạy được ở lượt đó | theo `models.goal`, không có thì theo `planner` |
| `roles.reviewer` | Đánh giá (`b-review`) | `opus` / `gpt-6-astra` / `gemini-4-argon-high` |
| `roles.evolver` | Soạn đề xuất tiến hoá L1/L2 | `opus` / `gpt-6-astra` / `gemini-4-argon-high` |
| `roles.reflector` | Rút bài học từ thất bại (kế hoạch E) | `opus` / `gpt-6-astra` (chỉ chạy trên `claude` và `codex`) |
| `roles.<tên>` | Role tuỳ biến của flow trong `.bint/flows` (xem dưới) | theo `models.<tên>`, không có thì theo role gốc của bước |
| `roles.skill-tester` | Agent chỉ đọc của `bint skill test` (kiểm thử skill tuỳ biến) | theo `roles.planner` / `models.planner` khi chưa đặt |

- **Thứ tự chọn harness trong workflow:** `--role <role>=<harness>` → `--harness` → `roles.<role>` →
  `harnesses.default` → `claude`. `roles.reflector` cần khoá toàn bộ công cụ nên chỉ chạy trên `claude` (`--tools ""`) và `codex` (app-server cô lập,
  không công cụ); `roles.evolver` chỉ chạy trên `claude` và `codex` (chỉ đọc). Khi dùng Antigravity hoặc omp làm harness chính, giữ
  `roles.reflector` và `roles.evolver` ở `claude` hoặc `codex` nếu muốn tiến hoá tri thức.
- **Role tuỳ biến (flow):** khoá cùng cấp với role cố định, ở `roles:` (harness) và `harnesses.<h>.models:` (mô hình), ví dụ
  `roles.test-writer: codex`, `harnesses.claude.models.test-writer: haiku`. Tên theo cú pháp id bước (chữ thường, số, gạch
  ngang, tối đa 40 ký tự), không trùng role cố định (`planner`, `implementer`, `reviewer`, `evolver`, `reflector`) và không phải
  `interactive`; harness phải là harness được hỗ trợ. Role chưa đặt rơi về role gốc theo kind của bước (plan → `planner`,
  implement → `implementer`, review → `reviewer`): harness theo `--role <gốc>` → `roles.<gốc>` → `harnesses.default`, mô hình
  theo `models.<gốc>`. Quyền MCP của role lấy từ `mcp.grants.<tên>` nếu khai báo, không thì từ `mcp.grants.<gốc>`. Các lớp cấu
  hình (toàn cục → dự án → `local.yml`) ghép role tuỳ biến theo từng khoá. Vì yaml nội tuyến không bắt khoá lạ, `bint doctor`
  cảnh báo role không thuộc bước nào của flow.
- **Thứ tự chọn mô hình:** `--model` → `harnesses.<harness>.models.<role>` → mô hình chung
  (`workflow.agent.model` cho Claude; `harnesses.<harness>.model` cho Codex/Antigravity) → mặc định
  của CLI. Tên mô hình không được chứa khoảng trắng; đặt chuỗi rỗng `""` ở mô hình theo role để rơi
  xuống mô hình chung.
- **Mức suy luận theo role `harnesses.<h>.efforts.<role>`** (mặc định `{}`): cùng cú pháp và cùng cách rơi về role gốc như
  `models` (role cố định, role tuỳ biến như `goal` ở khoá cùng cấp; `efforts.goal` chưa đặt thì theo `efforts.planner`). Rỗng
  hoặc không đặt = Bint không truyền gì, harness tự quyết như trước (vd. `model_reasoning_effort` trong `~/.codex/config.toml`).
  Giá trị và cách truyền (đối chiếu bằng `--help` của CLI):

  | Harness | Giá trị | Cách Bint truyền |
  |---|---|---|
  | `claude` | `low`, `medium`, `high`, `xhigh`, `max` | `claude -p --effort <v>` |
  | `codex` | `minimal`, `low`, `medium`, `high`, `xhigh` | `codex exec -c model_reasoning_effort="<v>"` |
  | `antigravity` | `low`, `medium`, `high`, `xhigh`, `max` | `agy --effort <v>` |
  | `omp` | (chưa hỗ trợ) | không truyền; `bint doctor` cảnh báo "bỏ qua" khi đặt |

  Tập của codex là phần CLI nhận; mức dùng được còn phụ thuộc model, model không hỗ trợ một mức thì máy chủ có thể từ chối lượt chạy (Bint không kiểm trước). Giá trị ngoài tập của harness là lỗi cấu hình (`harnesses.codex.efforts.goal: mức "ultra" không hợp lệ`). Cờ nằm trước
  `extra_args`, nên `extra_args` vẫn ghi đè được. Effort chỉ áp cho bước workflow của `bint run`/`/b-do` chạy bằng driver
  process (không áp cho `bint eval`, `bint evolve`, `bint skill test`: `NewAgent` bỏ effort ở chế độ đánh giá). Driver session (`workflow.driver: session`) chạy role claude bằng subagent và subagent không nhận effort: `harnesses.claude.efforts` không áp, không được ghi vào `agent_choices`, `bint run next` ghi chú một lần ở bước subagent đầu và `bint doctor` cảnh báo; role gán codex/antigravity vẫn chạy bằng tiến trình Bint dựng (action `process`) nên nhận efforts bình thường. Lựa chọn
  được chụp cùng harness/model vào `agent_choices.<role>.effort` của phiếu (resume không đổi dù cấu hình đổi; phiếu tạo trước
  khi có khoá này giữ "harness tự quyết"), ghi ở `effort` của `workflow.started` và hiện ở cột AGENT của `bint run`
  (`codex/gpt-6.2-sol (effort medium)`). Ví dụ hạ riêng `b-goal` xuống `medium` mà không đụng vai khác:

  ```yaml
  harnesses:
    codex:
      efforts:
        goal: medium        # b-goal; planner/implementer/reviewer vẫn theo ~/.codex/config.toml
  ```
- **Bảng giá model Claude `harnesses.claude.pricing`** (mặc định `{}`): dùng để quy token của subagent (driver session) ra
  USD khi `bint run complete --agent-id`. Khoá là id model (`claude-sonnet-5-5`; hậu tố ngày như `-20251001` được bỏ khi tra),
  giá trị gồm `input_usd_per_mtok`, `output_usd_per_mtok`, `cache_write_usd_per_mtok`, `cache_read_usd_per_mtok` (USD mỗi triệu
  token, không âm; hai giá cache để 0 ⇒ suy từ giá input: ghi 1,25 lần, đọc 0,1 lần). Cấu hình thắng bảng dựng sẵn trong mã
  (các model Claude hiện hành, nguồn <https://platform.claude.com/docs/en/about-claude/pricing> ngày 2026-11-12); model không
  có trong cả hai thì chi phí là `unknown`. Ví dụ: `pricing: { claude-sonnet-5-5: { input_usd_per_mtok: 2, output_usd_per_mtok: 10 } }`.
- **Cấu hình riêng của Codex / Antigravity / omp:** `harnesses.codex`, `harnesses.antigravity` và `harnesses.omp` có thêm
  `binary` (`""` = tìm `codex`/`agy`/`omp` trong `PATH`), `model` (`null`) và `extra_args` (`[]`).
- **omp (oh-my-pi):** mô hình mặc định theo role để trống, tức dùng `modelRoles.default` của omp; đặt tên kiểu
  `provider/model` (`anthropic/claude-sonnet-5-5`) hoặc tên mờ (`sonnet`). omp báo chi phí thật theo message nên
  `max_cost_usd` được áp bằng `--max-cost` (thoát 3 khi chạm trần); không có cờ giới hạn lượt. Bước chỉ đọc chạy với lớp
  `--config` tạm đặt `tools.approval` = `deny` cho `edit`/`write`/`ast_edit`/`notebook` (bash vẫn chạy, Bint kiểm cây làm việc
  sau bước); bước workflow chặn thêm `task` (agent con). Hook là extension `.omp/hooks/pre/bint.ts` do `bint init --hooks`
  sinh; MCP ở `.omp/mcp.json` (`bint init --mcp`).

Ví dụ kết hợp Claude (lập kế hoạch, review, tiến hoá) và Codex (thực thi):

```yaml
harnesses:
  enabled: [claude, codex]
  default: claude
  codex:
    models:
      implementer: gpt-6-luna
roles:
  implementer: codex
  reflector: claude
```

## Workflow và giới hạn vận hành

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `workflow.max_review_rounds` | `2` | Số vòng sửa sau `b-review` tối đa trong `b-do` (`0..10`); review còn giảm số phát hiện nghiêm trọng thì sửa tiếp tới trần `2 ×` số này, không giảm thì dừng ([workflows.md](workflows.md)). |
| `workflow.timeout_minutes` | `60` | Thời gian tối đa cho mỗi bước agent (`>= 1` phút). |
| `workflow.verify_timeout_minutes` | `15` | Thời gian tối đa cho lệnh kiểm chứng tác vụ (`>= 1` phút). |
| `workflow.idle_timeout_minutes` | `0` (bật tay) | Dừng bước agent khi harness không có đầu ra quá số phút này (treo), thay vì chờ hết `timeout_minutes`; `resume` nối tiếp được. `0` = 30 phút, `-1` = tắt (`>= -1`). |
| `workflow.idle_timeout_role_minutes` | `{}` (bật tay) | Trần im lặng riêng theo role của bước workflow (map role → phút, vd. `{goal: 25}`), thắng `idle_timeout_minutes` cho role đó; áp cho mọi bước agent chạy role ấy, kể cả thăm dò nền B′ của `b-goal` (role `goal`). `0` = dùng trần chung, `-1` = tắt cho role đó (`>= -1`). Không đặt khoá: role `goal` dừng sau **20 phút** im lặng khi `idle_timeout_minutes` còn mặc định (đo: lượt `b-goal` bình thường im tối đa ~8,4 phút; trần chung 30 phút để lượt treo chờ quá lâu); đã chỉnh `idle_timeout_minutes` (kể cả `-1`) thì `goal` theo trần chung đó; role khác luôn theo trần chung. Tên role phải đúng cú pháp tên role; tên không khớp bước nào (kể cả role chỉ khai ở `role:` của bước flow tuỳ biến) thì không có tác dụng. Không áp cho `evolver`, `reflector`, `skill-tester`, `interactive` (không chạy bước workflow): Validate từ chối. |
| `workflow.external_retry` | `["30s", "2m", "5m"]` | Lịch chờ giữa các lần Bint tự nối tiếp phiên cũ khi bước dừng vì lỗi ngoại cảnh (5xx/529 quá tải, hạn mức, mất kết nối, harness chết); số phần tử = số lần thử tối đa; `[]` = tắt. Mỗi phần tử là thời lượng dương (`30s`, `2m`). |
| `workflow.fast_path` | `false` | `true` = Bint tự chọn đường nhanh của `b-do` cho yêu cầu ngắn, mơ hồ, rủi ro thấp (bỏ `b-req`, một phiên `b-feat`, một vòng review); `false` = `Classify` quyết như thường, đường nhanh chỉ chạy khi người dùng chọn `bint run b-do --fast` hoặc `/b-do-fast` ([workflows.md](workflows.md)). |
| `workflow.small_plan_max_files` | `5` | Ngưỡng "kế hoạch nhỏ" sau `b-req`: số tệp và số nhóm bề mặt trong `plan.md` không quá ngưỡng (và các điều kiện khác đạt) thì `b-feat` chạy ngay, không dừng chờ người; `0` = mọi kế hoạch dừng chờ người (`>= 0`). |
| `workflow.slice_timeout_minutes` | `30` | Kế hoạch lớn của `b-do` chạy theo lát mỏng (mỗi nhóm bề mặt một `b-feat`); thời gian agent của lát là `min(timeout_minutes, khoá này)`. Lát quá trần hoặc không giảm ô đỏ của kiểm tra mục tiêu thì được giữ cây và `blocked` chờ người (`resume --slice keep\|discard\|more`). `0` = tắt lát mỏng (`>= 0`). |
| `workflow.slicing`, `workflow.goal_check` | `auto` | Khi nào chia lát mỏng / chạy `b-goal` (kiểm tra mục tiêu độc lập): `auto` = theo mục `## Chiến lược thực thi` của `plan.md`; `off` = không bao giờ; `always` = luôn. Chia lát còn cần `slice_timeout_minutes > 0`; `--fast` bỏ cả hai. |
| `workflow.max_diff_lines` | `0` | Trần số dòng thêm+xoá (bỏ tệp kiểm tra mục tiêu đóng băng) của mỗi lát so với điểm xanh, hoặc của phần `b-feat` đã làm khi không chia lát; vượt thì coi như kiểm chứng không qua. `0` = tắt (`>= 0`). |
| `workflow.variant` | `bprime` (bật tay) | Luồng `b-do` của tác vụ **mới**, chốt một lần lúc lập phiếu: `bprime` (`b-req` chỉ hỏi khi thiếu đặc tả, chỉ ghi danh sách "xong là gì" ngắn) hoặc `classic` (luồng cũ, chỉ để chọn lui). |
| `workflow.probe_catalog`, `workflow.probe_confirm` | `""`, `false` (bật tay) | Luồng B′: `probe_catalog` là tệp danh mục loại đầu vào (đường dẫn tương đối trong repo) mà bước thăm dò phải phủ từng mục hoặc ghi lý do loại trừ; `probe_confirm: true` dừng chờ người xem danh sách loại đầu vào sau khi thăm dò đóng băng. |
| `workflow.budget_minutes`, `workflow.review_reserve_minutes` | `0`, `0` (bật tay) | Luồng B′: trần tổng thời gian các lượt `b-feat` trong một lần chạy `b-do` (`0` = tắt); `review_reserve_minutes` là phần giữ sẵn cho review và một vòng sửa (`0` = 25 phút; phải nhỏ hơn `budget_minutes`). |
| `workflow.perf.command`, `workflow.perf.max_slowdown` | `""`, `1.5` | Cổng hồi quy hiệu năng (tuỳ chọn): đo lệnh trước `b-feat` đầu và sau mỗi `b-feat` (nhỏ nhất của 3 lần); chậm hơn mốc quá `max_slowdown` lần (`>= 1`, và quá sàn nhiễu 0,1 giây) hoặc lệnh thoát khác 0 thì coi như kiểm chứng không qua. `command` rỗng = tắt; chỉ chạy khi lệnh kiểm chứng của phiếu đã được người xác nhận. |
| `workflow.verify.bint_config_full` | `true` | Mọi lần chạy test của tác vụ chạy các test bị ảnh hưởng do bgraph chọn ([workflows.md](workflows.md#chọn-test-bị-ảnh-hưởng-bgraph-và-bint-test-affected)). `true` = thay đổi trong `.bint/**` là thay đổi như mọi tệp khác; `false` = bỏ `.bint/**` khỏi tập thay đổi. Sổ phiếu `.bint/tasks/**` luôn bị bỏ. |
| `workflow.verify.affected_command` | `""` | Lệnh chạy một danh sách tệp test (có `{test_files}` hoặc `{test_dirs}`), chỉ dùng cho cổng mục tiêu khi bgraph không dựng được lệnh cho tệp đóng băng (ví dụ kiểm tra viết bằng shell); rỗng = `verify.command`. |
| `workflow.verify.dynamic` | `auto` (không đặt) | Lớp dynamic của bgraph: bản ghi theo từng test (`bgraph record`) thu hẹp thêm các đơn vị test mà lớp tĩnh phải nới (import động, cả module JVM…), xem [docs/dynamic-layer.md của bgraph](https://github.com/qxbao/bgraph/blob/main/docs/dynamic-layer.md). `auto` = theo `[dynamic_layer] ecosystems` của `bgraph.toml`; `on` = bật cho mọi hệ sinh thái có lớp dynamic (Python, Node, JVM, .NET, Ruby, PHP); `off` = tắt kể cả khi `bgraph.toml` bật. Áp cho mọi lần chọn test của Bint (kiểm chứng, cổng mục tiêu, kiểm nền, `bint test affected`). Chưa có bản ghi dùng được thì lớp này không thu hẹp gì. |
| `workflow.verify.dynamic_record` | `auto` (không đặt) | Tự ghi/làm mới bản ghi của lớp dynamic. `auto`: khi lớp dynamic bật (`dynamic: on`, hoặc `bgraph.toml` bật mà chưa có bản ghi của hệ sinh thái đó, hoặc hệ sinh thái đã có tệp bản ghi không rỗng), lần chọn test kế tiếp tách một tiến trình nền chạy `bint test record --if-stale` (mọi hệ sinh thái, không riêng Go). Tiến trình đó hỏi `bgraph dynamic status` từng hệ sinh thái và chỉ ghi lại hệ nào thiếu hoặc cũ (chưa có bản ghi của môi trường hiện tại; với Go: còn bản ghi đầy đủ nào cũ ở HEAD; hệ khác: dưới nửa số bản ghi đầy đủ còn dùng được ở HEAD; bản ghi chưa đủ, như của test chạy git, không tính). Với Go, hàm test có bản ghi còn đúng không chạy lại, nên lượt làm mới chỉ chạy các hàm bị thay đổi ảnh hưởng, và lượt bị ngắt vẫn lưu phần đã xong (nếu HEAD và cây không đổi) nên lượt sau chạy tiếp. Tiến trình đó dùng một phần tư số CPU; chạy lại mỗi khi HEAD của cây chính đổi (commit, land, sửa lỗi; sau lần chọn test thì hai lượt cách nhau ít nhất 10 phút, còn ngay sau commit của Bint thì không chờ), còn HEAD đứng yên thì tối đa 6 giờ một lần (1 giờ nếu lỗi). Không cần cây chính sạch: cây sạch thì ghi tại chỗ; cây bẩn (khác HEAD theo tiêu chí của bgraph: tệp theo dõi bị sửa, tệp chưa theo dõi không bị ignore; `bgraph.toml` chưa theo dõi không tính) thì hệ Go ghi trong một worktree tạm tách rời ở HEAD (dưới thư mục tạm của Bint, gỡ ngay khi xong), nên không chờ người dùng commit (hệ khác giữ cách cũ: bỏ qua, thử lại sau 15 phút); tiến trình nền chạy ở ưu tiên thấp (Windows: BELOW_NORMAL; Unix: nice 10); bản ghi khoá theo đường dẫn tương đối và blob OID nên cây chính dùng được. Commit đến lúc một lượt đang ghi thì lượt đó, ghi xong và thấy HEAD đổi, ghi thêm một vòng cho HEAD mới (tối đa 5 vòng). Chi tiết: [workflows.md](workflows.md). Nhật ký: `<state>/bgraph/dynamic-refresh.log`. Đặt `BINT_DYNAMIC_RECORD_OFF=1` để tắt tạm. `off`: không bao giờ tự ghi. Ghi tay: `bint test record [--eco go,node] [--allow-dirty]`; xem trạng thái mới/cũ/thiếu: `bint test record --status [--json]`. |
| `workflow.verify.runner_args` | (không đặt) | Tham số thêm vào lệnh test do bgraph dựng, theo runner (`go`, `pytest`, `django`, `cargo`, `dotnet`, `maven`, `gradle`, `vitest`, `jest`, `phpunit`, `pest`, `rspec`, `minitest`…), vd. `{jest: ["--runInBand"], pytest: ["-n", "auto"]}`. Lệnh chọn lọc của bgraph chỉ là `<runner> <test>…`, không mang tùy chọn của `verify.command` (script `npm test`/`make test`, cờ timeout, cấu hình), nên kiểm hẹp có thể chạy khác kiểm rộng. `go test` chèn ngay sau `go test`, runner khác nối vào cuối. Runner `go` không có khoá thì Bint chép cờ của `verify.command` khi đó là `go test …` thuần (thiếu `-timeout` thì mỗi gói chết ở trần mặc định 10 phút); `go: []` tắt việc đó. Monorepo: khoá `<runner>@<thư mục project>` (thư mục project của lệnh bgraph dựng, tương đối gốc repo, vd. `go@server: ["-tags=dev"]`, `vitest@apps/web: ["--reporter=dot"]`) chỉ áp cho lệnh của project đó và thắng khoá `<runner>`; mọi module Go của phần chọn đều có khoá áp dụng thì Bint không cần đọc cờ của `verify.command`. `bint doctor` cảnh báo khi không đọc được cờ go test của lệnh kiểm thử (recipe gọi script, `env … go test`) mà còn module Go chưa có khoá: khi đó mọi lần chọn hẹp có test Go bị nới ra chạy cả lệnh. Bint chuyển cả `runner_args` (cùng cờ go test suy từ `verify.command` khi chưa có khoá `go`) sang bgraph: lớp dynamic ghi từng test với đúng tham số đó và chỉ dùng bản ghi khi tham số không đổi, nên lệnh hẹp chạy `-tags dev` không bị thu hẹp theo bản ghi làm không có tag; cờ chỉ đổi cách báo cáo hay lập lịch (`-v`, `-count=1`, `-timeout`, `-n 4`…) không tính. `verify.command` gọi go test với nhiều bộ cờ khác nhau (`make check && make check-slow`) thì Bint tắt lớp dynamic ở lần chọn đó (cảnh báo `dynamic_skipped`). |
| `workflow.verify.runner_env` | (không đặt) | Biến môi trường `KEY=VALUE` đặt trước lệnh test do bgraph dựng, cùng khoá với `runner_args` (vd. `{go: ["CGO_ENABLED=0"], "pytest@services/api": ["APP_ENV=test"]}`). Cũng được chuyển cho bgraph: bản ghi dynamic làm với đúng các biến này, đổi biến thì bản ghi thành cũ và lượt làm mới nền ghi lại. |
| `workflow.preexisting_red` | (không đặt = `ask`) | Cổng done gặp lần kiểm chứng đỏ đã phân loại "đỏ sẵn ở mốc": trước hết Bint chạy lại riêng các test đó, tuần tự (`-p=1`), lúc không còn bước nào chạy; xanh thì coi là test nhạy tải và cho done. Vẫn đỏ: `ask` dừng chờ người; `accept` cho done (kèm ghi chú) khi tác vụ không đổi tệp nào trong gói của các test đó. Lần chạy lại ở mốc đỏ mà cây mốc từng có lần kiểm chứng xanh phủ các gói đó thì phân loại là `unstable` (nhạy tải), không phải đỏ sẵn, và `accept` không áp. Khoá bật tay: mẫu chỉ ghi chú thích. |
| `workflow.verify.scope`, `workflow.verify.done`, `workflow.verify.suggested_affected_command` | (bỏ) | Khoá của bộ chọn cũ. Cấu hình cũ vẫn nạp được, Bint không dùng; `bint init --update` nhắc xoá. |
| `workflow.isolation` | `"auto"` | Nơi tác vụ chạy, **chọn một lần lúc lập phiếu** (`bint task new`, `bint run` khi tự lập phiếu) và ghi vào phiếu: `auto` = sửa thẳng trên cây đang làm (`shared`), nhưng tự vào worktree riêng khi cây đó đang có tác vụ khác chưa `done`/`cancelled` (kể cả tác vụ bỏ dở `failed`/`blocked`); `shared` = luôn sửa thẳng trên cây đang làm; `worktree` = luôn chạy trong worktree riêng. Cờ `--worktree` / `--shared` của từng lệnh thắng khoá này. Đổi khoá không đổi phiếu đã lập; muốn đổi một phiếu đã lập (chưa sửa mã: created/planned, hoặc blocked/failed/interrupted chưa từng chạy b-feat) dùng `bint task set <id> --worktree` hoặc `--shared` (hai cờ loại trừ nhau; từ worktree về shared thì worktree phải chưa có thay đổi). |
| `workflow.commit` | `"auto"` | Bint có tự commit thay đổi của tác vụ khi tác vụ `done` không, **chọn một lần lúc lập phiếu** (`bint task new`, `bint run` khi tự lập phiếu) và ghi vào phiếu (`classification.commit`): `auto` = ngay sau khi finalize đặt `done` (cả driver `process` lẫn `session`, sau verify/review/land), Bint commit **riêng các tệp của tác vụ** (tác vụ `shared`: các tệp đổi qua các lượt b-feat; tác vụ `worktree`: các tệp `land` vừa đưa về cây gốc) bằng `git commit --only`, nên không cuốn thay đổi khác của người dùng, kể cả thứ đã `git add`; hook pre-commit chạy như thường (không `--no-verify`) và danh tính git là của người dùng; thông điệp là tiêu đề phiếu kèm dòng `Bint-Task: <id>`; `off` = để chưa commit như trước. Cờ `--no-commit` của `bint task new` / `bint run` thắng khoá này. Bỏ qua cả commit (tác vụ vẫn `done`, lý do ghi vào ghi chú của lượt chạy và `state.committed.skipped`) khi tệp của tác vụ lẫn thay đổi chưa commit có sẵn của người dùng, hook pre-commit lỗi, repo đang merge/rebase/cherry-pick, hay không còn gì để commit. Sổ phiếu `.bint/tasks/<id>/` chỉ đi cùng commit nếu đã được Git theo dõi. Phiếu lập trước khi có khoá này (không có `classification.commit`) không bị commit. Đổi khoá không đổi phiếu đã lập; `bint task status <id> done` do người gõ cũng không commit. |
| `workflow.driver` | `"process"` | Ai chạy các bước agent của tác vụ, **chọn một lần lúc lập phiếu** (`bint task new`) và ghi vào phiếu (`classification.driver`): `process` = `bint run` tự gọi harness cho từng bước (hành vi mặc định); `session` = phiên đang mở (orchestrator, ví dụ `/b-do --subagent`) chạy từng bước bằng subagent qua `bint run next` → Agent → `bint run complete`, còn Bint vẫn giữ mọi cổng kiểm tra (khoá, kiểm bước chỉ đọc, phạm vi, đường dẫn bảo vệ, kiểm chứng, finalize, số vòng review). Cờ `--driver auto\|process\|session` của `bint task new` thắng khoá này. **`bint run` tự lập phiếu bỏ qua khoá này** (bản thân nó là driver process): chỉ `bint run --driver session` mới lập phiếu session và dừng. Đổi khoá không đổi phiếu đã lập. Xem [workflows.md](workflows.md). |
| `workflow.worktree.copy` | `[]` | Danh sách glob (đường dẫn tương đối với gốc repo; không tuyệt đối, không `..`) của tệp cần **chép** từ cây gốc vào worktree mới tạo, thường là tệp bị gitignore như `.env`, `config/*.local.json`; tên cụ thể là thư mục thì chép cả cây. Chỉ chép tệp chưa có ở worktree; bỏ qua liên kết tượng trưng; tối đa 20000 tệp mỗi mẫu. Bint luôn chép sẵn tệp cục bộ do chính nó quản lý (`.bint/local.yml`, hook phạm vi local: `.claude/settings.local.json`, `.codex/hooks.json`, `.agents/hooks.json`) nếu chúng không nằm trong commit. |
| `workflow.worktree.regenerate` | _(không đặt)_ | Khoá bật tay (mẫu chỉ ghi chú thích): danh sách `{paths: [<glob>], command: "<lệnh>"}` khai báo tệp sinh tự động và lệnh sinh lại, ví dụ `[{paths: ["gen/**", "testdata/golden.json"], command: "make gen"}]`. Khi `bint task land` (hay finalize của `b-do`) gộp 3-way mà xung đột thật **chỉ** còn ở tệp khớp `paths`, Bint giữ bản ở cây gốc cho các tệp đó, đưa phần còn lại về, rồi chạy `command` bằng shell ở cây gốc (giới hạn `workflow.timeout_minutes`, nhật ký `logs/land-regenerate-<n>.log` của tác vụ) và báo kết quả; lệnh lỗi không huỷ việc đưa về mà được báo rõ và ghi vào `Landed.Note`. Khi `security.require_approval_for_commands` bật (mặc định) Bint **không** tự chạy lệnh này, chỉ nhắc đúng lệnh cần chạy ở cây gốc. Glob phải tương đối trong repository; `command` không rỗng. |
| `workflow.worktree.setup_command` | `""` | Lệnh shell chạy trong worktree mới tạo (ví dụ `npm ci`), giới hạn thời gian bởi `workflow.timeout_minutes`, nhật ký ở `logs/worktree-setup.log` của tác vụ. Lỗi (mã khác 0, hết giờ) ⇒ tác vụ `failed` kèm đường dẫn nhật ký, phần đã tạo bị dọn, `bint run resume` tạo lại. Lệnh chạy với quyền của bạn nên **phải được người xác nhận cho từng tác vụ worktree** (giống `verify.command`, khi `security.require_approval_for_commands` bật — mặc định): lượt `bint run` đầu của tác vụ worktree chưa được xác nhận dừng ở `blocked` **trước khi tạo worktree hay chạy lệnh**, lý do nêu lệnh và các lệnh `bint task approve <id>` rồi `bint run resume <id>`. `bint task approve <id> --setup-sha <băm>` (chỉ người; trong phiên agent trả lỗi) lưu băm sha256 của lệnh vào phiếu (`state.json`: `setup_approval`) chỉ khi `<băm>` (≥ 12 ký tự đầu) khớp lệnh hiện tại: thiếu cờ thì lệnh in lệnh và băm để xem rồi chạy lại, băm không khớp (cấu hình đổi sau khi bạn xem) thì báo lỗi và không duyệt gì; hộp duyệt của TUI tự gửi băm của lệnh nó hiển thị; đổi `setup_command` (băm khác) thì phải xác nhận lại, còn lệnh rỗng hoặc tác vụ `shared` thì không cần. `bint task show` (kèm `setup_command`, `setup_confirmed` ở `--json`), hộp duyệt và thẻ Kiểm chứng của TUI, và `bint doctor` hiện lệnh cùng trạng thái xác nhận. Đặt `security.require_approval_for_commands: false` thì lệnh chạy không cần xác nhận (có ghi chú trong kết quả lượt chạy). Xác nhận là theo từng tác vụ, không theo repo: mỗi tác vụ worktree mới phải được duyệt một lần. Vẫn chỉ đặt khoá này từ nguồn tin cậy và xem diff cấu hình khi review (`.bint/config.yml` không nằm trong đường dẫn bảo vệ mặc định). Biến môi trường: `BINT_TASK_ID`, `BINT_ORIGIN_ROOT` (cây gốc). |
| `workflow.ui_preview.mode` | `auto` | Khoá bật tay (mẫu chỉ ghi chú thích để binary cũ vẫn nạp được cấu hình; mặc định vẫn có hiệu lực khi không đặt). Bint chụp giao diện sau bước b-feat cuối khi tác vụ sửa tệp giao diện (`.html`, `.css`, `.tsx`, `.vue`…): ảnh toàn trang ở mỗi độ rộng nằm ở `ui/round-N/` của thư mục tác vụ (kèm `report.md`, `shots.json`), đường dẫn vào đề bài `b-review` và vòng sửa. Trang rộng hơn khung nhìn (tràn ngang) coi như kiểm chứng không qua: mở vòng sửa, còn tràn ở finalize thì chặn chờ người. Bint chụp chứ không phải agent, nên chạy được cả khi agent ở sandbox không có trình duyệt (Codex). `auto` = chụp khi có cách chụp: `url` bên dưới, hoặc không có `url` thì các tệp `.html` tài liệu đầy đủ (có `<!doctype html>`/`<html`) tác vụ đã sửa, mở qua `file://`; `off` = không chụp. Không có trình duyệt, app không lên hay lỗi chụp: bỏ bước kèm ghi chú, không chặn. Xem [b-ui-plan.md](b-ui-plan.md) mục 7. |
| `workflow.ui_preview.command` | `""` | Lệnh chạy app trước khi chụp (ví dụ `npm run dev`), tắt cả cây tiến trình sau khi chụp; nhật ký `ui/round-N/app.log`. Cần `url`. Lệnh chạy với quyền của bạn nên, như `workflow.perf.command`, chỉ chạy khi lệnh kiểm chứng của phiếu đã được người xác nhận (hoặc `security.require_approval_for_commands: false`); chưa xác nhận thì bỏ bước chụp kèm ghi chú. |
| `workflow.ui_preview.url` | `""` | Gốc của app (`http://`/`https://`), ví dụ `http://localhost:5173`. Bint chờ tới 90 giây cho tới khi URL trả mã dưới 500. Rỗng = chỉ chụp tệp `.html` tác vụ đã sửa. |
| `workflow.ui_preview.routes` | `["/"]` | Đường dẫn chụp khi có `url`, mỗi mục bắt đầu bằng `/`. |
| `workflow.ui_preview.widths` | `[375, 1280]` | Độ rộng khung nhìn (1–6 giá trị, 240–3840 px); mỗi độ rộng một ảnh toàn trang (cao tối đa 12000 px). Bint chờ font và cuộn qua trang trước khi chụp để nội dung hiện khi cuộn tới cũng có trong ảnh. |
| `workflow.ui_preview.browser` | `""` | Đường dẫn Chrome, Edge hoặc Chromium; rỗng = tìm ở chỗ cài quen thuộc và trong `PATH`. Bint không cài trình duyệt. |
| `workflow.agent.model` | `null` | Mô hình chung cho Claude Code trong workflow. |
| `workflow.agent.permission_mode` | `"acceptEdits"` | Chế độ quyền của Claude Code (`acceptEdits`, `auto`, `dontAsk`, `bypassPermissions`). |
| `workflow.agent.allowed_tools` | `[Read, Edit, Write, Glob, Grep, Bash, "mcp__bint__*"]` | Công cụ cho bước có quyền ghi (`b-feat`) trên Claude Code. |
| `workflow.agent.readonly_tools` | `Read, Glob, Grep, Bash(bint:*), Bash(git diff|log|show|status:*), Bash(grep:*), Bash(git grep:*), Bash(git ls-files:*), mcp__bint__*` | Công cụ cho bước chỉ đọc (`b-req`, `b-review`) trên Claude Code. `grep` và `git grep` cho phép tìm kiếm bằng shell; `git grep -O`/`--open-files-in-pager` (chạy chương trình) bị guardrail chỉ đọc chặn. Repo đã có khoá này trong `.bint/config.yml` không tự nhận mẫu mới: thêm tay hai mẫu hoặc xoá khoá để dùng mặc định. |
| `workflow.agent.setting_sources` | `""` | Nguồn settings truyền cho Claude Code (`""` = mặc định của CLI). |
| `workflow.agent.extra_args` | `[]` | Đối số dòng lệnh bổ sung cho Claude Code. |
| `limits.per_run.max_cost_usd` | `null` | Trần chi phí USD mỗi lượt (`> 0` hoặc `null`). |
| `limits.per_run.max_turns` | `null` | Trần số lượt gọi mô hình mỗi lượt (`>= 1` hoặc `null`). |
| `limits.workflows.<wf>` | `{}` | Ghi đè `max_cost_usd` / `max_turns` cho `b-do`, `b-req`, `b-feat`, `b-review`, `b-debug`, tên một flow tuỳ biến (tổng cả flow nhiều bước) hoặc id một bước của flow (giới hạn của riêng bước). Validate chỉ kiểm cú pháp tên; `bint doctor` cảnh báo khoá không trỏ tới đâu. |
| `limits.protected_paths` | `["migrations/**", ".github/workflows/**"]` | Mẫu glob đường dẫn nhạy cảm cần người duyệt khi bị sửa. |

Trong `b-do`, `max_cost_usd` và `max_turns` là **tổng ngân sách của toàn chuỗi**; mỗi bước con nhận
`min(giới hạn riêng của bước, phần ngân sách tổng còn lại)`. Claude Code thực thi trực tiếp cả hai
trần qua `--max-budget-usd` và `--max-turns`; omp áp `max_cost_usd` qua `--max-cost` nhưng không có
cờ giới hạn lượt; với Codex và Antigravity (chỉ báo token, không báo USD và không có cờ giới hạn lượt),
các giới hạn này chỉ mang tính chỉ dẫn. Riêng bước Codex, Bint tự quy token ra USD theo bảng giá OpenRouter (xem
[status.md](status.md) mục giới hạn vận hành), nên `max_cost_usd` của bước được ghi lỗi khi vượt và ngân sách tổng của `b-do` tính
cả bước Codex; vẫn không có cờ dừng Codex giữa chừng.

## Phiếu tác vụ (`tasks`)

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `tasks.ledger` | `"git"` | Nơi lưu phiếu tác vụ: `git` = thêm bản chiếu bền của phiếu ở `.bint/tasks/<ID>/` trong cây làm việc (commit cùng mã, tự nhập sau `git pull`/merge); `local` = chỉ thư mục trạng thái cục bộ, không đọc không ghi `.bint/tasks`. Xem [workflows.md](workflows.md#phiếu-trong-git-binttasks-và-bint-task-sync). |

## MCP của service ngoài (`mcp`)

Khối `mcp` khai báo service MCP ngoài (danh mục nhúng trong binary: `codegraph`, `specmatic`, `deepwiki`,
`context7`, `jira`, `chrome-devtools`) mà dự án dùng và quyền của từng role; `bint mcp serve` là cửa vào duy
nhất tới chúng, qua daemon gateway dùng chung ([workflows.md](workflows.md#quản-lý-mcp-bint-mcp)). Mặc định cả hai bảng đều rỗng.

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `mcp.services.<id>` | `{}` | Service dự án dùng; `<id>` phải thuộc danh mục. `required` (mặc định `true`): tuỳ chọn (`false`) thì `bint doctor` chỉ báo mức thông tin khi máy chưa đăng ký. `options`: tuỳ chọn riêng của dự án, tên phải có trong danh mục (ví dụ `specmatic.options.specs`: glob tệp OpenAPI/AsyncAPI). |
| `mcp.grants.<role>` | `{}` | Quyền theo role (tên tự do, không khoảng trắng): danh sách `<service>.<nhóm>` hoặc `<service>.*`. Role `interactive` (phiên ngoài `bint run`) không khai báo thì được `<service>.*` của mọi service trong `mcp.services` mà máy đã đăng ký; role khác không khai báo thì không có gì. Tool chỉ dùng được khi service có trong `mcp.services` **và** đã đăng ký trên máy; tool ghi vào cây làm việc bị loại ở bước chỉ đọc (`b-req`, `b-review`). |

Xem kết quả giải quyền bằng `bint mcp grants [--role <role>]`; đăng ký trên máy bằng `bint mcp add` (chỉ người dùng),
`bint mcp list` và `bint mcp check` kiểm trạng thái.

## Ngữ cảnh, tri thức và bộ nhớ

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `context.max_tokens` | `6000` | Ngân sách token cho gói ngữ cảnh tri thức (`> 0`). |
| `context.interfaces.mcp` | `true` | Bật kênh MCP server (kiểm tra trong `bint doctor`, cài qua `init --mcp`). |
| `context.interfaces.path_hooks` | `true` | Bật hook chèn ngữ cảnh theo đề bài và đường dẫn tệp. |
| `context.interfaces.cli` | `true` | Cho phép workflow dựng gói ngữ cảnh qua Context Engine. |
| `context.path_max_items` | `5` | Số mục tối đa khi chèn ngữ cảnh theo đường dẫn (`1..30`). |
| `context.path_hook_timeout_ms` | `1500` | Hạn thời gian xử lý của hook chèn ngữ cảnh (`100..10000` ms); quá hạn thì bỏ qua. |
| `context.freshness.fingerprint` | `"symbol"` | Mức lấy fingerprint bằng chứng: `symbol`, `hunk`, `file`. |
| `context.lessons.global_k` | `3` | Số bài học phạm vi `global` tối đa chèn vào mỗi lượt (`0..10`; `0` = tắt bài học chung). |
| `context.lessons.max_tokens` | `600` | Ngân sách token riêng cho phần bài học từ thất bại (`>= 0`; `0` = tắt). |
| `context.history.enabled` | `false` | Bật hai công cụ MCP chỉ đọc `history_for_paths` và `run_get` (lịch sử lượt chạy theo tệp); không áp cho chế độ đánh giá. Xem [knowledge.md](knowledge.md). |
| `context.history.max_runs` | `10` | Số lượt chạy mặc định `history_for_paths` trả về (`1..50`; agent có thể nêu `limit` nhỏ hơn hoặc lớn hơn tới 50). |
| `workflow.agent.allowed_tools` / `readonly_tools` | gồm `mcp__bint__*` | Quy tắc quyền để subagent (`bint-planner`, `bint-reviewer`, `bint-implementer`) gọi công cụ MCP của Bint. Repository đã có cấu hình cũ cần thêm tay vào `.bint/config.yml`. |
| `knowledge.require_human_approval_for` | `[rule]` | Danh sách loại mục bắt buộc người duyệt (luôn phải chứa `rule`). |
| `knowledge.agents_md_max_items` | `15` | Số mục `rule`/`warning` tối đa đưa vào khối Bint trong `AGENTS.md` (`1..50`). |
| `knowledge.stale_deprecate_days` | `30` | Số ngày ở trạng thái `stale` trước khi được đề xuất loại bỏ (`>= 1`). |
| `memory.scope` | `"project"` | Phạm vi bộ nhớ (schema v1 chỉ nhận `project`). |
| `memory.retention_days` | `90` | Cửa sổ lịch sử (ngày) khi quét cơ hội tiến hoá (`>= 0`; `0` = không giới hạn). |

**Khoá dự phòng trong schema:** `context.retrieval.{lexical, structural, semantic}`,
`context.freshness.verify_changed_sources` và `memory.enabled` đã được khai báo trong schema v1 theo
kế hoạch thiết kế nhưng chưa gắn nhánh xử lý riêng (Context Engine hiện luôn kết hợp FTS5 + đường dẫn;
để tắt tích hợp ghi nhận/MCP, dùng `bint init --no-hooks` hoặc `--no-mcp`).

## Khung đánh giá (`eval`)

`eval.test_command` và `eval.setup_command` mặc định là `null`. `bint init` chỉ ghi lệnh phát hiện tự
động vào `suggested_test_command` / `suggested_setup_command`; Bint không chạy lệnh kiểm thử cho tới
khi bạn chép sang `eval.test_command`.

Gốc repo không có lệnh test riêng (không manifest, `package.json` không có script `test`, không Makefile có đích `test`) thì
`bint init` coi repo là monorepo: quét thư mục con (sâu tối đa 4 cấp, bỏ `node_modules`, `vendor`, `third_party`, đầu ra build) và
đề xuất một lệnh chạy mọi **gốc test**: mỗi module của `go.work` và mỗi `go.mod` rời (`go test ./...`), mỗi workspace Node
(`pnpm-workspace.yaml` hoặc `workspaces`) hay dự án Node có script `test`, mỗi Cargo workspace (`cargo test --workspace`) hay crate rời,
mỗi dự án Python. Thành viên của workspace không có lệnh riêng. Lệnh ghép chạy hết các gốc rồi thoát khác 0 nếu một gốc đỏ.

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `eval.repeats` | `3` | Số lần lặp cho mỗi cặp (tác vụ, nhánh), `>= 1`. |
| `eval.arms` | `[none, minimal, bint]` | Danh sách nhánh đánh giá (chấp nhận thêm `ideal` và biến thể `bint@…`). |
| `eval.leakage_mode` | `"strict"` | Chế độ chống rò rỉ: `strict` hoặc `economy`. |
| `eval.budget_usd` | `null` | Ngân sách USD cho đợt chạy (`>= 0`; bắt buộc với Claude qua đây hoặc `--budget`). |
| `eval.prior_run_usd` | `0.5` | Chi phí tiên nghiệm mỗi lượt khi chưa có lịch sử (`>= 0`; `0` = tắt dự báo lượt đầu). |
| `eval.harness` | `"claude"` | Harness chạy đánh giá (`claude`, `codex`, `antigravity`, `omp`). |
| `eval.timeout_minutes` | `30` | Thời gian tối đa cho mỗi lượt đánh giá (`>= 1` phút). |
| `eval.minimal_source` | `"knowledge"` | Nguồn dựng `AGENTS.md` ở nhánh `minimal`: `knowledge` hoặc `file`. |
| `eval.minimal_context` | `".bint/evals/minimal.md"` | Đường dẫn tệp trong repository khi `minimal_source: file`. |
| `eval.minimal_include_candidates` | `false` | Đưa cả mục `candidate` vào nhánh `minimal` (ảnh chụp `eval bootstrap` luôn bật). |
| `eval.keep_bases` | `false` | Giữ lại kho đệm commit gốc sau khi chạy xong. |
| `eval.base_cache_max_mb` | `0` | Giới hạn dung lượng kho đệm theo LRU khi `keep_bases: true` (`0` = không giới hạn). |
| `eval.base_depth` | `0` | Độ sâu clone lịch sử (`0` = đầy đủ lịch sử; `> 0` = clone nông). |
| `eval.min_free_mb` | `1024` | Dung lượng đĩa trống tối thiểu (MB) trước khi nạp kho đệm (`>= 0`). |
| `eval.agent.*` | tương tự `workflow.agent` | Cấu hình Claude Code trong eval (`setting_sources` mặc định `"project,local"`). |
| `eval.mine.*` | `max_commits: 2000`, `min_source_lines: 3`, `max_source_lines: 400`, `max_files: 12`, `min_message_chars: 20` | Bộ lọc kích thước commit và mẫu tệp (`test_patterns`, `ignore_patterns`) cho `bint eval mine`. |

## Tiến hoá (`evolution`)

| Khoá | Mặc định | Ý nghĩa và ràng buộc |
|---|---|---|
| `evolution.enabled` | `true` | Bật phát hiện cơ hội và tạo đề xuất tiến hoá. |
| `evolution.mode` | `"propose"` | `propose` hoặc `auto` (việc tự áp dụng đề xuất rủi ro thấp trong `evolve cycle` do `adoption.auto_low_risk` quyết định). |
| `evolution.execution` | `"manual"` | `manual` hoặc `deferred` (xử lý yêu cầu đã đánh dấu ở lần gọi CLI tiếp theo). |
| `evolution.deferred.max_per_run` | `2` | Số yêu cầu tối đa xử lý mỗi lần gọi CLI ở chế độ `deferred` (`>= 1`). |
| `evolution.deferred.budget_usd` | `null` | Ngân sách cho evolver ở chế độ `deferred` (`null` = chỉ chạy yêu cầu xác định không tốn mô hình). |
| `evolution.trigger.min_similar_runs` | `3` | Số lượt chạy (hoặc tác vụ phân biệt với `failure_lesson`) tối thiểu để mở cơ hội. |
| `evolution.trigger.min_new_evidence` | `2` | Số bằng chứng mới tối thiểu kể từ đề xuất trước cùng đối tượng. |
| `evolution.trigger.group_depth` | `0` | Độ sâu gom nhóm thư mục (`0` = mặc định 2 cấp, tự tách sâu hơn nếu nhóm quá lớn). |
| `evolution.adoption.auto_low_risk` | `false` | Cho phép `evolve cycle` tự áp dụng tối đa 1 đề xuất rủi ro thấp chỉ tạo mục `candidate` mới mỗi vòng. |
| `evolution.adoption.bind_to_model_version` | `true` | Gắn kết quả đối chiếu với phiên bản mô hình; báo cần xác thực lại khi đổi mô hình. |
| `evolution.evaluation.enabled` | `true` | Bật đối chiếu định lượng (`false` = `evolve evaluate` từ chối chạy). |
| `evolution.evaluation.max_candidates` | `2` | Số đề xuất tối đa tạo trong một lần `propose` (`>= 1`). |
| `evolution.evaluation.metric` | `"pass_rate"` | Thước đo chính: `pass_rate`, `cost_usd`, `turns`. |
| `evolution.evaluation.min_effect` | `0.15` | Mức cải thiện tối thiểu cần phát hiện khi tính cỡ mẫu Probe, thuộc `(0, 1)`. |
| `evolution.evaluation.non_inferiority_margin` | `0.10` | Biên không kém hơn khi đánh giá loại bỏ/gộp, thuộc `[0, 1)`. |
| `evolution.evaluation.repeats` | `0` | Số lần lặp cố định của Probe (`0` = tự chọn trong `1..max_repeats` để cực tiểu tổng số lượt). |
| `evolution.evaluation.max_repeats` | `8` | Số lần lặp tối đa của Probe (`>= 1`). |
| `evolution.evaluation.effect_sd` | `0.15` | Độ lệch chuẩn hiệu ứng giữa các tác vụ (`σ_b`) khi chưa đủ lịch sử ước lượng, thuộc `(0, 1)`. |
| `evolution.evaluation.budget_usd` | `null` | Ngân sách tối đa cho một lần Probe (`> 0` hoặc `null`). |
| `evolution.evaluation.delivery` | `"bint"` | Kênh đưa tri thức khi đối chiếu: `bint` hoặc `minimal`. |
| `evolution.evaluation.leakage_mode` | `"economy"` | Chế độ chống rò rỉ khi đối chiếu đề xuất (`strict` hoặc `economy`). |

## Profile harness (`iso`)

Khối `iso` cấu hình `bint iso` ([usage.md](usage.md#profile-harness-bint-iso)). Là **cài đặt của máy**: `bint iso` đọc cấu hình toàn cục
(mặc định + `config.yml` của máy), không đọc `.bint/` của repo; vì vậy đặt ở cấu hình toàn cục hoặc `.bint/local.yml` (với `bint run`/`bint eval`).
Thêm khoá mới theo đủ bốn chỗ: struct, `Default()`, `Validate()` và mẫu `Render`.

| Khoá | Mặc định | Ý nghĩa |
|---|---|---|
| `iso.home` | `"auto"` | Gốc store profile: `auto` = `<thư mục dữ liệu người dùng>/bint/iso` (Linux `~/.local/share/bint/iso`, macOS `~/Library/Application Support/bint/iso`, Windows `%LOCALAPPDATA%\bint\iso`) hoặc đường dẫn tuyệt đối. Biến `BINT_ISO_HOME` ghi đè. |
| `iso.cache` | `"shared"` | `shared`: dùng chung cache thật của máy (liên kết); `private`: giữ cache trong profile, dọn theo `cache_ttl`. |
| `iso.share` | `[cache, npm, pnpm-store, uv-data, go-mod, cargo-registry, bun]` | Mục chia sẻ khi `cache: shared`; chỉ nhận các tên này, không trùng. |
| `iso.cache_ttl` | `"720h"` | Tuổi tối đa của cache riêng (chỉ `cache: private`). Dạng `time.ParseDuration`, không âm. |
| `iso.sessions_ttl` | `"2160h"` | Tuổi tối đa của lịch sử phiên **trong profile** (90 ngày); `0` = không dọn. Phiên mà tác vụ chưa kết thúc còn tham chiếu được giữ. |
| `iso.gc_interval` | `"6h"` | Chu kỳ dọn nhẹ tự động khi chạy profile. |
| `iso.tmp_ttl` | `"24h"` | Tuổi tối đa của mục trong thư mục temp khi profile còn daemon sống (và của temp mồ côi). |
| `iso.pass_env` | `[]` | Biến môi trường giữ lại cho harness dù `bint iso` gỡ theo mặc định (credential như `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`). Không được nêu biến do `iso` tự đặt (`HOME`, `XDG_*`, `TMPDIR`, `CODEX_HOME`, `CLAUDE_CONFIG_DIR`…). |
| `iso.drop_env` | `[]` | Biến gỡ thêm khỏi env của harness. |
| `harnesses.claude.profile` | `""` | Tên profile `bint iso` (tool `claude`) mà `bint run`/`bint eval` dùng; rỗng = tài khoản thật. |
| `harnesses.codex.profile` | `""` | Như trên cho `codex`. |

- `harnesses.antigravity.profile` và `harnesses.omp.profile` phải để rỗng (chưa hỗ trợ profile cho Antigravity và omp); `Validate` báo lỗi nếu đặt. Tên profile theo mẫu
  `^[A-Za-z0-9._-]{1,64}$`, không phải `.` hay `..`.
- **Biến môi trường:** `BINT_ISO_HOME` (gốc store), `BINT_ISO_CODEX_LB_URL` (URL Codex LB cho `create`/`run`, thứ tự dò: `--lb` → biến này →
  `base_url` trong `~/.codex/config.toml` thật → `http://127.0.0.1:2455`), `CODEX_LB_API_KEY` (chỉ chuyển cho harness khi profile Codex `linked`
  hoặc nêu trong `iso.pass_env`), `AI_ISOLATOR_HOME` (nguồn của `bint iso import --from-ai-isolator`). `BINT_ISO_PROFILE` và `BINT_ISO_REAL_*` do
  `bint iso` đặt bên trong tiến trình con, không cấu hình tay.
- Chia sẻ cache là liên kết trong HOME giả tới thư mục thật; đổi `iso.share`/`iso.cache` có hiệu lực ở lần `create`/`run` kế tiếp (thư mục
  riêng đã có dữ liệu ở chỗ liên kết được giữ và báo, không bị thay).

## Bảo mật (`security`)

- `security.require_approval_for_commands` (mặc định `true`): yêu cầu người dùng xác nhận
  `verify.command` của tác vụ trước khi `bint task verify` hoặc `bint run` thực thi.
- `security.allow_external_agents` (`false`) và `security.allow_network_in_evals` (`false`): hiện là
  khoá khai báo trong schema, **chưa có lớp chặn tiến trình hoặc cô lập mạng ở tầng hệ điều hành**;
  quyền thực tế của agent phụ thuộc vào cấu hình sandbox của từng harness.

## Giao diện (`ui`)

- `ui.layout` (mặc định `{}`): tỉ lệ độ rộng pane trái (20–80 phần trăm) của màn hai pane theo tên màn
  (`knowledge`, `tasks`, `runs`, `eval`, `evolve`, `system`, `mcp`), ví dụ `{knowledge: 55}`. TUI tự ghi
  vào `.bint/local.yml` khi đổi tỉ lệ (phím `<` `>` hoặc kéo đường chia).
- `ui.advanced` (mặc định `false`): TUI mở ở chế độ nâng cao (liệt kê đủ tám tab và mọi thao tác); `false` = chế độ cơ bản (năm tab và
  thao tác hằng ngày, phím tắt của phần ẩn vẫn chạy). Phím `M` trong TUI đổi và tự ghi vào `.bint/local.yml`; cờ `bint tui --advanced` mở
  nâng cao cho riêng lần chạy đó.
- `ui.language` (mặc định `"auto"`): ngôn ngữ giao diện TUI, `auto` | `vi` | `en`. Thứ tự ưu tiên khi
  chọn: cờ `--lang` của `bint tui` > biến `BINT_LANG` > `ui.language` > `LC_ALL`/`LANG` > `vi`. Giá trị
  `auto` bỏ qua bước cấu hình, chuyển sang `LC_ALL`/`LANG` rồi tiếng Việt. Trong TUI, phím `L` đổi
  ngôn ngữ ngay trong phiên (không cần khởi động lại) nhưng **không lưu** vào cấu hình; muốn lưu thì dùng màn
  Hệ thống › Ngôn ngữ (ghi `ui.language` vào lớp dự án hoặc `.bint/local.yml`). Repository có cấu hình cũ chưa
  có khối `ui` được thêm bằng `bint init --update`.
