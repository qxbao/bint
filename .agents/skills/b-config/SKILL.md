---
name: b-config
description: Edit Bint configuration (.bint/config.yml, .bint/local.yml, bgraph.toml) on the user's behalf, then re-check with bint doctor. Use when the user asks to change, enable or disable a Bint setting (model, harness, role, limits, test command, verification, MCP, worktree, test selection; "đổi cấu hình bint", "bật/tắt thiết lập"), asks to configure Bint to fit the repo, or when bint doctor reports that configuration needs fixing.
---

# b-config — edit Bint configuration for the user

Request: $ARGUMENTS

The user does not want to open config files themselves: you find the right key, edit it, verify, and report each change in plain words. Done when `bint doctor`
has no `fail` item and no new `warn` caused by your change, and every key the user mentioned has its new value or a reason why not yet.

## Language

Reply to the user in their language (Vietnamese by default). Bint's output is Vietnamese: quote it verbatim (doctor check names, `cũ`/`thiếu`, `test (đề xuất)`).

## Step 1 — Identify the change

- The request names a specific setting ("use opus for the reviewer", "turn off fast path", "tests need -race"): find the matching key. The comments in
  `.bint/config.yml` explain each key; full docs are in Bint's `docs/configuration.md` if the repo has it. If a key is missing from the file (old template),
  `bint init --update` upgrades the template first (preview, then write).
- The request is "configure for this repo": **survey** before editing: `bint doctor --json`, `bint inspect --json` (language, manifests, suggested
  commands), `bint test affected` on a few recent commits (`--base <commit>~1`) to see the scope and the reasons for widening. Apply the **recipes** below
  for the symptoms actually seen, not the whole set.

## Step 2 — Choose the config layer

| Layer | When |
|---|---|
| `.bint/config.yml` | default: project settings, committed with the repo |
| `.bint/local.yml` | settings specific to this machine (iso profile, personal model, TUI ratio…), not committed; write only the keys to override |
| `<user config dir>/bint/config.yml` | the user says "for every repo" |
| `bgraph.toml` at the repo root | how Bint selects affected tests (bgraph); see the test-selection recipes |

## Step 3 — Edit

Edit minimally, keep comments and key order, correct YAML indentation. Bint rejects unknown keys (the whole repo's config load breaks), so use only
keys present in the template or docs.

These keys are **human confirmations**: write them when the user stated the value explicitly in the request; otherwise present a proposal with its rationale and wait for
their agreement in the conversation before writing:

- `eval.test_command`, `eval.setup_command` (Bint will run that command on the machine). A command Bint guessed and wrote to `suggested_test_command` /
  `suggested_setup_command` needs no asking.
- `security.*`; raising `limits.*`; shrinking `limits.protected_paths`; loosening `workflow.agent.permission_mode`.

## Step 4 — Verify

1. `bint doctor --json`: no `fail`; compared with before the edit, no new `warn`.
2. A key that affects test selection (`workflow.verify.*`, `bgraph.toml`): run `bint test affected --base <commit>~1` on the commit with the symptom and
   see the scope, test units and command are as expected.
3. The dynamic layer is on (`workflow.verify.dynamic: on` or `bgraph.toml [dynamic_layer]`) and you just changed the toolchain version, `GOFLAGS`, runner
   config or `[dynamic_layer]`: `bint test record --status`; an ecosystem showing `cũ`/`thiếu` (stale/missing) is re-recorded by the background pass at the next test selection,
   say so in the report. First-time enabling dynamic on a large repo: tell the user the first recording costs about a full test-suite run.
4. Changed a skill/harness/hook: `bint sync` (or `bint init --hooks`) to republish.

If verification fails, fix again or restore the old value; never leave the repo with broken config.

## Step 5 — Report

One line per key: file, `key: old → new`, reason. Include `git diff -- .bint/config.yml bgraph.toml` (local.yml is untracked: state its content).
List the keys awaiting the user's confirmation with their proposed values.

## Recipes by repo characteristic

| Symptom | Fix |
|---|---|
| `bint doctor` reports "cờ go test": the test command is `make …`/a script and Bint cannot read the flags | `workflow.verify.runner_args.go` = the flags of the test recipe (e.g. `["-count=1"]`); in a monorepo with different flags per module use `go@<module dir>` per module |
| A runner's tests need their own flags when run narrowly (timeout, serial, config) | `workflow.verify.runner_args.<runner>`, or `<runner>@<project dir>` when only one project needs it |
| Tests need environment variables or build flags when run (`CGO_ENABLED=0`, `-tags integration`, `pytest -m`) | `workflow.verify.runner_env.<runner>` / `runner_args.<runner>` (or `<runner>@<project>`). The dynamic layer uses exactly these values: after changing them old records expire, and `bint test record --status` reports `cũ` until the next recording pass |
| A monorepo with no root test command | The command `bint inspect` suggests (`test (đề xuất)`) for `eval.test_command`, or the root Makefile's `test` target; ask the user before writing |
| Third-party code copied straight into the repo drags foreign tests (ctest, dotnet…) into every selection | `bgraph.toml`: exclude that directory from the index (test-selection recipes) |
| A Dockerfile, Makefile, `.env` in a subdirectory turns every selection into `full` | `bgraph.toml`: widen by subtree (test-selection recipes) |
| Tooling-only files (`.agents/**`, skill scripts) widen the whole repo (`unreferenced_file`) | `bgraph.toml`: a `[[rule]]` with `affects = "none"` and `reason` |
| Changes under `.bint/**` cause redundant test runs | `workflow.verify.bint_config_full: false` |

## Test-selection recipes (`bgraph.toml`)

`bgraph.toml` sits at the repo root (write each `reason` in the user's language, Vietnamese by default); an unknown key or bad value turns the selection into `full` (reason `user_rule`), so re-check with
`bint test affected` after every edit. **Narrowing** entries (fewer tests run: `[index]`, `affects = "none"`, `nested_global_inputs =
"subtree"`) can miss affected tests: write a real `reason`, and state it in the report so the user can review. If `bint test affected` reports
`user_rule` right after adding `[index]` or `nested_global_inputs`, the installed Bint embeds an old bgraph: restore the old value and
tell the user Bint needs updating.

```toml
# Third-party code copied into the repo: not analyzed, no test units generated; imports from the repo's code into it are still followed.
[index]
exclude = ["voice/telephony/freeswitch/**", "voice/telephony/fusionpbx/**"]
reason = "upstream code copied into the repo; its tests run upstream, none here goes through it"

# Dockerfile, Makefile, .env, go.work, pnpm-workspace.yaml… under a subdirectory widen only to the project/subtree containing them instead of the whole suite.
# Files at the repo root, CI files and .gitmodules still run the whole suite.
[options]
nested_global_inputs = "subtree"

[[rule]]
paths = [".agents/**"]
affects = "none"
reason = "agent skill scripts, read by no build or test"

[[rule]]
paths = ["proto/**/*.proto"]
affects = ["server", "web"]
reason = "code generated from proto lives in server/ and web/"
```
