# CI/CD của Bint

Bint là một CLI Go thuần (`module bint`, Go theo `go.mod`, không CGO khi build), một tệp thực
thi duy nhất `./cmd/bint`. CI/CD dùng GitHub Actions, gồm hai workflow tách biệt:

| Workflow | Tệp | Trạng thái | Trigger |
|---|---|---|---|
| CI | `.github/workflows/ci.yml` | **Đang hoạt động** | PR vào `main`, push lên `main`, chạy tay |
| Release (CD) | `.github/workflows/release.yml` | **Đang hoạt động** | push tag `v*`, chạy tay (`workflow_dispatch`) |

Chỉ workflow Release tạo artifact công khai (GitHub Release); nó chạy khi người bảo trì push tag `vX.Y.Z`, không bao giờ tự
tạo tag. CI không publish gì. Cách cắt release và hai trình cài một dòng: mục "CD (`release.yml`)" bên dưới.

## CI (`ci.yml`)

### Trigger và chống chạy trùng

- `pull_request` nhắm vào `main` và `push` lên `main`. Push lên nhánh khác không chạy CI (nhánh
  đó được kiểm khi mở PR), nên một commit trong PR không bị chạy hai lần.
- `workflow_dispatch`: chạy lại thủ công trên nhánh bất kỳ từ tab Actions.
- `concurrency` theo `ref`: commit mới trong cùng PR huỷ lần chạy cũ; push lên `main` không bị
  huỷ để commit nào trên `main` cũng có kết quả.
- Không dùng `paths-ignore`: nếu đặt các job CI là required check, PR chỉ sửa tài liệu vẫn có
  kết quả, không bị kẹt ở trạng thái "chờ".

### Các job

Các job chạy song song: Lint, Test (race) và Build trên `ubuntu-24.04`, Test (Windows) trên `windows-2025`; mỗi job có `timeout-minutes`.
Hai job test chạy theo matrix `part: [a1, a2, b, c]` (8 runner test cùng lúc). Quyền của toàn
workflow: `contents: read`; checkout với `persist-credentials: false`. Không dùng secret nào.

**Chia gói giữa các runner test.** `.github/scripts/test-packages.sh <a1|a2|b|c>` in danh sách gói của mỗi phần:
`a1`, `a2` = `internal/workflow`, mỗi phần một nửa số test top-level (`BINT_TEST_SPLIT=1/2`, `2/2`: `testutil.RunTests`
xếp tên test theo thứ tự chữ rồi chia vòng tròn, không theo số đo, nên hai runner luôn chia giống nhau); `b` =
`internal/tui/...`, `internal/app/...` và `internal/eval`; `c` = mọi gói còn lại (gói mới tự vào `c`, không gói nào bị sót
hay chạy hai lần). Gói `workflow` chạy một mình trên runner vẫn mất 924 s (7c451d3) vì bị giới hạn bởi tổng khối lượng
test trên 4 lõi, nên phải chia test của chính nó. Runner có 4 lõi; bộ test bị chặn bởi việc sinh tiến trình (git, sh,
bint), nên chia ra nhiều runner rút ngắn gần tỉ lệ thời gian chờ. Repository công khai nên runner chuẩn không tính
phút. Trước khi chia và bỏ fsync trong test (commit e531515): Test (Windows) 35 phút, Test (race) 16 phút. Sau (PR #11,
lần đầu chưa có cache số đo): cả lượt CI 16,5 phút; gói chậm nhất trên Windows là workflow 838 s, tui/app 606 s, cli
381 s. Phần nào chậm hẳn các phần khác thì cân lại trong script (thời gian từng gói ở dòng `ok` cuối log của job).

