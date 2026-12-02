---
schema: 1
id: 01M8TSDY1VPM8G9F3EWJDPVJTH
type: warning
status: verified
title: Lớp dynamic (bint test record / bgraph record) chạy mỗi hàm test trong một tiến trình riêng và đánh dấu bản ghi là chưa…
scope:
  paths:
    - internal/testutil/**
    - '**/main_test.go'
    - internal/cli/e2e_test.go
evidence:
  - path: internal/testutil/treebint.go
    lines: "59"
    fingerprint: lines:1455a5d693da7760
origin:
  kind: agent
  session: a54bf670-fcf1-4ac7-a2e3-3261c2759cd5
  commit: 7caf7c5a24df91d55449c7b26297837e7fa9a748
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-02T07:18:59Z"
version: 1
created_at: "2026-12-02T07:10:16Z"
updated_at: "2026-12-02T07:18:59Z"
verified_at: "2026-12-02T07:18:59Z"
status_reason: người duyệt chấp nhận
---

Lớp dynamic (bint test record / bgraph record) chạy mỗi hàm test trong một tiến trình riêng và đánh dấu bản ghi là chưa đủ (không bao giờ thu hẹp) khi tiến trình test khởi chạy tiến trình con không gắn coverage, kể cả trong TestMain. Vì vậy TestMain không được spawn tiến trình mỗi lần chạy: go build bint trong TestMain từng làm cả 1267 test của workflow/app/tui/app/cli chưa đủ; TreeBintExe dùng lại bản dựng theo băm nội dung nên thường không spawn. Sửa internal/testutil làm cũ bản ghi của gần như mọi test (đều phụ thuộc gói này), nên lượt ghi sau phải chạy lại gần hết.
