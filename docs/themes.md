# HobStack themes

A theme changes how HobStack looks: the colors, the fonts, a background picture, the layout of the main zones
(navigation, board, chat, cards, spacing) and, if needed, a stylesheet of its own (where any decoration lives).
Themes are picked in **Settings > Appearance**. The same section imports, exports and removes them, and lets you
override any layout zone of the active theme.

HobStack ships three built-in themes that cannot be removed or replaced: **Default**, **Neon night** and **Sakura**.
Their files are in `internal/web/static/themes/<slug>/` and are a good starting point for your own. Neon night is a
sidebar (`nav` `side`) with the name beside the logo and the main menu at its bottom (`brand` `name`, `menu` `side`);
Sakura is a rail with the main menu as icons at its bottom (`nav` `rail`, `menu` `side`).

## Making a theme

1. In Settings > Appearance, click **Export** on the built-in theme closest to what you want (Neon night has every
   part: palette, font, background and a theme.css with glow and stars). You get a zip.
2. Unzip it, change `name` in `theme.json` (a built-in name is refused) and edit what you like.
3. Drag the folder onto Settings > Appearance, or zip it and pick the zip with **Import theme…**. HobStack tells by
   itself what it got: a `.zip`, a single `.json` or the files of a theme's folder (the picker chooses files, so for
   a folder select all the files inside it, or drag the folder itself). Importing a theme with the same name again
   replaces it after a confirmation, and the open pages pick up the new files at once.

A theme that only sets colors can also be a single `.json` file, imported the same way.

A theme in a GitHub repo imports straight from its folder: paste `owner/repo/folder` or a github.com link to the
folder in **From GitHub** (next to Import theme…). HobStack downloads the folder at its last commit and checks it like
an upload. The same works from a script: `POST /api/themes` with JSON `{"url": "owner/repo/folder"}`. The example
themes are in [examples/themes](../examples/themes).

If a theme breaks the page so badly that you cannot reach Settings, open HobStack with `?theme=default` in the
address (for example `http://127.0.0.1:7777/?theme=default`). That one load ignores the theme and your overrides,
and the bar at the bottom has **Reset appearance to Default**.

## The folder

```
my-theme/
  theme.json       required
  theme.css        optional, must be in the top folder
  bg.svg           optional assets: png, jpg/jpeg, webp, avif, gif, svg
  display.woff2    fonts: woff2 only
  OFL.txt          optional license text for a bundled font (OFL.txt, LICENSE, LICENSE.txt, LICENSE.md); kept and exported, never served
  preview.png      optional, the theme's picture in Settings and the Gallery (1600x1000, see The preview image)
```

Files may sit in one level of subfolders (`fonts/a.woff2`). Names are plain: letters, digits, `.`, `_`, `-`.
Skipped without counting toward the limits: anything hidden (a file or folder whose name starts with `.`, such as
`.git/`, `.gitignore`, `.DS_Store`), `README*` and other Markdown files (`*.md`, except `LICENSE.md`), `Thumbs.db` and
`__MACOSX/`. So a git checkout of a theme, or GitHub's "Download ZIP", imports as it is. A zip or a folder with one folder
around everything is fine.

Limits: 50 files, 10 MB in all, 2 MB per file, `theme.css` at most 200 KB, the name at most 40 characters.

## theme.json

Schema 2 (schema 1 files, from the first version, are read as schema 2 with only `name`, `colorScheme` and `vars`):

```json
{
  "schema": 2,
  "name": "Neon night",
  "version": "1.0.0",
  "author": "HobStack",
  "colorScheme": "dark",
  "vars": { "--bg": "#0e0b1f", "--amber": "#ff3ea5", "--display": "Orbitron", "--shadow": "deep" },
  "layout": { "nav": "side", "board": "grid", "chat": "docked", "card": "large", "density": "normal", "projects": "cards", "brand": "name", "menu": "side" },
  "fonts": [{ "family": "Orbitron", "file": "orbitron.woff2", "weight": "400 900", "use": "display" }],
  "background": { "image": "bg.svg", "opacity": 0.25, "blur": 0, "fit": "cover" },
  "css": "theme.css",
  "preview": "preview.png"
}
```

| Field | Meaning |
|---|---|
| `schema` | 1 or 2. |
| `name` | Required, at most 40 characters; the theme's id (slug) comes from it. `Default` and the built-in names are taken. |
| `version`, `author` | Shown on the theme's card. |
| `colorScheme` | `dark` (the default) or `light`: the browser's own controls (scroll bars, date pickers) follow it. |
| `vars` | CSS variables, see below. A value that is not allowed is an import error that names the variable. |
| `layout` | Any subset of the zones below. An unknown zone or variant is an import error. |
| `fonts` | Fonts shipped in the folder: `family` (letters, digits, space, `_`, `-`), `file` (a `.woff2`), `weight` (`400` or a range `400 900`), `use` (`text`, `display` or `mono`). |
| `background` | A picture from the folder drawn behind the whole app: `image`, `opacity` 0..1, `blur` 0..40 px, `fit` `cover` (default), `contain` or `tile`. `opacity` is 1 when left out. |
| `css` | The theme's stylesheet (see the rules below). The theme's card then says "Uses custom CSS". |
| `preview` | An image from the folder for the theme's card. Without one, the card shows swatches of the palette. |

