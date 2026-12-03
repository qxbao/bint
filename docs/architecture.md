# Kiến trúc và dữ liệu (P0–P8)

Tổng quan cấu trúc package, luồng ghi nhận sự kiện và phân định nguồn dữ liệu của Bint
(chi tiết thiết kế tại [docs/bint-plan.md](bint-plan.md)).

```text
cmd/bint/                     điểm vào
internal/cli/                 cobra, định dạng đầu ra, mã thoát
internal/app/                 logic các lệnh tách khỏi CLI: init, doctor, hook, tri thức, MCP và gateway, flow, iso sync/import, theo dõi dữ liệu
internal/app/evolvesvc/       dịch vụ tiến hoá: agent evolver/reflector, vòng `evolve cycle`, yêu cầu deferred
internal/tui/                 giao diện terminal Bubble Tea: app, screens (tám tab), components, actions, jobs, theme, ui
internal/i18n/                danh mục chuỗi giao diện vi/en (YAML nhúng, NFC)
internal/config/              schema v1, mặc định, nạp theo lớp: toàn cục → dự án → .bint/local.yml
internal/state/               thư mục trạng thái ngoài repository, repo-id từ git-common-dir
internal/store/               SQLite (WAL) + migration có phiên bản (migrations/*.sql)
internal/spool/               hàng đợi sự kiện dạng tệp (mỗi lần hook ghi lô sự kiện nguyên tử)
internal/runlog/              nạp spool → events/runs, loại trùng theo event_id; truy vấn, tín hiệu kết quả
internal/harness/             P5: HarnessAdapter, bảng khả năng, chọn harness/mô hình theo role
internal/harness/hookcore/    P5: xử lý hook dùng chung (dialect theo từng harness)
internal/harness/claude/      adapter Claude Code: hook, .mcp.json
internal/harness/codex/       P5: adapter Codex: .codex/hooks.json, .codex/config.toml, apply_patch
internal/harness/antigravity/ P5: adapter Antigravity CLI: .agents/hooks.json, payload camelCase
internal/harness/omp/         adapter omp (oh-my-pi): shim TS .omp/hooks/pre/bint.ts, .omp/mcp.json
internal/jsondoc/             sửa tệp JSON của harness, giữ thứ tự khoá
internal/fsafe/               ghi nguyên tử, sao lưu, khối đánh dấu, manifest băm
internal/detect/              phát hiện harness, lệnh test đề xuất (kể cả monorepo), nhận diện lệnh test, che bí mật
internal/fslock/              khoá tệp không chờ của hệ điều hành (flock / LockFileEx), dùng chung cho mọi khoá liên tiến trình
internal/gitrepo/             gốc worktree, git-common-dir và lệnh Git cơ bản
internal/pathutil/            so sánh đường dẫn mà không đổi cách viết (symlink, Windows)
internal/ulid/                sinh ULID
internal/eval/                P1: khai thác tác vụ, kiểm tra rò rỉ, môi trường cô lập, nhánh, agent, thống kê
internal/knowledge/           P2: định dạng mục tri thức, bảng chuyển trạng thái, kiểm tra xác định được, dựng AGENTS.md
internal/inspect/             P2: static discovery (ngôn ngữ, manifest, lệnh, công cụ, tài liệu, mã sinh, điểm nóng Git)
internal/skills/              P2/P4/P7: 31 skill gốc nhúng trong tệp thực thi (có tệp phụ), lớp phủ, skill tuỳ biến, skill tiến hoá, skill điều phối của flow, core.lock
internal/flow/                mô hình flow: dãy bước plan/implement/review; bốn workflow gốc là flow nhúng, flow tuỳ biến ở .bint/flows/
internal/pathglob/            mẫu glob dùng chung
internal/symbols/             P3: vùng dòng của ký hiệu (go/parser cho Go, heuristic cho ngôn ngữ khác)
internal/kindex/              P3: chỉ mục FTS5 dẫn xuất từ tệp tri thức
internal/ctxengine/           P3: Context Engine — truy xuất theo tác vụ/đường dẫn, bài học, gói ngữ cảnh
internal/mcpserver/           P3: MCP server stdio, sáu công cụ (thêm history_for_paths và run_get khi context.history.enabled)
internal/mcpcat/              danh mục MCP nhúng (service, tiền tố tool, nhóm thao tác, chính sách chia sẻ)
internal/mcpgw/               daemon gateway MCP dùng chung cho mỗi người dùng (Streamable HTTP trên loopback, ghép phiên vào upstream stdio)
internal/task/                P4: phiếu tác vụ, bảng chuyển trạng thái, hợp đồng tài liệu v1, kiểm chứng, review
internal/workflow/            P4/P5: thao tác tác vụ dùng chung, khoá ghi, hậu kiểm chỉ đọc, orchestrator `bint run`, cổng kiểm chứng, tự commit, chụp giao diện
internal/affected/            kiểu dữ liệu phần chọn test bị ảnh hưởng (tầng none → graph → package → module → full) và cách dựng lệnh chạy; không import bgraph
internal/testsel/             chọn test bị ảnh hưởng bằng bgraph nhúng cho mọi lần chạy test của Bint
internal/dynrec/              bản ghi lớp dynamic của bgraph: `bint test record`, kiểm bản ghi cũ/thiếu, làm mới nền
internal/testreport/          đọc log chạy test thành kết quả có cấu trúc (test đỏ, gói lỗi build, thời gian từng gói)
internal/uishot/              chụp giao diện web bằng Chrome/Edge/Chromium có sẵn (CDP) cho bước chụp sau b-feat
internal/hcomp/               P8-H: thành phần quy trình (guidance, guardrail, script, strategy): nạp, kiểm tra, đánh giá guardrail, trạng thái phiên
internal/evolve/              P6/P7/P8: cơ hội, đề xuất L1/L2, Probe tuần tự, áp dụng/quay lui, digest và reflector
internal/iso/                 profile tài khoản/cấu hình tách biệt cho harness (`bint iso`): store, env, liên kết cache, khoá phiên, đồng bộ
internal/codexconfig/         đọc cấu hình Codex cục bộ (trust, project_root_markers); không sửa, không chạy mô hình
internal/pricing/             bảng giá OpenRouter dùng quy token của bước Codex ra USD (cache chung cả máy)
internal/testutil/            tiện ích kiểm thử: repository Git tạm, Isolate, chia test ra nhiều tiến trình
```

