---
name: b-ui
description: Dựng, sửa, làm lại hoặc audit giao diện web (trang, màn app, dashboard, component; React, Vue, Svelte, HTML/CSS, Tailwind, shadcn) để giao diện đúng hệ thiết kế của dự án, truy cập được và không mang dấu vết "do AI làm" (gradient tím, glow, emoji làm icon, nhãn chữ HOA, số liệu bịa). Dùng khi tạo hoặc chỉnh giao diện người dùng, khi người dùng nói UI trông generic/AI-looking/"slop" hay nhờ polish, redesign, unslop, hoặc audit/review chất lượng giao diện.
---

# b-ui — giao diện được thiết kế, không phải được sinh ra

Đầu vào: $ARGUMENTS

Giao diện do mô hình sinh ra hỏng theo cùng một kiểu: dùng mặc định thay cho lựa chọn (gradient tím, card đều nhau, nhãn chữ HOA, chữ
quảng cáo), bỏ qua hệ thiết kế đang có, thiếu trạng thái và truy cập. Skill này giữ một **sàn** kiểm được cho mọi thay đổi giao diện, và
chỉ thêm định hướng thẩm mỹ khi tác vụ thật sự cần.

Mâu thuẫn về lựa chọn thẩm mỹ: **lời của người dùng/đề bài > hệ thiết kế của dự án > hướng dẫn của skill này**. Sàn **FAIL** là cổng, không
xếp hạng: hệ thiết kế không miễn được FAIL; chỉ đề bài nói rõ (ví dụ "giữ nút bằng div") mới giữ được, và giữ thì ghi lại, không báo là
đạt ([floor.md](floor.md) mục "Hai tầng").

## Bước 0 — Ngữ cảnh trước, gu sau

Đọc trước khi quyết định gì (chi tiết: [design-system.md](design-system.md)):

1. `DESIGN.md`/`design.md` ở gốc: hệ đã khoá, thắng mọi gợi ý thẩm mỹ của skill.
2. `components.json` (shadcn): đọc nó và thư mục component; CLI chỉ khi gói đã có trong dự án, không tải từ mạng.
3. Token: Tailwind config / `@theme`, biến CSS ở `:root`, theme provider; font đã nạp; thư viện icon, motion.
4. Component có sẵn và một màn gần nhất đã làm tốt trong repo: bắt chước cấu trúc, khoảng cách, cách đặt tên của nó.

Viết một dòng: hệ đang có gì, bạn sẽ dùng gì. Dự án chưa có hệ nào thì nói vậy.

## Bước 1 — Chọn chế độ

Chọn **một**, theo phạm vi thật của việc (không theo độ dài đề bài):

| Chế độ | Khi | Làm gì thêm ngoài sàn |
|---|---|---|
| **component** | một nút, ô nhập, card, modal, menu… | đủ trạng thái (F14), dùng component/variant của hệ; không hợp đồng, không hướng |
| **trong hệ** | sửa/thêm vào màn có sẵn, tính năng mới trên app đã có hệ | hợp đồng ngắn ([direction.md](direction.md) mục 1); giữ nguyên hướng thẩm mỹ |
| **màn app mới** | màn làm việc mới (dashboard, cài đặt, bảng quản trị, form) | hợp đồng + quy tắc màn app ([direction.md](direction.md) mục 3) |
| **trang/nhận diện mới** | landing, trang marketing, sản phẩm chưa có hệ | hợp đồng + hướng 5 dòng + kế hoạch token, tự soát "mặc định?" trước khi code ([direction.md](direction.md) mục 2, 4) |
| **làm lại** | người dùng nói UI trông AI/generic, nhờ polish/redesign/unslop | audit dấu hiệu → phân mức → sửa theo lượt ([direction.md](direction.md) mục 5) |
| **audit** | nhờ review/đánh giá giao diện, hoặc bước review | chỉ đọc; [audit.md](audit.md) |

Đa số tác vụ trong một repo đang chạy là **component** hoặc **trong hệ**: đừng bịa "thế giới", "chữ ký" hay bảng màu mới cho màn cài đặt.

## Bước 2 — Hợp đồng thiết kế

Trừ chế độ component và audit, viết hợp đồng theo mẫu ở [direction.md](direction.md) mục 1 trước khi code (trong báo cáo hoặc kế hoạch).

## Bước 3 — Dựng

