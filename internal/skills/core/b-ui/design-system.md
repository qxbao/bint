# Đọc hệ thiết kế của dự án

Mục tiêu: dùng đúng thứ dự án đã có trước khi tạo thứ mới. Chỉ đọc; đừng cài hay khởi tạo gì (trừ khi đề bài yêu cầu).

## Tín hiệu, theo thứ tự

1. **`DESIGN.md` / `design.md` ở gốc** (định dạng của Google Stitch, còn alpha): token YAML trong front matter hoặc khối ```yaml (màu,
   typography, khoảng cách, bo góc, component) là giá trị chuẩn; văn xuôi giải thích cách dùng. Có tệp này thì hệ đã khoá: màu, font, bo
   góc lấy từ đó, không chọn lại. Mâu thuẫn giữa DESIGN.md và mã thì theo mã đang chạy và nêu chỗ lệch trong báo cáo.
2. **`components.json`** (shadcn/ui): đọc thẳng nó và thư mục component. Lấy: framework, phiên bản Tailwind, alias, base (`radix` /
   `base`), thư viện icon, component đã cài. Gói `shadcn` đã có trong dự án (`node_modules/.bin/shadcn`) thì có thể chạy
   `npx --no shadcn info --json` (`--no`: không tải gói từ mạng). Không chạy `shadcn@latest` hay `dlx`: đó là tải và chạy mã ngoài.
3. **Token**: Tailwind (`tailwind.config.*`, hoặc `@theme` trong CSS với Tailwind v4), biến CSS ở `:root`/`[data-theme]`/`.dark`, theme
   provider (MUI, Chakra, Mantine, styled-components `ThemeProvider`, vanilla-extract). Ghi: thang màu ngữ nghĩa, thang khoảng cách, bo góc,
   font.
4. **Font và icon**: font nạp ở đâu (`next/font`, `<link>`, `@font-face`); một bộ icon (lucide, heroicons, phosphor…). Dùng đúng bộ đó.
5. **Màn mẫu**: một màn gần nhất đã làm tốt; bắt chước cấu trúc, khoảng cách, cách tách component.

## Quy tắc khi dự án dùng shadcn/ui

- Tìm component có sẵn trong thư mục component trước khi viết markup riêng. Thêm component bằng CLI (tải registry từ mạng) chỉ khi người
  dùng nhờ, ngoài bước `bint run`; trong bước `bint run` thì dùng component đã có, thiếu thì ghi vào báo cáo.
- Biến thể có sẵn (`variant`, `size`) trước style riêng; `className` cho bố cục, không đè màu hay kiểu chữ của component.
- Màu ngữ nghĩa (`bg-primary`, `text-muted-foreground`), không `bg-blue-500`; không `dark:` thủ công cho màu.
- `flex` + `gap-*` thay cho `space-x-*`/`space-y-*`; `size-*` khi rộng = cao; `cn()` cho class có điều kiện.
- Overlay (`Dialog`, `Sheet`, `Drawer`) luôn có tiêu đề (`DialogTitle`…, có thể `className="sr-only"`). Item nằm trong Group của nó
  (`SelectItem` trong `SelectGroup`…). `Avatar` có `AvatarFallback`.
- Form dùng `Field`/`FieldGroup` nếu bản shadcn có; lỗi bằng `data-invalid` trên Field và `aria-invalid` trên control.
- Callout → `Alert`, rỗng → `Empty`, kẻ ngang → `Separator`, khung tải → `Skeleton`, nhãn → `Badge`.

## Khi dự án chưa có hệ

Đừng dựng cả một design system. Định nghĩa đủ dùng ở một chỗ (biến CSS ở `:root` hoặc theme Tailwind): 4–6 màu ngữ nghĩa (nền, bề mặt,
chữ chính, chữ phụ, viền, accent), thang khoảng cách 4px, 2–3 bán kính bo, một họ font (thêm một họ cho tiêu đề nếu hướng cần). Màn sau dùng
lại các token đó. Người dùng muốn giữ hệ cho các phiên sau thì đề xuất ghi `DESIGN.md` (token YAML + vài dòng cách dùng); đừng tự tạo khi
không được nhờ.
