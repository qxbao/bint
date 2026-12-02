# Audit giao diện

Chỉ đọc: ghi phát hiện, không sửa. Dùng cho chế độ **audit** và bước review.

## Cách làm

1. Xác định phạm vi: tệp/màn được nhờ audit, hoặc diff của tác vụ.
2. Chạy `sh <thư mục skill>/scripts/floor.sh <tệp…>`; xác nhận từng ứng viên trong ngữ cảnh (bỏ báo nhầm, nói rõ là báo nhầm).
3. Đọc các luật "đọc" của [floor.md](floor.md); render nếu dự án/phiên có sẵn công cụ (tối đa 3 lượt), không thì ghi phần chưa kiểm.
4. Chấm 5 chiều, mỗi chiều 0–4, kèm phát hiện quan trọng nhất của chiều đó.

| Chiều | 0 | 2 | 4 |
|---|---|---|---|
| Truy cập (F2–F6, F9, F10, F12, F13) | trượt WCAG A (không dùng được bằng bàn phím, thiếu nhãn khắp nơi) | có cố gắng, còn lỗ lớn | đạt WCAG AA, tiệm cận AAA |
| Hiệu năng (R17, R9, ảnh, re-render) | animate bố cục, ảnh nặng không tối ưu khắp nơi | tối ưu một phần | nhẹ, chuyển động rẻ, ảnh đúng cỡ |
| Theme (R0, theme tối, F10 ở theme tối) | literal khắp nơi | có token, dùng không đều | token đầy đủ, theme tối đúng |
| Responsive (F11, F12, F15) | chỉ desktop | dùng được trên di động, còn gợn | lỏng ở mọi độ rộng, vùng chạm đúng |
| Toàn vẹn thiết kế (R1–R16, R18, F1, F14, dùng hệ) | trôi khỏi hệ, dấu vết AI có hệ thống | vài lỗi đã xác nhận | nhất quán, có chủ đích, riêng cho sản phẩm |

Tổng /20: 18–20 rất tốt (chỉ đánh bóng) · 14–17 tốt · 10–13 tạm (cần làm thêm đáng kể) · 6–9 kém · 0–5 nghiêm trọng.

Chiều thiếu bằng chứng (chưa render, không biết màu lúc chạy) chấm `?`, không quy ra 0 hay 4; tổng chỉ cộng chiều đã chấm (ví dụ 11/16).
Quét tĩnh không đủ để chấm 4 ở Truy cập: "đạt WCAG AA" cần đã tính tương phản và đã render.

## Báo cáo

- Dòng cổng đầu tiên: `Sàn: đạt` | `không đạt (n FAIL)` | `chưa đủ bằng chứng (luật …)`. Còn P0/P1 thì không dùng nhãn dải "tốt"/"rất
  tốt", dù tổng cao: điểm là chẩn đoán, không phải nghiệm thu.
- Kết luận toàn vẹn: giao diện có biểu đạt một hệ nhất quán, riêng cho sản phẩm này không; dẫn bằng chứng đã xác nhận.
- Bảng điểm 5 chiều + tổng + dải.
- Phát hiện theo mức, mỗi mục có vị trí (`tệp:dòng`), chiều, tác động lên người dùng, chuẩn vi phạm (WCAG…), cách sửa:
  - **P0** chặn việc của người dùng · **P1** vi phạm WCAG AA hoặc khó dùng đáng kể · **P2** phiền, có cách vòng · **P3** đánh bóng.
- Ít P3: danh sách dài lỗi vặt chôn mất lỗi quan trọng. Ghi cả điều đang làm tốt nên giữ.
- Vấn đề có tính hệ thống ("màu literal ở 15 component") gộp thành một mục, không lặp từng chỗ.

## Dưới b-review

Phiếu có tiêu chí "Giao diện qua sàn b-ui" (hoặc diff chạm giao diện người dùng thấy):

- Chạy lại `floor.sh` trên tệp UI của diff và so với bằng chứng b-feat ghi ở tiêu chí. Bằng chứng không khớp đầu ra thật (ghi FAIL 0 nhưng
  script còn ứng viên FAIL chưa được giải thích) là phát hiện trục **[Spec]** gắn với tiêu chí đó.
- FAIL ghi "giữ theo đề bài": đối chiếu câu trích với đề bài; đề bài không nói vậy thì coi như FAIL còn trong diff.
- FAIL đã xác nhận còn trong diff: `bug` trục [Spec], mức theo tác động (P0/P1 → `high`, P2 → `medium`), `repro` là `tệp:dòng` của chỗ sai
  hoặc lệnh `sh …/floor.sh <tệp>` cho thấy nó.
- REFLEX không có lý do, điểm rubric, gu thẩm mỹ: `suggestion` trục **[Standards]** mức `low`. Không mở vòng sửa vì gu; không nâng mức vì
  điểm rubric thấp.
- Đề bài có mục "Ảnh chụp giao diện" (Bint chụp sau b-feat): mở từng ảnh bằng Read. Lỗi hiển thị thấy được (chữ chồng hay bị cắt,
  phần tử đè nhau, vỡ bố cục, nút chính không thấy ở màn đầu) là `bug` [Spec], `repro` là `tệp:dòng` gây ra kèm đường dẫn ảnh; dấu vết
  "AI làm" thấy trên ảnh vẫn chỉ là `suggestion` `low`.
- Không đòi render hay công cụ dự án không có; phần chưa kiểm được là ghi chú, không phải lỗi.