**Số đo thời gian test giữa các lần chạy.** `testutil.RunTests` xếp test dài chạy trước và gộp các test ngắn đã đo vào
chung một tiến trình con, dựa trên thời gian đo ở lần chạy trước. Runner mới không có số đo đó, nên mỗi job test đặt
`BINT_TEST_DURATIONS_DIR` vào `runner.temp`, khôi phục thư mục này bằng `actions/cache/restore` (bản gần nhất theo tiền tố
job và phần). Chỉ push lên `main` mới lưu bản mới (`actions/cache/save`, khoá theo `run_id` vì cache GitHub không ghi đè
được): PR khác không đọc được cache của một PR, lưu chỉ thêm rác. Khoá cũ GitHub tự xoá sau 7 ngày không dùng. Trong tệp
số đo, test không còn trong gói (đã đổi tên, đã xoá) bị bỏ ở mỗi lần lưu, và tệp số đo cục bộ không được ghi lại trong
30 ngày (worktree đã xoá) bị dọn. Cache trống (lần đầu, cache bị xoá) chỉ làm chậm hơn, không làm sai kết quả.

**Lint** (10 phút)

| Bước | Lệnh | Bắt lỗi gì |
|---|---|---|
| gofmt | `gofmt -l .` (có tệp nào in ra là fail) | định dạng |
| go.mod/go.sum gọn | `go mod tidy -diff` | phụ thuộc thừa/thiếu |
| go mod verify | `go mod verify` | module trong cache bị sửa |
| go vet | `go vet ./...` và `GOOS=windows go vet ./...` | lỗi phổ biến; bản Windows kiểm cả `proc_windows.go` |
| staticcheck | `staticcheck ./...` cho linux và windows, bản cố định `v0.7.0` | phân tích tĩnh, mã chết, lỗi API |

staticcheck chạy với bộ quy tắc mặc định, không có tệp cấu hình riêng. Không dùng golangci-lint
để tránh thêm một lớp cấu hình; khi cần nhiều linter hơn có thể chuyển sang sau.

**Test (race)** (25 phút)

`CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...`

- Hạn 20 phút áp dụng cho từng package; job có thêm 5 phút cho khởi tạo và biên dịch.
  Bộ test TUI từng mất hơn 14 phút trên runner nên hạn 15 phút không đủ dư địa.
- Chạy mọi package; package không có tệp test vẫn được biên dịch (go test báo
  `[no test files]`), không package nào bị loại.
- `-race` cần CGO; gcc có sẵn trên runner Ubuntu. Đây là lựa chọn có chủ đích vì Bint có khoá
  ghi, spool và worktree song song.
- `GORACE=atexit_sleep_ms=0`: mặc định tiến trình build với `-race` còn goroutine sống ngủ 1 s trước khi thoát. Mỗi mẻ
  test của `testutil.RunTests` và mỗi fixture chạy lại binary test là một tiến trình, hơn một nghìn lần mỗi job, nên
  khoản ngủ này chiếm nhiều phút. Race đã phát hiện vẫn được báo và làm test fail như cũ. `RunTests` tự đặt biến này
  cho tiến trình con khi `GORACE` chưa đặt, nên chạy `-race` trên máy dev cũng được lợi.
- `-count=1` vì `actions/setup-go` khôi phục cache build (gồm cache kết quả test); kiểm thử
  đầu-cuối gọi `git` thật nên không nên dùng lại kết quả cũ.
- Bước "Môi trường" in phiên bản Go/git và đặt `user.name`/`user.email` toàn cục cho git
  (Bint yêu cầu git >= 2.31; runner Ubuntu 24.04 có bản mới hơn).
- Bất kỳ test nào fail → `go test` thoát khác 0 → job fail.

**Test (Windows)** (50 phút)

`go test -count=1 -timeout 30m ./...` trên `windows-2025`.

- `GOOS=windows go vet`/`staticcheck` ở job Lint chỉ bắt lỗi biên dịch. Lỗi hành vi riêng của Windows chỉ lộ ra khi
  chạy thật: tiến trình bị giết trả `exit status 1` thay vì `signal: killed`, CRLF do `core.autocrlf`, khoá
  `LockFileEx`, và git chậm (mỗi lần gọi khoảng 25 ms) làm lộ race. Ví dụ: `TestEvalRunEscCancelsBatchAndShowsResumeCommand`
  qua trên Ubuntu nhưng hỏng trên Windows, vì lệnh `git diff` bị huỷ giữa chừng không được nhận là huỷ.
