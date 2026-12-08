<p align="center">
    <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
        <img src="docs/assets/logo-light.svg" alt="bint" width="300">
    </picture>
    <br>
    <br>
    <strong>Meta-harness &amp; Task Manager cho coding agent</strong>
    <br>
    <em>"Một lớp điều phối trên Claude Code, Codex, Antigravity và omp: giao việc, kiểm chứng, ghi nhận và tiến hoá có bằng chứng."</em>
    <br>
    <br>
    <a href="https://github.com/qxbao/bint/releases">
        <img src="https://img.shields.io/github/v/release/qxbao/bint?style=flat&labelColor=1d1d1d&color=5FB3A1&logo=GitHub&logoColor=white&label=release" alt="Bản phát hành"></a>
    <a href="https://github.com/qxbao/bint/actions/workflows/ci.yml">
        <img src="https://img.shields.io/github/actions/workflow/status/qxbao/bint/ci.yml?branch=main&style=flat&labelColor=1d1d1d&color=5FB3A1&logo=GitHub%20Actions&logoColor=white&label=CI" alt="CI"></a>
    <a href="go.mod">
        <img src="https://img.shields.io/github/go-mod/go-version/qxbao/bint?style=flat&labelColor=1d1d1d&color=5FB3A1&logo=Go&logoColor=white" alt="Go"></a>
    <a href="LICENSE">
        <img src="https://img.shields.io/badge/license-Apache--2.0-E5A55A?style=flat&labelColor=1d1d1d" alt="License: Apache-2.0"></a>
    <br>
    <img src="https://img.shields.io/badge/n%E1%BB%81n%20t%E1%BA%A3ng-Linux%20%7C%20macOS%20%7C%20Windows-white?style=flat&labelColor=1d1d1d" alt="Linux | macOS | Windows">
    <img src="https://img.shields.io/badge/harness-Claude%20Code%20%7C%20Codex%20%7C%20Antigravity%20%7C%20omp-white?style=flat&labelColor=1d1d1d" alt="Claude Code | Codex | Antigravity | omp">
    <a href="docs/status.md">
        <img src="https://img.shields.io/badge/tr%E1%BA%A1ng%20th%C3%A1i-b%E1%BA%A3n%20%E1%BB%95n%20%C4%91%E1%BB%8Bnh%20%C4%91%E1%BA%A7u%20ti%C3%AAn-E5A55A?style=flat&labelColor=1d1d1d" alt="Trạng thái: bản ổn định đầu tiên"></a>
</p>

<h4 align="center">
  <a href="docs/usage.md">Hướng dẫn sử dụng</a> |
  <a href="docs/README.md">Tài liệu</a> |
  <a href="docs/bint-plan.md">Đặc tả thiết kế</a> |
  <a href="docs/status.md">Trạng thái</a>
</h4>

**Bint** là **meta-harness và trình quản lý tác vụ** cho coding agent. Thay vì thay thế Claude Code, Codex, Antigravity hay
omp, Bint đứng trên chúng như một lớp điều phối chung (CLI + giao diện terminal):

- **Meta-harness**: một cấu hình cho mọi harness: role nào chạy harness và mô hình nào (vd Claude lập kế hoạch, Codex viết
  mã), skill, hook, MCP gateway và tri thức dự án được xuất bản đồng nhất cho từng harness; profile tách biệt để chạy nhiều tài
  khoản song song.
- **Task Manager**: mỗi việc là một tác vụ có phạm vi đường dẫn, tiêu chí chấp nhận và lệnh kiểm chứng, đi qua workflow
  yêu cầu → triển khai → review với cổng do người kiểm soát; chạy song song trên worktree riêng, chỉ kiểm các test bị ảnh hưởng
  và tự commit khi `done`.
- **Có bằng chứng**: ghi nhận từng lượt chạy, giữ tri thức dự án kèm bằng chứng `tệp:dòng` do người duyệt, đánh giá trong môi
  trường Git cô lập và chỉ tiến hoá tri thức/skill khi số đo chứng minh là có ích.

## Bắt đầu nhanh

