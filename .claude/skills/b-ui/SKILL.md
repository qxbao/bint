---
name: b-ui
description: Build, edit, redo or audit web UI (pages, app screens, dashboards, components; React, Vue, Svelte, HTML/CSS, Tailwind, shadcn) so it matches the project's design system, is accessible and carries no "made by AI" tells (purple gradient, glow, emoji as icons, ALL-CAPS labels, invented numbers). Use when creating or changing a user interface, when the user says the UI looks generic/AI-looking/"slop", or asks to polish, redesign, unslop ("làm lại giao diện", "giao diện trông như AI làm") or audit/review UI quality ("review giao diện").
---

# b-ui — a designed interface, not a generated one

Input: $ARGUMENTS

Model-generated UI fails in one pattern: defaults stand in for choices (purple gradient, equal cards, ALL-CAPS labels, marketing copy), the existing
design system is ignored, states and accessibility are missing. This skill keeps a checkable **floor** for every UI change and adds aesthetic
direction only when the task truly needs it.

Conflicts on aesthetic choices: **the user's words/the task text > the project's design system > this skill's guidance**. Floor **FAIL** is a gate, not a
ranking: a design system does not waive a FAIL; only the task text stating it explicitly (for example "keep the button as a div") keeps one, and keeping it
is recorded, not reported as passing ([floor.md](floor.md), section "Two tiers").

## Language

Reply to the user, and write the report and the design contract (labels and values, [direction.md](direction.md)), in the user's language (Vietnamese by default). Project UI text follows the project's own UI language
([copy.md](copy.md)). The output of `floor.sh` and Bint is Vietnamese: copy it verbatim. The Vietnamese strings quoted in this skill are what Bint prints or
what other skills name by exact text (the criterion "Giao diện qua sàn b-ui", the section "Ảnh chụp giao diện").

## Step 0 — Context first, taste second

Read before deciding anything (details: [design-system.md](design-system.md)):

1. `DESIGN.md`/`design.md` at the root: a locked system, beats every aesthetic suggestion of this skill.
2. `components.json` (shadcn): read it and the component directory; use the CLI only when the package is already in the project, never download from the network.
3. Tokens: Tailwind config / `@theme`, CSS variables on `:root`, theme provider; loaded fonts; icon library, motion library.
4. Existing components and the nearest well-made screen in the repo: copy its structure, spacing, naming.

Write one line: what system exists, what you will use. A project with no system: say so.

## Step 1 — Pick the mode

Pick **one**, by the real scope of the work (not by the length of the task text):

| Mode | When | What to do beyond the floor |
|---|---|---|
| **component** | one button, input, card, modal, menu… | all states (F14), use the system's components/variants; no contract, no direction |
| **in-system** | edit/add to an existing screen, new feature in an app that has a system | short contract ([direction.md](direction.md) section 1); keep the existing aesthetic direction |
| **new app screen** | new working screen (dashboard, settings, admin table, form) | contract + app-screen rules ([direction.md](direction.md) section 3) |
| **new page/identity** | landing, marketing page, product with no system yet | contract + 5-line direction + token plan, self-check "default?" before coding ([direction.md](direction.md) sections 2, 4) |
| **redo** | user says the UI looks AI/generic, asks to polish/redesign/unslop | audit the tells → grade severity → fix in passes ([direction.md](direction.md) section 5) |
| **audit** | asked to review/assess the UI, or the review step | read-only; [audit.md](audit.md) |

Most tasks in a running repo are **component** or **in-system**: do not invent a "world", "signature" or new palette for a settings screen.

## Step 2 — Design contract

Except in component and audit modes, write the contract using the template in [direction.md](direction.md) section 1 before coding (in the report or the plan).

## Step 3 — Build

- The system's components, variants and tokens first; hand-written markup only when the system has none (R16). Colors and fonts through tokens (R0).
- One focal point per screen: one thing carries color and care (the main chart, product image, the key number); quiet around it.
- Spacing on the project's scale; tighter inside a group than between groups; equal things get equal sizes.
- Real or plausible content; never invent numbers, testimonials, logos (F1). UI text follows [copy.md](copy.md).
- Motion only to explain a change (open, confirm, number change); `transform`/`opacity`; with a reduced-motion branch (F6, R17).
- Dark theme (if the project has one): via semantic tokens, no scattered manual `dark:`.

## Step 4 — Verify

1. Run the floor: `sh <skill dir>/scripts/floor.sh` (see [floor.md](floor.md)); confirm each candidate; fix every FAIL; fix each REFLEX or record the reason.
   Read the "read" rules. Re-run the script after fixing.
2. Run the **project's** lint, typecheck, relevant tests. Install no new tool just to verify.
3. Render only when something is already available: dev server, Storybook, the project's Playwright/Cypress, or the session's browser tool. View at ~375 and
   ~1280 px (plus dark theme if any); **at most 3 render passes** for the whole task. If you cannot render, say which parts were not checked by eye.
4. New page/identity and redo modes: **rename test** — swap the product name for another product in the same field; if the screen still fits, the direction
   is not specific enough: push further on copy, imagery and signature detail.

Budget: one combined scan, one fix batch, at most one confirming check. Do not loop on fixes to bring REFLEX to 0 when the reason to keep is real.

## Step 5 — Report

- The chosen mode and the context line (Step 0); the contract (Step 2) if any.
- Floor result in the "Recording results" format of [floor.md](floor.md): command, the real summary table, a verdict per candidate, rules not checked.
- Lint/typecheck/tests run and their results; whether rendering was done.
- Slots awaiting real content (images, numbers, testimonials) and their sizes.

## Under Bint

- **Inside a `bint run` step** (task text opens with a `<bint-task …>` block): spawn no sub-agents; the edit scope (`scope.allow`), the verify command and Bint's
  approval gates always beat this skill. Install no packages, open no browser unless the step already has one.
- Ticket has the criterion "Giao diện qua sàn b-ui": record `bint task criteria <id> <n> met --evidence "<result in the floor.md format>"` only when
  the script ran on the edited UI files, every FAIL was confirmed fixed (or kept per the task text, with the quote) and a re-run is clean; a FAIL that cannot be fixed within
  `scope.allow` gets `unmet` with a reason, do not widen the scope. If the script
  finds no UI file to scan (exit code 2), record exactly that.
- Bint screenshots the UI itself after b-feat (`workflow.ui_preview`: edited `.html` files, or an app that declares a `url`) at every configured width; horizontal
  overflow is a red verification, and the fix-round task text and b-review cite the image paths. When images exist, open them with Read instead of building your own browser.
- b-review step: grade by [audit.md](audit.md) section "Under b-review".
- When you apply a project knowledge entry (`[k:<id>]`), report it with `cite_knowledge`.
