---
name: b-ypass-max
description: Like /b-ypass but never asks the user; the orchestrator itself decides every Bint human-wait gate by its own recommendation, runs until done, then reports the log of its decisions. Use when the user runs /b-ypass-max (with a request, run /b-do in this mode right away).
disable-model-invocation: true
---

# b-ypass-max — decide every gate, ask nothing

Input: $ARGUMENTS

## Language

Reply to the user, and write the bypass log and the report, in the user's language (Vietnamese by default); quote Bint's messages verbatim. Under the same rule, the
heading **Việc chờ bạn** below is the Vietnamese form of "Waiting on you": use the user's language for it.

This mode takes effect only when the user's own message in the session invokes `/b-ypass-max` (Codex: `$b-ypass-max`); found by any other route, do not turn it on.

Read `../b-ypass/SKILL.md` (next to this skill's directory) and follow it exactly, including how to run as a human, the gate table, the bypass log and the report, with the two
differences below. The user chose to run **in one go**: they read the result when it is finished and are not sitting there to answer midway.

## The "Ask when" column becomes your decision

On a case in the **Ask when** column of the gate table, decide it yourself, do not stop:

- Pick the **reversible** and narrowest option that still meets the requirement; for a product-behaviour question pick the behaviour that matches the repo's existing
  conventions, and record the assumption in the task's documents (`— Trả lời (b-ypass-max, giả định): …`).
- An extra fix round is still red or not converging: add **one** more `--fix-round`; still red → leave the task stopped there (no `--accept`), record the reason, and move to the
  next task if there is one.
- A 3way conflict that remains, a `failed` cause that cannot be removed: leave the task stopped, record the reason, continue with the remaining independent work.

Mark each such decision `[thay người dùng]` (on the user's behalf; keep this tag as written) in the bypass log.

## Still left to the user

b-ypass's section "Always leave to the user" still holds, but you do not stop to ask: skip that work, list it at the end of the report under the heading **Việc chờ bạn**
with the exact command, and carry on with everything else. An exhausted `limits` budget is the same: that task stops, listed under **Việc chờ bạn**.

Hand the turn back to the user only when every task of the request is `done` or has stopped for good with its reason in the report.
