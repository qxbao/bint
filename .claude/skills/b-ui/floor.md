# UI floor

Check the **UI files you created or edited** in the task, not the whole repo. Registry-generated components you did not change (for example shadcn's
`components/ui/*`) and existing code you did not touch do not count, unless the task is an audit.

Two tiers:

- **FAIL**: accessibility, honesty or broken-layout defects. A confirmed candidate has exactly three exits: **fix**; **keep per the task text** when the task text
  says so explicitly (record `F3 giữ theo đề bài: «quote»`; it does not count as passing); or **not met** with a reason when it cannot be fixed within scope
  (under Bint: criterion `unmet`, the human decides). A design system does not waive a FAIL: if the system's tokens fail F10, fix the tokens when the file is in
  scope, otherwise report not met with the color pair and ratio.
- **REFLEX**: defaults models fall into that make UI look "AI-made". Fix, or keep with **one concrete reason line** in the report
  (the task text asked for it, the project's design system prescribes it, real content needs it). "Looks fine" is not a reason.

## Scan

```sh
sh <skill dir>/scripts/floor.sh            # UI files changed vs HEAD, including new untracked files
sh <skill dir>/scripts/floor.sh <file>…    # specified files
```

`<skill dir>` is `.claude/skills/b-ui` or `.agents/skills/b-ui` (write the path with `/`, even on Windows). The script needs only
`sh`, `grep`, `git`; it prints candidates per rule, then a summary table (its output is Vietnamese: copy it verbatim). **A candidate is not yet a defect**: open each line, confirm in context. If the project has
a11y lint (`eslint-plugin-jsx-a11y`, `eslint-plugin-vuejs-accessibility`, `@angular-eslint/template`, axe in tests) run it too; it is
more accurate than regex. Rules marked "read" cannot be scanned by regex: read the edited parts yourself.

## FAIL

| # | Rule | How to check |
|---|---|---|
| F1 | Invent no figures, testimonials, customer logos, user counts, rankings. Every number and quote in new text has a source in the task text or the project; otherwise leave a correctly sized slot and say so in the report. Sample data in an app screen (table, chart) is allowed when plausible and clearly sample | scan + read |
| F2 | Interactive elements are visible on keyboard focus. Remove `outline` only if the same element has a `:focus-visible`/`focus-visible:` style instead. Components of the system (shadcn/Radix Button, Input…) already have it | scan |
| F3 | Clickable things are `<button>`/`<a>` or the system's button component, not a `div`/`span` with `onClick` | scan |
| F4 | Content images have a descriptive `alt`, decorative images `alt=""`; icon-only buttons have `aria-label` or `sr-only` text | scan (F4 images, F4b icon buttons) |
| F5 | An input has a label bound to it (`<label for>`, wrapping `label`, `aria-label`, or the system's Field component). A placeholder is not a label | scan + read |
| F6 | Auto-running motion has a reduced-motion branch: `@media (prefers-reduced-motion: reduce)` (local, or global in the root CSS), Tailwind `motion-reduce:`/`motion-safe:`, framer-motion `useReducedMotion`/`MotionConfig`. That branch keeps state feedback (color change, fade), not a blanket `0.01ms` switch-off of everything | scan + read root CSS |
| F9 | Overlays (dialog, sheet, drawer, popover with content) have an accessible name: the component's title (`DialogTitle`…, may be `sr-only`) or `aria-labelledby`/`aria-label` | read |
| F10 | Text has enough contrast: 4.5:1 normal text, 3:1 large text (≥ 24px, or ≥ 18.66px bold), meaningful control borders and icons. Compute from the color pair when values are known (tokens, literals), dark theme too if the project has one; if unknowable, record "F10 not checked" | read / render |
| F11 | No horizontal overflow at 375px: no large fixed width without a breakpoint, no `100vw` for content blocks, no `overflow-x: hidden` to hide overflow (use `clip` at the root if truly needed); image-bearing grids use `minmax(0, 1fr)`, large headings have `overflow-wrap: break-word` and `min-width: 0` in flex/grid | scan + read |
| F12 | Minimum touch target 24×24px (WCAG 2.5.8), 44×44px preferred for primary controls on mobile; small icons get a larger hit area via padding | read |
| F13 | Color is never the only signal: errors, status, chart series have text, icon or shape as well | read |
| F14 | Required states are present when the element has them: hover, focus, active, disabled for controls; empty, loading, error for data blocks | read |
| F15 | A page that declares `dir="rtl"` (or must support RTL): use logical properties (`margin-inline-start`, `ps-*`/`pe-*`, `start-*`/`end-*`, `text-start`), flip directional icons. Does not apply to LTR-only pages | read |

## REFLEX — "AI-made UI" tells

These defaults appear whatever the product is. Valid when the task text or the project's system chose them; invalid when they are merely habit.

| # | Tell | How to check |
|---|---|---|
| R0 | Literal colors (`#hex`, `rgb()`, `bg-[#…]`) or a raw palette (`bg-blue-500`) while the project has semantic tokens (`bg-primary`, `var(--…)`); manual `dark:` overrides instead of tokens. SVG `currentColor` and token declarations in CSS do not count | scan |
| R1 | Color-shift gradient (purple/indigo → blue/pink) on background, buttons, text; gradient text | scan |
| R2 | Glow, colored shadow, blurry color smears (blob, orb) behind content | scan |
| R3 | Letter-spaced ALL-CAPS label (eyebrow) above a heading; ALL-CAPS labels, table headers, nav | scan |
| R4 | One word in a heading italicized, recolored or gradient "for emphasis" | read |
| R5 | Meta strings joined with ` · `, labels like `WORD — fragment`, `→` stuck to link/button text | scan |
| R6 | `01 / 02 / 03` numbering when the content is not a sequence | scan |
| R7 | Card inside card for no reason; content cut into a grid of equal cards with the same radius and soft shadow | read |
| R8 | One radius for every level; inner radius not following the outer (inner = outer − padding, minimum 4px) | read |
| R9 | Decorative motion: `animate-pulse`/`ping` on something not "live", fade-slide-up on every section, `hover:scale` on cards, `transition-all` in new code | scan |
| R10 | Odd values off the project's spacing scale (default 4px grid): `mt-[13px]`, `py-[11px]`; `space-x-*`/`space-y-*` when the system uses `flex gap-*` | scan |
| R11 | A default font nobody chose (Inter, Roboto, system) for a screen with its own direction; display and body not given distinct roles | read |
| R12 | "AI" palette clusters: cream background near `#F4F1EA` + serif + terracotta accent near `#D97757`; near-black background + one neon accent; purple/indigo everywhere | read |
| R13 | Template hero: big number + small label + stat strip + gradient; everything centered and stacked; more than one primary and one secondary action | read |
| R14 | Marketing/decorative text ([copy.md](copy.md)): seamless, unlock, supercharge, "AI-powered", "Welcome back! 👋", exclamation marks, `New ✨`/`PRO` badge, `Lorem ipsum` | scan |
| R15 | Placeholders instead of real content: random images (`picsum`, `source.unsplash`), "Feature 1/2/3" | scan |
| R16 | Hand-built markup where the system already has a component (callout → Alert, empty → Empty, rule → Separator, loading shell → Skeleton, label → Badge) | read |
| R17 | Animating layout properties (`width`, `height`, `top`, `left`, `margin`, `padding`) instead of `transform`, `opacity`, color: janky and costly. Exception: height driven by a library variable (`--radix-accordion-content-height`, collapsible) | scan |
| R18 | Emoji as icons or decoration on labels, buttons, headings. User-entered content, and emoji that are part of the product's real identity, do not count; an emoji-only button still needs an accessible name (F4) | scan |

The old F7, F8 became R17, R18: they are not accessibility, honesty or layout defects.

## Recording results

The report, and the criterion's `--evidence` under Bint, record **the command run and the script's real summary table**, then a verdict per candidate (write the verdicts in the user's language; `giữ theo đề bài` stays as written):

```
sh .claude/skills/b-ui/scripts/floor.sh → 3 tệp; F2 1, F4 1, R5 2, còn lại 0
F2 src/Nav.tsx:14 đã sửa (thêm focus-visible:ring-2); F4 src/Hero.tsx:8 đã sửa (alt mô tả)
R5 giữ src/Breadcrumb.tsx:12, 20: breadcrumb của hệ thiết kế dùng " · " (src/components/Breadcrumb.tsx:5)
F3 giữ theo đề bài src/Legacy.tsx:30: «giữ nguyên widget cũ, không đổi markup»
Đọc: F9 F12–F14 đạt; F10 chưa kiểm (màu nút đến từ theme ngoài, không render được); F15 không áp (trang LTR)
Chạy lại sau sửa: FAIL 0
```

Never write "FAIL 0" for a rule that did not run: say which rules were not checked and why. Copy the summary table from the real output; the reviewer re-runs the same command.
