---
name: b-config
description: Sửa cấu hình Bint (.bint/config.yml, .bint/local.yml, bgraph.toml) thay người dùng rồi kiểm lại bằng bint doctor. Dùng khi người dùng nhờ đổi, bật, tắt một thiết lập của Bint (model, harness, role, giới hạn, lệnh test, kiểm chứng, MCP, worktree, chọn test), khi nhờ cấu hình Bint cho hợp với repo, hoặc khi bint doctor báo cấu hình cần sửa.
---

# b-config — sửa cấu hình Bint thay người dùng

Yêu cầu: $ARGUMENTS

Người dùng không muốn tự mở tệp cấu hình: bạn tìm đúng khoá, sửa, kiểm, rồi báo lại từng thay đổi bằng lời thường. Xong khi `bint doctor`
không có mục `fail` nào và không thêm `warn` nào do thay đổi của bạn, và mọi khoá người dùng nhắc tới đều đã có giá trị mới hoặc có lý do
vì sao chưa.

## Bước 1 — Xác định thay đổi

- Yêu cầu nêu thiết lập cụ thể ("dùng opus cho reviewer", "tắt fast path", "test cần -race"): tìm khoá tương ứng. Chú thích trong
  `.bint/config.yml` giải thích từng khoá; tài liệu đầy đủ ở `docs/configuration.md` của Bint nếu repo có. Thiếu khoá trong tệp (mẫu cũ)
  thì `bint init --update` nâng mẫu trước (xem trước rồi mới ghi).
- Yêu cầu là "cấu hình cho hợp repo": **khảo sát** trước khi sửa: `bint doctor --json`, `bint inspect --json` (ngôn ngữ, manifest, lệnh
  đề xuất), `bint test affected` trên vài commit gần đây (`--base <commit>~1`) để thấy scope và lý do nới. Áp các **công thức** bên dưới
  cho đúng triệu chứng thấy được, không áp cho đủ bộ.

## Bước 2 — Chọn lớp cấu hình

| Lớp | Khi nào |
|---|---|
| `.bint/config.yml` | mặc định: thiết lập của dự án, commit cùng repo |
| `.bint/local.yml` | thiết lập của riêng máy này (profile iso, model riêng, tỉ lệ TUI…), không commit; chỉ ghi các khoá cần ghi đè |
| `<thư mục cấu hình người dùng>/bint/config.yml` | người dùng nói "cho mọi repo" |
| `bgraph.toml` ở gốc repo | cách Bint chọn test bị ảnh hưởng (bgraph); xem công thức chọn test |

## Bước 3 — Sửa

Sửa tối thiểu, giữ nguyên chú thích và thứ tự khoá, đúng thụt lề YAML. Bint từ chối khoá lạ (nạp cấu hình hỏng cả repo), nên chỉ dùng
khoá có trong mẫu hoặc tài liệu.

Các khoá sau là **xác nhận của người**: ghi khi người dùng đã nói rõ giá trị trong yêu cầu, còn lại thì nêu đề xuất kèm căn cứ và chờ họ
đồng ý trong hội thoại rồi mới ghi:

- `eval.test_command`, `eval.setup_command` (Bint sẽ chạy lệnh đó trên máy). Lệnh tự đoán ghi vào `suggested_test_command` /
  `suggested_setup_command` thì không cần hỏi.
- `security.*`; tăng `limits.*`; bớt `limits.protected_paths`; nới `workflow.agent.permission_mode`.

## Bước 4 — Kiểm

1. `bint doctor --json`: không có `fail`; so với lúc chưa sửa, không thêm `warn` nào.
2. Khoá ảnh hưởng tới chọn test (`workflow.verify.*`, `bgraph.toml`): chạy `bint test affected --base <commit>~1` trên commit có triệu
   chứng, thấy scope, đơn vị test và lệnh đúng như mong đợi.
3. Lớp dynamic đang bật (`workflow.verify.dynamic: on` hoặc `bgraph.toml [dynamic_layer]`) mà vừa đổi phiên bản toolchain, `GOFLAGS`,
   cấu hình runner hay `[dynamic_layer]`: `bint test record --status`; hệ nào `cũ`/`thiếu` thì lượt nền tự ghi lại ở lần chọn test kế tiếp,
   nêu trong báo cáo. Bật dynamic lần đầu trên repo lớn: báo người dùng lượt ghi đầu tốn cỡ chạy cả bộ test.
