# Hợp đồng, hướng thiết kế và quy tắc theo loại màn

Nạp theo chế độ đã chọn ở SKILL.md Bước 1. Mỗi mục độc lập; đừng đọc mục không thuộc chế độ của mình.

Con số và lựa chọn ở mục 3, 4 là mặc định khi hệ thiết kế và đề bài không nói gì, không phải luật: hệ của dự án, đối tượng (trẻ em, màn
cảm ứng, người lớn tuổi) và F12 thắng chúng.

## 1. Hợp đồng thiết kế (mọi chế độ trừ component, audit)

4–6 dòng, viết trước khi code:

```
Việc: <màn này giúp ai làm gì, một câu>
Hành động chính: <một hành động; hành động phụ nếu có>
Trạng thái: <rỗng | đang tải | lỗi | không quyền | dữ liệu dài/nhiều — cái nào áp dụng, hiển thị gì>
Responsive: <375px xếp thế nào, phần nào gọn lại, phần nào ẩn sau menu>
Loại: <REFLEX chủ động tránh ở màn này, ví dụ R7 lưới card đều, R13 hero khuôn mẫu>
```

Có ảnh/màn tham chiếu (người dùng đưa, hoặc màn tốt có sẵn trong repo) thì lấy **cấu trúc và tỉ lệ**, dựng lại bằng component, token và
nội dung của sản phẩm này; không chép thương hiệu hay bố cục nguyên xi.

## 2. Hướng 5 dòng (chỉ trang/nhận diện mới, làm lại mức nặng)

Rút từ việc sản phẩm làm và cho ai, không từ xu hướng:

- **Sản phẩm**: làm gì, cho ai, một câu thường.
- **Tính cách**: 2–3 từ cụ thể ("điềm tĩnh, chính xác, hơi ấm"). Cấm: clean, modern, sleek, minimal, premium — chúng tả mọi template.
- **Thế giới**: nơi chốn hay chất liệu sản phẩm thuộc về (app ghi chú gần giấy và mực; công cụ giám sát gần đồng hồ đo và ca đêm). Nó quyết
  định sắc của màu trung tính, accent và hình minh hoạ.
- **Khoảnh khắc**: 1–2 chỗ màn được giàu màu và chi tiết, chọn từ thứ sản phẩm hiển thị (biểu đồ chính, vật thể dựng bằng mã, ảnh thật).
- **Chữ ký**: một chi tiết nhỏ chỉ sản phẩm này có, dùng nhất quán (chấm trạng thái sống cho công cụ giám sát, keycap cho công cụ dev).

Sản phẩm có thương hiệu thật (logo, màu, font không phải "slop") thì giữ và dựng hướng quanh nó. Gradient tím–xanh, sparkle, glow không tính
là thương hiệu trừ khi người dùng nói vậy.

## 3. Màn app (dashboard, cài đặt, bảng quản trị, form, công cụ)

- Nền, bề mặt, viền, chữ dùng thang trung tính; màu nằm ở nội dung (biểu đồ, trạng thái, con số quan trọng). Nền ngả cam/nâu/xanh là quá.
- Ba vai chữ: chính, phụ, mờ. Một accent trong khung, dùng hiếm: hành động chính, mục đang chọn, con số quan trọng nhất.
- Tỉ lệ app thật: khung lấp viewport, sidebar ~240–280px, nội dung co giãn (thường giới hạn ~1440–1600px), trang dài theo nội dung. Không ép
  app vào một cột hẹp căn giữa.
- Mật độ: nav và bảng là phần dày nhất (hàng ~32–36px); card 20–24px padding; mép trang 24–32px.
- Thẻ số liệu là số: nhãn, con số lớn, mức đổi kèm mốc so sánh ("+12% so với tháng trước"). Không nhét sparkline, icon trang trí cho đầy.
- Biểu đồ có thứ bậc: một biểu đồ chính lớn nhất; phần dữ liệu khác nhỏ hơn và khác loại (danh sách xếp hạng, bảng ngắn). Một accent mỗi
  biểu đồ; nhiều sắc chỉ khi phải phân biệt chuỗi. Loại biểu đồ theo dữ liệu: xu hướng → đường, so sánh → cột, tỉ phần → một thanh chồng.
