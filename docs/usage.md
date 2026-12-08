# Sử dụng CLI và TUI

Hướng dẫn chi tiết cài đặt, khởi tạo, các lệnh chính, profile harness (`bint iso`) và giao diện terminal của Bint. Giới thiệu
ngắn và ảnh chụp xem tại [README.md](../README.md); mục lục toàn bộ tài liệu xem tại [README.md](README.md).

## Cài đặt

Có hai cách: tải bản dựng sẵn (không cần Go) hoặc build từ mã nguồn. Cả hai cần git >= 2.31 (`bint doctor`
báo lỗi nếu thấp hơn) và CLI của harness muốn dùng (Claude Code, Codex, Antigravity, omp).

### Bản dựng sẵn

Linux/macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/qxbao/bint/main/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/qxbao/bint/main/install.ps1 | iex
```

Script tải bản phát hành cho hệ điều hành và kiến trúc của máy (linux, darwin, windows × amd64, arm64), kiểm tổng
SHA-256 theo `SHA256SUMS` rồi đặt tệp thực thi vào thư mục cài. Hai biến môi trường:

| Biến | Mặc định | Việc |
|---|---|---|
| `BINT_VERSION` | bản phát hành mới nhất | cài đúng một phiên bản, ví dụ `v1.0.0` |
| `BINT_INSTALL_DIR` | `~/.local/bin` (Unix), `%LOCALAPPDATA%\Programs\bint` (Windows) | thư mục đặt tệp thực thi |

Biến phải đặt cho tiến trình chạy script, không phải cho `curl`:

```sh
curl -fsSL https://raw.githubusercontent.com/qxbao/bint/main/install.sh | BINT_VERSION=v1.0.0 BINT_INSTALL_DIR=/usr/local/bin sh
```

```powershell
$env:BINT_VERSION = 'v1.0.0'; irm https://raw.githubusercontent.com/qxbao/bint/main/install.ps1 | iex
```

Script Windows thêm thư mục cài vào `PATH` của người dùng (mở lại terminal để có hiệu lực). Trên Unix, đảm bảo
`~/.local/bin` (hoặc `BINT_INSTALL_DIR`) nằm trong `PATH`. Kiểm tra bằng `bint --version`, rồi `bint doctor` trong một repository.

**Tải tay.** Vào [trang phát hành](https://github.com/qxbao/bint/releases), tải
`bint_<phiên bản>_<hệ điều hành>_<kiến trúc>.tar.gz` (`.zip` trên Windows) cùng `SHA256SUMS`, kiểm tổng
(`sha256sum -c --ignore-missing SHA256SUMS`; Windows: `Get-FileHash -Algorithm SHA256` rồi đối chiếu với dòng của tệp trong
`SHA256SUMS`), giải nén và đặt tệp thực thi vào một thư mục nằm trong `PATH`.

### Build từ mã nguồn

```sh
git clone https://github.com/qxbao/bint.git && cd bint
go install ./cmd/bint            # hoặc: go build ./cmd/bint (bint trên Unix, bint.exe trên Windows)
```

Go thuần (>= 1.25.1 theo `go.mod`), không cần CGO (SQLite qua `modernc.org/sqlite`, có FTS5),
biên dịch chéo được cho Linux/macOS/Windows. Khi dùng `go install`, đảm bảo `$(go env GOBIN)` hoặc
`$(go env GOPATH)/bin` nằm trong `PATH`.

### Nâng cấp

- **Bản dựng sẵn:** `bint update` tải bản mới nhất từ GitHub Release, kiểm SHA-256 theo `SHA256SUMS` (lệch thì không cài) rồi
  thay tệp đang chạy; đã đúng phiên bản thì không làm gì (`--force` để cài lại). `--version X.Y.Z` ghim phiên bản. Chạy lại script
  cài cũng được. Biến môi trường giống script cài: `BINT_VERSION`, `BINT_DOWNLOAD_BASE`, `BINT_LATEST_URL`, `BINT_NO_VERIFY=1`.
- **Chuyển từ bản build từ mã nguồn sang bản chính thức:** `bint update --release` (tệp đang chạy được thay bằng bản release).
  Sau khi cài, `bint` khác trong `$GOBIN`, `$GOPATH/bin` (mặc định `~/go/bin`) hoặc đứng trước trong `PATH` bị gỡ nếu build info cho
  thấy đó là Bint build không có `-trimpath`; tệp khác chỉ được cảnh báo. `--keep-source-build` để không gỡ.
- **Build từ mã nguồn:** `bint update` chạy `go install ./cmd/bint` trong thư mục mã nguồn (`--source`, biến `BINT_SOURCE_DIR`, hoặc
  thư mục lúc build nếu không dùng `-trimpath`); `--pull` chạy `git pull --ff-only` trước. Mặc định chỉ build mã đang có, kể cả
  thay đổi chưa commit.
- Chế độ được chọn theo phiên bản của bản đang chạy: có hậu tố `-dev` (mặc định khi build từ mã nguồn) là chế độ mã nguồn, ngược
  lại là release; `--release`/`--version` ép release, `--source`/`--pull`/`BINT_SOURCE_DIR` ép mã nguồn.
- Sau khi nâng cấp, chạy `bint init --update` (hoặc `bint sync`) trong từng repository để thêm khoá cấu hình mới và xuất bản skill
  gốc mới. Binary cũ hơn bản đã ghi trong `core.lock` thì `bint sync` từ chối ghi skill (`--allow-downgrade` để ép).

## Khởi tạo và lệnh cơ bản

```sh
bint init --hooks        # khởi tạo; cài hook ghi nhận + skill gốc cho các harness được bật
bint init --update       # repository init bằng bản cũ: thêm khoá cấu hình mới (giữ giá trị, có sao lưu)
bint init --git local    # dùng Bint riêng trên máy: tệp của Bint không vào Git (track = commit cho nhóm)
bint init --harness claude,codex --mcp   # chọn harness bật khi tạo cấu hình mới; đăng ký MCP server của Bint (bỏ: --no-mcp)
bint doctor [--json]     # kiểm tra môi trường, cấu hình, hook, MCP, bản ghi dynamic của bgraph
bint sync                # ghép skill gốc + lớp phủ + skill/flow tuỳ biến rồi xuất bản cho harness (sau khi sửa lớp phủ hoặc nâng cấp)
bint update              # tải bản release, hoặc build lại từ mã nguồn (xem "Nâng cấp"); sau đó bạn chạy bint init --update hoặc bint sync trong từng repository
bint runs list           # lượt chạy đã ghi nhận (tự nạp spool trước)
bint runs show <id>      # chi tiết, chấp nhận tiền tố ID
bint status
bint events ingest       # nạp spool thủ công
```

**Dọn thư mục trạng thái** (`bint gc`). Thư mục trạng thái nằm ngoài repository (Windows:
`%LOCALAPPDATA%\bint\state\<repo-id>`) và có thể phình lên hàng GB: worktree của tác vụ đã xong mà không ai gỡ,
cùng cache Go/pnpm, tệp thực thi, thư mục tạm mà agent đặt vào đây.

```sh
bint gc --dry-run              # liệt kê: worktree mồ côi sẽ gỡ, mục lạ kèm dung lượng
bint gc                        # gỡ worktree mồ côi của tác vụ đã kết thúc (cùng nhánh bint/<id>); mục lạ chỉ liệt kê
bint gc --foreign [--min-age 24h]   # xoá cả mục lạ không đổi trong --min-age gần nhất (chỉ người dùng)
```

Worktree còn tệp chưa commit, commit chưa gộp hoặc thay đổi chưa đưa về thì được giữ kèm lý do. Mục lạ là
tệp/thư mục không do Bint tạo ngay dưới `<state>`, `<state>/runtime` và thư mục gốc chung chứa trạng thái mọi
repository (chỉ khi `state.dir` là mặc định). gc không đụng tới cơ sở dữ liệu, tri thức hay hồ sơ tác vụ.

**Hiện diện trong Git** (`--git`, nhớ theo máy, lần init đầu thì hỏi): `track` (mặc định) để tệp
của Bint được commit cho cả nhóm, tệp riêng của máy vào khối bint của `.gitignore`. `local` dành cho
dùng riêng: tệp/thư mục chưa được Git theo dõi (`.bint/`, skill đã xuất bản, hook, `.mcp.json`…) vào
khối bint của `.git/info/exclude` (không commit, chung mọi worktree); tệp đã được theo dõi mà Bint sửa
(AGENTS.md, CLAUDE.md…) được đặt `git update-index --skip-worktree` (không dùng `--assume-unchanged`:
đó chỉ là gợi ý hiệu năng, Git có thể bỏ và ghi đè thay đổi cục bộ); `.gitignore` không bị đụng.
Upstream đổi một tệp skip-worktree thì `git pull` báo lỗi: chạy `bint init --git track` để gỡ cả hai.

`bint init` chạy lại bao nhiêu lần cũng an toàn:

- Skill gốc được xuất bản cho từng harness được bật (`.claude/skills/` cho Claude Code,
  `.agents/skills/` cho Codex và Antigravity; phiên bản ghi trong `.bint/skills/core.lock`);
  bản bị sửa tay không bị ghi đè (`--force`), `--no-skills` để bỏ.
- `.bint/config.yml` chỉ được tạo khi chưa có; `bint init --update` bổ sung khoá mới vào tệp đã có
  mà giữ nguyên giá trị/chú thích cũ và sao lưu trước khi ghi.
- Lệnh kiểm thử được phát hiện và ghi dưới dạng `suggested_test_command`; Bint không
  chạy gì cho tới khi bạn điền `eval.test_command`.
- `.gitignore`, `AGENTS.md`, `CLAUDE.md` chỉ bị chạm trong khối `bint:begin … bint:end`.
  Nếu bạn sửa tay khối đó, Bint báo xung đột thay vì ghi đè (`--force` để ghi đè, bản
  cũ được sao lưu). `AGENTS.md`/`CLAUDE.md` chỉ được tạo khi có `--agents-md`.
- Hook được thêm vào cấu hình của từng harness mà giữ nguyên các khoá và hook khác
  (Claude Code: `.claude/settings[.local].json`; Codex: `.codex/hooks.json`; Antigravity:
  `.agents/hooks.json`; omp: `.omp/hooks/pre/bint.ts`). `--hooks-scope local|project|user` (mặc định `local`: tệp trong
  repository và được thêm vào `.gitignore`; `user`: thư mục cấu hình người dùng).
  `--no-hooks` gỡ hook của Bint.
- `--mcp` đăng ký MCP server của Bint (Context Engine) cho harness hỗ trợ: `.mcp.json` (Claude Code),
  `.codex/config.toml` (Codex), `.omp/mcp.json` (omp); `--mcp-user` ghi vào cấu hình MCP cấp người dùng của Antigravity
  (`~/.gemini/config/mcp_config.json`, có sao lưu); `--no-mcp` gỡ.
- `--harness` chọn harness bật khi tạo cấu hình mới (`claude`, `codex`, `antigravity`, `omp`; không đặt thì theo harness
  phát hiện trên máy); đổi sau ở `harnesses.enabled`. Bảng khả năng từng harness: `bint harness list`.

### Mã thoát

| Mã | Ý nghĩa |
|---|---|
| 0 | thành công |
| 1 | lỗi, hoặc `init`/`doctor` có mục cần xử lý; `bint run` khi tác vụ blocked / failed / interrupted |
| 2 | sai cú pháp |
| 3 | lệnh dự kiến, chưa triển khai (hiện chỉ `bint docs`) |
| 4 | không phải repository Git, hoặc chưa `bint init` |
| 69 | dịch vụ phụ thuộc chưa sẵn sàng (Codex LB của `bint iso`) |

`bint test affected --run` thoát theo mã của lệnh test đã chạy.

## Luồng làm việc chính

```sh
bint bootstrap                        # static discovery + xuất bản skill b-bootstrap
bint knowledge review                 # người dùng duyệt mục candidate → verified
bint bootstrap publish                # dựng khối quy tắc đã duyệt vào AGENTS.md
bint context "Mô tả tác vụ"            # truy xuất gói ngữ cảnh (FTS5 + phạm vi + bài học)
bint run b-do "Mô tả thay đổi"         # Classify → b-req (nếu cần) → b-feat → b-review → Finalize
bint run b-do --fast "Sửa nhỏ"         # đường nhanh: không b-req, một phiên b-feat, kiểm chứng, một lượt review
bint run b-do --no-commit "…"          # để thay đổi chưa commit khi tác vụ done (mặc định Bint tự commit)
bint run status <task-id>             # tiến độ tác vụ và các lượt chạy con
bint run resume <task-id> --answer "…" # trả lời câu hỏi của b-feat (hoặc nói rõ thêm khi b-feat không đổi tệp), chạy lại trên chính tác vụ
bint run resume <task-id> --accept     # hết vòng sửa review: chấp nhận như hiện tại (hoặc --fix-round: sửa thêm một vòng; bint task cancel: huỷ)
bint test affected --run              # chỉ chạy các test bị ảnh hưởng bởi thay đổi chưa commit
bint eval run --arms none --budget 20 # đánh giá trên môi trường Git cô lập
bint evolve cycle --budget 20         # vòng đề xuất → đối chiếu validation/test → áp dụng
```

Trong phiên tương tác của harness có hỗ trợ skill, gọi `/b-bootstrap`, `/b-knowledge`, `/b-knowledge-audit`, `/b-req`, `/b-feat`,
`/b-review`, `/b-do`, `/b-do-fast`, `/b-debug`, `/b-ui` (giao diện web), `/b-config` (sửa cấu hình Bint thay người dùng),
`/b-ypass` và `/b-ypass-max` (orchestrator tự gỡ các chốt chờ người; `-max` không hỏi người dùng), `/b-add-skill`, `/b-add-flow`,
cùng các skill kỷ luật (`/grill-with-docs`, `/improve-arch`, `/retro`, `/handoff`, `/create-verification-skill`,
`/maintain-verification-skill`, `tdd`, `diagnosing-bugs`…). Danh sách và trạng thái xuất bản: `bint skill list`. Mọi mục tri thức
do agent tạo đều ở trạng thái `candidate` chờ người duyệt; với Codex cần duyệt hook trong `/hooks` (kiểm tra bằng `bint doctor`).

**Luồng `b-do`.** Mặc định là luồng B′ (`--variant classic` hoặc `workflow.variant` cho luồng cũ): lõi chạy được trước, `b-goal`
viết kiểm tra mục tiêu hộp đen từ requirement (Bint đóng băng tệp test và chạy làm cổng riêng), `b-feat` triển khai, `b-review`
kiểm lại. Việc cần người (lệnh kiểm chứng, đường dẫn bảo vệ, kế hoạch lớn, câu hỏi của `b-feat`, hết vòng sửa review) dừng tác vụ ở
`blocked`, hoặc hỏi tại chỗ khi có terminal; tiếp tục bằng `bint run resume <id>` (kèm `--answer`, `--accept`, `--fix-round`).
`--worktree` / `--shared` chọn cô lập lúc lập phiếu (`workflow.isolation`, mặc định `auto`). Bước dừng vì lỗi ngoại cảnh (5xx, quá
tải, hạn mức, mất kết nối) tự được nối tiếp theo `workflow.external_retry`. `bint run b-debug "<mô tả lỗi>"` (hoặc `/b-debug`) tái
hiện lỗi bằng test hỏng rồi mới sửa. Chi tiết từng bước, cổng và khoá cấu hình: [workflows.md](workflows.md).

**Tự commit khi tác vụ done.** Mặc định (`workflow.commit: auto`) Bint commit riêng các tệp của tác vụ ngay khi tác vụ `done`, với
dòng `Bint-Task: <id>` trong thông điệp; `--no-commit` (chọn lúc lập phiếu, không đi cùng `--task`) hoặc `workflow.commit: off` để
thay đổi nằm chưa commit. Bint bỏ qua việc commit (tác vụ vẫn `done`, kèm ghi chú) khi tệp của tác vụ lẫn thay đổi chưa commit của
người dùng, hook pre-commit lỗi, hoặc repository đang merge/rebase.

**Chọn test theo thay đổi.** Mọi lần chạy test của tác vụ (kiểm chứng, cổng mục tiêu) và `bint test affected` dùng bgraph (nhúng
trong Bint) để chọn các test bị ảnh hưởng bởi thay đổi so với `--base` (mặc định `HEAD`). Phạm vi từ hẹp đến rộng: `none`, `graph`,
`package`, `module`, `full`; không thu hẹp im lặng (không chắc thì nới rộng và ghi lý do).

```sh
bint test affected --base origin/main          # in phạm vi, tệp đổi, lý do nới và lệnh test
bint test affected --base origin/main --run    # chạy luôn, thoát theo mã của lệnh test (dùng được trong CI)
bint test record [--status]                    # ghi / xem bản ghi lớp dynamic của bgraph (test đã đọc tệp nào) để thu hẹp thêm
```

Khi `workflow.verify.dynamic` bật (hoặc `[dynamic_layer]` trong `bgraph.toml`), Bint tự làm mới bản ghi dynamic ở nền (cây chính đang sửa thì ghi ở worktree tạm tại HEAD)
(`workflow.verify.dynamic_record`); `bint doctor` báo bản ghi thiếu hoặc cũ. Chi tiết:
[workflows.md](workflows.md#chọn-test-bị-ảnh-hưởng-bgraph-và-bint-test-affected) và [ci-cd.md](ci-cd.md#chỉ-chạy-test-bị-ảnh-hưởng-bint-test-affected).

**Skill và flow tuỳ biến.** Skill riêng của dự án nằm ở `.bint/skills/<tên>/` (`bint skill new` / `lint` / `test`, hoặc `/b-add-skill`);
flow riêng ở `.bint/flows/<tên>.yml` (dãy bước plan → implement → review; `bint flow list` / `show` / `lint`, hoặc `/b-add-flow`).
`bint sync` xuất bản skill cho các harness và biến mỗi flow thành skill điều phối `/<tên>`, chạy qua `bint run <tên>`.

**Phát hiện review.** `bint findings list` liệt kê phát hiện review qua mọi tác vụ; `bint findings set` đặt kết cục (`fixed` kèm
`--commit`, `rejected` / `deferred` kèm `--reason`); `bint task new --from-findings <id>…` lập phiếu sửa từ phát hiện.

## Profile harness (`bint iso`)

Mỗi profile là một **HOME giả** riêng cho `claude` hoặc `codex` (đăng nhập, cấu hình, lịch sử phiên của harness), nên chạy được
nhiều tài khoản song song trên một máy (vd `codex` cá nhân và `codex` công ty). Cache gói (`~/.cache`, npm, uv…) dùng chung với
máy thật, thư mục temp nằm ở temp hệ thống và được dọn khi hết phiên; `bint` chạy trong profile vẫn đọc đúng state/config thật của
máy. Kế hoạch thiết kế và quyết định: [iso-plan.md](iso-plan.md); khoá cấu hình `iso.*`: [configuration.md](configuration.md).

> **Không phải sandbox.** Tiến trình con chạy cùng UID, quyền tệp không đổi; profile chỉ tách tài khoản/cấu hình/lịch sử, không
> ngăn harness đọc tệp khác của người dùng hay gọi mạng.

Profile nằm ở `<thư mục dữ liệu người dùng>/bint/iso/profiles/<tool>--<tên>/` (Linux `~/.local/share/bint/iso`; `iso.home` hoặc
`BINT_ISO_HOME` đổi gốc). Tên mặc định `default`; chỉ chữ, số, `.`, `_`, `-` (1–64 ký tự).

```sh
bint iso create codex --name work      # tạo profile (Codex: chốt Codex LB linked|direct; --lb URL, --no-lb)
bint iso login  codex --name work      # đăng nhập trong profile (claude auth login / codex login)
bint iso run    codex --name work -- exec "tóm tắt repo"   # cờ của harness đặt sau --
bint iso status [--json]               # profile: đăng nhập, LB, phiên đang chạy, temp, dung lượng, cảnh báo
bint iso du [--profile codex/work]     # dung lượng theo nhóm (auth/config, phiên, cache riêng, bản cài, temp, dữ liệu người dùng)
bint iso gc [--dry-run] [--deep]       # dọn temp, cache riêng và phiên quá iso.sessions_ttl; --deep thêm bản cài thừa (chỉ người)
bint iso sync [--check] [--profile codex/work]   # đồng bộ skill, MCP, trust và hook từ máy thật
bint iso remove codex --name work      # xoá profile (chỉ người; cần --yes khi không có terminal)
bint iso shell-init zsh                # in hàm codex-work, claude-… cho RC của shell (bint không tự sửa RC)
bint iso import --from-ai-isolator     # nhập profile từ ai-isolator (xem dưới)
```

- **`create`** tạo bố cục HOME giả, liên kết thư mục cache chia sẻ (`iso.share`), liên kết bản cài harness rồi tự `sync`. Profile đã có
  thì báo lỗi, không ghi đè. Codex dò Codex LB một lần (`--lb`, `BINT_ISO_CODEX_LB_URL`, `base_url` trong `~/.codex/config.toml` thật,
  `http://127.0.0.1:2455`, mỗi nguồn kiểm `GET /health/ready`) và lưu `linked`/`direct` vào `profile.json`; `--lb`/biến môi trường mà
  LB không sẵn sàng thì thoát mã 69 và không để lại profile.
