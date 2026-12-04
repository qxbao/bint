---
schema: 1
id: 01M8XBWZP8K9TTYNWFWFBD8KN0
type: warning
status: verified
title: TestUIGateOverflowOpensFixRound (và test chụp giao diện khác) cần Chrome thật; trên runner CI Linux với -race, trình du…
scope:
  paths:
    - internal/workflow/uigate*
    - internal/uishot/**
evidence:
  - path: internal/uishot/uishot.go
    lines: "179"
    fingerprint: lines:72167751934a420f
origin:
  kind: agent
  session: 0afab1da-ace4-4032-887d-f148fed17603
  commit: 9b45e1d561bc329a2c2ee5e8b915a60021e4a705
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-04T02:27:48Z"
version: 1
created_at: "2026-12-03T07:11:32Z"
updated_at: "2026-12-04T02:27:48Z"
verified_at: "2026-12-04T02:27:48Z"
status_reason: người duyệt chấp nhận
---

TestUIGateOverflowOpensFixRound (và test chụp giao diện khác) cần Chrome thật; trên runner CI Linux với -race, trình duyệt có lúc không mở cổng DevTools trong hạn 20 s của uishot, bước chụp bị bỏ kèm ghi chú và test báo 0 lần chụp (run 47054501401, commit 9b45e1d). Đây là lỗi môi trường: chạy lại job trước khi nghi mã; muốn sửa gốc thì nới hạn hoặc cho test chờ lâu hơn khi CI.