- Không `-race`: cần CGO và gcc, runner Windows không có sẵn.
- Hạn 30 phút mỗi gói: chạy tuần tự, `internal/workflow` từng mất ~28 phút trên runner này.
- Test E2E bị chặn bởi việc sinh tiến trình (git, sh, cmd: 20–70 ms mỗi lần trên Windows), tiến trình test gần như
  không dùng CPU, và không dùng được `t.Parallel` vì `testutil.Isolate` gọi `t.Setenv`. Vì vậy `testutil.RunTests`
  (gọi từ `testutil.Main` và TestMain của `cli`, `app`) chạy chính binary test thành nhiều tiến trình con, mỗi con
  một mẻ test top-level. Số tiến trình: `BINT_TEST_PROCS` (mặc định `min(số CPU, 8)`, `1` để tắt). Không chia khi
  có `-run`, `-skip`, `-bench`, cover hay profile. Nhật ký đầu vào (`-test.testlogfile`) của các mẻ được gộp lại,
  nên bộ nhớ đệm kết quả của `go test` vẫn đúng. Đo trên máy dev 32 lõi: `internal/workflow` giảm từ 1748 s
  xuống 305 s.
- Trên Windows ngoài Git Bash, `git` trong PATH là trình bọc `Git\cmd\git.exe`; trình này sinh thêm
  `mingw64\bin\git.exe`, nên mỗi lệnh tốn gấp đôi thời gian. `RunTests` đưa `mingw64\bin` lên đầu PATH của tiến
  trình test.