- **`run`** không tự tạo profile (gõ sai tên sẽ báo lệnh `create`). Harness được tìm trên `PATH` thật, chạy với `HOME`/`XDG_*`/`TMPDIR`
  của profile, `CODEX_HOME`/`CLAUDE_CONFIG_DIR`, `BINT_STATE_DIR`/`BINT_CONFIG_HOME` ghim về của máy, và biến credential của máy bị gỡ
  (giữ lại bằng `iso.pass_env`). Codex `linked` thêm `-c model_provider=codex-lb` và thoát 69 khi LB không sẵn sàng. Mã thoát của
  harness được trả lại (chết vì tín hiệu `n` thì `128+n`).
- **`status`/`du`** chỉ đọc. `du` đếm số khối như `du` và không đi qua liên kết chia sẻ; mục ở gốc HOME giả không bắt đầu bằng dấu chấm
  và không thuộc cache (vd `Projects/`) được báo là dữ liệu người dùng và **không bao giờ tự xoá**.
- **`gc`** dọn theo `iso.tmp_ttl`, `iso.cache_ttl` (chỉ cache `private`), `iso.sessions_ttl` (trừ phiên mà tác vụ chưa kết thúc còn
  tham chiếu); cũng tự chạy nhẹ mỗi `iso.gc_interval` khi chạy profile. Profile đang có phiên thì bị bỏ qua.
