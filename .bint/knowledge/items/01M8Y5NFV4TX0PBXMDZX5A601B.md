---
schema: 1
id: 01M8Y5NFV4TX0PBXMDZX5A601B
type: warning
status: verified
title: 'bgraph Index.Record chụp HEAD/cây lúc bắt đầu và không kiểm lại trước khi lưu: mọi lượt ghi dynamic phải đi qua dynrec.…'
scope:
  paths:
    - internal/dynrec/**
evidence:
  - path: internal/dynrec/guard.go
    lines: "1"
    fingerprint: lines:fda3850a5d1badf6
origin:
  kind: agent
  session: 982f3b88-71de-404c-af3d-2d4e0dfd3cd5
  commit: 9b45e1d561bc329a2c2ee5e8b915a60021e4a705
author: orca <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-05T10:32:21Z"
version: 1
created_at: "2026-12-03T14:41:49Z"
updated_at: "2026-12-05T10:32:21Z"
verified_at: "2026-12-05T10:32:21Z"
status_reason: người duyệt chấp nhận
---

bgraph Index.Record chụp HEAD/cây lúc bắt đầu và không kiểm lại trước khi lưu: mọi lượt ghi dynamic phải đi qua dynrec.recordGuarded (ghi vào RecordOptions.Out, chỉ ImportRecords khi checkout không đổi), không gọi ix.Record ghi thẳng vào state.
