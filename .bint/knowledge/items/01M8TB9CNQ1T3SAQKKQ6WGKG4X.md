---
schema: 1
id: 01M8TB9CNQ1T3SAQKKQ6WGKG4X
type: warning
status: verified
title: testutil.RunTests gộp các test top-level đã đo dưới 2 s (số đo lần trước ở BINT_TEST_DURATIONS_DIR hoặc %TEMP%/bint-tes…
scope:
  paths:
    - internal/**/*_test.go
    - internal/testutil/**
evidence:
  - path: internal/testutil/shard.go
    lines: "361"
    fingerprint: lines:151fa7adafd9a490
  - path: internal/testutil/shard.go
    lines: "124"
    fingerprint: lines:b7e1939f09e47795
origin:
  kind: agent
  session: a54bf670-fcf1-4ac7-a2e3-3261c2759cd5
  commit: e531515a5809a95ea7fc53b1cc1bc795ab1c571c
author: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_by: Dương Quân Bảo <dquanbao@gmail.com>
reviewed_at: "2026-12-02T03:06:01Z"
version: 1
created_at: "2026-12-02T03:03:07Z"
updated_at: "2026-12-02T03:06:01Z"
verified_at: "2026-12-02T03:06:01Z"
status_reason: người duyệt chấp nhận
---

testutil.RunTests gộp các test top-level đã đo dưới 2 s (số đo lần trước ở BINT_TEST_DURATIONS_DIR hoặc %TEMP%/bint-test-durations; CI giữ qua actions/cache) vào chung một tiến trình con, mỗi mẻ tối đa ~4 s. Test không được dựa vào việc có tiến trình riêng: trạng thái toàn cục (biến gói, sync.Once, cache LookPath, os.Chdir) phải dọn qua t.Cleanup/t.Setenv, như khi chạy BINT_TEST_PROCS=1. Test qua lần đầu nhưng hỏng từ lần thứ hai thường là do gộp mẻ; tái hiện bằng BINT_TEST_PROCS=1 hoặc -run '^(TestA|TestB)$'. Tiến trình con của mẻ tự thoát khi tiến trình cha chết (BINT_TEST_SHARD_PARENT).