- **`sync`** ghi receipt (`sync-receipt.json`) nên khoá bị sửa tay ở profile là **xung đột**: báo tên khoá và tệp, không ghi đè.
  `--check` không ghi gì, thoát 1 khi lệch hoặc xung đột. Không bao giờ chép `auth.json`, `.credentials.json` hay khoá tài khoản của
  `.claude.json`.
- **Dùng profile cho `bint run`/`bint eval`:** đặt `harnesses.claude.profile` / `harnesses.codex.profile` (nên ở `.bint/local.yml` hoặc
  cấu hình toàn cục vì tên profile là của máy); bước agent chạy trong profile đó và profile được ghi vào log bước. Profile chưa có
  thì bước báo lỗi và nêu lệnh `bint iso create`.
- **Mã thoát:** 0 thành công; 1 lỗi (hoặc `sync --check` lệch, `import` có profile lỗi); 2 sai cú pháp; 69 Codex LB không sẵn sàng.

### Nhập profile từ ai-isolator

```sh
bint iso import --from-ai-isolator --dry-run                 # liệt kê tệp, dung lượng, nhóm bị bỏ; không ghi gì
bint iso import --from-ai-isolator                           # mọi profile claude/codex trong store ai-isolator
bint iso import --from-ai-isolator codex--personal --with-sessions
```