- Component, variant và token của hệ trước; markup tự viết chỉ khi hệ không có (R16). Màu và font qua token (R0).
- Một điểm nhấn mỗi màn: một thứ mang màu và sự chăm chút (biểu đồ chính, ảnh sản phẩm, con số quan trọng); xung quanh yên tĩnh.
- Khoảng cách theo thang của dự án; trong nhóm nhỏ hơn giữa các nhóm; thứ giống nhau có kích thước giống nhau.
- Nội dung thật hoặc mẫu hợp lý; không bịa số liệu, lời chứng thực, logo (F1). Chữ giao diện theo [copy.md](copy.md).
- Chuyển động chỉ khi giải thích một thay đổi (mở, xác nhận, số đổi); `transform`/`opacity`; có nhánh giảm chuyển động (F6, R17).
- Theme tối (nếu dự án có): qua token ngữ nghĩa, không rải `dark:` thủ công.

## Bước 4 — Kiểm

1. Chạy sàn: `sh <thư mục skill>/scripts/floor.sh` (xem [floor.md](floor.md)); xác nhận từng ứng viên; sửa mọi FAIL; REFLEX sửa hoặc ghi lý
   do. Đọc các luật "đọc". Chạy lại script sau khi sửa.
2. Chạy lint, typecheck, test liên quan **của dự án**. Không cài công cụ mới chỉ để kiểm.
3. Render chỉ khi đã có sẵn: dev server, Storybook, Playwright/Cypress trong dự án, hoặc công cụ trình duyệt của phiên. Xem ở ~375 và
   ~1280 px (thêm theme tối nếu có); **tối đa 3 lượt render** cho cả tác vụ. Không render được thì nói rõ phần nào chưa kiểm bằng mắt.
4. Chế độ trang/nhận diện mới và làm lại: **thử đổi tên** — thay tên sản phẩm bằng một sản phẩm khác cùng ngành; màn vẫn hợp thì hướng
   chưa đủ riêng, đẩy thêm ở chữ, hình và chi tiết chữ ký.

Ngân sách: một lượt quét gộp, một lô sửa, tối đa một lượt kiểm xác nhận. Đừng sửa vòng quanh để đổi REFLEX thành 0 khi lý do giữ là thật.

## Bước 5 — Báo cáo

- Chế độ đã chọn và dòng ngữ cảnh (Bước 0); hợp đồng (Bước 2) nếu có.
- Kết quả sàn theo mẫu "Ghi kết quả" của [floor.md](floor.md): lệnh, bảng tóm tắt thật, kết luận từng ứng viên, luật chưa kiểm.
- Lint/typecheck/test đã chạy và kết quả; render đã làm hay chưa.
- Chỗ trống chờ nội dung thật (ảnh, số liệu, lời chứng) và kích thước của chúng.

## Khi chạy dưới Bint

- **Trong một bước `bint run`** (đề bài mở đầu bằng khối `<bint-task …>`): không sinh agent con; phạm vi sửa (`scope.allow`), lệnh kiểm
  chứng và cổng duyệt của Bint luôn thắng chỉ dẫn của skill này. Không cài gói, không mở trình duyệt nếu bước không có sẵn.
- Phiếu có tiêu chí "Giao diện qua sàn b-ui": ghi `bint task criteria <id> <số> met --evidence "<kết quả theo mẫu floor.md>"` chỉ khi
  script đã chạy trên tệp UI đã sửa, mọi FAIL đã xác nhận được sửa (hoặc giữ theo đề bài, có trích lời) và chạy lại sạch; FAIL không sửa được trong
  `scope.allow` thì `unmet` kèm lý do, không mở rộng phạm vi. Script
  không có tệp UI nào để quét (mã thoát 2) thì ghi đúng như vậy.
- Bint tự chụp giao diện sau b-feat (`workflow.ui_preview`: tệp `.html` đã sửa, hoặc app khai báo `url`) ở mọi độ rộng cấu hình; tràn
  ngang là kiểm chứng đỏ, đề bài vòng sửa và b-review nêu đường dẫn ảnh. Có ảnh thì mở bằng Read thay vì tự dựng trình duyệt.
- Bước b-review: chấm theo [audit.md](audit.md) mục "Dưới b-review".
- Áp dụng một mục tri thức của dự án (`[k:<id>]`) thì báo bằng `cite_knowledge`.