- Số dùng `tabular-nums` và một định dạng trên cả màn.
- Không ảnh sinh/hero cho màn app; khoảnh khắc đến từ chính sản phẩm (biểu đồ chăm chút, dữ liệu thật, trạng thái sống).
- Lưới có nhịp: 3–4 thẻ số nhỏ trên một biểu đồ rộng, hoặc biểu đồ rộng cạnh danh sách hẹp; tránh hàng thẻ bằng nhau cùng nội dung.

## 4. Trang (landing, marketing) và kế hoạch token

Làm hai lượt trước khi code:

1. **Kế hoạch token gọn**: 4–6 màu đặt tên kèm hex; font và vai (một họ, hoặc hai họ khác hẳn nhau); ý tưởng bố cục bằng một câu + phác ASCII
   (căn trái/giữa ra sao); 2–3 nguyên tắc riêng của trang này.
2. **Soát "mặc định?"**: với từng phần, hỏi một đề bài tương tự có ra đúng thứ này không; nếu có, đổi phần đó và ghi đổi gì, vì sao. Đặc biệt
   so với các cụm R12 và R13 của floor.md.

Rồi dựng:

- Hero mở bằng thứ đặc trưng nhất của chủ đề (ảnh thật, sản phẩm đang chạy, một con số là lời chào hàng). Tiêu đề, một câu và hành động
  chính thấy trọn ở 1280×800 không cuộn. Tiêu đề dài căn trái; căn giữa chỉ cho 1–2 dòng ngắn.
- Một hành động chính, tối đa một hành động phụ. Nav yên: logo, các link có sẵn, một nút.
- Dòng chữ < 80 ký tự; chữ thân ≥ 16px; cỡ chữ theo thang; phân bậc bằng cỡ và màu hơn là độ đậm.
- Táo bạo ở một chỗ, phần còn lại kỷ luật; bỏ trang trí không phục vụ đề bài ("nhìn gương, bỏ bớt một món").
- Container giới hạn và căn giữa: màn 1920px thì lề rộng ra, độ dài dòng và lưới không giãn.
- Trang dùng chữ sẵn có của người dùng; thiếu ảnh/số thật thì để chỗ trống đúng kích thước, không bịa.

## 5. Làm lại (polish, redesign, unslop)

1. **Nhìn**: tìm tệp dựng màn; render được thì chụp để đánh giá thứ người dùng thấy, không chỉ mã.
2. **Audit**: chạy `scripts/floor.sh` trên các tệp đó và đọc các luật "đọc"; liệt kê mỗi dấu hiệu một dòng kèm vị trí.
3. **Phân mức** trung thực:
   - **Nặng** (nhiều dấu hiệu ở màu, chữ, icon, câu chữ): viết hướng 5 dòng (mục 2) rồi sửa đủ lượt.
   - **Nhẹ** (màn đã được thiết kế, còn vài dấu hiệu): chỉ sửa thứ audit tìm thấy; giữ bảng màu, font, bố cục, hướng thương hiệu. Ý lớn hơn
     ghi vào báo cáo dạng đề xuất.
   - **Không có**: nói thẳng; đề xuất tối đa 2–3 tinh chỉnh kèm giá trị cụ thể, chỉ làm khi người dùng đồng ý. Không đổi màn tốt chỉ để khác.
4. **Hỏi trước khi sửa** khi chạy tương tác: đưa audit + hướng cho người dùng và chờ, trừ khi họ đã nói cứ làm. Trong bước `bint run` không
   hỏi được: làm theo mức đã phân, ghi hướng đã chọn vào báo cáo.
5. **Sửa theo lượt, xong một lượt trên cả màn rồi mới tới lượt sau**: khoảng cách → màu → icon → chữ (copy) → kiểu chữ → bố cục → chi tiết
   (bo góc, trạng thái) → hình → chuyển động. Khoảng cách trước vì nhịp đổi thì mọi thứ khác đọc khác; copy trước kiểu chữ và bố cục vì độ
   dài tiêu đề quyết định cỡ và chỗ của nó; hình và chuyển động sau cùng vì chúng phải hợp một màn đã ổn khi không có chúng.
6. Giữ nguyên sản phẩm: tên, tính năng, nội dung, thứ tự section. Không thay trang trí bỏ đi bằng trang trí mới (glass, grain, neon, bento).