Tạo profile bint **cùng `<tool>/<tên>`** từ store ai-isolator (`--source`, rồi `AI_ISOLATOR_HOME`, mặc định
`~/.local/share/ai-isolator` của home thật). Chỉ người dùng chạy được (không chạy từ phiên agent). Import chép theo **danh sách cho phép**
và chỉ tệp thường (symlink bị bỏ), tệp đích 0600, store ai-isolator không bị sửa:

| Tool | Được chép | Chỉ khi `--with-sessions` |
|---|---|---|
| Codex | `.codex/auth.json`, `.codex/config.toml`, `.codex/rules/`, `.gitconfig`; `codex-lb.mode`/`codex-lb.url` thành LB của `profile.json` (không gọi mạng) | `.codex/sessions/`, `archived_sessions/`, `session_index.jsonl`, `history.jsonl` |
| Claude | `.claude/.credentials.json`, `.claude/.claude.json`, `.claude/settings.json`, `.claude/CLAUDE.md`, `.gitconfig` | `.claude/projects/`, `.claude/history.jsonl` |

**Không** chép: `cache/`, `tmp/`, `data/`, `state/`, `config/` ở gốc profile ai-isolator; bản cài (`.local/share/claude/versions`,
`.codex/packages`); temp/log/sqlite của harness (`.codex/.tmp`, `tmp/`, `*.sqlite*`); symlink (vd `hooks.json` trỏ tệp thật); mọi dữ liệu người
dùng ở gốc HOME (`Projects/`, `.gemini/`, `.docker/`…). Lịch sử phiên có thể rất lớn (cả GB): xem trước bằng `--dry-run`. `agy--*` chưa hỗ trợ
(bị bỏ qua và báo).

