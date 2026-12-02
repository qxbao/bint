---
schema: 1
id: 01M8TB94Q08RJRARRDSDYR4EQN
type: warning
status: verified
title: 'Test E2E trên Windows chậm chủ yếu vì fsync: bint init ghi hàng chục tệp skill qua fsafe.WriteAtomic, mỗi FlushFileBuff…'
scope:
  paths:
    - internal/**/*_test.go
    - internal/testutil/**
    - internal/fsafe/**
    - internal/store/**
evidence:
  - path: internal/fsafe/fsafe.go
    lines: "23"
    fingerprint: lines:19eb9fd6291211e3
  - path: internal/testutil/git.go
    lines: "69"
    fingerprint: lines:2b519db717e17e91
  - path: internal/store/store.go
    lines: "91"
    fingerprint: lines:4ff4522e0923b3ca
origin:
  kind: agent
  session: a54bf670-fcf1-4ac7-a2e3-3261c2759cd5
  commit: e531515a5809a95ea7fc53b1cc1bc795ab1c571c
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-02T03:05:58Z"
version: 1
created_at: "2026-12-02T03:02:59Z"
updated_at: "2026-12-02T03:05:58Z"
verified_at: "2026-12-02T03:05:58Z"
status_reason: người duyệt chấp nhận
---

Test E2E trên Windows chậm chủ yếu vì fsync: bint init ghi hàng chục tệp skill qua fsafe.WriteAtomic, mỗi FlushFileBuffers tốn hàng chục–hàng trăm ms (đo: 7,7 s trên 8,4 s của app.Init). testutil.Isolate đặt BINT_UNSAFE_NO_FSYNC=1 (fsafe.EnvNoSync) để bỏ fsync của WriteAtomic và đặt SQLite synchronous(OFF), tiến trình bint con thừa hưởng qua môi trường. Test gọi Init/bint mà không qua Isolate sẽ chậm lại; đừng thêm fsync mới mà không kiểm biến này. Biến chỉ dành cho test, không đặt cho người dùng.
