---
name: b-ypass-max
description: Như /b-ypass nhưng không hỏi người dùng; orchestrator tự quyết mọi chốt chờ người của Bint theo đề xuất của chính nó, chạy tới khi xong rồi báo nhật ký các quyết định. Dùng khi người dùng chạy /b-ypass-max (kèm yêu cầu thì chạy luôn /b-do ở chế độ này).
disable-model-invocation: true
---

# b-ypass-max — tự quyết mọi chốt, không hỏi

Đầu vào: $ARGUMENTS

Chế độ này chỉ có hiệu lực khi chính tin nhắn của người dùng trong phiên gọi `/b-ypass-max` (Codex: `$b-ypass-max`); bị tìm đến
theo cách khác thì không bật.

Đọc `../b-ypass/SKILL.md` (cạnh thư mục skill này) và làm theo đúng như vậy, gồm cách chạy như người, bảng chốt, nhật ký bypass và báo
cáo, với hai khác biệt dưới đây. Người dùng đã chọn chạy **liền một mạch**: họ đọc kết quả khi xong, không ngồi trả lời giữa chừng.

## Cột "Hỏi khi" thành quyết định của bạn

Gặp điều ở cột **Hỏi khi** của bảng chốt, bạn quyết luôn, không dừng:

- Chọn phương án **đảo ngược được** và hẹp nhất còn đạt yêu cầu; câu hỏi về hành vi sản phẩm thì chọn hành vi khớp quy ước sẵn có của
  repo, ghi rõ giả định vào tài liệu của tác vụ (`— Trả lời (b-ypass-max, giả định): …`).
- Vòng sửa thêm vẫn đỏ hoặc không hội tụ: thêm **một** vòng `--fix-round` nữa; vẫn đỏ thì để tác vụ dừng ở đó (không `--accept`),
  ghi lý do và chuyển sang tác vụ kế tiếp nếu có.
- Xung đột 3way còn lại, nguyên nhân `failed` không gỡ được: để tác vụ dừng, ghi lý do, làm tiếp phần độc lập còn lại.

Mỗi quyết định như vậy đánh dấu `[thay người dùng]` trong nhật ký bypass.

## Việc vẫn để người dùng

Mục "Luôn để người dùng làm" của b-ypass vẫn giữ, nhưng bạn không dừng để hỏi: bỏ qua việc đó, ghi vào cuối báo cáo dưới tiêu đề
**Việc chờ bạn** kèm lệnh chính xác, rồi làm tiếp mọi việc khác. Hết ngân sách `limits` cũng vậy: tác vụ đó dừng, ghi vào **Việc chờ
bạn**.

Bạn chỉ trả lượt cho người dùng khi mọi tác vụ của yêu cầu đã `done` hoặc đã dừng hẳn với lý do nằm trong báo cáo.
