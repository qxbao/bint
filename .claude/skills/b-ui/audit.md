# UI audit

Read-only: record findings, do not fix. Used for **audit** mode and the review step.

## Procedure

1. Fix the scope: the files/screens the audit was asked for, or the task's diff.
2. Run `sh <skill dir>/scripts/floor.sh <file…>`; confirm each candidate in context (drop false positives, and say they are false positives).
3. Read the "read" rules of [floor.md](floor.md); render if the project/session already has the tooling (at most 3 passes), otherwise record what was not checked.
4. Score 5 dimensions, each 0–4, with the most important finding of that dimension.

| Dimension | 0 | 2 | 4 |
|---|---|---|---|
| Accessibility (F2–F6, F9, F10, F12, F13) | fails WCAG A (unusable by keyboard, labels missing throughout) | effort made, big holes remain | meets WCAG AA, near AAA |
| Performance (R17, R9, images, re-render) | animates layout, heavy unoptimized images throughout | partly optimized | light, cheap motion, right-sized images |
| Theming (R0, dark theme, F10 in dark theme) | literals everywhere | tokens exist, used unevenly | full tokens, dark theme correct |
| Responsive (F11, F12, F15) | desktop only | usable on mobile, rough edges | fluid at every width, correct touch targets |
| Design integrity (R1–R16, R18, F1, F14, system use) | drifts from the system, systematic AI tells | a few confirmed defects | consistent, deliberate, specific to the product |

Total /20: 18–20 excellent (polish only) · 14–17 good · 10–13 fair (needs substantial work) · 6–9 poor · 0–5 critical.

A dimension lacking evidence (not rendered, runtime colors unknown) scores `?`, not 0 or 4; the total sums only scored dimensions (for example 11/16).
A static scan is not enough to give Accessibility a 4: "meets WCAG AA" needs contrast computed and a render.

## Report

Write the report in the user's language (Vietnamese by default); translate the gate and band labels below the same way.

- First line is the gate: `Floor: pass` | `fail (n FAIL)` | `insufficient evidence (rules …)`. While any P0/P1 remains, use no "good"/"excellent" band label,
  however high the total: the score is a diagnosis, not an acceptance.
- Integrity conclusion: does the UI express one consistent system specific to this product; cite confirmed evidence.
- Score table of the 5 dimensions + total + band.
- Findings by severity, each with location (`file:line`), dimension, user impact, violated standard (WCAG…), fix:
  - **P0** blocks the user's task · **P1** WCAG AA violation or significantly hard to use · **P2** annoying, has a workaround · **P3** polish.
- Few P3: a long list of nitpicks buries the important defects. Also note what is done well and should stay.
- Systemic problems ("literal colors in 15 components") merge into one item, not repeated per place.

## Under b-review

The ticket has the criterion "Giao diện qua sàn b-ui" (or the diff touches user-visible UI):

- Re-run `floor.sh` on the diff's UI files and compare with the evidence b-feat recorded on the criterion. Evidence that does not match the real output (records FAIL 0 but
  the script still has unexplained FAIL candidates) is a finding on axis **[Spec]**, tied to that criterion.
- A FAIL recorded as kept per the task text ("giữ theo đề bài"): match the quote against the task text; if the task text does not say that, treat it as a FAIL still in the diff.
- A confirmed FAIL still in the diff: `bug` on axis [Spec], severity by impact (P0/P1 → `high`, P2 → `medium`), `repro` is the `file:line` of the defect
  or the command `sh …/floor.sh <file>` that shows it.
- A REFLEX with no reason, a rubric score, aesthetic taste: `suggestion` on axis **[Standards]**, severity `low`. Do not open a fix round over taste; do not
  raise severity because of a low rubric score.
- The task text has a section "Ảnh chụp giao diện" (Bint screenshots after b-feat): open each image with Read. A visible rendering defect (overlapping or clipped text,
  elements on top of each other, broken layout, the primary button not visible on the first screen) is a `bug` [Spec], `repro` is the causing `file:line` plus the image path; "AI-made" tells
  seen in the image remain only a `suggestion` `low`.
- Do not demand a render or tooling the project lacks; what could not be checked is a note, not a defect.
