# Sàn giao diện (floor)

Kiểm trên **tệp giao diện bạn đã tạo hoặc sửa** trong tác vụ, không trên cả repo. Component do registry sinh ra mà bạn không đổi (ví dụ
`components/ui/*` của shadcn) và mã có sẵn không đụng tới thì không tính, trừ khi tác vụ là audit.

Hai tầng:

- **FAIL**: lỗi về truy cập, tính trung thực hay bố cục vỡ. Ứng viên đã xác nhận có đúng ba lối ra: **sửa**; **giữ theo đề bài** khi đề
  bài nói rõ (ghi `F3 giữ theo đề bài: «trích lời»`, không tính là đạt); hoặc **chưa đạt** kèm lý do khi không sửa được trong phạm vi
  (dưới Bint: tiêu chí `unmet`, người quyết). Hệ thiết kế không miễn FAIL: token của hệ trượt F10 thì sửa token nếu tệp nằm trong phạm
  vi, không thì chưa đạt kèm cặp màu và tỉ lệ.
- **REFLEX**: mặc định mà mô hình hay rơi vào, làm giao diện trông "do AI làm". Sửa, hoặc giữ kèm **một dòng lý do cụ thể** trong báo cáo
  (đề bài yêu cầu, hệ thiết kế của dự án quy định, nội dung thật cần nó). "Trông ổn" không phải lý do.

## Quét

```sh
sh <thư mục skill>/scripts/floor.sh            # tệp UI đổi so với HEAD, kể cả tệp mới chưa theo dõi
sh <thư mục skill>/scripts/floor.sh <tệp>…     # tệp chỉ định
```

`<thư mục skill>` là `.claude/skills/b-ui` hoặc `.agents/skills/b-ui` (viết đường dẫn bằng `/`, kể cả trên Windows). Script chỉ cần
`sh`, `grep`, `git`; in ứng viên theo từng luật rồi bảng tóm tắt. **Ứng viên chưa phải lỗi**: mở từng dòng, xác nhận trong ngữ cảnh. Dự án có
lint a11y (`eslint-plugin-jsx-a11y`, `eslint-plugin-vuejs-accessibility`, `@angular-eslint/template`, axe trong test) thì chạy thêm; nó
chính xác hơn regex. Luật ghi "đọc" không quét được bằng regex: tự đọc phần đã sửa.

## FAIL

| # | Luật | Cách kiểm |
|---|---|---|
| F1 | Không bịa số liệu, lời chứng thực, logo khách hàng, số người dùng, xếp hạng. Mỗi con số và trích dẫn trong chữ mới có nguồn trong đề bài hoặc dự án; không có thì để chỗ trống đúng kích thước và nêu trong báo cáo. Dữ liệu mẫu trong màn app (bảng, biểu đồ) được phép khi hợp lý và rõ là mẫu | quét + đọc |
| F2 | Phần tử tương tác thấy được khi focus bằng bàn phím. Bỏ `outline` chỉ khi cùng phần tử có kiểu `:focus-visible`/`focus-visible:` thay thế. Component của hệ (Button, Input của shadcn/Radix…) đã có sẵn thì không cần thêm | quét |
| F3 | Thứ bấm được là `<button>`/`<a>` hoặc component nút của hệ, không phải `div`/`span` có `onClick` | quét |
| F4 | Ảnh nội dung có `alt` mô tả, ảnh trang trí `alt=""`; nút chỉ có icon có `aria-label` hoặc chữ `sr-only` | quét (F4 ảnh, F4b nút icon) |
| F5 | Ô nhập có nhãn gắn với nó (`<label for>`, bọc trong `label`, `aria-label`, hoặc component Field của hệ). Placeholder không thay nhãn | quét + đọc |
| F6 | Chuyển động tự chạy có nhánh giảm chuyển động: `@media (prefers-reduced-motion: reduce)` (cục bộ hoặc toàn cục trong CSS gốc), Tailwind `motion-reduce:`/`motion-safe:`, framer-motion `useReducedMotion`/`MotionConfig`. Nhánh đó giữ phản hồi trạng thái (đổi màu, mờ dần), không tắt sạch kiểu `0.01ms` cho mọi thứ | quét + đọc CSS gốc |
| F9 | Overlay (dialog, sheet, drawer, popover có nội dung) có tên truy cập: tiêu đề của component (`DialogTitle`…, có thể `sr-only`) hoặc `aria-labelledby`/`aria-label` | đọc |
| F10 | Chữ đủ tương phản: 4.5:1 chữ thường, 3:1 chữ lớn (≥ 24px, hoặc ≥ 18.66px đậm), viền control và icon mang nghĩa. Tính từ cặp màu khi biết giá trị (token, literal), cả theme tối nếu dự án có; không biết được thì ghi "F10 chưa kiểm" | đọc / render |
| F11 | Không tràn ngang ở 375px: không chiều rộng cố định lớn không có điểm ngắt, không `100vw` cho khối nội dung, không `overflow-x: hidden` để giấu tràn (dùng `clip` ở gốc nếu thật cần); lưới chứa ảnh dùng `minmax(0, 1fr)`, tiêu đề lớn có `overflow-wrap: break-word` và `min-width: 0` trong flex/grid | quét + đọc |
| F12 | Vùng chạm tối thiểu 24×24px (WCAG 2.5.8), nên 44×44px cho điều khiển chính trên di động; icon nhỏ thì nới vùng bấm bằng padding | đọc |
| F13 | Màu không là tín hiệu duy nhất: lỗi, trạng thái, chuỗi trong biểu đồ có thêm chữ, icon hay hình dạng | đọc |
| F14 | Trạng thái bắt buộc có mặt khi phần tử có chúng: hover, focus, active, disabled của control; rỗng, đang tải, lỗi của khối dữ liệu | đọc |
| F15 | Trang khai báo `dir="rtl"` (hoặc phải hỗ trợ RTL): dùng thuộc tính logic (`margin-inline-start`, `ps-*`/`pe-*`, `start-*`/`end-*`, `text-start`), lật icon có hướng. Không áp cho trang chỉ LTR | đọc |

