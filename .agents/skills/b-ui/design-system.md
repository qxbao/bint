# Reading the project's design system

Goal: use what the project already has before creating anything new. Read-only; install or initialize nothing (unless the task text asks).

## Signals, in order

1. **`DESIGN.md` / `design.md` at the root** (Google Stitch format, still alpha): YAML tokens in the front matter or a ```yaml block (color,
   typography, spacing, radius, components) are the canonical values; the prose explains usage. With this file the system is locked: color, font, radius
   come from it, not re-chosen. If DESIGN.md contradicts the code, follow the running code and note the mismatch in the report.
2. **`components.json`** (shadcn/ui): read it and the component directory directly. Take: framework, Tailwind version, aliases, base (`radix` /
   `base`), icon library, installed components. If the `shadcn` package is already in the project (`node_modules/.bin/shadcn`) you may run
   `npx --no shadcn info --json` (`--no`: do not download packages from the network). Never run `shadcn@latest` or `dlx`: that downloads and runs outside code.
3. **Tokens**: Tailwind (`tailwind.config.*`, or `@theme` in CSS with Tailwind v4), CSS variables on `:root`/`[data-theme]`/`.dark`, theme
   provider (MUI, Chakra, Mantine, styled-components `ThemeProvider`, vanilla-extract). Record: semantic color scale, spacing scale, radius,
   fonts.
4. **Fonts and icons**: where fonts load (`next/font`, `<link>`, `@font-face`); the one icon set (lucide, heroicons, phosphor…). Use exactly that set.
5. **Reference screen**: the nearest well-made screen; copy its structure, spacing, component split.

## Rules when the project uses shadcn/ui

- Look for an existing component in the component directory before writing your own markup. Add components via the CLI (downloads the registry from the network) only when the user
  asks, outside a `bint run` step; inside a `bint run` step use installed components, and record any missing one in the report.
- Existing variants (`variant`, `size`) before custom styling; `className` for layout, not to override a component's color or typography.
- Semantic colors (`bg-primary`, `text-muted-foreground`), not `bg-blue-500`; no manual `dark:` for color.
- `flex` + `gap-*` instead of `space-x-*`/`space-y-*`; `size-*` when width = height; `cn()` for conditional classes.
- Overlays (`Dialog`, `Sheet`, `Drawer`) always have a title (`DialogTitle`…, may be `className="sr-only"`). Items sit inside their Group
  (`SelectItem` in `SelectGroup`…). `Avatar` has `AvatarFallback`.
- Forms use `Field`/`FieldGroup` if the shadcn version has them; errors via `data-invalid` on Field and `aria-invalid` on the control.
- Callout → `Alert`, empty → `Empty`, rule line → `Separator`, loading shell → `Skeleton`, label → `Badge`.

## When the project has no system

Do not build a whole design system. Define just enough in one place (CSS variables on `:root` or the Tailwind theme): 4–6 semantic colors (background, surface,
primary text, secondary text, border, accent), a 4px spacing scale, 2–3 radii, one font family (add one for headings if the direction needs it). Later screens
reuse those tokens. If the user wants to keep the system for later sessions, propose writing a `DESIGN.md` (YAML tokens + a few lines on usage); do not create it
unasked.