**Luồng ghi nhận:** harness gọi `bint hook claude`, `bint hook codex`,
`bint hook antigravity <sự kiện>` hoặc `bint hook omp` (qua extension shim) → hook xác định repository từ `cwd`, ghi một tệp
`<ulid>.jsonl` vào `spool/` rồi thoát 0 (không mở SQLite, không gọi mô hình, lỗi chỉ được
ghi vào `hook-errors.log`; trước khi thoát, hook có thể trả quyết định guardrail đọc từ
`.bint/harness`). Mỗi lệnh đọc (`runs`, `status`) nạp spool vào SQLite trong giao
dịch; `event_id` tất định (từ `session_id` + `tool_use_id`) nên hook bị gọi trùng không tạo
bản ghi trùng.

**Thư mục trạng thái** (`BINT_STATE_DIR` ghi đè gốc; `state.dir` trong `.bint/local.yml`
ghi đè cho một repository):

| Hệ điều hành | Mặc định |
|---|---|
| Linux | `${XDG_STATE_HOME:-~/.local/state}/bint/<repo-id>` |
| macOS | `~/Library/Application Support/bint/state/<repo-id>` (hoặc `$XDG_STATE_HOME/bint`) |
| Windows | `%LOCALAPPDATA%\bint\state\<repo-id>` |