> [!TIP]
> Xem qua GIF bên dưới để biết `bint` làm được gì trước khi cài.

**Bản dựng sẵn** (Linux, macOS, Windows × amd64, arm64; script kiểm tổng SHA-256 theo `SHA256SUMS`):

```sh
# Linux/macOS
curl -fsSL https://raw.githubusercontent.com/qxbao/bint/main/install.sh | sh
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/qxbao/bint/main/install.ps1 | iex
```

`BINT_VERSION` (ví dụ `v1.0.0`; mặc định bản phát hành mới nhất) chọn phiên bản, `BINT_INSTALL_DIR` chọn thư mục cài (mặc định
`~/.local/bin` trên Unix, `%LOCALAPPDATA%\Programs\bint` trên Windows; script Windows thêm thư mục này vào `PATH` của người
dùng). Tải tay `bint_<phiên bản>_<hệ điều hành>_<kiến trúc>.tar.gz` (`.zip` trên Windows) và `SHA256SUMS` ở
[trang phát hành](https://github.com/qxbao/bint/releases). Nâng cấp bản dựng sẵn: `bint update` (tải bản phát hành mới nhất,
kiểm SHA-256 rồi thay tệp đang chạy; `--version X.Y.Z` chọn phiên bản) hoặc chạy lại script.

**Build từ mã nguồn** (Go thuần, không cần CGO):

```sh
git clone https://github.com/qxbao/bint.git && cd bint
go install ./cmd/bint
```

Nâng cấp bản build từ mã nguồn: `bint update [--pull]` build lại và cài. Sau khi nâng cấp (cả hai cách), chạy `bint init --update`
(hoặc `bint sync`) trong từng repository để nhận khoá cấu hình và skill mới.

Chuyển từ bản build mã nguồn sang bản dựng sẵn: chạy script cài hoặc `bint update --release`. Bản dựng sẵn thay hẳn bản cũ: bint
trong thư mục bin của Go (`GOBIN`, `GOPATH/bin`) bị gỡ để không che bản mới trong `PATH` (giữ lại bằng `BINT_KEEP_SOURCE_BUILD=1`
cho script, `--keep-source-build` cho `bint update`).

> [!NOTE]
> Cả hai cách cần git >= 2.31 và CLI của harness muốn dùng; build từ mã nguồn cần thêm Go >= 1.25.1. Cách đặt biến
> môi trường cho script, tải tay, nâng cấp và chi tiết `bint init`: [docs/usage.md](docs/usage.md) 📦

Khởi tạo trong repository của bạn rồi mở giao diện terminal:

```sh
cd path/to/your-repo
bint init --hooks   # cài hook ghi nhận + skill gốc cho các harness được bật
bint doctor         # kiểm tra môi trường
bint                # mở TUI
```

![Demo](docs/assets/screenshots/demo.gif)

## Tính năng

> [!NOTE]
> Mỗi tính năng có hướng dẫn riêng trong [docs/](docs/README.md) 📚. Ảnh chụp lấy từ dữ liệu thật của chính
> repository này (Bint được phát triển bằng Bint).

### Ghi nhận lượt chạy

Hook của từng harness ghi sự kiện vào spool (không bao giờ chặn agent); Bint nạp vào SQLite và gắn nhãn
kết quả cho mỗi lượt chạy: commit, kiểm thử cuối cùng qua hay hỏng, tệp đã đọc/sửa, chi phí.
Lượt thất bại được tóm tắt thành bài học cho lần sau.

[![Lượt chạy](docs/assets/screenshots/runs.png)](docs/architecture.md)

➡️ [docs/architecture.md](docs/architecture.md)

### Tri thức có bằng chứng

Quy tắc, điểm dễ sai và mẫu của dự án được lưu thành mục tri thức kèm bằng chứng `tệp:dòng` và
fingerprint. Mục do agent đề xuất ở trạng thái `candidate` cho tới khi **người** duyệt; bằng chứng đổi
thì mục bị đánh dấu `stale`. Mục đã duyệt được xuất bản vào `AGENTS.md`/`CLAUDE.md` và phục vụ qua
Context Engine (FTS5) cùng MCP server cho agent.