Sau khi chép, import chạy cùng bước hoàn thiện như `create` (liên kết cache, bản cài, `sync`). Mục MCP trùng tên bản thật và khoá
`hooks.state` trỏ vào thư mục profile ai-isolator bị bỏ khỏi cấu hình đã chép để `sync` dựng lại, không báo xung đột. Profile bint đã có thì bỏ qua và
báo (không ghi đè); lỗi giữa chừng thì gỡ profile vừa tạo; thoát 1 khi có profile lỗi. Trên macOS Claude có thể lưu đăng nhập ở Keychain thay vì
`.credentials.json` nên import không chuyển được: khi đó đăng nhập lại bằng `bint iso login claude` (chưa đo, xem [acceptance.md](acceptance.md) `NT-ISO-PROF-MAC`).

## Giao diện terminal (TUI)

Bint có giao diện terminal để xem và duyệt thay cho việc gõ lệnh: tri thức chờ duyệt, tác vụ, lượt chạy,
đánh giá, tiến hoá và cấu hình. Kế hoạch thiết kế và quyết định chi tiết: [tui-plan.md](tui-plan.md).

**Mở**

```sh
bint                     # không đối số: mở TUI nếu có terminal tương tác; ngược lại in trợ giúp như mọi lệnh CLI
bint tui                 # mở tường minh (lỗi nếu stdin/stdout không phải terminal)
bint tui --lang en       # ngôn ngữ giao diện vi | en
bint tui --read-only     # chỉ xem: ẩn mọi hành động ghi
bint tui --advanced      # mở thẳng ở chế độ nâng cao (liệt kê đủ tám tab và mọi thao tác)
```