Mọi worktree của một repository có cùng `<repo-id>` nên ghi về cùng một cơ sở dữ liệu.
Worktree phụ khi `.bint/` chưa được commit sẽ dùng cấu hình của worktree chính.

**Sự kiện được ghi:** `session.started` (nguồn, mô hình, HEAD, nhánh), `session.ended` (lý do),
`file.modified` (đường dẫn tương đối trong repository; tệp ngoài repository bị bỏ qua),
`test.completed` (lệnh đã che bí mật, ok/lỗi theo `PostToolUse`/`PostToolUseFailure` hoặc
`exit_code` trong transcript). Lượt `running` không có sự kiện trong 12 giờ được chuyển
`interrupted`. Giá trị không đo được để `NULL`, không ghi 0. Trên Claude Code còn có `file.read`
(tệp agent đọc) và `skill.activated` (khi công cụ Skill chạy); lệnh shell có ảnh chụp cây làm
việc trước/sau để phát hiện tệp sửa qua shell (trong ngân sách thời gian, bỏ qua tệp bị Git
ignore). Khi có guardrail kích hoạt, hook ghi thêm `guardrail.triggered`; daemon gateway MCP ghi `mcp.called` cho mỗi lời gọi tool của service ngoài. Sự kiện mà harness không cung cấp không bao giờ được tổng hợp giả (mục 13.2).

## Nguồn chuẩn và dữ liệu dẫn xuất