[![Tri thức](docs/assets/screenshots/knowledge.png)](docs/knowledge.md)

➡️ [docs/knowledge.md](docs/knowledge.md)

### Workflow đa harness

`bint run b-do` điều phối Classify → `b-req` (yêu cầu, kế hoạch; bỏ qua được với việc nhỏ hoặc `--fast`) → `b-feat`
(triển khai) → `b-review` (review có bằng chứng); luồng mặc định (B′) có thể thêm bước `b-goal` viết kiểm tra mục tiêu hộp đen
mà Bint đóng băng và dùng làm cổng (`workflow.goal_check`). Mỗi role chọn được harness và mô hình riêng, ví dụ Claude lập kế hoạch còn Codex
viết mã; tác vụ chạy trên cây chung hoặc worktree riêng, có phạm vi đường dẫn được sửa, tiêu chí chấp
nhận và lệnh kiểm chứng. Khi tác vụ `done`, Bint tự commit riêng các tệp của nó (tắt bằng `--no-commit` hoặc
`workflow.commit: off`). Kiểm chứng chỉ chạy các test bị ảnh hưởng do bgraph chọn từ đồ thị phụ thuộc (và bản ghi dynamic
tuỳ chọn); cùng bộ chọn dùng được ngoài tác vụ và trong CI qua `bint test affected --run`.

Dự án tự mở rộng quy trình: **skill tuỳ biến** (`.bint/skills/<tên>/`, tạo bằng `/b-add-skill` hoặc `bint skill new`) và
**flow tuỳ biến** (`.bint/flows/<tên>.yml`: dãy bước plan → implement → review, mỗi bước chọn skill và role, tạo bằng
`/b-add-flow`). `bint sync` xuất bản skill cho các harness và biến mỗi flow qua `bint flow lint` thành skill điều phối `/<tên>`
chạy qua `bint run <tên> --task`, với cùng cổng kiểm soát của Bint.

[![Tác vụ](docs/assets/screenshots/tasks.png)](docs/workflows.md)

➡️ [docs/workflows.md](docs/workflows.md)

### Đánh giá cô lập

Khai thác tác vụ đánh giá từ lịch sử Git, kiểm chứng fail→pass, rồi chạy agent thật trên bản sao cô lập
với kiểm thử ẩn và chống rò rỉ lời giải. So sánh các nhánh (`none`, `minimal`, `bint`, biến thể `bint@…`)
bằng tỷ lệ đạt kèm khoảng tin cậy 95 %, chi phí, thời gian và số lượt agent.

[![Đánh giá](docs/assets/screenshots/eval.png)](docs/evaluation.md)

➡️ [docs/evaluation.md](docs/evaluation.md)

### Tiến hoá có kiểm chứng