### The preview image

`preview` is a screenshot of HobStack wearing the theme. It shows on the theme's card in Settings > Appearance and,
for a theme shared on GitHub, in the website's Gallery: on the card and large in the theme's details.

- **Size: 1600 x 1000 px (8:5).** Take it from a 1440 x 900 window at 2x and scale it down, or use any 8:5
  screenshot of at least 1280 x 800. A smaller picture looks blurry in the details on a high-density screen.
- **Format:** PNG for flat colors and text; WebP or JPEG for a photo or a busy background. Keep it under 500 KB
  (a file can be 2 MB at most).
- **What it shows:** a project's board with a few tasks, so the colors, the cards and the layout zones are all in
  view. Keep what matters away from the top and bottom edges: the Gallery fills an 8:5 frame from the top, and the
  card in Settings is 16:9, so it loses about 5% at the top and at the bottom.
- **No real data:** use a demo project, with no names, paths or tokens of your own.

### Variables

- Palette (colors: `#rgb`, `#rrggbb`, `#rrggbbaa` or `rgb()` / `rgba()` with plain numbers): `--deep` (top bar, fields,
  side panels), `--bg` (page), `--col` (board columns, sections), `--card`, `--card-hi` (hover), `--line`, `--line-2`,
  `--text`, `--soft`, `--muted`, `--dim`, `--amber` (the main action and "you have something to do"), `--amber-ink`
  (text on it), `--amber-bg`, `--amber-line`, `--teal` (working now), `--teal-bg`, `--teal-line`, `--red`, `--red-bg`,
  `--green`, `--blue`, `--purple`, `--me` (your chat bubbles), `--them` (the agents' bubbles), `--glow` (a color the theme's own
  css may use for a halo; HobStack itself does not read it).
- Sizes (px, like `12px`):
  - `--radius` (default `12px`): sections, cards on the list pages, panels. The board columns and Needs you use
    `--radius` + 2px, the modals `--radius` + 4px.
  - `--radius-sm` (default `--radius` - 1px, so `11px`): the task cards and the Needs you cards. Buttons use
    `--radius-sm` - 2px, text fields `--radius-sm` - 1px, list rows (`board` `list`) - 2px, `large` cards + 3px.
    Setting only `--radius` therefore rounds everything in step; set `--radius-sm` too to round the small things apart.
  - `--border-w` (default `1px`): the border of the task and Needs you cards, the list-page cards and sections, the
    modals and the agent panel.

  The defaults give exactly the look without a theme.
- `--shadow`: a preset, `none`, `soft` or `deep`. Unset, every surface keeps its own shadow; set, it replaces the
  shadow of the modals, the agent panel (drawer and `floating`), the menus, popovers and toasts. A theme.css can use it
  too, as `box-shadow: var(--shadow)`.
- Fonts: `--sans` (text), `--display` (headings), `--mono` (ids, paths, code). The value is a family declared in
  `fonts` or one of `system-ui`, `serif`, `monospace`, `rounded`; HobStack adds the fallbacks.

## Zones and variants

The active variants are attributes on `<html>`, for example
`<html data-theme="neon-night" data-nav="side" data-board="grid" data-chat="docked" data-card="large" data-density="normal" data-projects="cards" data-brand="name" data-menu="side">`.

| Zone | Variants (first = default) | What changes |
|---|---|---|
| `nav` | `top` · `side` · `rail` | `top`: the two-row bar. `side`: row 1 (logo, project tabs, team, Start/Stop) becomes a left sidebar with the tab names. `rail`: the same sidebar narrow, tabs as colored initials. |
| `board` | `columns` · `list` · `grid` | `columns`: side by side. `list`: each column is a full-width section, cards as rows. `grid`: each column is a section of larger tiles. Needs you sits above the board in `list` / `grid`. |
| `chat` | `drawer` · `docked` · `floating` | `drawer`: over the board. `docked`: beside the board, which gets narrower. `floating`: a window in the bottom-right corner. |
| `card` | `normal` · `compact` · `large` | The task cards' size; `compact` hides the second line. |
| `density` | `normal` · `compact` · `airy` | The spacing of the board, chat, Projects / Memory tables, Settings rows and modals. |
| `projects` | `table` · `cards` · `list` | The Projects page. `table`: the table with columns. `cards`: a grid of tiles (initial, name, status, team, progress, activity, cost). `list`: one compact line per project. |
| `brand` | `icon` · `name` | The logo in the navigation. `icon`: the logo alone. `name`: the logo and "HobStack" in `--display` (always in the sidebar; on the top bar only in a window at least 1280 px wide, so the project tabs keep their room; the rail always shows the logo alone). |
| `menu` | `top` · `side` | Where Projects, Library, Gallery and Settings sit when the navigation is a sidebar or a rail. `top`: on the top bar's second row. `side`: a block pinned at the bottom of the sidebar on every page (icon + label; icons with a tooltip in the rail), the update badge above it, and the second row no longer shows them. With `nav` `top` the menu stays on the second row. |