4. Đổi skill/harness/hook: `bint sync` (hoặc `bint init --hooks`) để xuất bản lại.

Kiểm không qua thì sửa lại hoặc trả về giá trị cũ; không để repo ở trạng thái cấu hình hỏng.

## Bước 5 — Báo cáo

Mỗi khoá một dòng: tệp, `khoá: cũ → mới`, lý do. Kèm `git diff -- .bint/config.yml bgraph.toml` (local.yml không theo dõi: nêu nội dung).
Liệt kê khoá đang chờ người dùng xác nhận cùng giá trị đề xuất.

## Công thức theo đặc điểm repo

| Triệu chứng | Sửa |
|---|---|
| `bint doctor` báo "cờ go test": lệnh test là `make …`/script mà Bint không đọc được cờ | `workflow.verify.runner_args.go` = cờ của recipe test (vd. `["-count=1"]`); monorepo cờ khác nhau theo module thì `go@<thư mục module>` cho từng module |
| Test của một runner cần cờ riêng khi chạy hẹp (timeout, chạy tuần tự, config) | `workflow.verify.runner_args.<runner>`, hoặc `<runner>@<thư mục project>` khi chỉ một project cần |
| Test cần biến môi trường hay cờ build khi chạy (`CGO_ENABLED=0`, `-tags integration`, `pytest -m`) | `workflow.verify.runner_env.<runner>` / `runner_args.<runner>` (hoặc `<runner>@<project>`). Lớp dynamic dùng đúng các giá trị này: đổi xong thì bản ghi cũ hết, `bint test record --status` báo `cũ` cho tới lượt ghi kế tiếp |
| Monorepo chưa có lệnh test ở gốc | Lệnh `bint inspect` đề xuất (`test (đề xuất)`) cho `eval.test_command`, hoặc đích `test` của Makefile gốc; hỏi người dùng trước khi ghi |
| Mã bên thứ ba chép thẳng vào repo kéo theo test lạ (ctest, dotnet…) vào mọi lần chọn | `bgraph.toml`: loại thư mục đó khỏi chỉ mục (công thức chọn test) |
| Dockerfile, Makefile, `.env` trong thư mục con làm mọi lần chọn thành `full` | `bgraph.toml`: nới theo cây con (công thức chọn test) |
| Tệp chỉ phục vụ công cụ (`.agents/**`, script của skill) làm cả repo bị nới (`unreferenced_file`) | `bgraph.toml`: `[[rule]]` với `affects = "none"` và `reason` |
| Thay đổi trong `.bint/**` làm chạy test thừa | `workflow.verify.bint_config_full: false` |

## Công thức chọn test (`bgraph.toml`)

`bgraph.toml` nằm ở gốc repo; khoá lạ hay giá trị sai làm phần chọn thành `full` (lý do `user_rule`), nên kiểm lại bằng
`bint test affected` sau mỗi lần sửa. Mục **thu hẹp** (ít test chạy hơn: `[index]`, `affects = "none"`, `nested_global_inputs =
"subtree"`) có thể làm bỏ sót test bị ảnh hưởng: ghi `reason` thật, và nêu nó trong báo cáo để người dùng rà. `bint test affected` báo
`user_rule` ngay sau khi thêm `[index]` hay `nested_global_inputs` nghĩa là bản Bint đang cài còn nhúng bgraph cũ: trả lại giá trị cũ và
báo người dùng cần cập nhật Bint.

```toml
# Mã bên thứ ba chép vào repo: không phân tích, không sinh đơn vị test; import từ mã của repo vào đó vẫn được theo.
[index]
exclude = ["voice/telephony/freeswitch/**", "voice/telephony/fusionpbx/**"]
reason = "mã upstream chép vào repo; bộ test của chúng chạy ở upstream, không test nào ở đây đi qua chúng"

# Dockerfile, Makefile, .env, go.work, pnpm-workspace.yaml… nằm dưới thư mục con chỉ nới tới project/cây con chứa nó thay vì cả bộ.
# Tệp ở gốc repo, tệp CI và .gitmodules vẫn chạy cả bộ.
[options]
nested_global_inputs = "subtree"

[[rule]]
paths = [".agents/**"]
affects = "none"
reason = "script của skill agent, không build hay test nào đọc"

[[rule]]
paths = ["proto/**/*.proto"]
affects = ["server", "web"]
reason = "mã sinh từ proto nằm trong server/ và web/"
```