Bint quét lịch sử lượt chạy để tìm cơ hội: tri thức không dùng tới, skill nên tạo, bài học từ thất bại.
Đề xuất chỉ được áp dụng sau khi đối chiếu trên tập validation/test độc lập (Probe tuần tự, dừng sớm
O'Brien–Fleming), có quay lui và kiểm tra hồi quy khi đổi mô hình.

[![Tiến hoá](docs/assets/screenshots/evolve.png)](docs/evolution.md)

➡️ [docs/evolution.md](docs/evolution.md)

### Gateway MCP

Một gateway MCP dùng chung cho mọi harness: danh mục service (codegraph, context7, deepwiki,
chrome-devtools…), đăng ký/kiểm tra/khởi động lại, bí mật nằm trong `secrets.env` và bảng quyền
role × service để mỗi bước workflow chỉ thấy đúng công cụ nó cần.

[![MCP](docs/assets/screenshots/mcp.png)](docs/workflows.md#quản-lý-mcp-bint-mcp)

➡️ [docs/workflows.md › Quản lý MCP](docs/workflows.md#quản-lý-mcp-bint-mcp)

### Profile harness

`bint iso` tạo profile tách biệt (HOME giả: đăng nhập, cấu hình, lịch sử phiên) cho `claude` và `codex`, để chạy nhiều tài khoản
song song trên một máy (vd Codex cá nhân và Codex công ty), đồng bộ skill/MCP/hook từ máy thật, dọn dung lượng và nhập profile từ
ai-isolator. Đặt `harnesses.<h>.profile` để `bint run` và `bint eval` chạy trong profile. Không phải sandbox: tiến trình con vẫn
cùng người dùng và quyền tệp.

➡️ [docs/usage.md › Profile harness](docs/usage.md#profile-harness-bint-iso)

### Giao diện terminal

Tám tab cho mọi thứ ở trên, điều khiển bằng bàn phím hoặc chuột. Bảng lệnh (`:` hoặc `Ctrl+K`) tìm mờ
trên mọi hành động của mọi màn; trợ giúp theo ngữ cảnh (`?`); tiếng Việt và tiếng Anh (`L`); chế độ
chỉ đọc (`--read-only`) và đơn sắc khi đặt `NO_COLOR`. Thao tác chỉ dành cho người (duyệt, áp dụng,
loại bỏ) bị khoá khi chạy trong phiên agent.

[![Bảng lệnh](docs/assets/screenshots/palette.png)](docs/usage.md#giao-diện-terminal-tui)

➡️ [docs/usage.md › Giao diện terminal](docs/usage.md#giao-diện-terminal-tui)

## Luồng làm việc

```sh
bint bootstrap                        # khảo sát tĩnh + xuất bản skill b-bootstrap
bint knowledge review                 # duyệt mục candidate → verified
bint bootstrap publish                # dựng khối quy tắc đã duyệt vào AGENTS.md
bint context "Mô tả tác vụ"            # gói ngữ cảnh (FTS5 + phạm vi + bài học)
bint run b-do "Mô tả thay đổi"         # Classify → b-req → b-feat → b-review (tự commit khi done)
bint test affected --run              # chỉ chạy các test bị ảnh hưởng bởi thay đổi chưa commit
bint eval run --arms none --budget 20 # đánh giá trên môi trường Git cô lập
bint evolve cycle --budget 20         # đề xuất → đối chiếu validation/test → áp dụng
```

Trong phiên của harness có hỗ trợ skill, gọi trực tiếp `/b-bootstrap`, `/b-knowledge`, `/b-knowledge-audit`, `/b-req`,
`/b-feat`, `/b-review`, `/b-do`, `/b-do-fast`, `/b-debug`, `/b-ui`, `/b-config`, `/b-grill-ultra`, `/b-ypass`, `/b-ypass-max`, `/b-add-skill`,
`/b-add-flow` (cùng `/<tên>` cho mỗi flow tuỳ biến). Toàn bộ lệnh, mã thoát và phím tắt: [docs/usage.md](docs/usage.md).

## Hướng dẫn sử dụng

Dùng hằng ngày, theo việc cần làm. Lệnh `/…` gõ trong phiên Claude Code (Codex: `$…`); lệnh `bint …` gõ trong terminal.

**Lần đầu trong một repository**

1. `bint init --hooks` rồi `bint doctor`.
2. `/b-bootstrap` để agent khảo sát repo và đề xuất tri thức ban đầu.
3. `bint knowledge review` (hoặc tab Tri thức trong TUI) để duyệt từng mục, rồi `bint bootstrap publish` để đưa quy tắc đã duyệt vào
   `AGENTS.md`/`CLAUDE.md`.

**Giao một việc cho agent**

| Tình huống | Cách làm |
|---|---|
| Việc đã rõ (sửa nhỏ, thêm tính năng có mô tả cụ thể) | `/b-do <mô tả>`: agent lập kế hoạch → viết test trước rồi sửa mã → tự review |
| Ý tưởng còn mơ hồ, việc lớn | `/grill-with-docs <ý tưởng>`: agent hỏi bạn từng vòng (mỗi câu kèm đáp án đề xuất), ghi thuật ngữ vào `GLOSSARY.md` và quyết định vào `docs/adr/`, cuối cùng đưa lệnh `bint task new …` soạn sẵn để bạn chạy hoặc chuyển sang `/b-do` |
| Việc lớn, nhiều lựa chọn kỹ thuật cần bằng chứng trước khi chốt plan | `/b-grill-ultra <tệp plan hoặc ý tưởng>`: grill như trên → deep research (khớp mã thật + nguồn ngoài) → plan final v1 → Gemini Notebook tự tìm nguồn và phản biện có trích dẫn qua nhiều vòng tới khi SHIP; ghi nhật ký phản biện vào plan. Cần `nlm` (`uv tool install notebooklm-mcp-cli`, rồi `nlm login`) |
| Việc nhỏ, rủi ro thấp, muốn xong nhanh | `/b-do-fast <mô tả>`: đường nhanh (`bint run b-do --fast`): không lập kế hoạch, một phiên `b-feat`, kiểm chứng, một lượt review |
| Có lỗi cần sửa | `/b-debug <mô tả lỗi>`: tái hiện bằng test hỏng trước, rồi mới sửa, sau đó tự review |
| Làm hoặc sửa giao diện web | `/b-ui <yêu cầu>`: dựng, sửa hoặc audit giao diện theo hệ thiết kế của dự án |
| Đổi một thiết lập của Bint (model, harness, role, giới hạn, lệnh test…) | `/b-config <yêu cầu>`: sửa `.bint/config.yml` / `.bint/local.yml` / `bgraph.toml` thay bạn rồi kiểm lại bằng `bint doctor` |
| Muốn biết mã nên tái cấu trúc ở đâu | `/improve-arch`: đề xuất chỗ làm module "sâu" hơn, dễ test hơn |

Không muốn bị dừng ở mỗi chốt chờ người (duyệt kế hoạch, câu hỏi mở, hết vòng sửa, xung đột khi đưa về…): `/b-ypass <yêu cầu>` để
orchestrator tự gỡ chốt theo đề xuất của nó và chỉ hỏi ở vài điểm thật sự cần; `/b-ypass-max` không hỏi gì, chạy tới khi xong rồi
báo nhật ký quyết định. Hai chế độ này chạy các thao tác vốn chỉ dành cho người (xác nhận lệnh kiểm chứng, duyệt đường dẫn bảo
vệ…) bằng cách gỡ biến môi trường nhận diện agent, nên chỉ bật khi bạn chấp nhận giao những quyết định đó cho agent.

Agent tự dùng các skill kỷ luật khi hợp ngữ cảnh, bạn không cần gọi: `tdd` (test trước), `diagnosing-bugs` (tìm nguyên nhân gốc
trước khi sửa), `codebase-design`, `domain-modeling`, `grilling`, `principles`, `writing-for-agents`
([ADR 0001](docs/adr/0001-mattpocock-skills.md)).

**Sau khi làm việc**

- `bint knowledge review`: duyệt các điều agent phát hiện trong lúc làm (chỉ người duyệt được; mục chưa duyệt không có hiệu lực).
- `/retro`: khi agent mắc cùng một lỗi nhiều lần, đề xuất cách **chặn tự động** (lint, test, hook) thay vì chỉ thêm ghi chú.
- `/handoff`: tóm tắt phiên dở dang để agent khác hoặc người khác làm tiếp.

**Giữ tri thức có giá trị**

- Quy tắc đã có công cụ tự kiểm thì ghi lại bằng `--enforced-by`, ví dụ
  `bint knowledge add --type rule --enforced-by test:internal/config/config_test.go --evidence internal/config/config.go:40 "…"`.
- `bint knowledge audit --all` (hoặc `/b-knowledge-audit`) định kỳ: báo mục lỗi thời, trùng lặp, ít dùng, và quy tắc quan trọng
  chưa có gì tự kiểm (`unenforced`), tức chỗ nên viết lint/test.

**Cho agent tự chạy thử ứng dụng**

`/create-verification-skill` tạo skill `verify-<app>` để agent dựng và chạy ứng dụng thật, lấy bằng chứng thay vì chỉ dựa vào unit test;
`/b-do` sẽ dùng nó khi tiêu chí chấp nhận nói về hành vi người dùng thấy. Ứng dụng đổi cách chạy thì cập nhật bằng
`/maintain-verification-skill`. Ví dụ: `.bint/skills/verify-bint/` của chính repo này.

**Tuỳ biến quy trình**: `/b-add-skill` thêm skill riêng của dự án, `/b-add-flow` thêm chuỗi bước riêng; chạy `bint sync` để xuất bản.

## Giao diện terminal (TUI)

Xem và duyệt tri thức, tác vụ, lượt chạy, đánh giá, tiến hoá và cấu hình ngay trong terminal thay cho việc
gõ lệnh. Thiết kế chi tiết: [docs/tui-plan.md](docs/tui-plan.md); hướng dẫn dùng:
[docs/usage.md](docs/usage.md#giao-diện-terminal-tui).

```sh
bint                  # không đối số: mở TUI nếu có terminal tương tác, ngược lại in trợ giúp
bint tui              # mở tường minh (lỗi nếu stdin/stdout không phải terminal)
bint tui --lang en    # ngôn ngữ giao diện: vi | en
bint tui --read-only  # chỉ xem: ẩn mọi hành động ghi
bint tui --advanced   # mở thẳng ở chế độ nâng cao (đủ tám tab và mọi thao tác)
```

Khi stdin/stdout không phải terminal (đường ống, CI) hoặc đang chạy trong phiên agent, `bint` in trợ giúp
thay vì mở TUI. Gõ `bint tui` trong phiên agent vẫn mở được, nhưng thao tác chỉ dành cho người (duyệt, áp
dụng, loại bỏ) bị khoá kèm lý do.

**Tám tab**: Tổng quan, Tri thức, Tác vụ, Lượt chạy, Đánh giá, Tiến hoá, Hệ thống, MCP. Repository chưa
`bint init` thì TUI mở trình hướng dẫn khởi tạo.

**Phím toàn cục**

| Phím | Việc |
|---|---|
| `1`-`8` | chuyển thẳng tới tab (`1` Tổng quan … `7` Hệ thống, `8` MCP) |
| `[` `]` | tab trước / sau |
| `:` hoặc `Ctrl+K` | bảng lệnh: tìm mờ trên mọi hành động của mọi màn |
| `ctrl+f` | tìm mọi nơi: tri thức (kể cả đã loại bỏ), tác vụ (kể cả đã xong), lượt chạy, ứng viên đánh giá; `Enter` nhảy tới mục |
| `?` | trợ giúp theo ngữ cảnh |
| `!` | hộp Thông báo: nguyên văn thông báo hiện tại và 50 thông báo gần nhất |
| `L` | đổi ngôn ngữ trong phiên (vi ⇄ en) |
| `M` | chuyển chế độ cơ bản ⇄ nâng cao: cơ bản (mặc định) chỉ liệt kê năm tab và thao tác hằng ngày, phím tắt của phần ẩn vẫn chạy và bảng lệnh vẫn tìm ra; lựa chọn lưu vào `ui.advanced` của `.bint/local.yml` |
| `<` `>` `z` `=` | màn hai pane: thu / nới pane trái 5%, phóng to pane đang chọn, về tỉ lệ mặc định (kéo đường chia bằng chuột cũng được); tỉ lệ lưu vào `ui.layout` của `.bint/local.yml` |
| `r` | làm mới ở Tổng quan (các màn khác: `Ctrl+R`) |
| `q` | thoát (còn việc nền thì hỏi trước) |

**Chuột** bật mặc định (bấm tab, thẻ phụ, hàng danh sách, phím ở chân phím); mọi thứ vẫn dùng được chỉ
bằng bàn phím. **Chế độ chỉ đọc** (`--read-only`) ẩn và từ chối mọi hành động ghi; đây là chế độ xem an
toàn tiện dụng, không phải ranh giới bảo mật. Đặt `NO_COLOR` để chuyển sang đơn sắc. **Ngôn ngữ** theo thứ
tự: `--lang` > `BINT_LANG` > `ui.language` trong cấu hình > `LC_ALL`/`LANG` > tiếng Việt.

## Trạng thái dự án

Bint v1.0.0 là bản ổn định đầu tiên. Các giai đoạn P0–P8 đã có trong mã, được CI kiểm trên Linux lẫn Windows và đã chạy thực
nghiệm trên Claude Code lẫn Codex ([docs/evals](docs/evals/README.md)).

> [!NOTE]
> Một số phép đo và cổng nghiệm thu vẫn còn mở, nên đừng đọc "ổn định" là "đã nghiệm thu đầy đủ":
> cổng quyết định [1](docs/gate-1.md) và [2](docs/gate-2.md) chưa nghiệm thu chính thức (mới có pilot); chưa có đề xuất tiến hoá
> nào được chứng minh cải thiện có ý nghĩa thống kê trên tập `test` độc lập; Antigravity chưa nghiệm thu với binary thật; Windows,
> TUI với người dùng và terminal thật, profile harness (`bint iso`) và skill/flow tuỳ biến với harness thật chưa nghiệm thu thủ
> công; Codex và Antigravity không báo chi phí USD (với Codex Bint tự quy ra theo giá API); mạng và agent ngoài chưa bị chặn ở tầng
> hệ điều hành (khoá `security.*` mới là khai báo). Giới hạn đã biết: [docs/status.md](docs/status.md); trạng thái và kế hoạch
> nghiệm thu từng tiêu chí: [docs/acceptance.md](docs/acceptance.md).

## Tài liệu

| Chủ đề | Tài liệu |
|---|---|
| Cài đặt (bản dựng sẵn hoặc từ mã nguồn), nâng cấp, khởi tạo, lệnh CLI, profile harness và phím tắt TUI | [docs/usage.md](docs/usage.md) |
| Kiến trúc, luồng sự kiện và lưu trữ | [docs/architecture.md](docs/architecture.md) |
| Cấu hình YAML, harness/mô hình theo role, ngân sách | [docs/configuration.md](docs/configuration.md) |
| Tri thức, Context Engine và vòng đời | [docs/knowledge.md](docs/knowledge.md) |
| Workflow, hợp đồng `b-req`, multi-harness và MCP | [docs/workflows.md](docs/workflows.md) |
| Khung đánh giá, chống rò rỉ và biến thể ngữ cảnh | [docs/evaluation.md](docs/evaluation.md) |
| Tiến hoá tri thức L1, skill L2, bài học và cycle | [docs/evolution.md](docs/evolution.md) |
| Thành phần quy trình: guidance, guardrail, script, strategy | [docs/harness-components.md](docs/harness-components.md) |
| Trạng thái triển khai, giới hạn vận hành và nghiệm thu | [docs/status.md](docs/status.md), [docs/acceptance.md](docs/acceptance.md) |
| Mục lục đầy đủ, kế hoạch và biên bản nghiệm thu | [docs/README.md](docs/README.md) |

## Phát triển

```sh
go test ./...                 # gồm kiểm thử đầu-cuối build tệp thực thi thật
go test -race ./...           # cần CGO/gcc
GOOS=windows go vet ./...     # kiểm tra biên dịch chéo Windows
bint test affected --run      # sau khi sửa mã: chỉ chạy test bị ảnh hưởng bởi thay đổi chưa commit (CI vẫn là lần kiểm cuối)
```

CI chạy `gofmt`, `go mod tidy -diff`, `go vet` và `staticcheck` cho Linux lẫn Windows, `go test -race`
và build chéo 6 nền tảng trên mỗi PR/push vào `main`. Quy ước của dự án nằm trong [AGENTS.md](AGENTS.md);
cách chạy cục bộ và quy trình phát hành: [docs/ci-cd.md](docs/ci-cd.md).

## Giấy phép

Phát hành theo [Apache License 2.0](LICENSE).

## Bản quyền

Copyright © 2026, [Duong Quan Bao](https://github.com/qxbao)
