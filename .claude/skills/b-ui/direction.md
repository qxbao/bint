# Contract, design direction and per-screen-type rules

Loaded by the mode chosen in SKILL.md Step 1. Each section is independent; do not read sections outside your mode.

The numbers and choices in sections 3 and 4 are defaults when the design system and the task text are silent, not laws: the project's system, the audience (children,
touch screens, older users) and F12 beat them.

## 1. Design contract (every mode except component and audit)

4–6 lines, written before coding, in the user's language (labels and values; the English labels below are a template):

```
Job: <who this screen helps do what, one sentence>
Primary action: <one action; secondary action if any>
States: <empty | loading | error | no permission | long/much data — whichever apply, and what is shown>
Responsive: <how 375px stacks, what condenses, what hides behind a menu>
Avoid: <REFLEX actively avoided on this screen, e.g. R7 equal-card grid, R13 template hero>
```

With a reference image/screen (supplied by the user, or a good screen already in the repo) take its **structure and proportions**, rebuild with this product's
components, tokens and content; do not copy the brand or layout verbatim.

## 2. 5-line direction (new page/identity only, heavy redo)

Derive from what the product does and for whom, not from trends:

- **Product**: what it does, for whom, one plain sentence.
- **Personality**: 2–3 concrete words ("calm, precise, slightly warm"). Banned: clean, modern, sleek, minimal, premium — they describe every template.
- **World**: the place or material the product belongs to (a notes app is near paper and ink; a monitoring tool is near gauges and night shifts). It decides
  the tint of the neutrals, the accent and the illustrations.
- **Moment**: 1–2 places where the screen is rich in color and detail, chosen from what the product displays (main chart, an object built in code, a real photo).
- **Signature**: one small detail only this product has, used consistently (a live status dot for a monitoring tool, a keycap for a dev tool).

A product with a real brand (logo, color, font that is not "slop"): keep it and build the direction around it. Purple–blue gradient, sparkle, glow do not count
as a brand unless the user says so.

## 3. App screens (dashboard, settings, admin table, form, tool)

- Background, surface, border, text use the neutral scale; color lives in the content (charts, status, key numbers). A background tilted orange/brown/blue is too much.
- Three text roles: primary, secondary, muted. One accent per frame, used sparingly: primary action, selected item, the most important number.
- Real-app proportions: the frame fills the viewport, sidebar ~240–280px, content flexes (usually capped at ~1440–1600px), page length follows content. Do not squeeze
  an app into a narrow centered column.
- Density: nav and tables are the densest part (rows ~32–36px); cards 20–24px padding; page margin 24–32px.
- A metric card is a number: label, big figure, change with its comparison ("+12% vs last month"). Do not stuff in sparklines or decorative icons to fill space.
- Charts have hierarchy: one main chart, largest; other data smaller and of a different kind (ranked list, short table). One accent per
  chart; several hues only when series must be told apart. Chart type follows data: trend → line, comparison → bars, share → one stacked bar.
- Numbers use `tabular-nums` and one format across the screen.
- No generated image/hero for app screens; the moment comes from the product itself (a well-made chart, real data, live status).
- A grid with rhythm: 3–4 small metric cards above one wide chart, or a wide chart beside a narrow list; avoid a row of equal cards with the same content.

## 4. Pages (landing, marketing) and the token plan

Do two passes before coding:

1. **Compact token plan**: 4–6 named colors with hex; fonts and roles (one family, or two clearly different); the layout idea in one sentence + an ASCII sketch
   (how it aligns left/center); 2–3 principles specific to this page.
2. **"Default?" check**: for each part, ask whether a similar prompt would produce exactly this; if so, change that part and record what changed and why. Check especially
   against the R12 and R13 clusters of floor.md.

Then build:

- The hero opens with the most characteristic thing of the topic (a real photo, the running product, a number as the pitch). Heading, one sentence and the primary
  action fully visible at 1280×800 without scrolling. Long headings left-aligned; centered only for 1–2 short lines.
- One primary action, at most one secondary. Quiet nav: logo, the existing links, one button.
- Lines < 80 characters; body text ≥ 16px; sizes from a scale; build hierarchy with size and color rather than weight.
- Bold in one place, disciplined elsewhere; drop decoration that does not serve the brief ("look in the mirror, take one thing off").
- A bounded, centered container: on a 1920px screen the margins widen, line length and grid do not stretch.
- The page uses the user's existing copy; missing images/real numbers get a correctly sized empty slot, not invention.

## 5. Redo (polish, redesign, unslop)

1. **Look**: find the files that build the screen; if you can render, capture it to judge what the user sees, not only the code.
2. **Audit**: run `scripts/floor.sh` on those files and read the "read" rules; list each tell on one line with its location.
3. **Grade severity** honestly:
   - **Heavy** (many tells across color, type, icons, copy): write the 5-line direction (section 2), then fix in full passes.
   - **Light** (the screen was designed, a few tells remain): fix only what the audit found; keep palette, fonts, layout, brand direction. Bigger ideas
     go in the report as proposals.
   - **None**: say so plainly; propose at most 2–3 refinements with concrete values, do them only if the user agrees. Do not change a good screen just to be different.
4. **Ask before fixing** when interactive: give the user the audit + direction and wait, unless they already said go ahead. Inside a `bint run` step you cannot
   ask: work to the graded severity and record the chosen direction in the report.
5. **Fix in passes, finish one pass across the whole screen before the next**: spacing → color → icons → copy → typography → layout → details
   (radius, states) → imagery → motion. Spacing first because once the rhythm changes everything else reads differently; copy before typography and layout because
   heading length decides its size and place; imagery and motion last because they must suit a screen that already works without them.
6. Keep the product intact: name, features, content, section order. Do not replace removed decoration with new decoration (glass, grain, neon, bento).
