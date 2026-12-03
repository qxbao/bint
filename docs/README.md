# Tài liệu Bint

Mục lục các hướng dẫn sử dụng, tài liệu thiết kế và biên bản thực nghiệm của Bint.
Cài đặt và khởi tạo nhanh xem tại [README.md](../README.md).

## Hướng dẫn sử dụng

| Tài liệu | Nội dung |
|---|---|
| [Sử dụng CLI và TUI](usage.md) | Cài đặt (bản dựng sẵn hoặc từ mã nguồn) và nâng cấp, `bint init` và hiện diện trong Git, mã thoát, luồng lệnh chính (`b-do`, tự commit khi done, `bint test affected`, skill/flow tuỳ biến), profile harness `bint iso`, mở và điều khiển giao diện terminal |
| [Kiến trúc và dữ liệu](architecture.md) | Cây package, luồng ghi nhận qua spool, thư mục trạng thái, nguồn chuẩn và dữ liệu dẫn xuất |
| [Cấu hình](configuration.md) | Các lớp YAML, mặc định, chọn harness/mô hình theo role, giới hạn ngân sách và khoá dự phòng |
| [Tri thức và Context Engine](knowledge.md) | Bootstrap (P2), nhập tài liệu, vòng đời tri thức, kiểm tra xác định được, Context Engine, MCP và hook (P3) |
| [Workflow và multi-harness](workflows.md) | `b-req`/`b-feat`/`b-review`/`b-do`/`b-debug` (P4), luồng B′ mặc định, hợp đồng artifact v1, độ sâu lập kế hoạch, lớp phủ skill, skill và flow tuỳ biến, chọn test bị ảnh hưởng bằng bgraph, tự commit, adapter đa harness (P5) và quản lý MCP |
| [Khung đánh giá](evaluation.md) | Khai thác tác vụ từ Git, đặc tả đề bài, môi trường cô lập, chống rò rỉ, các nhánh đánh giá và biến thể `bint@…` (P1) |
| [Tiến hoá](evolution.md) | Tiến hoá tri thức L1 (P6), skill L2 (P7), bài học từ thất bại, Probe tuần tự, chế độ deferred và vòng `evolve cycle` (P8) |
| [Thành phần quy trình](harness-components.md) | `.bint/harness` (chỉ dẫn, guardrail, script, chiến lược ngữ cảnh), lệnh `bint harness component`/`render`, thực thi qua hook, đo trong eval và đề xuất tiến hoá (P8, kế hoạch H) |
| [Trạng thái và giới hạn](status.md) | Tổng hợp khả năng đã triển khai, kết quả đo đã có và giới hạn vận hành |
| [Nghiệm thu](acceptance.md) | **Nguồn chuẩn duy nhất về nghiệm thu:** trạng thái từng giai đoạn, tiêu chí còn mở (mã `NT-…`), kế hoạch các vòng nghiệm thu đã gom và hướng dẫn chạy |
| [Phát triển và CI/CD](ci-cd.md) | Kiểm tra cục bộ trên Linux/Windows/macOS, chia test giữa các runner, lưu ý chạy test từ phiên agent, `bint test affected` trong CI và quy trình phát hành |

## Thiết kế và kế hoạch