| Dữ liệu | Nơi lưu | Tính chất |
|---|---|---|
| Cấu hình dự án | `.bint/config.yml` | Nguồn chuẩn (commit được); ghi đè theo máy ở `.bint/local.yml` |
| Mục tri thức | `.bint/knowledge/items/<ulid>.md` | Nguồn chuẩn duy nhất (YAML frontmatter + Markdown, commit được) |
| Skill gốc | `internal/skills/core/` | Nhúng trong tệp thực thi; bản xuất cho harness theo dõi qua `.bint/skills/core.lock` |
| Lớp phủ và skill tiến hoá | `.bint/skills/overlays/`, `.bint/skills/evolved/` | Nguồn chuẩn của dự án (commit được) |
| Skill và flow tuỳ biến | `.bint/skills/<tên>/`, `.bint/flows/<tên>.yml` | Nguồn chuẩn của dự án (commit được); `bint sync` xuất bản flow thành skill điều phối `/<tên>` |
| Sổ phiếu tác vụ | `.bint/tasks/<ID>/` (khi `tasks.ledger: git`) | Bản chiếu bền của phiếu trong cây làm việc, commit cùng mã và tự nhập sau `git pull`; bản đang chạy vẫn ở `<state>/runtime/tasks/` |
| Đăng ký MCP trên máy | `mcp.yml`, `secrets.env` ở thư mục cấu hình người dùng | Dữ liệu của máy (không commit); `mcp.yml` không bao giờ chứa giá trị credential |
| Profile `bint iso` | `iso.home` (mặc định `<thư mục dữ liệu người dùng>/bint/iso`) | Dữ liệu của máy, ngoài repository ([configuration.md](configuration.md#profile-harness-iso)) |
| Thành phần quy trình | `.bint/harness/{guidance,guardrails,scripts}/`, `strategy.yml` | Nguồn chuẩn (commit được); chỉ `verified` có hiệu lực ở phiên thật ([harness-components.md](harness-components.md)) |
| Tác vụ đánh giá đã duyệt | `.bint/evals/cases/*.yml` | Corpus chuẩn phục vụ đánh giá và tiến hoá (commit được) |
| Chỉ mục tìm kiếm (`knowledge_index`) | SQLite trong `<state>/` | Dẫn xuất từ `.bint/knowledge/items/`; tự đồng bộ theo chữ ký thư mục hoặc `bint index rebuild` |
| Lượt chạy, sự kiện, tín hiệu, đề xuất, kiểm toán | SQLite trong `<state>/` (`migrations/*.sql`) | Dữ liệu vận hành cục bộ của máy |
| Phiếu tác vụ và tài liệu workflow | `<state>/runtime/tasks/<task-id>/` | `task.yml`, `state.json`, `requirement.md`, `plan.md`, `tasks.md`, `review.*`, `logs/` |
| Theo dõi phiên cho guardrail | `<state>/runtime/harness/` | Tệp JSONL nối thêm (lệnh và tệp đã sửa trong phiên), do hook ghi; không khoá, dòng hỏng bị bỏ qua |
| Kho đệm, thư mục làm việc và nhật ký đánh giá | `<state>/eval-work/` | Dữ liệu cô lập phục vụ `bint eval` và `bint evolve evaluate` |
| Bản ghi lớp dynamic của bgraph | `<state>/bgraph/dynamic/<eco>.jsonl` (nhật ký làm mới: `<state>/bgraph/dynamic-refresh.log`) | Dẫn xuất, ghi bằng `bint test record` hoặc lượt làm mới nền; khoá theo nội dung tệp nên dùng lại được qua các commit |
| Bảng giá model | `<state>/pricing/openrouter.json` | Cache dùng chung cả máy, tải lại khi quá một ngày |

## Điều phối và tương thích nền tảng

- **Workflow (`internal/workflow`):** điều phối `b-req → b-feat → b-review` (luồng B′ của `b-do` thêm `b-goal`; flow tuỳ biến theo `internal/flow`), gắn `task_id` và
  `parent_run_id` cho từng bước. Bước có quyền ghi (`b-feat`) giữ khoá hệ điều hành
  (`flock`/`LockFileEx` trong `<state>/runtime/locks/`) để mỗi worktree chỉ chạy một bước ghi tại
  một thời điểm; hệ điều hành tự nhả khoá khi tiến trình chết. Bước chỉ đọc (`b-req`, `b-review`)
  được hậu kiểm bằng chỉ mục Git tạm trước/sau: mọi thay đổi ngoài việc thêm mục tri thức
  `candidate` mới hợp lệ đều làm bước thất bại.
- **Chọn test (`internal/testsel`, `internal/dynrec`):** mọi lần chạy test của tác vụ và `bint test affected` chọn test bị ảnh hưởng
  bằng bgraph nhúng, từ hẹp đến rộng `none → graph → package → module → full`; không chắc thì nới rộng. Bản ghi lớp dynamic
  (`<state>/bgraph/dynamic/`) được `bint test record` hoặc một tiến trình nền làm mới khi HEAD của cây chính đổi.
- **Tự commit và chụp giao diện (`internal/workflow`, `internal/uishot`):** khi tác vụ `done`, Bint commit riêng các tệp của
  tác vụ (`workflow.commit`); sau `b-feat` cuối, tác vụ sửa tệp giao diện thì Bint chụp trang bằng trình duyệt có sẵn
  (`workflow.ui_preview`).
- **Tiến hoá (`internal/evolve`, `internal/app/evolvesvc`):** phát hiện cơ hội từ lịch sử đã
  lọc, tạo đề xuất L1 (tri thức, bài học từ thất bại) và L2 (skill), đối chiếu bằng Probe tuần tự
  trên tập `validation` rồi `test`, và lưu bản ghi kiểm toán để quay lui (`rollback`). Khoá
  liên tiến trình của `evolve` (`evolve.AcquireLock`) dùng `fslock` như workflow.
- **Đa nền tảng:** các lời gọi `syscall` đặc thù của hệ điều hành (khoá tệp, nhóm tiến trình,
  dung lượng đĩa) tách thành cặp `*_unix.go` (`//go:build !windows`) và `*_windows.go`
  (`//go:build windows`) có cùng chữ ký hàm; CI kiểm tra `go vet` và `staticcheck` cho cả Linux
  lẫn Windows và chạy `go test ./...` trên `windows-2025` ([ci-cd.md](ci-cd.md)).