`bint` không đối số in trợ giúp (thay vì mở TUI) khi stdin hoặc stdout không phải terminal (đường ống, CI,
chuyển hướng) hoặc khi chạy trong phiên agent; agent không điều khiển được TUI. Gõ `bint tui` trong phiên
agent vẫn mở được, nhưng các thao tác chỉ dành cho người (duyệt, áp dụng, loại bỏ) bị khoá kèm lý do.

**Tám tab**: Tổng quan, Tri thức, Tác vụ, Lượt chạy, Đánh giá, Tiến hoá, Hệ thống, MCP. Mỗi tab có thẻ phụ riêng
(chọn bằng bàn phím hoặc chuột); phím của thẻ đang xem hiện ở viền dưới khung. Repository chưa `bint init`
thì TUI mở trình hướng dẫn khởi tạo.

Tab **MCP** (phím `8`) quản lý MCP của máy: danh mục service với trạng thái (chưa đăng ký, đã đăng ký, đang chạy,
degraded, lỗi), thêm/gỡ đăng ký, kiểm tra, lập chỉ mục codegraph, khởi động lại upstream, xem log của daemon
gateway, bảng quyền role × service (chỉ xem) và công cụ của `bint mcp serve`. Giá trị bí mật không nhập trong
TUI: ghi vào `secrets.env`.

