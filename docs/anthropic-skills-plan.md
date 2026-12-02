# Kế hoạch: tham khảo anthropics/skills để đo và viết skill tốt hơn

> Nguồn: [anthropics/skills](https://github.com/anthropics/skills) @ `6e83444` (2026-12-01, giấy phép Apache-2.0) và chuẩn
> [Agent Skills](https://agentskills.io/specification). Lập ngày 2026-12-02 từ phiên nghiên cứu; mỗi giai đoạn (GĐ) lập một phiếu b-do riêng.
> Tiếp nối [mattpocock-skills-plan.md](mattpocock-skills-plan.md) (Matt Pocock + pstack).

Trạng thái (2026-12-02): **chưa viết mã**. Đã đo trước bằng tay câu hỏi gốc của GĐ4–GĐ6 trong `bint run` (mục 9): skill thư viện
không được gọi qua chỗ trỏ mềm, và ép gọi không cải thiện kết quả. **GĐ4–GĐ6 hoãn**; GĐ0–GĐ3 và GĐ8 vẫn chờ trả lời mục 8.

## 1. Mục tiêu và kết luận khả thi

Mục tiêu: lấy từ anthropics/skills những gì giúp Bint **đo** skill chặt hơn (skill có được kích hoạt đúng lúc không, kịch bản kiểm có
phân biệt được không, bản mới có hơn bản cũ không) và **theo chuẩn** định dạng skill chung, mà không thêm skill thừa vào ngữ cảnh.

Kết luận:

- **Không nhập skill nào vào skill gốc.** Khác hai nguồn trước (kỷ luật kỹ thuật), repo này chủ yếu là skill tài liệu, sáng tạo và
  doanh nghiệp (mục 4); phần liên quan tới Bint là **phương pháp** của `skill-creator` và chuẩn frontmatter.
- **Khoảng trống lớn nhất: đo kích hoạt.** Nhánh `with` của `bint skill test` dán SKILL.md vào đề bài
  (`internal/eval/skilltest.go`, `SkillTestPrompt`), nên chỉ đo *tuân thủ khi skill đã nằm trong ngữ cảnh*; không đo agent có tự chọn skill theo
  `description` hay không. `bint skill check` tự ghi là không đo được kích hoạt chủ động (`internal/cli/skill_evolved.go:145`); dữ liệu
  `skill.activated` từ hook chỉ là quan sát thụ động.
- **Kỹ thuật: khả thi.** Bint đã đọc được `tool_use` Skill từ `stream-json` (`parseClaudeSkills`, `internal/eval/agent.go:383`), có role
  `skill-tester`, cổng ước tính chi phí và hàm thống kê (`internal/eval/stats.go`). Phải viết lại bằng Go: script của `skill-creator`
  (`run_eval.py`) dùng `select.select` trên pipe, không chạy được trên Windows.

## 2. Nội dung repo và chỗ khớp với Bint

| Ý tưởng (nguồn) | Bint đã có | Phần mới cần lấy |
|---|---|---|
| **Đo kích hoạt + tối ưu mô tả** (`skill-creator`, `scripts/run_eval.py`, `run_loop.py`): ~20 câu hỏi thật, nửa nên kích hoạt, nửa *suýt khớp* không nên; 3 lượt/câu, ngưỡng 0,5; chia 60 % train / 40 % test, chọn mô tả theo điểm test | `skill.activated` từ hook Claude (thụ động); cơ hội `skill_ignored` của tiến hoá viết lại mô tả (`internal/evolve/skill_scan.go:116`) | Lệnh đo chủ động, có tập câu hỏi, có tranh chấp giữa các skill thật được xuất bản |
| **Analyzer** (`agents/analyzer.md`): mỗi điều kiện kiểm qua 100 % ở cả hai nhánh → không phân biệt; nhánh có skill thấp hơn → skill gây hại; dao động mạnh → không ổn định; thời gian/token trung bình ± độ lệch | `SkillTestRun.Failed` ghi điều kiện trượt từng lượt; chi phí USD | Tổng hợp theo từng điều kiện, thời gian và token mỗi nhánh |
| **Mốc so sánh là bản cũ** khi sửa skill (chụp bản trước rồi chạy song song) | Hai nhánh `without`/`with`; `b-add-skill` đòi RED cả khi sửa skill đã có | Nhánh `old` lấy skill ở một git rev |
| **Grader có bằng chứng** (`agents/grader.md`): mỗi kết luận đạt phải trích dẫn; không chắc thì trượt; người chấm phê bình chính bộ kiểm | Chấm bằng chuỗi/regex trên câu trả lời cuối | (Tuỳ chọn) loại điều kiện `judge:` cho tiêu chí không viết được bằng regex |
| **Chuẩn Agent Skills**: frontmatter `name`, `description`, `license`, `compatibility`, `metadata`, `allowed-tools` | Lint chỉ nhận `name`, `description`, `disable-model-invocation`, `argument-hint` (`internal/skills/custom.go:48`) | Nhận thêm `license`, `compatibility`, `metadata`; vẫn từ chối `allowed-tools` (cấp quyền) |
| **Viết mô tả "hơi nài"**: nêu cả làm gì lẫn khi nào, vì Claude hay *bỏ sót* skill | Lint cảnh báo khi mô tả không mở đầu "Dùng khi …" và dặn không tóm tắt cách làm (`custom.go:261`, `b-add-skill` Bước 3) | Không chọn theo quan điểm: đo bằng GĐ4 rồi chốt ở GĐ6 |
| **Script đóng gói là hộp đen** (`webapp-testing`): chạy `--help` trước, không đọc mã; lượt test cùng tự viết một script → đóng gói nó | `create-verification-skill` mục Helpers; `b-add-skill` mục tệp phụ | Hai câu dặn ngắn (GĐ8) |
| **Xem trạng thái đã hiển thị rồi mới thao tác** (`webapp-testing`: chờ app rảnh, lấy selector từ DOM thật) | `create-verification-skill` mục Drive (ưu tiên handle ổn định) | Một câu dặn (GĐ8) |

## 3. Quyết định đề xuất (chờ chốt ở mục 8)

### 3.1. Chỉ lấy phương pháp, không chép mã hay văn bản

Mã của `skill-creator` gắn với Claude Code (`claude -p`, `.claude/commands`), cần Python và trình xem HTML, và không chạy trên Windows.
Bint viết lại bằng Go theo kiến trúc sẵn có (`internal/eval` thuần, `internal/app` chạy agent). Không chép văn bản nên không phải mang
`LICENSE`/`NOTICE` của Apache-2.0; nếu về sau chép nguyên đoạn nào (ví dụ hướng dẫn grader) thì theo quy ước `LICENSE` + `UPSTREAM.md`
như các skill đã nhập.

### 3.2. Đo kích hoạt chỉ cho skill tự gọi, trong bộ skill thật

Skill có `disable-model-invocation: true` không tự kích hoạt nên không cần đo. Hiện có 8 skill gốc tự gọi (`b-knowledge-audit`,
`codebase-design`, `diagnosing-bugs`, `domain-modeling`, `grilling`, `principles`, `tdd`, `writing-for-agents`) cộng skill tuỳ biến
`verify-bint` của repo này. Lượt đo xuất bản **toàn bộ** skill mà `bint sync` sẽ xuất bản (gốc đã ghép lớp phủ, tiến hoá, tuỳ biến) vào thư
mục tạm, chỉ thay mô tả của skill đích. Như vậy đo được cả **tranh chấp**: lượt lẽ ra gọi `diagnosing-bugs` mà gọi `tdd` được ghi tên
skill thắng.

### 3.3. Claude trước, Codex sau khi kiểm chứng

Claude Code có `tool_use` Skill trong `stream-json`. Codex chưa có sự kiện tương đương (`skillEventHarnesses = ["claude"]`); cách nhận biết
qua việc đọc `.agents/skills/<tên>/SKILL.md` trong `codex exec --json` chưa kiểm chứng (rủi ro 4).

### 3.4. Chấm bằng regex vẫn là mặc định

Chấm bằng mô hình tốn thêm tiền, không lặp lại được và có thể thiên vị. Chỉ thêm (GĐ7) khi gặp kịch bản thật không viết được bằng regex.

## 4. Phân loại 19 skill của repo

| Skill | Quyết định | Lý do |
|---|---|---|
| `skill-creator` | Không nhập; lấy phương pháp (GĐ2–GĐ5, GĐ7) | Trùng việc `b-add-skill`; gắn Claude Code/Claude.ai/Cowork; script không chạy trên Windows |
| `webapp-testing` | Không nhập; lấy hai câu dặn (GĐ8) | `create-verification-skill` đã phủ phần lớn; Playwright Python là phụ thuộc riêng của dự án web |
| `mcp-builder` | Không nhập; phương pháp eval MCP để xét sau (mục 7) | MCP server của Bint đã có `readOnlyHint` (`internal/mcpserver/tools.go:54`) |
| `doc-coauthoring` | Không nhập | Ý "thử tài liệu với agent không có ngữ cảnh" đã có dạng mạnh hơn ở `bint skill test` |
| `docx`, `pdf`, `pptx`, `xlsx` | Không nhập | Ngoài trọng tâm workflow coding; người dùng cài thẳng `/plugin install document-skills@anthropic-agent-skills` |
| `algorithmic-art`, `canvas-design`, `theme-factory`, `brand-guidelines`, `slack-gif-creator`, `web-artifacts-builder`, `frontend-design`, `internal-comms` | Không nhập | Sáng tạo/thương hiệu, ngoài trọng tâm |
| `claude-api`, `academy-guide`, `discernment-nudge` | Không nhập | Sản phẩm Anthropic / trò chuyện chung, không liên quan workflow của Bint |

## 5. Rủi ro và điểm vướng

1. **Cô lập môi trường đo kích hoạt.** Skill và plugin cấp người dùng (`~/.claude/skills`, plugin marketplace như `anthropic-skills` đã cài
   trên máy này) cũng nằm trong danh sách skill của `claude -p` và làm lệch kết quả. Chưa biết `--setting-sources project` có loại plugin
   không. Đổi `HOME`/`CLAUDE_CONFIG_DIR` thì mất xác thực. TSK-4.0 phải kiểm chứng trước khi viết phần còn lại.
2. **Mẫu nhỏ và không tất định.** 20 câu × 3 lượt vẫn ít; chọn mô tả theo tập test, in khoảng tin cậy, không kết luận khi khoảng chồng nhau.
3. **Phụ thuộc mô hình.** Hành vi kích hoạt đổi theo mô hình; kết quả ghi mô hình, giống cách `bint skill regress` gắn skill tiến hoá với
   mô hình đã kiểm.
4. **Codex chưa có tín hiệu kích hoạt** (mục 3.3).
5. **Dừng sớm luồng.** Muốn rẻ phải dừng tiến trình ngay khi thấy `tool_use` đầu tiên; bộ chạy hiện đọc hết đầu ra. Trên Windows phải
   dừng cả tiến trình con của `claude`.
6. **Câu hỏi quá đơn giản không kích hoạt skill nào** (Claude tự làm được), nên tập câu hỏi phải đủ thực tế và nhiều bước; hướng dẫn soạn
   ghi rõ điều này.
7. **Ngôn ngữ.** Mô tả skill tuỳ biến của Bint viết tiếng Việt, skill nhập viết tiếng Anh; câu hỏi của người dùng trộn hai thứ tiếng.
   Tập câu hỏi phải có cả hai.
8. **Lệch bản gốc.** Sửa mô tả skill đã nhập (Matt, pstack) thì ghi vào danh sách sửa đổi trong `UPSTREAM.md`.
9. **Đổi skill gốc làm đổi golden** (màn Skill, `flow_golden.json`) và `core.lock`; sinh lại có chủ đích.
10. **Nới frontmatter**: `metadata` phải là ánh xạ chuỗi → chuỗi theo chuẩn, không nhận cấu trúc lồng; định dạng `.agents/skills` vẫn
    chỉ giữ `name` và `description` (`ForTarget`, `internal/skills/skills.go:262`) cho tới khi kiểm Codex hiểu các khoá mới.

## 6. Kế hoạch theo giai đoạn

### GĐ0 — Quyết định (≈ 0,5 ngày, không mã)

- TSK-0.1: ADR `docs/adr/0002-anthropic-skills.md`: chỉ lấy phương pháp (mục 3.1), đo kích hoạt cho skill tự gọi trong bộ skill thật
  (3.2), Claude trước (3.3), regex là mặc định (3.4). — xong khi: ADR có trong repo, mục 8 đã trả lời.

### GĐ1 — Frontmatter theo chuẩn Agent Skills (≈ 0,5–1 ngày, có Go)

- TSK-1.1: `customKeys` (`internal/skills/custom.go:48`) nhận thêm `license` (chuỗi), `compatibility` (chuỗi ≤ 500 ký tự), `metadata` (ánh
  xạ chuỗi → chuỗi). `allowed-tools` bị từ chối với thông điệp riêng nêu lý do (khoá cấp quyền). Thông điệp lỗi liệt kê đủ khoá được phép.
- TSK-1.2: Xuất bản: bản `.claude/skills` giữ nguyên các khoá mới; bản `.agents/skills` vẫn chỉ giữ `name`, `description` (rủi ro 10).
- TSK-1.3: Sửa câu "frontmatter chỉ được có …" trong `b-add-skill` (Bước 3), `writing-for-agents` (mục "Khi chạy dưới Bint") và
  `create-verification-skill` (mục 2).
- Tiêu chí: test lint cho từng khoá (hợp lệ, sai kiểu, `metadata` lồng, `allowed-tools`); `bint sync` trên repo này không đổi bản xuất bản
  hiện có; vet/staticcheck cả `GOOS=windows`.

### GĐ2 — Phân tích bộ chấm của `bint skill test` (≈ 1–1,5 ngày, có Go, không tốn tiền agent)

- TSK-2.1: `SkillTestReport` thêm thống kê theo từng điều kiện `expect` × kịch bản × nhánh (số lượt đạt / số lượt chấm), tính từ
  `SkillTestRun.Failed` có sẵn (`internal/eval/skilltest.go`, thuần, có test).
- TSK-2.2: Gắn cờ cho từng điều kiện: `non_discriminating` (đạt ở mọi lượt của cả hai nhánh), `harmful` (nhánh `with` thấp hơn `without`),
  `unstable` (nhánh `with` đạt trong khoảng 20–80 %). Ngưỡng là hằng số trong mã, không thêm khoá cấu hình.
- TSK-2.3: Mỗi lượt ghi thời gian và token (từ dòng `result` của harness); báo cáo in trung bình ± độ lệch chuẩn mỗi nhánh cạnh chi phí.
- TSK-2.4: In cờ ở bảng CLI, JSON và màn TUI (`internal/tui/actions/skilltest.go`).
- TSK-2.5: `b-add-skill` Bước 3 (GREEN): điều kiện bị cờ `non_discriminating` thì viết lại điều kiện trước khi kết luận GREEN; `harmful`
  thì đọc `answer.txt` của nhánh `with`.
- Tiêu chí: báo cáo cũ (thiếu trường mới) vẫn đọc được; test cho cả ba cờ.

### GĐ3 — Nhánh bản cũ và skill ngoài `.bint/skills` (≈ 1–1,5 ngày, có Go)

- TSK-3.1: `bint skill test <tên> --baseline <git-rev>` thêm nhánh `old`: SKILL.md và tệp phụ lấy từ git ở rev đó (`git show`), chạy cùng
  kịch bản. `--arm` nhận `old`. Báo cáo ghi rev và băm của bản cũ.
- TSK-3.2: `bint skill test --dir <thư mục skill>`: chạy kịch bản của một thư mục skill bất kỳ, kể cả skill gốc trong mã nguồn Bint
  (`internal/skills/core/<tên>/`), thay cho cách chép tạm sang `.bint/skills/mp-<tên>/` ở TSK-1.4 của kế hoạch trước.
- TSK-3.3: `b-add-skill` Bước 2: khi sửa skill đã có, RED chạy `--arm old --baseline HEAD` (bản hiện tại trượt kịch bản mới) thay cho
  `--arm without`.
- Tiêu chí: test với repo git tạm (môi trường git kín, tri thức `01M7B2GCBFCZEE8D2F84FDC8BR`); `--baseline` trỏ rev không có skill → lỗi rõ.

### GĐ4 — Đo kích hoạt `bint skill trigger` (≈ 3–4 ngày, có Go)

- TSK-4.0 (chặn): kiểm chứng cô lập (rủi ro 1). Thư mục tạm có một skill hoàng yến trong `.claude/skills/`; xem `claude -p` có thấy skill
  cấp người dùng và plugin không, với từng cách: `--setting-sources project`, `CLAUDE_CONFIG_DIR` riêng có chép xác thực. Ghi kết luận vào
  mục 9. Không cô lập được thì kết quả phải ghi danh sách skill ngoài đã thấy.
- TSK-4.1: Tệp `tests/triggers.yml` trong thư mục skill (không xuất bản, như kịch bản áp lực):

  ```yaml
  runs: 3                 # lượt mỗi câu, 1–10
  queries:
    - query: "test TestDataWatch lúc xanh lúc đỏ trên Windows, chạy -count=20 thì hỏng 3 lần, xem giúp vì sao"
      should_trigger: true
    - query: "viết test trước cho hàm ParseScenario rồi mới cài đặt"
      should_trigger: false   # suýt khớp: thuộc tdd
      expect_other: tdd       # tuỳ chọn: skill nên thắng
  ```

  Phân tích và kiểm hợp lệ thuần trong `internal/eval/skilltrigger.go` (≥ 8 câu mỗi loại, không trùng câu).
- TSK-4.2: `bint skill trigger <tên> [--set <tệp>] [--description <chuỗi> | --description-file <tệp>]`: dựng thư mục tạm, xuất bản bộ
  skill như `bint sync` (mục 3.2), thay mô tả skill đích nếu có cờ; mỗi lượt chạy `claude -p` với `stream-json`, chỉ công cụ chỉ đọc.
  Dừng sớm khi gặp `tool_use` Skill đầu tiên (ghi tên skill được gọi) hoặc hết số lượt giới hạn; không gọi skill nào → không kích hoạt.
- TSK-4.3: Chấm: tỉ lệ kích hoạt mỗi câu, ngưỡng 0,5; recall (câu nên kích hoạt), tỉ lệ kích hoạt nhầm (câu không nên), độ chính xác,
  kèm khoảng tin cậy (`internal/eval/stats.go`); ma trận tranh chấp (câu nên kích hoạt mà skill khác thắng, và skill nào).
  Chia train/test 60/40 tất định theo băm câu hỏi.
- TSK-4.4: Cổng chi phí giống `bint skill test`: không `--yes` thì in ước tính rồi dừng; `--agent-command` cho test tất định (agent giả in
  `stream-json`). Kết quả JSON và log ở `<thư mục trạng thái>/runtime/skill-triggers/<tên>/`.
- TSK-4.5: Lệnh mới cần hàng trong `cliRefs` và `litsrUsage` của `TestServiceMessageCLIInventory` (tri thức `01M78XP5NXWWRAZQHN5PSHNC13`);
  thông điệp qua i18n vi/en; trợ giúp `bint skill` liệt kê lệnh.
- TSK-4.6: `b-add-skill` thêm bước cho skill **tự gọi**: soạn `triggers.yml` (câu thật, có câu suýt khớp với skill gốc gần nhất), chạy
  `bint skill trigger` sau GREEN; `writing-for-agents` mục "Khi chạy dưới Bint" trỏ tới lệnh này khi sửa mô tả.
- Tiêu chí: test thuần cho phân tích, chấm, chia tập; test dừng sớm có dọn tiến trình con trên Windows; một lượt đo thật trên `verify-bint`
  ghi ở mục 9.

### GĐ5 — Vòng tối ưu mô tả (≈ 1,5–2 ngày, có Go)

- TSK-5.1: `bint skill trigger <tên> --optimize [--iterations 5]`: mô hình của role `skill-tester` đề xuất mô tả mới **chỉ từ lỗi trên tập
  train** (không thấy câu test, để không rò), đo lại trên cả hai tập, chọn bản có điểm test cao nhất (bằng nhau → bản ngắn hơn). Mô tả
  ≤ 1024 ký tự, phải qua lint.
- TSK-5.2: Kết quả in bảng từng vòng và mô tả tốt nhất. Skill tuỳ biến: `--write` ghi vào SKILL.md (agent được phép sửa skill tuỳ biến);
  skill gốc/tiến hoá: chỉ in.
- TSK-5.3 (tuỳ chọn): Tiến hoá: đề xuất `skill_ignored` (agent viết lại mô tả, `internal/evolve/skill_generate.go:193`) chạy đo kích hoạt
  làm cổng rẻ trước Probe khi skill có `triggers.yml`.
- Tiêu chí: test với agent giả: chọn theo test chứ không theo train; câu test không xuất hiện trong đề bài gửi mô hình đề xuất.

### GĐ6 — Đo trên skill gốc và chốt cách viết mô tả (≈ 1 ngày + chi phí agent)

- TSK-6.1: Viết `tests/triggers.yml` cho 8 skill gốc tự gọi và `verify-bint`. Nhóm câu suýt khớp ưu tiên: `diagnosing-bugs` ↔ `tdd` (sửa
  lỗi viết test trước); `principles` ↔ `codebase-design`; `grilling` ↔ `domain-modeling`; `writing-for-agents` ↔ `b-add-skill` (người gọi)
  và ↔ `skill-creator` nếu plugin có mặt; `b-knowledge-audit` ↔ thao tác tri thức đơn lẻ (`bint knowledge add`).
- TSK-6.2: So hai kiểu mô tả trên cùng tập: (a) chỉ điều kiện "Dùng khi/Use when …" (quy ước hiện tại); (b) làm gì + khi nào, "hơi nài"
  (Anthropic). Thêm biến thể tiếng Việt/tiếng Anh cho `b-knowledge-audit` (đang tiếng Việt và mở đầu bằng cách làm, trái quy ước lint).
- TSK-6.3: Sửa mô tả các skill có điểm test tăng rõ (khoảng tin cậy không chồng); ghi vào `UPSTREAM.md` của skill nhập; `bint sync`, sinh
  lại golden và `core.lock`.
- TSK-6.4: Theo kết quả TSK-6.2, chỉnh cảnh báo lint (`custom.go:261`) và hướng dẫn viết mô tả ở `b-add-skill` Bước 3; không có khác biệt
  rõ thì giữ nguyên quy ước.
- Tiêu chí: bảng trước/sau ở mục 9 (recall, kích hoạt nhầm, tranh chấp, mô hình, chi phí).

### GĐ7 (tuỳ chọn) — Điều kiện chấm bằng mô hình (≈ 1,5 ngày, có Go)

Chỉ làm khi có kịch bản thật không viết được bằng regex.

- TSK-7.1: Loại điều kiện `judge: "<tiêu chí>"` trong `expect`. Mô hình chấm nhận câu trả lời và tiêu chí, trả `{passed, evidence}`;
  `evidence` phải là **chuỗi con nguyên văn** của câu trả lời (Bint kiểm tất định), sai thì tính trượt; không chắc thì trượt.
- TSK-7.2: Mô hình chấm có thể trả thêm nhận xét về chính bộ kiểm (điều kiện quá dễ, kết quả quan trọng chưa ai kiểm); in ở báo cáo,
  không tự sửa kịch bản. Chi phí chấm cộng vào ước tính.

### GĐ8 (tuỳ chọn, nhỏ) — Câu dặn vào skill gốc (≈ 0,5 ngày, không Go)

- TSK-8.1 `create-verification-skill`: mục Drive thêm "chờ app ở trạng thái ổn định rồi lấy handle từ trạng thái đã hiển thị, không
  đoán selector"; mục Helpers thêm "helper có `--help`, gọi như hộp đen, chỉ đọc mã khi cần sửa". Ghi vào `UPSTREAM.md` (nguồn pstack).
- TSK-8.2 `b-add-skill` Bước 2 (đọc `answer.txt`): nhiều lượt cùng tự dựng một script hay chuỗi lệnh giống nhau → đóng gói thành tệp phụ
  `scripts/` của skill.
- Tiêu chí: kịch bản áp lực của hai skill vẫn đạt; golden và `core.lock` cập nhật.

### Thứ tự

GĐ0 → GĐ1 và GĐ2 (độc lập, nhỏ) → GĐ3 → GĐ4 (TSK-4.0 chặn) → GĐ5 → GĐ6. GĐ7 và GĐ8 chỉ làm khi cần.

**Hoãn GĐ4–GĐ6 (2026-12-02).** Đo kích hoạt có giá trị khi skill được chọn theo `description` *và* việc chọn đúng làm kết quả tốt hơn.
Mục 9 cho thấy trong bước `bint run` cả hai điều kiện đều chưa thoả: skill thư viện không được tự gọi, và ép gọi không đổi kết quả. Mở lại
khi có một trong hai: (a) một skill tự gọi mà người dùng báo bị bỏ sót trong phiên tương tác; (b) một tác vụ mà nhánh nạp skill hơn rõ
nhánh không nạp.

## 7. Ngoài phạm vi

- Nhập bất kỳ skill nào của anthropics/skills vào skill gốc (mục 4); cài plugin của repo song song là việc của người dùng.
- Trình xem kết quả HTML và vòng góp ý qua trình duyệt của `skill-creator`; Bint đã có TUI và JSON.
- So sánh mù A/B bằng agent (`agents/comparator.md`): tốn thêm agent mà Bint đã có so sánh định lượng giữa nhánh.
- Đóng gói `.skill` và marketplace plugin: `bint sync` đã xuất bản cho mọi harness.
- Eval MCP server của Bint bằng bộ hỏi–đáp (`mcp-builder/reference/evaluation.md`: ~10 câu chỉ đọc, đáp án cố định, cần nhiều lượt gọi
  công cụ): xét sau, khi có thay đổi lớn ở công cụ MCP.

## 8. Câu hỏi mở

- [ ] Q-1: Nới frontmatter (GĐ1) nhận `license`, `compatibility`, `metadata`? Đề xuất: có; vẫn từ chối `allowed-tools`.
- [ ] Q-2: `--optimize` được ghi thẳng mô tả mới vào SKILL.md của skill tuỳ biến (`--write`) không? Đề xuất: có, chỉ khi có cờ; skill gốc
  chỉ in.
- [ ] Q-3: Làm GĐ7 (chấm bằng mô hình) ngay hay hoãn? Đề xuất: hoãn.
- [ ] Q-4: GĐ4 chỉ hỗ trợ Claude, Codex làm sau khi có cách nhận biết kích hoạt? Đề xuất: có.

## 9. Nhật ký triển khai

### Skill thư viện trong bước b-feat của `bint run` (2026-12-02)

Câu hỏi: trong `bint run b-do`, bước `b-feat` có tự gọi skill thư viện (`tdd`, `principles`…) qua chỗ trỏ mềm như "(skill `tdd`)"
không; nếu ép gọi thì kết quả có tốt hơn không.

**Dữ liệu thụ động.** Một dự án thật dùng Bint (callbot) có `tdd/SKILL.md` xuất bản từ trước lượt chạy đầu: 0/99 lượt bước Claude gọi
công cụ Skill. Công cụ Skill vẫn dùng được trong bước (bước nạp skill người dùng và plugin; `allowed_tools` là danh sách duyệt, không phải
danh sách chặn).

**Thí nghiệm.** Repo Go nháp riêng cho mỗi lượt, `bint run b-do --fast --driver process`, implementer `claude-haiku`, trạng thái cô lập.
Nhánh A: skill gốc hiện tại. Nhánh B: thêm overlay `test-strategy prepend` ra lệnh "gọi công cụ Skill với `tdd` trước khi viết test hay
mã; ở vòng sửa gọi `principles`". Chấm bằng test ẩn chép vào sau khi chạy xong; mutation score là số bản lỗi đơn (sinh từ lời giải tham
chiếu, mỗi bản đều bị test ẩn bắt) mà test agent tự viết bắt được, chỉ tính test đạt trên lời giải tham chiếu.

| Đợt | Bài | Reviewer | Lượt A / B | Gọi `tdd` A / B | Test ẩn đạt hết A / B | $/lượt A / B |
|---|---|---|---|---|---|---|
| 1 | 4 bài nhỏ (đếm cỡ, slug, chia khối, LRU) | haiku | 12 / 12 | 0 / 10 | 12 / 12 | 0.022 / 0.025 |
| 2 | `glob` (viết mới, 36 ca), `cron` (sửa 6 lỗi, 19 ca) | haiku | 10 / 10 | 0 / 10 | 10 / 10 | 0.038 / 0.038 |
| 3 | `semver` (viết mới theo npm, 69 ca), `cron` | sonnet | 10 / 10 | 0 / 10 | 10 / 10 | 0.48 / 0.44 |

- Viết test trước khi sửa mã: A 31/32, B 32/32 (kỷ luật lát dọc đã chép sẵn trong thân `b-feat`).
- Mutation score: `cron` A 62/64, B 63/64 (gộp đợt 2–3). `semver`: 6/14 lượt chỉ còn 0–3 test hợp lệ (agent kiểm cả hành vi npm ngoài đặc
  tả, như số 0 đầu, trong vòng lặp không có `t.Run`, nên cả hàm test bị loại); 4 lượt còn lại mỗi nhánh: A 35/40, B 37/40.
- Reviewer sonnet báo phát hiện mức nghiêm trọng và kéo theo vòng sửa ở 5/10 lượt mỗi nhánh (reviewer haiku: 1/44); chi phí tăng khoảng
  12 lần. Test ẩn đã đạt hết trước đó, nên chưa rõ vòng sửa có làm mã tốt hơn.
- Hạn chế: implementer haiku giải được mọi bài nên test ẩn chạm trần; mutation score phụ thuộc cách agent tổ chức test; bài đều một tệp,
  đặc tả rõ (đúng điều kiện Bint nhắm tới, nhưng không đo được skill có ích với tác vụ nhiều tệp hay không).

**Kết luận và việc đã làm.** Chỗ trỏ mềm không nạp skill; ép nạp `tdd` thêm khoảng $0.002–0.004 mỗi lượt mà không cải thiện chỉ số nào.
Đã bỏ "(skill `tdd`)" khỏi `b-feat`. Các chỗ trỏ khác chưa đo, giữ nguyên như ghi chú nguồn gốc (xem
[mattpocock-skills-plan.md](mattpocock-skills-plan.md) mục 9). Không gỡ skill nào. GĐ4–GĐ6 hoãn (mục 6, Thứ tự).

Lỗi Bint tìm thấy trong lúc chạy và đã sửa: đề bài nêu tệp sẽ tạo mới ("kèm test trong `add_test.go`") không được đưa vào `scope.allow`
nên bước sửa bị chặn (`task.FromRequest`, commit d9ef52b).