In a window narrower than 1100 px, `nav` goes back to `top` and `chat` to `drawer`; the other zones still apply.

There are no built-in effects. The old `fx` field of theme.json (`glow`, `stars`, `petals`, `scanlines`, `grain`) was
removed: an old theme that still has it imports fine, the field is ignored. A theme that wants decoration draws it
itself in its `theme.css`, for example a faint starfield (Neon night and Sakura do exactly this):

```css
body::before { content: ""; position: fixed; inset: 0; z-index: -1; pointer-events: none; opacity: .5;
  background: radial-gradient(1.2px 1.2px at 40px 60px, #fff 98%, transparent) 0 0 / 240px 240px;
  animation: drift 90s linear infinite; }
@keyframes drift { to { background-position: 0 240px; } }
@media (prefers-reduced-motion: reduce) { body::before { animation: none; } }
```

Keep such layers `pointer-events: none` and stop the animation under `prefers-reduced-motion`.

The user's overrides (the Layout tab of Settings > Appearance) win over the theme; **Reset to theme** clears them.

## theme.css

`theme.css` is loaded after HobStack's own stylesheets, so it can change anything. It is checked at import and
refused, with the line number, when it has:

- `@import`;
- a backslash anywhere (no CSS escapes);
- `url(…)`, `image-set(…)`, `-webkit-image-set(…)` or `src(…)` pointing at anything but a file of the theme: no
  scheme (`https:`, `data:`…), no `//`, no `..`, no leading `/`. `url(bg.svg)` and `url("fonts/a.woff2")` are fine;
  the paths are relative to theme.css;
- `expression(`, `behavior`, `-moz-binding`.

So a theme can never load anything from the network. A few more things to know:

- The background picture is `html::before`. Use `body::before` / `body::after` or `html::after` for your own layers
  and leave `html::before` alone.
- `backdrop-filter`, `filter` or `transform` on `.topbar`, `.tb-row1` or anything that holds fixed panels moves those
  panels (a fixed element is placed against such an ancestor). Use them on `.col`, cards and other leaves.
- Select by the attributes to style one variant only, e.g. `html[data-board="list"] .task { … }`. A rule of
  `layouts.css` that is scoped by an attribute needs the same weight to be overridden (`html[data-nav] .tb-row1`).

## The stable contract

What a theme may rely on; anything else in the markup or in HobStack's CSS may change in an update:

- The `<html>` attributes `data-theme`, `data-nav`, `data-board`, `data-chat`, `data-card`, `data-density`, `data-projects`, `data-brand`, `data-menu`.
- The variables listed above.
- These classes:

| Class | What it is |
|---|---|
| `.topbar`, `.tb-row1`, `.tb-row2` | The top bar and its two rows (row 1 is the sidebar with `nav` `side` / `rail`). |
| `.logo`, `.logo-name` | The logo and the app's name beside it (`.logo-name` is always in row 1, hidden unless `brand` is `name`). |
| `.side-menu` | The main menu in the sidebar (always in row 1, hidden unless `menu` is `side` with `nav` `side` / `rail`): one `a` per section with an `svg` icon and a `span` label; the current section's link has `aria-current="page"`. |
| `.ws`, `.ws-main` | A project's page and its main column (the board, Team, Files…). |
| `.console` | The agent panel (chat and details) in every `chat` variant. |
| `.board`, `.col`, `.col-head`, `.col-cards` | The board, one column (or section), its heading and its cards. |
| `.task`, `.task-title` | A task card and its title. |
| `.needs-you` | The Needs you column / band. |
| `.modal` | A modal window (the task, the file view…). |
| `.btn`, `.btn.primary` | Buttons and the main action. |
| `.card` | A card on the list pages (projects, Library…). |
| `.proj-cards`, `.proj-card` | The Projects grid (`projects` `cards`) and one project tile in it (also a `.card`). |
| `.proj-list`, `.proj-row` | The Projects list (`projects` `list`) and one project line in it. |
| `.page` | The content of a page that is not a project (Projects, Library, Settings…). |
| `.chat`, `.msg` | A chat thread and one message in it. |

## Safety

- Go is the only validator: theme.json, theme.css and the assets are checked by the server at import, and a theme that
  fails is not stored.
- Theme files are served from `/themes/<slug>/<file>` only for the allowed types, with their real MIME type,
  `nosniff`, and SVGs with a sandbox CSP, so a script inside an SVG never runs.
- Bundled fonts in the built-in themes are under the SIL Open Font License (the license is next to the font), and the
  backgrounds are HobStack's own SVG drawings.