| Tài liệu | Vai trò |
|---|---|
| [Đặc tả thiết kế](bint-plan.md) | Kiến trúc tổng thể, nguyên tắc thiết kế và điều kiện nghiệm thu P0–P8 (số mục được mã nguồn và tri thức tham chiếu) |
| [Cổng quyết định 1](gate-1.md) | Phụ lục giao thức đã chốt: ngưỡng và điều kiện của cổng bootstrap tối giản (P2) |
| [Cổng quyết định 2](gate-2.md) | Phụ lục giao thức đã chốt: ngưỡng và điều kiện của cổng Context Engine (P3) |
| [Quyết định fingerprint và outcome](fingerprint-outcome-decisions.md) | Quyết định về sai khác fingerprint đa ngôn ngữ và các tín hiệu kết quả trong đợt đo thực tế |
| [Tiến hoá quy trình và bài học từ thất bại](p8-harness-evolution-plan.md) | Kế hoạch E (bài học từ thất bại) và Kế hoạch H (tiến hoá thành phần quy trình); mã E1–E5 và H1–H4 đã xong, phần đo chưa chạy |
| [Kế hoạch thử nghiệm tiếp theo](p8-next-experiments.md) | Thiết kế thực nghiệm A (tri thức do người viết) và B (model mạnh rút bài học cho model yếu) |
| [Hướng phát triển tiếp theo](next-directions.md) | Khảo sát các dự án tương tự (claude-mem, superpowers, Beads…), hướng chiến lược và tính năng mới đề xuất (chưa chốt, chưa có phiếu) |
| [Kế hoạch TUI](tui-plan.md) | Thiết kế giao diện terminal tương tác và nhật ký triển khai giai đoạn 0–6 (đã triển khai) |
| [Kế hoạch gateway MCP](mcp-gateway-plan.md) | Gateway MCP dùng chung cho mọi harness, danh mục và quản lý MCP (API/CLI/TUI), cấp MCP theo role, cấp MCP cho các bước `bint run` (M0–M4 đã triển khai, M5 đã đo bộ nhớ) |
| [Kế hoạch cô lập và driver session](isolation-subagent-plan.md) | Cô lập tác vụ chạy song song (khoá, worktree), điều phối `b-do` bằng subagent trong phiên (G1–G4 đã triển khai) |
| [Kế hoạch tích hợp skill Matt Pocock và pstack](mattpocock-skills-plan.md) | Nhập kỷ luật (grilling, glossary/ADR, TDD theo seam, chẩn đoán lỗi, module sâu, review hai trục, retro/correct, kiểm chứng trên app thật, nguyên tắc) từ mattpocock/skills và pstack của Lauren Tan thẳng vào skill gốc (kèm hỗ trợ tệp phụ cho skill gốc), đo để giữ/gỡ (GĐ0–3, GĐ4b, TSK-5.1 đã viết mã; chưa chạy phần đo tốn tiền) |
| [Kế hoạch tham khảo anthropics/skills](anthropic-skills-plan.md) | Lấy phương pháp của `skill-creator` (đo kích hoạt và tối ưu mô tả, phân tích tính phân biệt của kịch bản, nhánh bản cũ) và chuẩn frontmatter Agent Skills; không nhập skill nào (GĐ0–GĐ8, chưa viết mã) |
| [Kế hoạch custom skill/flow](custom-flow-plan.md) | Skill tuỳ biến, flow tuỳ biến, `b-add-skill`/`b-add-flow`, `bint skill test` (GĐ1–6 đã triển khai; chờ nghiệm thu thủ công `NT-CF-MANUAL`) |
| [Kế hoạch profile harness](iso-plan.md) | `bint iso`: profile tài khoản/cấu hình tách biệt cho `claude`/`codex` (HOME giả, Codex LB, cache chia sẻ, GC, đồng bộ cấu hình, nhập từ ai-isolator); GĐ0–6 đã viết mã, chờ nghiệm thu `NT-ISO-PROF-*` |
| [Kế hoạch vòng chạy dự đoán được](run-predictability-plan.md) | mô phỏng vòng chạy (đề xuất) và ước lượng từ lịch sử, phát hiện vòng sửa không tiến triển (đo offline và chế độ bóng trước khi dừng sớm), trần kích thước khối `AGENTS.md`, thử nghiệm effort (bản đề xuất, chưa có phiếu) |
| [Kế hoạch skill `b-ui`](b-ui-plan.md) | Nghiên cứu 10 bộ skill giao diện, phản biện và kế hoạch đo; skill gốc `b-ui` và tiêu chí b-ui trong `b-do`/`b-do-fast`/`b-review` đã thêm, chưa đo hiệu quả |
| [Kế hoạch nối tiếp phiên của bước](step-continuation-plan.md) | Phân loại lý do dừng của bước, nối tiếp phiên cũ thay vì chạy lại từ đầu (driver session và process); [bàn giao](step-continuation-handoff.md) ghi trạng thái từng giai đoạn (2026-11-16) |
| [Kế hoạch giảm quỹ thời gian và token của luồng B′](bprime-budget-plan.md) | Bản nháp chờ duyệt (2026-11-21), chưa việc nào được làm thử |
| [Benchmark Bint so với không dùng Bint](benchmark-bint-vs-plain-plan.md) | Kế hoạch các đợt đo: [lần 1](benchmark-bint-vs-plain-plan.md), [lần 2](benchmark-bint-vs-plain-v2-plan.md), [lần 3](benchmark-bint-vs-plain-v3-plan.md), [đợt 6](benchmark-bint-vs-plain-v6-plan.md); kết quả tổng hợp ở [evals/bench-bint-vs-plain-tong-hop.md](evals/bench-bint-vs-plain-tong-hop.md) |
| [Khảo sát tương thích macOS](macos-compatibility.md) | Lỗi đường dẫn qua symlink và giả định Linux/GNU trong fixture đã sửa kèm kiểm thử hồi quy (2026-11-14) |
| [ADR 0001: nhập kỷ luật từ mattpocock/skills và pstack](adr/0001-mattpocock-skills.md) | Quyết định kiến trúc đã chấp nhận cho kế hoạch tích hợp skill ở trên |

## Nghiệm thu và thực nghiệm

Trạng thái nghiệm thu hiện tại, tiêu chí còn mở và kế hoạch các vòng nghiệm thu: [acceptance.md](acceptance.md).

Bản ghi lịch sử (bất biến): [mục lục thực nghiệm và nghiệm thu](evals/README.md) gồm các báo cáo chạy harness
thật (Claude Code, Codex, hỗn hợp Claude↔Codex) và các biên bản nghiệm thu theo commit (`P0–P4`, `P5`, `P6`,
tái nghiệm thu và biên bản đóng lỗi). Các đợt sau đó chưa có trong mục lục đó, xem thẳng trong `evals/`: vòng nghiệm thu
[V0](evals/v0-p6-fixes-2026-11-13/README.md) và [V1](evals/v1-real-session-2026-11-16/README.md), benchmark Bint so với không dùng
Bint ([tổng hợp 5 đợt](evals/bench-bint-vs-plain-tong-hop.md), [đợt 6](evals/bench-bint-vs-plain-v6-20261120/README.md),
[đợt 7](evals/bench-abbp-v7-20261121/README.md), [đợt 8](evals/bench-l2-v8-20261121/README.md)). Nhật ký bàn giao giữa máy:
[progress/core-improvements-20261118](progress/core-improvements-20261118/README.md).

Khối `bint:begin … bint:end` trong `AGENTS.md` và `CLAUDE.md` ở gốc repository do Bint sinh từ
`.bint/knowledge/items/`; sửa mục nguồn rồi chạy `bint bootstrap publish`, không sửa tay khối đã sinh.
