# HobStack themes with layout — design

Date: 2026-12-07. Status: draft for approval.

## Intent

Today HobStack always looks the same: one palette, one layout (two-row top bar, board columns side by side, chat in a
closable drawer over the board). The just-added theme import (Settings > Interface > Theme, a JSON file with palette
colors) only changes colors.

The user wants themes to be **modular**: a theme changes how *everything* looks, including the layout, and the user can
**customize** each piece instead of taking a theme as a fixed whole. "If we make a theme, it should be customizable."

## Goals

- The app is split into **zones**, each with a few **built-in variants**. A theme picks a variant per zone; the user can
  override any zone in Settings, with or without a theme, and switch back to "From theme".
- A theme is a **folder** (or a .zip of it): `theme.json` for the simple settings, plus an optional `theme.css` and
  asset files (background image, fonts) for fine detail.
- Theme settings and the active theme are shared by the app window and the browser (server-side, not localStorage).
- Themes keep working across HobStack updates: they target a documented, stable contract (zone attributes, CSS
  variables, a list of hook classes), not arbitrary internals.
- HobStack ships three built-in themes: **Default** (today's look), **Neon night** (cyber anime, dark) and
  **Sakura** (light, pastel).

## Non-goals

- Themes that run JavaScript or replace components (approach C was rejected: a theme would be a program with access
  to agents, commands and files).
- A visual color editor / theme builder. Themes are made by editing files; HobStack imports, exports and previews them.
- Themes in the Gallery (a natural later step once the format is stable; not now).
- New content or a different logical order of pages (e.g. Needs you as its own screen). Variants rearrange and restyle
  what exists.
- Per-project themes.

## Anti-goals (failure even if it "works")

- A theme from someone else can load things from the internet, track the user, or break the app so it cannot be
  switched back. There must always be a way back to Default (Settings > Appearance is reachable in every variant, and
  `?theme=default` in the URL forces Default for that page load).
- Drag and drop, keyboard shortcuts, modals, the omnibox or any feature stops working in a non-default variant.
- The default look changes for users who never touch themes.

## Approaches

- **A. Folder theme with free CSS only.** Fast and fully flexible for the author, but only CSS authors can customize,
  and class names are not a contract, so themes break on updates.
- **B. Zones with built-in variants, chosen by the theme or in Settings.** Stable across updates, customizable with
  clicks; more work, and limited to the variants we build.
- **C. Themes that replace components with JavaScript.** Maximum freedom; a theme becomes code with full access. Rejected.

**Chosen: B + A** (user's pick, on recommendation). B is the modular, customizable base; A adds `theme.css` and assets on
top for detail.

## Zones and variants

The active variants are written as attributes on `<html>`, e.g.
`<html data-nav="side" data-board="list" data-chat="docked" data-card="large" data-density="airy" data-fx="glow stars">`.
All variant styling lives in a new `static/layouts.css`, selected by these attributes. The default values reproduce
today's look exactly (no CSS changes for default).

| Zone | Variants (first = today) | What changes |
|---|---|---|
| `nav` | `top` · `side` · `rail` | `top`: the two-row bar. `side`: row 1 (logo, project tabs, team, Start/Stop) becomes a left sidebar ~232 px with the tabs listed vertically with their names; row 2 stays as a single top bar. `rail`: the same sidebar collapsed to ~64 px, tabs as colored initials (like the recent-projects rail), names on hover. |
| `board` | `columns` · `list` · `grid` | `columns`: today. `list`: each column becomes a full-width section stacked vertically (header + cards as rows). `grid`: each column is a section and its cards wrap in a responsive grid of larger tiles. Needs you sits above the board in `list` / `grid`. |
| `chat` | `drawer` · `docked` · `floating` | `drawer`: today (overlays the board). `docked`: the panel is part of the layout on the right and the board shrinks beside it. `floating`: a window ~440×640 fixed bottom-right, over the content, with rounded corners and shadow. |
| `card` | `normal` · `compact` · `large` | Task card size: `compact` hides the secondary line and shrinks paddings; `large` bigger title, avatar and spacing. Same data as today (the board's task list has no description). |
| `density` | `normal` · `compact` · `airy` | Spacing scale through CSS variables, *only* on: the board (columns, cards, Needs you), the chat / drawer, the Projects and Memory tables, Settings rows and modals. Other pages keep fixed spacing (my call: limits the refactor and the regression risk). |
| `fx` (per effect) | none · `glow` · `stars` · `petals` · `scanlines` · `grain` | Decorative, pure CSS: glow on primary buttons, the working agent and focused fields; a slow starfield / falling petals / scanlines / film grain layer behind the content (pointer-events none). All animations off under `prefers-reduced-motion`. |

Rules for all variants:
- Under 1100 px of window width, `nav` and `chat` fall back to `top` / `drawer` (today's narrow behavior); `board`,
  `card`, `density`, `fx` still apply.
- `--topbar-h` stays the single source for sticky offsets: `top` 113px, `side` / `rail` 61px (only row 2). A new
  `--nav-w` (0 / 232px / 64px) is the left offset; `.page`, `.ws-main`, the settings / library / wizard side columns
  and the fixed panels (`.console`, full-screen map / canvas) use it. Modals and full-screen overlays keep covering
  everything.
- With `nav` = `side` or `rail`, the recent-projects rail is hidden (the tabs are already on the side).
- Drag and drop keeps working in every board variant: every column keeps its `.col[data-target]` wrapper and cards keep
  `closest(".col")`. The stage-reorder indicators become top/bottom lines in `list` / `grid`.
- In `docked`, opening / closing the chat resizes the board instead of covering it; the saved open/closed state
  ("hobstack-drawer") is unchanged.

## The theme format

A theme is a folder (imported as a folder or a .zip; a single `.json` file is still accepted for color-only themes,
so the color-only themes of the first version keep working):

```
neon-night/
  theme.json
  theme.css        (optional)
  bg.webp          (optional assets: png, jpg, webp, avif, gif, svg, woff2)
  orbitron.woff2
  preview.png      (optional, shown on the theme's card in Settings)
```

`theme.json`, schema 2 (schema 1 files are read as schema 2 with only `vars`):

```json
{
  "schema": 2,
  "name": "Neon night",
  "version": "1.0.0",
  "author": "HobStack",
  "colorScheme": "dark",
  "vars": { "--bg": "#0e0b1f", "--amber": "#ff3ea5", "...": "..." },
  "layout": { "nav": "side", "board": "grid", "chat": "docked", "card": "large", "density": "normal" },
  "fx": ["glow", "stars"],
  "fonts": [ { "family": "Orbitron", "file": "orbitron.woff2", "weight": "400 900", "use": "display" } ],
  "background": { "image": "bg.webp", "opacity": 0.25, "blur": 0, "fit": "cover" },
  "css": "theme.css",
  "preview": "preview.png"
}
```

- `vars`: the palette variables of today (`THEME_VARS`) plus new stable ones: `--sans`, `--display`, `--mono` (only
  font families declared in `fonts` or a fixed list of system stacks), `--radius`, `--radius-sm`, `--border-w`,
  `--shadow` (fixed presets: none / soft / deep), `--glow` (a color). Values are checked as today (colors, px lengths).
- `layout`: any subset of the zones; unknown zone or variant = import error with a readable message.
- `fonts.use`: `text` / `display` / `mono`; the font is declared with `@font-face` from the theme's own file.
- `background`: an image from the theme folder, drawn behind the page with the given opacity / blur.
- Limits: 50 files, 10 MB total, 2 MB per file, `theme.css` max 200 KB, name max 40.

## Safety of theme.css and assets

There is no CSP on the main page and adding one now could break existing features, so safety is enforced at import:
- `theme.css` is parsed and refused (with the line) if it contains `@import`, `url(...)` pointing anywhere but a file
  of the theme folder (relative path, no `..`, no scheme, no `//`), `expression(`, `behavior:`, `-moz-binding`, or
  `@font-face` sources outside the theme. This blocks loading anything from the network (no tracking, no exfiltration
  through attribute selectors + url()).
- SVG assets are only used through CSS / `<img>` (no script runs there).
- Theme files are served by a dedicated handler `GET /themes/{slug}/{file}` from `<data>/themes/<slug>/` through
  `os.OpenRoot`, only the listed extensions, correct MIME, `nosniff`.
- `theme.css` is loaded *after* `app.css` and `layouts.css`, so it can override anything; that is intended. The stable
  contract (below) is what we promise not to break; anything else in a theme.css may break on an update, and the
  theme's card says "Uses custom CSS".

## The stable contract (documented in docs/themes.md)

- The `<html>` attributes `data-nav`, `data-board`, `data-chat`, `data-card`, `data-density`, `data-fx`, `data-theme`.
- The CSS variables listed above.
- A list of hook classes we keep stable: `.topbar`, `.tb-row1`, `.tb-row2`, `.ws`, `.ws-main`, `.console`, `.board`,
  `.col`, `.col-head`, `.task`, `.task-title`, `.needs-you`, `.modal`, `.btn`, `.btn.primary`, `.card`, `.page`,
  `.chat`, `.msg` (exact list settled in the plan from the current CSS).

## Storage and API

- Themes live in `<data>/themes/<slug>/` (imported) and in the embedded static files (built-in: `static/themes/<slug>/`,
  read-only, cannot be removed).
- The active theme and the user's overrides go in `app.json` (appprefs): `theme` (slug, "" = default) and
  `appearance` `{nav?, board?, chat?, card?, density?, fx?}` where a missing key = "from theme".
- API: `GET /api/themes` (built-in + imported, with the parsed theme.json, `customCss` flag, preview URL),
  `POST /api/themes` (multipart: a .zip, a folder's files, or a .json; returns 400 with the readable error),
  `DELETE /api/themes/{slug}`, `GET /api/themes/{slug}/export` (zip), `GET /api/appearance`,
  `PUT /api/appearance {theme?, overrides?}`. Importing a theme whose slug exists replaces it (confirm in the UI).
- On first start after this change, the localStorage themes from the first version (`hobstack-themes`) are uploaded
  once as color-only themes and the localStorage keys are removed; the active one stays active.
- The page applies the appearance as early as possible (an inline bootstrap in index.html reads a small cached copy
  from localStorage to avoid a flash of the default look, then app.js fetches `/api/appearance`). Syncing between the
  window and browser tabs (my call: no new app-wide stream): the project SSE stream gets an `appearance` event, and
  every page refetches `/api/appearance` on focus / visibilitychange.
- `appearance.fx` is a map effect -> true/false; a missing effect = from theme (my call, matches the per-effect toggles).
- **Go is the only validator** of theme.json, theme.css and assets (the import is server-side; tests in Go are the
  source of truth). theme-logic.js only merges theme + overrides into the active attributes (tested in node) and shows
  the server's error message.
- `?theme=default` (my call): for that page load ignores the theme *and* all overrides and skips the localStorage
  cache, writes nothing, and shows a bar "Showing the default look · Reset appearance to Default" whose button writes
  theme "" and clears overrides.
- Migration of the first version's localStorage themes (my call): whichever window / tab loads first uploads its
  list; it sets the active theme only while the server has theme "" and no overrides. A theme whose slug matches a
  built-in (e.g. Neon night) is not uploaded; if it was the active one, the built-in becomes active.

## Settings > Appearance

A new Settings section **Appearance** (the Theme row leaves Interface):
- **Themes**: cards with the preview image (or palette swatches), name, author, "Uses custom CSS" label, Built-in
  label; click = apply at once. Import theme… (folder, .zip or .json), Export, Remove (imported only).
- **Layout**: one row per zone with the variants as segmented buttons and a "From theme" choice (shows which variant
  the theme picks); a small schematic icon per variant so the user sees what they pick.
- **Effects**: toggles per effect (+ "From theme").
- **Reset to theme** clears all overrides.
- Every change applies live; nothing needs Save.

## Built-in themes

- **Default**: today's palette and layout (top, columns, drawer, normal, normal, no fx).
- **Neon night**: the palette of the first version's Neon night, nav `side`, board `grid`, chat `docked`, card `large`, fx `glow
  stars`, a display font for headings, a dark night-city background at low opacity, a theme.css with neon borders.
- **Sakura**: light palette (cream, sakura pink, lavender), nav `rail`, board `list`, chat `floating`, density `airy`,
  fx `petals`, rounder corners.

Fonts and images bundled with built-in themes must have a license that allows redistribution (OFL fonts; background
images we make ourselves as SVG/CSS gradients — no copied anime art).

## Left to the builder

- Exact pixel values, the schematic icons, the effect animations, the exact hook-class list.
- How the CSS checker parses theme.css (a small tokenizer is enough; a full CSS parser is not needed).
- How the inline bootstrap caches the appearance.

## Testing

- Pure logic tested with node (theme-logic: parse/validate schema 1 and 2, appearance merge theme + overrides) and Go
  (zip/folder import, limits, the theme.css checker with accept/refuse cases, the handler only serving theme files).
- Every variant combination checked with Chrome headless screenshots on the main pages (Projects, project board with
  drawer open, task modal, Settings, Library, wizard, map full screen), including drag and drop on the board in each
  board variant and the 1100 px fallback.