**Phím toàn cục**

| Phím | Việc |
|---|---|
| `1`-`8` | chuyển thẳng tới tab (`1` Tổng quan … `7` Hệ thống, `8` MCP) |
| `[` `]` | tab trước / sau |
| `:` hoặc `Ctrl+K` | bảng lệnh: tìm mờ trên mọi hành động của mọi màn, kể cả hành động không có phím |
| `ctrl+f` | tìm mọi nơi: tri thức (kể cả đã loại bỏ), tác vụ (kể cả đã xong), lượt chạy, ứng viên đánh giá; `Enter` nhảy tới mục |
| `?` | trợ giúp theo ngữ cảnh: giới thiệu thẻ đang xem, phím của thẻ, phím toàn cục, các màn khác (cuộn bằng `j`/`k`, `PgUp`/`PgDn`, bánh xe) |
| `!` | hộp Thông báo: nguyên văn thông báo hiện tại và 50 thông báo gần nhất (thông báo bị cắt bằng `…` luôn đọc đủ ở đây) |
| `L` | đổi ngôn ngữ trong phiên (vi ⇄ en) |
| `M` | chuyển chế độ cơ bản ⇄ nâng cao (xem dưới); lựa chọn lưu vào `ui.advanced` của `.bint/local.yml` |
| `<` `>` `z` `=` | màn hai pane: thu / nới pane trái 5%, phóng to pane đang chọn, về tỉ lệ mặc định (kéo đường chia bằng chuột cũng được); tỉ lệ lưu vào `ui.layout` của `.bint/local.yml` |
| `r` | làm mới ở Tổng quan (các màn khác: `Ctrl+R`) |
| `q` | thoát (còn việc nền thì hỏi: huỷ an toàn rồi thoát, hoặc ở lại) |

