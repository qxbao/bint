---
schema: 1
id: 01M8J0ND3WH0GXCKFW77ANDSE1
type: warning
status: verified
title: 'omp: đừng giới hạn công cụ bằng --tools (tắt MCP); công cụ MCP gọi qua bash vẫn phát tool_call riêng'
scope:
  paths:
    - internal/harness/omp/**
    - internal/eval/omp_agent*
evidence:
  - path: internal/eval/omp_agent.go
    lines: 22-25
    fingerprint: lines:93bb0aaf9e510dde
  - path: internal/harness/omp/omp.go
    lines: 42-45
    fingerprint: lines:9bef79e31f165e50
origin:
  kind: agent
  session: 58dada11-8576-4136-9a63-9dd3e1b54596
  commit: f75583932c8c39516eaea0a30717af37d38f575a
author: orca <dquanbao@gmail.com>
reviewed_by: orca <dquanbao@gmail.com>
reviewed_at: "2026-11-28T22:11:07Z"
version: 1
created_at: "2026-11-28T21:23:31Z"
updated_at: "2026-11-28T22:11:07Z"
verified_at: "2026-11-28T22:11:07Z"
status_reason: người duyệt chấp nhận
---

omp 19.2.1: truyền --tools làm omp không khởi động MCP (tài liệu mcp-runtime-lifecycle: MCP chỉ chạy khi tên công cụ không bị giới hạn), nên bước chỉ đọc/NoSubagents chặn bằng lớp --config tạm đặt tools.approval.<công cụ>: deny. Công cụ MCP tên mcp__<server>_<tool> (một gạch dưới) và model thường gọi chúng như lệnh trong bash (mcp__bint_context_for_task -j '{...}'); extension vẫn nhận tool_call/tool_result riêng với toolName mcp__bint_..., nên Classify không cần tách lệnh bash. Đã đo bằng lượt chạy thật (hook trace).
