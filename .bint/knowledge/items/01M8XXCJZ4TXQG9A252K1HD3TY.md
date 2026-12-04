---
schema: 1
id: 01M8XXCJZ4TXQG9A252K1HD3TY
type: warning
status: verified
title: Worktree tạm (kiểm nền, thăm dò B′, đỏ ở mốc) phải dựng bằng addTempWorktree, đừng gọi gitrepo.Run("worktree", "add"...…
scope:
  paths:
    - internal/workflow/**
    - internal/gitrepo/**
evidence:
  - path: internal/workflow/tempworktree.go
    lines: "18"
    fingerprint: lines:ed51c1644fc01df0
  - path: internal/gitrepo/gitrepo.go
    lines: "202"
    fingerprint: lines:e3b0c44298fc1c14
origin:
  kind: agent
  session: f6614384-2c22-4240-9e54-db8d537a26ce
  commit: 9b45e1d561bc329a2c2ee5e8b915a60021e4a705
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-04T02:27:47Z"
version: 1
created_at: "2026-12-03T12:17:09Z"
updated_at: "2026-12-04T02:27:44Z"
verified_at: "2026-12-04T02:27:47Z"
status_reason: người duyệt chấp nhận
---

Worktree tạm (kiểm nền, thăm dò B′, đỏ ở mốc) phải dựng bằng addTempWorktree, đừng gọi gitrepo.Run("worktree", "add"...) trực tiếp: worktree add của repo vừa trên Windows mất hàng chục giây và vẫn có thể bị giết (hết WriteTimeout hay ctx bị huỷ); git bị giết giữa chừng để lại .git/worktrees/<tên> khoá "initializing" mà git worktree prune không dọn, chỉ xoá thư mục thì đăng ký dồn mãi. Gỡ bằng gitrepo.WorktreeForget (remove --force --force); addTempWorktree còn dọn đăng ký chết dưới verifyTempBase.