## REFLEX — dấu vết "giao diện do AI làm"

Các mặc định này xuất hiện bất kể sản phẩm là gì. Hợp lệ khi đề bài hay hệ của dự án chọn chúng; không hợp lệ khi chỉ là thói quen.

| # | Dấu vết | Cách kiểm |
|---|---|---|
| R0 | Màu literal (`#hex`, `rgb()`, `bg-[#…]`) hoặc bảng màu thô (`bg-blue-500`) trong khi dự án có token ngữ nghĩa (`bg-primary`, `var(--…)`); sửa đè `dark:` thủ công thay vì dùng token. SVG `currentColor` và khai báo token trong CSS không tính | quét |
| R1 | Gradient chuyển sắc (tím/chàm → xanh/hồng) trên nền, nút, chữ; chữ gradient | quét |
| R2 | Glow, bóng màu, vệt màu mờ (blob, orb) sau nội dung | quét |
| R3 | Nhãn chữ HOA giãn chữ (eyebrow) trên tiêu đề; nhãn, đầu bảng, nav viết HOA | quét |
| R4 | Một từ trong tiêu đề in nghiêng, đổi màu hay gradient để "nhấn" | đọc |
| R5 | Chuỗi meta nối bằng ` · `, nhãn kiểu `CHỮ — mảnh`, `→` dính vào chữ link/nút | quét |
| R6 | Đánh số `01 / 02 / 03` khi nội dung không phải trình tự | quét |
| R7 | Card lồng card không có lý do; nội dung cắt thành lưới card đều nhau cùng bo, cùng bóng mờ | đọc |
| R8 | Một bán kính bo cho mọi cấp; bo trong không theo bo ngoài (bo trong = bo ngoài − padding, tối thiểu 4px) | đọc |
| R9 | Chuyển động trang trí: `animate-pulse`/`ping` trên thứ không "live", fade-slide-up cho mọi section, `hover:scale` trên card, `transition-all` trong mã mới | quét |
| R10 | Giá trị lẻ ngoài thang khoảng cách của dự án (mặc định lưới 4px): `mt-[13px]`, `py-[11px]`; `space-x-*`/`space-y-*` khi hệ dùng `flex gap-*` | quét |
| R11 | Font mặc định không ai chọn (Inter, Roboto, system) cho màn có hướng riêng; display và body không phân vai | đọc |
| R12 | Bảng màu "AI" theo cụm: nền kem gần `#F4F1EA` + serif + accent đất nung gần `#D97757`; nền gần đen + một accent neon; tím/chàm khắp nơi | đọc |
| R13 | Hero khuôn mẫu: số to + nhãn nhỏ + dải thống kê + gradient; mọi thứ căn giữa xếp chồng; hơn một hành động chính và một hành động phụ | đọc |
| R14 | Chữ quảng cáo, trang trí ([copy.md](copy.md)): seamless, unlock, supercharge, "AI-powered", "Welcome back! 👋", dấu chấm than, badge `New ✨`/`PRO`, `Lorem ipsum` | quét |
| R15 | Placeholder thay nội dung thật: ảnh ngẫu nhiên (`picsum`, `source.unsplash`), "Feature 1/2/3" | quét |
| R16 | Markup tự dựng trong khi hệ đã có component (callout → Alert, rỗng → Empty, đường kẻ → Separator, khung tải → Skeleton, nhãn → Badge) | đọc |
| R17 | Animate thuộc tính bố cục (`width`, `height`, `top`, `left`, `margin`, `padding`) thay vì `transform`, `opacity`, màu: giật và tốn. Ngoại lệ: chiều cao theo biến của thư viện (`--radix-accordion-content-height`, collapsible) | quét |
| R18 | Emoji làm icon hay trang trí nhãn, nút, tiêu đề. Nội dung người dùng nhập, và emoji thuộc nhận diện thật của sản phẩm, thì không tính; nút chỉ có emoji vẫn cần tên truy cập (F4) | quét |

F7, F8 cũ đã chuyển thành R17, R18: chúng không phải lỗi truy cập, trung thực hay bố cục.

## Ghi kết quả

Báo cáo, và `--evidence` của tiêu chí khi chạy dưới Bint, ghi **lệnh đã chạy và bảng tóm tắt thật** của script, rồi kết luận từng ứng viên:

```
sh .claude/skills/b-ui/scripts/floor.sh → 3 tệp; F2 1, F4 1, R5 2, còn lại 0
F2 src/Nav.tsx:14 đã sửa (thêm focus-visible:ring-2); F4 src/Hero.tsx:8 đã sửa (alt mô tả)
R5 giữ src/Breadcrumb.tsx:12, 20: breadcrumb của hệ thiết kế dùng " · " (src/components/Breadcrumb.tsx:5)
F3 giữ theo đề bài src/Legacy.tsx:30: «giữ nguyên widget cũ, không đổi markup»
Đọc: F9 F12–F14 đạt; F10 chưa kiểm (màu nút đến từ theme ngoài, không render được); F15 không áp (trang LTR)
Chạy lại sau sửa: FAIL 0
```

Không ghi "FAIL 0" cho luật không chạy: nêu luật nào chưa kiểm và vì sao. Bảng tóm tắt phải chép từ đầu ra thật; người review chạy lại cùng lệnh.