- Bước "Môi trường" chạy bằng `bash` (Git Bash có sẵn trên runner), giống job Test (race).
- Runner `windows-2025` đã tắt quét thời gian thực của Defender (`RealTimeProtectionEnabled : False`, đo ở PR #11),
  nên không cần bước loại trừ thư mục. Trên máy dev Defender vẫn bật; chi phí lớn nhất của test E2E là fsync, đã bỏ
  qua `testutil.Isolate` (xem `fsafe.EnvNoSync`).
- `testutil.RunTests` gộp các test ngắn đã đo (dưới 2 s, mỗi mẻ tối đa 4 s theo số đo) vào một tiến trình con, nên
  test trong cùng gói có thể chạy chung tiến trình. Test không được dựa vào việc có tiến trình riêng: trạng thái toàn cục
  phải được dọn qua `t.Cleanup`/`t.Setenv`, như khi chạy `BINT_TEST_PROCS=1`.
- Khi tiến trình cha của một gói bị giết (quá `-timeout`, hay bị người dùng/agent giết), tiến trình con của các mẻ
  (`BINT_TEST_SHARD_PARENT`) tự thoát. Trước đây trên Windows chúng chạy tiếp, giữ chỗ chạy và CPU, làm lần chạy sau chậm
  hẳn, và `go test` báo `unlinkat …test.exe: Access is denied`.

**Build (đa nền tảng)** (15 phút)

Biên dịch chéo với `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X bint/internal/cli.Version=…"`
cho `linux/{amd64,arm64}`, `darwin/{amd64,arm64}`, `windows/{amd64,arm64}` — đúng các nền tảng
README nói là hỗ trợ. Chuỗi phiên bản ở CI là `0.0.0-ci+<12 ký tự SHA>`. Sau đó chạy
`bint --version` và `bint --help` trên bản `linux/amd64`. Binary **không** được upload.

Cờ build trùng với job đóng gói của `release.yml`, nên CI xanh nghĩa là bản release build được.

### Cache

`actions/setup-go` với `go-version-file: go.mod` tự cache module và build cache theo `go.sum`.
Không có cấu hình cache thủ công.

### Pin phiên bản

Mọi action pin theo commit SHA, kèm comment tag:

| Action | Tag | SHA |
|---|---|---|
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` |
| `actions/setup-go` | v7.0.0 | `b7ad1dad31e06c5925ef5d2fc7ad053ef454303e` |
| `actions/upload-artifact` (chỉ release) | v7.0.2 | `cf430e030ddbb5b0abf93d22962f4752f3646cd9` |
| `actions/download-artifact` (chỉ release) | v8.0.2 | `9000827ccba6bdab643e8b6fd33ac0654aef8333` |

Go: theo dòng `go` trong `go.mod` (hiện 1.25.1). staticcheck: biến `STATICCHECK_VERSION` trong
`ci.yml`. Nâng cấp: đổi SHA + comment cùng lúc; lấy SHA bằng
`git ls-remote https://github.com/actions/checkout refs/tags/vX.Y.Z`.

## Chạy CI trên local

Cùng lệnh với CI (cần Go đúng bản trong `go.mod`, git >= 2.31; `-race` cần trình biên dịch C):

```sh
# Lint
gofmt -l .                       # không in gì là đạt
go mod tidy -diff
go mod verify
go vet ./... && GOOS=windows go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.7.0 ./...
# staticcheck cho windows: cài binary rồi đặt GOOS (go run với GOOS khác sẽ build sai nền tảng)
go install honnef.co/go/tools/cmd/staticcheck@v0.7.0 && GOOS=windows "$(go env GOPATH)/bin/staticcheck" ./...

# Test
CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...

# Build một nền tảng
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o dist/bint ./cmd/bint
```

Kiểm tra cú pháp workflow (tuỳ chọn, không bắt buộc trong CI):
`go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12` (cài thêm `shellcheck` để kiểm cả
các khối `run:`).

> **Chạy `go test` từ phiên agent:** `app.InAgentSession` coi tiến trình là agent khi có biến môi
> trường nhận diện (`BINT_AGENT`, `CLAUDECODE`, `AI_AGENT`, `CODEX_SANDBOX`,
> `CODEX_SANDBOX_NETWORK_DISABLED`, `GEMINI_CLI`) và chặn các thao tác chỉ dành cho người
> (`approve`, `apply`, `reject`). `testutil.Isolate` không tự xoá các biến này, nên kiểm thử đóng
> vai người dùng phải gọi `asHuman(t)` (hoặc đặt rỗng từng biến) để không lỗi `ErrAgentForbidden`
> khi chạy trong phiên agent.
>
> **macOS:** chạy test với `$TMPDIR` mặc định (`/var/folders/…`, qua symlink tới
> `/private/var/…`). So sánh đường dẫn phải nhận diện cùng đối tượng qua symlink,
> kể cả tệp chưa tạo hoặc đã xóa; không cần đổi TMPDIR để làm xanh test.
> Xem [báo cáo tương thích macOS](macos-compatibility.md) để biết kết quả và giới hạn.
> Suite dùng cổng loopback động qua `httptest`; sandbox cấm bind sẽ làm suite lỗi.

### Chỉ chạy test bị ảnh hưởng: `bint test affected`

Workflow CI của dự án khác (dùng bint) có thể rút ngắn job test bằng cùng bộ chọn (bgraph) mà mọi lần chạy test của tác vụ dùng
(xem [workflows.md](workflows.md#chọn-test-bị-ảnh-hưởng-bgraph-và-bint-test-affected)). Checkout đủ lịch sử (`fetch-depth: 0`)
để tính `merge-base`, đặt `eval.test_command` (dùng khi bgraph đòi chạy cả bộ) trong `.bint/config.yml`, rồi:

```sh
bint test affected --base origin/main --run     # thoát theo mã của lệnh test
bint test affected --base origin/main --json    # chỉ xem phạm vi (scope, tệp đổi, lý do nới, lệnh)
```

Phạm vi `none` không chạy gì; `graph`/`package`/`module` chạy lệnh bgraph dựng cho runner của dự án; `full` (bgraph không có mốc, tệp
CI hay toolchain pin đổi…) chạy `eval.test_command` và ghi lý do.

## Xem kết quả CI trên GitHub

- PR: mục **Checks** ở cuối PR hiện các check `CI / Lint`, `CI / Test (race, a|b|c)`,
  `CI / Test (Windows, a|b|c)`, `CI / Build (đa nền tảng)`.
- Tab **Actions** → workflow **CI** → chọn lần chạy → từng job/bước có log; lỗi gofmt được
  đánh dấu bằng annotation `::error::`.
- CLI: `gh run list --workflow ci.yml`, `gh run view <id> --log-failed`,
  chạy tay: `gh workflow run ci.yml --ref <nhánh>`.
- Khuyến nghị: Settings → Branches → bảo vệ `main`, bật "Require status checks" với ba check
  trên (cần ít nhất một lần chạy để GitHub biết tên check).

## CD (`release.yml`)

Đẩy tag `vX.Y.Z` lên GitHub là đủ để phát hành: workflow test, build 6 nền tảng rồi tạo GitHub Release công khai kèm
`SHA256SUMS`. Hai trình cài ở gốc repo (`install.sh`, `install.ps1`) tải đúng release đó.

### Quy ước phiên bản và tag

- SemVer có tiền tố `v`: `vX.Y.Z` cho bản chính thức, `vX.Y.Z-rc.N` (mọi hậu tố sau `-`) cho bản thử. Bản thử được
  đánh dấu *prerelease* nên không thành "latest" và trình cài mặc định không chọn nó.
- Phiên bản được gắn khi build qua `-ldflags "-X bint/internal/cli.Version=vX.Y.Z"`. Bản build từ mã nguồn (không
  ldflags) mang số của bản kế tiếp kèm `-dev` (`internal/cli/root.go`, hiện `1.0.0-dev`). `doctor` và `bint sync` so
  phiên bản chỉ theo phần số (`skills.CompareVersions`): cùng số thì so tiếp theo thời điểm commit, nên `1.0.0-dev` không
  bị coi là cũ hơn release `v1.0.0`. **Sau khi cắt release `vX.Y.Z`, tăng `Version` trong `root.go` lên `X.Y.(Z+1)-dev`**
  (nếu không, bản build mới hơn mang số bằng hoặc nhỏ hơn release sẽ so sai với `core.lock` do binary release ghi).
- Tag do người bảo trì tạo và push bằng tay; workflow **không** tạo tag.

### Cách cắt một release

```sh
git switch main && git pull --ff-only          # tag phải nằm trên lịch sử main và CI của commit đó đã xanh
git tag -a v1.0.0 -m "Bint v1.0.0"
git push origin v1.0.0
```

Rồi theo dõi: `gh run watch` (hoặc tab Actions → **Release**). Khi xong, release xuất hiện ở
`https://github.com/qxbao/bint/releases/tag/v1.0.0`; thử cài bằng một trong hai trình cài bên dưới và chạy `bint --version`.
Ghi chú release do GitHub tự sinh (`--generate-notes`), sửa lại trên trang release nếu cần.

Bản thử trước khi phát hành chính thức: `git tag -a v1.0.0-rc.1 -m ... && git push origin v1.0.0-rc.1`, cài thử bằng
`BINT_VERSION=1.0.0-rc.1`.

### Luồng của workflow

```
push tag v*  (hoặc Actions → Release → Run workflow, nhánh main, tag=vX.Y.Z, dry_run)
        │
guard   — chạy tay thì phải chọn nhánh main
        — tag đúng dạng vX.Y.Z[-pre], đã tồn tại, nằm trên lịch sử main
build   — checkout đúng tag, không dùng cache; go test -race
        — build 6 nền tảng, đóng gói bint_<ver>_<os>_<arch>.tar.gz (zip cho Windows), kèm README.md
        — SHA256SUMS; kiểm `bint --version` khớp tag
        — upload artifact của lần chạy (giữ 7 ngày, chỉ để chuyển sang job publish)
publish — bỏ qua nếu chạy tay với dry_run = true
        — từ chối nếu release của tag đã tồn tại
        — gh release create <tag> --verify-tag [--prerelease] --title "Bint <tag>" --generate-notes
```

Tài sản của mỗi release (`<ver>` là số phiên bản không có `v`):

| Tệp | Nội dung |
|---|---|
| `bint_<ver>_{linux,darwin}_{amd64,arm64}.tar.gz` | thư mục `bint_<ver>_<os>_<arch>/` chứa `bint` và `README.md` |
| `bint_<ver>_windows_{amd64,arm64}.zip` | thư mục `bint_<ver>_windows_<arch>/` chứa `bint.exe` và `README.md` |
| `SHA256SUMS` | băm SHA-256 của các tệp trên (định dạng `sha256sum`) |

### Chạy lại và sửa lỗi

- Một bước lỗi trước `publish` (test đỏ, guard từ chối): sửa nguyên nhân rồi **Re-run failed jobs** trên lần chạy đó, hoặc
  chạy tay Actions → Release → Run workflow (chọn nhánh `main`, nhập tag). Nếu phải sửa mã thì tag cũ đang trỏ sai commit:
  xoá tag (`git push origin :refs/tags/vX.Y.Z`, `git tag -d vX.Y.Z`) rồi tạo lại trên commit đúng.
- `dry_run = true` (chỉ chạy tay): test và build, không tạo release; artifact tải được từ trang lần chạy trong 7 ngày.
- Release của tag đã tồn tại thì `publish` dừng với lỗi rõ ràng, không ghi đè: tài sản đã công khai không được đổi lặng lẽ
  (người dùng có thể đã kiểm băm). Muốn phát hành lại cùng tag (vd `publish` hỏng giữa chừng): `gh release delete vX.Y.Z --yes`
  (giữ nguyên tag) rồi chạy lại workflow. Đã có người cài bản đó thì nên đi tiếp bằng số phiên bản mới thay vì dùng lại tag.

### Trình cài

Một dòng lệnh, tải bản dựng sẵn, kiểm SHA-256 theo `SHA256SUMS` của chính release đó rồi mới cài:

```sh
# Linux, macOS
curl -fsSL https://raw.githubusercontent.com/qxbao/bint/main/install.sh | sh
```

```powershell
# Windows (PowerShell 5.1 hoặc 7)
irm https://raw.githubusercontent.com/qxbao/bint/main/install.ps1 | iex
```

Đặt biến môi trường trước lệnh trên để đổi hành vi: `BINT_VERSION=1.0.0 curl … | sh`, hoặc trong PowerShell
`$env:BINT_VERSION = '1.0.0'` rồi chạy `irm … | iex`. Trình cài lấy từ nhánh `main`, nên sửa trình cài là sửa ngay những người
cài về sau; release không cần dựng lại.

| Biến | `install.sh` | `install.ps1` | Mặc định / ý nghĩa |
|---|---|---|---|
| `BINT_VERSION` | có | có | Phiên bản cần cài, có hoặc không có `v` (`1.0.0`, `v1.0.0`, `1.1.0-rc.1`). Mặc định: release mới nhất, tra qua `https://api.github.com/repos/qxbao/bint/releases/latest` (không tính prerelease) |
| `BINT_INSTALL_DIR` | có | có | Thư mục đích. `$HOME/.local/bin` (Unix); `%LOCALAPPDATA%\Programs\bint` (Windows) |
| `BINT_DOWNLOAD_BASE` | có | có | Gốc URL tải: `<gốc>/v<ver>/<tệp>`. Mặc định `https://github.com/qxbao/bint/releases/download`; đổi để dùng bản sao hoặc kiểm thử |
| `BINT_NO_VERIFY` | có | có | `1` = bỏ qua kiểm SHA-256. Mặc định luôn kiểm; `install.sh` dừng nếu máy không có `sha256sum`, `shasum` hay `openssl` thay vì cài tệp chưa kiểm |
| `BINT_NO_MODIFY_PATH` | — | có | `1` = không sửa PATH (không thêm, không đổi thứ tự); việc xoá bản dựng từ mã nguồn vẫn chạy |
| `BINT_KEEP_SOURCE_BUILD` | có | có | `1` = không xoá bint dựng từ mã nguồn trong thư mục bin của Go (xem "Thay bản dựng từ mã nguồn" bên dưới) |
| `BINT_OS`, `BINT_ARCH` | có | `BINT_ARCH` | Ép hệ điều hành (`linux`, `darwin`) và kiến trúc (`amd64`, `arm64`) thay cho tự dò; để kiểm thử |
| `BINT_LATEST_URL` | có | có | URL trả JSON có `tag_name` của bản mới nhất; để kiểm thử hoặc bản sao |
| `BINT_ENV_SUBKEY` | — | có | Khoá con của `HKCU` chứa PATH người dùng (mặc định `Environment`); chỉ để kiểm thử |

`install.sh`: dò OS (`linux`, `darwin`; MSYS/Cygwin/MinGW bị từ chối kèm chỉ dẫn dùng `install.ps1`) và kiến trúc
(`x86_64`/`amd64` → `amd64`, `aarch64`/`arm64` → `arm64`); dùng `curl`, thiếu thì `wget`; giải nén trong thư mục tạm (dọn
bằng `trap`), chép sang tên tạm rồi `mv` đè (thay nguyên tử, kể cả khi bint cũ đang chạy); in phiên bản và gợi ý `export PATH`
nếu thư mục cài chưa nằm trong PATH. Toàn bộ mã nằm trong hàm `main` gọi ở dòng cuối, nên đường ống bị cắt giữa chừng không
chạy nửa script.

`install.ps1`: bật TLS 1.2 cho Windows PowerShell 5.1; kiến trúc từ `PROCESSOR_ARCHITECTURE` (`AMD64`, `ARM64`); dời
`bint.exe` đang có sang `bint.exe.old` trước khi chép bản mới (Windows cho đổi tên exe đang chạy nhưng không cho ghi đè), rồi
xoá `.old`; thêm thư mục cài vào PATH người dùng bằng cách sửa thẳng registry (giữ kiểu `REG_EXPAND_SZ` và các mục `%VAR%` sẵn
có, khác `[Environment]::SetEnvironmentVariable` vốn bung và ghi lại thành `REG_SZ`) và vào PATH của phiên hiện tại (thứ tự
xem dưới). Không gọi `exit` (sẽ đóng shell của người dùng khi chạy qua `iex`), lỗi báo bằng `throw`; thông báo chỉ dùng ASCII vì console cũ làm
hỏng tiếng Việt có dấu.

**Thay bản dựng từ mã nguồn.** `go install ./cmd/bint` đặt tệp vào thư mục bin của Go, thường đứng trước thư mục cài trong
PATH. Sau khi cài, cả hai trình cài:

- Tìm thư mục bin của Go: `GOBIN` và `GOPATH/bin` (mục đầu của `GOPATH`). Biến trống thì hỏi `go env` nếu máy có `go`;
  vẫn không có `GOPATH` thì dùng `~/go/bin` (`%USERPROFILE%\go\bin`).
- Xoá `bint` (`bint.exe`) ở các thư mục đó và in từng đường dẫn đã xoá; tệp vừa cài không bao giờ bị xoá, kể cả khi
  thư mục cài chính là một trong các thư mục này. Trên Windows, tệp đang chạy không xoá được thì đổi tên thành
  `bint.exe.old`. Đặt `BINT_KEEP_SOURCE_BUILD=1` để giữ lại.
- Không xoá bản `bint` nằm nơi khác trên PATH; bản nào đứng trước bản vừa cài thì cảnh báo kèm đường dẫn và cách sửa.
- Chỉ `install.ps1`: trong PATH người dùng và phiên hiện tại, thư mục cài được đưa lên trước mục đầu tiên là thư mục bin
  của Go hoặc chứa một `bint` khác (mục `%VAR%` và kiểu registry giữ nguyên). PATH hệ thống đứng trước PATH người dùng và
  trình cài không sửa nó, chỉ cảnh báo. `install.sh` không sửa PATH.
- Cuối cùng kiểm `bint` tìm qua PATH đúng là bản vừa cài và in `--version`; sai hoặc không tìm thấy thì cảnh báo.

Hai tệp luôn checkout với LF (`.gitattributes`). Kiểm thử cục bộ không cần release thật: dựng gói theo đúng bước `Build và
đóng gói`, đặt dưới `<gốc>/v<ver>/`, phục vụ bằng một HTTP server tĩnh bất kỳ rồi chạy trình cài với `BINT_DOWNLOAD_BASE`,
`BINT_VERSION`, `BINT_INSTALL_DIR` (và `BINT_NO_MODIFY_PATH=1` trên Windows để không đụng PATH thật; PowerShell 7 không tải
được `file://`, nên dùng `http://127.0.0.1`).

### Các lớp bảo vệ

1. **Trigger hẹp**: chỉ `push` tag `v*` và `workflow_dispatch`. Tag không đúng dạng `vX.Y.Z[-pre]`, tag không nằm trên lịch
   sử `main`, hoặc chạy tay từ nhánh khác `main` đều bị `guard` từ chối trước khi build.
2. **Test trước khi phát hành**: `go test -race` toàn bộ trên đúng commit của tag; binary Linux được chạy `--version` và phải
   in đúng tag.
3. **Không ghi đè**: không tạo lại release đã có (xem trên); `gh release create --verify-tag` từ chối nếu tag không tồn tại.
4. **Quyền tối thiểu**: mặc định `permissions: {}`; chỉ `publish` có `contents: write`. Chỉ dùng `GITHUB_TOKEN` tự cấp, không có
   secret. Mọi action pin theo SHA (bảng ở trên). `concurrency: release` không cho hai lần phát hành chạy song song.
5. **Không có cổng duyệt tay**: workflow không dùng *environment* nên không có bước người duyệt; thay vào đó quyền tạo tag
   chính là quyền phát hành. Khuyến nghị bật Settings → Rules → Rulesets → *New tag ruleset* cho mẫu `v*`: chỉ người bảo trì
   được tạo, và cấm xoá/cập nhật (tránh đổi tag đã công bố). Muốn thêm người duyệt: tạo environment `release` có *Required
   reviewers* và thêm `environment: release` vào job `publish`.

Tắt tạm CD: Actions → **Release** → ⋯ → **Disable workflow**.

### Secrets và quyền

| Mục | Hiện tại |
|---|---|
| `GITHUB_TOKEN` | `contents: write` chỉ ở job `publish` (đã khai báo) |
| Secret khác | không có, không cần cho GitHub Release. Chỉ cần nếu mở rộng: ký/notarize macOS (chứng chỉ Apple), ký Windows, Homebrew tap (token có quyền ghi repo tap) |

Mở rộng có thể cân nhắc sau (chưa làm để tránh over-engineering): attestation nguồn gốc build
(`actions/attest-build-provenance`, cần `id-token: write`, `attestations: write`), Homebrew tap, ký binary, GoReleaser nếu
số kênh phát hành tăng. Binary chưa ký: Windows SmartScreen có thể cảnh báo lần đầu chạy tệp tải bằng trình duyệt (trình cài
dùng `Invoke-WebRequest` nên tệp không mang dấu Mark-of-the-Web); macOS không gắn cờ quarantine cho tệp tải bằng `curl`.
