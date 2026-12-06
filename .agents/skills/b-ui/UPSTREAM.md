# Nguồn gốc

`b-ui` là skill viết riêng cho Bint (nay viết tiếng Anh), tổng hợp **ý tưởng và phương pháp** từ các bộ skill dưới đây. Không chép nguyên văn
đoạn nào; giá trị mã màu, ngưỡng WCAG và tên API (shadcn, Tailwind) là sự thật kỹ thuật dùng chung. Nghiên cứu và phản biện:
`docs/b-ui-plan.md`.

| Nguồn | Commit | Giấy phép | Ý tưởng đã lấy |
|---|---|---|---|
| [heydamir/unslop](https://github.com/heydamir/unslop) | `620163e` (2026-11-15) | CC-BY-4.0 | Phân mức slop nặng/nhẹ/không; hướng 5 dòng (Sản phẩm, Tính cách, Thế giới, Khoảnh khắc, Chữ ký); thứ tự lượt sửa; quy tắc màn app và chữ giao diện; thử đổi tên sản phẩm; tối đa 3 lượt render |
| [Nutlope/hallmark](https://github.com/Nutlope/hallmark) | `04977e1` (2026-11-11) | MIT | Hai tầng luật không miễn / miễn có lý do ghi lại; luật bố cục chống tràn (`minmax(0, 1fr)`, `overflow-x`); không bịa số liệu; ngân sách kiểm chứng; quét tất định rồi sửa một lô |
| [anthropics/skills `frontend-design`](https://github.com/anthropics/skills/tree/main/skills/frontend-design) | `6e83444` (2026-12-01) | Apache-2.0 | Các cụm "dấu vết AI" (kem + đất nung, nền đen + accent neon, bộ card SaaS, khung chữ HOA/`·`/`→`); kế hoạch token rồi tự soát "mặc định?" trước khi code; táo bạo ở một chỗ; viết chữ giao diện |
| [pbakaus/impeccable](https://github.com/pbakaus/impeccable) | `b539465` (2026-12-02) | Apache-2.0 | Rubric audit 5 chiều × 0–4 và dải điểm; mức P0–P3, ít P3; tách phát hiện tất định khỏi phán đoán thị giác |
| [addyosmani/agent-skills `frontend-ui-engineering`](https://github.com/addyosmani/agent-skills) | `e997ac5` (2026-11-24) | MIT | Hợp đồng thiết kế trước khi code; tham chiếu lấy cấu trúc không chép thương hiệu; chỉ kiểm bằng công cụ dự án đã có, nói rõ phần chưa kiểm |
| [shadcn-ui/ui `skills/shadcn`](https://github.com/shadcn-ui/ui) | `c1ead5c` (2026-11-30) | MIT | Ngữ cảnh sống bằng `shadcn info --json`; component/variant/token ngữ nghĩa trước markup riêng; quy tắc cấu trúc (overlay có tiêu đề, item trong group) |
| [google-labs-code DESIGN.md / stitch-skills](https://github.com/google-labs-code/stitch-skills) | — | Apache-2.0 | `DESIGN.md` là hệ đã khoá; trích token từ CSS/Tailwind |
| [Leonxlnx/taste-skill](https://github.com/Leonxlnx/taste-skill), [nextlevelbuilder/ui-ux-pro-max-skill](https://github.com/nextlevelbuilder/ui-ux-pro-max-skill), [VoltAgent/awesome-design-md](https://github.com/VoltAgent/awesome-design-md) | — | MIT | Không lấy nội dung; tham khảo: render nhiều độ rộng có giới hạn vòng (taste), tra luật theo ngành (ui-ux-pro-max), DESIGN.md mẫu (awesome-design-md, không dùng vì là nhận diện của thương hiệu khác) |

Ghi công theo CC-BY-4.0 cho phần phỏng theo unslop: "unslop" của Damir Sokolovsky (@heydamir), https://heydamir.design/unslop.

## Khác với các nguồn

- Không hook tự chạy, không telemetry, không tải engine hay gọi dịch vụ ngoài; script `scripts/floor.sh` chỉ dùng `sh`, `grep`, `git`.
- Không chọn theme ngẫu nhiên, không thư viện ảnh, không sinh ảnh; không ép hướng thẩm mỹ cho màn trong hệ có sẵn.
- Ưu tiên hệ thiết kế của dự án hơn gu của skill; render chỉ khi dự án/phiên đã có công cụ.
