---
schema: 1
id: 01M8ZDE1S3Z3HR9JD7GHS2ZYJM
type: warning
status: verified
title: 'Lệnh git của Bint: đi qua gitrepo (luôn --no-optional-locks, lệnh ghi hạn WriteTimeout); git bị giết trên Windows bỏ lại index.lock'
scope:
  paths:
    - internal/**
evidence:
  - path: internal/gitrepo/command.go
    lines: 63-70
    fingerprint: lines:867f394edc02a2c5
  - path: internal/gitrepo/gitrepo.go
    lines: 103-110
    fingerprint: lines:981bc10d1f10e93a
origin:
  kind: agent
  session: 2f883d6d-30d7-4fdc-bfca-db6a5f1207f8
  commit: 9b45e1d561bc329a2c2ee5e8b915a60021e4a705
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-04T02:28:12Z"
version: 1
created_at: "2026-12-04T02:16:49Z"
updated_at: "2026-12-04T02:27:38Z"
verified_at: "2026-12-04T02:28:12Z"
status_reason: người duyệt chấp nhận
---

Git bị giết giữa chừng trên Windows (TerminateProcess, không có tín hiệu mềm) không dọn index.lock/<ref>.lock, chặn mọi lệnh ghi index sau đó (kể cả bước tự commit). gitrepo.CommandContext luôn thêm --no-optional-locks (git status không khoá index) và trên Unix huỷ bằng SIGTERM để git tự dọn khoá; Run cho lệnh trong writeSubcommands hạn WriteTimeout (10 phút) thay vì ReadTimeout 30 s. Thêm lệnh git con có thể giữ khoá thì thêm vào writeSubcommands. Lưu ý: git diff so với cây làm việc vẫn ghi lại index (refresh_index_quietly) dù có --no-optional-locks, nên diff nằm trong writeSubcommands. Đừng đặt hạn ngắn riêng cho lệnh git ghi, và đừng tự xoá index.lock theo phỏng đoán (không phân biệt được với khoá của git đang chạy).