**Chế độ cơ bản và nâng cao**: mặc định TUI ở chế độ **cơ bản**: thanh tab chỉ có Tổng quan, Tri thức, Tác vụ, Lượt chạy và Hệ thống;
chân phím, trợ giúp và bảng lệnh (khi chưa gõ tìm) chỉ liệt kê thao tác hằng ngày (tạo, chạy, tiếp tục, huỷ phiếu; duyệt, đưa về cây gốc,
khôi phục xanh, phát hiện review; duyệt tri thức chờ; doctor, đồng bộ, khởi tạo và nâng cấp cấu hình). Chế độ cơ bản **chỉ ẩn khỏi
danh sách, không chặn gì**: phím tắt của phần ẩn vẫn chạy (phím `5` `6` `8` mở Đánh giá, Tiến hoá, MCP; tab ẩn đang mở hiện tạm ở thanh
tab cùng thao tác của nó), và bảng lệnh (`:`) vẫn tìm ra mọi thao tác khi gõ tìm. Phím `M` chuyển sang chế độ **nâng cao** (liệt kê đủ tám
tab và mọi thao tác) và ngược lại; lựa chọn được lưu vào khoá `ui.advanced` của `.bint/local.yml` (không lưu ở chế độ chỉ đọc hay phiên
agent) nên lần mở sau giữ nguyên, hoặc mở thẳng bằng `bint tui --advanced`. Chế độ cơ bản hiện chỉ báo `[CƠ BẢN]` ở thanh trên và phím `M`
ở chân phím.

**Chuột** bật mặc định: bấm tab, thẻ phụ, hàng danh sách (bấm lại hàng đang chọn = `Enter`), phím ở chân phím
và nút của hộp thoại; bánh xe cuộn khung dưới con trỏ. Mọi thứ vẫn dùng được chỉ bằng bàn phím. Tắt/bật trong
phiên: bảng lệnh (`:`) → "Bật/tắt chuột".

**Chế độ chỉ đọc** (`--read-only`): mọi hành động ghi tệp, ghi cơ sở dữ liệu hoặc mở trình soạn thảo bị ẩn khỏi
chân phím, bảng lệnh và trợ giúp, và bị từ chối nếu vẫn được yêu cầu. Đây là chế độ tiện dụng để xem an toàn,
không phải ranh giới bảo mật (ranh giới là review Git và việc chặn thao tác chỉ dành cho người).

**Màu và NO_COLOR**: đặt `NO_COLOR` (bất kỳ giá trị khác rỗng) hoặc dùng terminal không màu thì TUI chuyển sang
chế độ đơn sắc: không dùng màu nào; khung đang chọn đảo màu tiêu đề, thông báo lỗi có dấu `✗`, hành động bị khoá
ghi rõ bằng chữ. Terminal 16 màu dùng bảng màu riêng; còn lại theo nền sáng/tối của terminal.

**Ngôn ngữ**: `--lang` > biến `BINT_LANG` > khoá `ui.language` trong cấu hình > `LC_ALL`/`LANG` > tiếng Việt.
Phím `L` đổi tạm trong phiên; Hệ thống › Ngôn ngữ lưu vào cấu hình (chọn lớp dự án hoặc riêng máy).

Thông điệp của tầng dịch vụ nhắc lệnh CLI (ví dụ "chạy `bint sync`") được TUI hiển thị bằng phím hoặc hành
động tương ứng của TUI; CLI giữ nguyên chữ.

