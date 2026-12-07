# HobStack Themes with Layout Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Themes that change colors, fonts, background, layout (zones with built-in variants) and fine detail (theme.css), customizable per zone in Settings > Appearance.

**Architecture:** A Go package `internal/themes` validates and stores theme folders (`<data>/themes/<slug>/`, built-ins embedded in `static/themes/<slug>/`) and checks theme.css; `internal/web` serves theme files and the appearance API (active theme + overrides in app.json). The UI applies the merged appearance as `data-*` attributes on `<html>` plus CSS variables, a fonts/background `<style>` and a `<link>` to theme.css; all variant styling lives in a new `static/layouts.css`.

**Tech Stack:** Go stdlib (archive/zip, os.OpenRoot, embed), vanilla JS modules, CSS. No new dependencies.

**Spec:** docs/superpowers/specs/2026-12-07-hobstack-themes-layout-design.md

## Global Constraints

- No new Go or JS dependencies (stdlib `archive/zip` is fine).
- Everything in the project is English: UI text, errors, comments, docs, commit messages.
- `go vet ./...` and `go build -race ./...` pass; `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack` and `GOOS=windows go build ./cmd/hobstack` pass.
- Every changed/new JS file: copy to `.mjs` in the scratchpad and `node --check`; `node --test scripts/jstest/*.test.mjs` passes.
- With no theme and no overrides the app must look exactly as before (zone defaults: nav `top`, board `columns`, chat `drawer`, card `normal`, density `normal`, no fx).
- Zones and variants exactly: nav `top|side|rail`; board `columns|list|grid`; chat `drawer|docked|floating`; card `normal|compact|large`; density `normal|compact|airy`; fx effects `glow|stars|petals|scanlines|grain`.
- Under 1100 px window width nav falls back to `top` and chat to `drawer`.
- Limits: 50 files, 10 MB total (uncompressed), 2 MB per file, theme.css max 200 KB, name max 40. Assets: png, jpg/jpeg, webp, avif, gif, svg, woff2 (plus theme.json, theme.css).
- theme.css refused (with line number) on: `@import`, any backslash, `url(`/`image-set(`/`-webkit-image-set(`/`src(` whose target is not a relative path to a file in the theme (no scheme, no `//`, no `..`, no leading `/`), `expression(`, `behavior`, `-moz-binding`.
- Go is the only validator of theme.json / theme.css / assets.
- Built-in themes: `default`, `neon-night`, `sakura`; cannot be removed or replaced. Bundled fonts must be OFL; backgrounds are our own SVG/CSS (no copied art).
- `?theme=default` in the page URL: ignore theme and overrides for that load, skip the localStorage cache, write nothing, show the bar "Showing the default look" with the button "Reset appearance to Default".
- Animations off under `prefers-reduced-motion`.
- Never restart the user's running HobStack (port 7777); verify UI on an isolated instance: `HOME=<scratch>/home ./hobstack start --port 7795 --no-open` and Chrome headless via CDP.

## Review Focus

1. A theme.css that sneaks a network load past the checker (CSS escapes like `u\rl(`, `image-set("https://…")`, `@import` in different case, url without quotes) must be refused — tests in Task 2.
2. A .zip with `../` paths, absolute paths, symlinks or a huge uncompressed size (zip bomb) must be refused without writing outside the theme folder or reading past the limit — tests in Task 3.
3. Drag and drop of tasks and stage-column reordering must keep working in `list` and `grid` board variants — screenshot+CDP check in Task 8.
4. Default look unchanged: pixel comparison of default screenshots before/after Task 5 — check in Task 5.
5. A broken theme (bad layout values hand-edited in app.json, missing theme folder) must fall back to Default without errors — tests in Task 4 and Task 6.

---

### Task 1: theme.json manifest parsing (Go)

**Files:**
- Create: `internal/themes/manifest.go`, `internal/themes/manifest_test.go`

**Interfaces:**
- Produces:
  - `type Manifest struct { Schema int; Name, Version, Author, ColorScheme string; Vars map[string]string; Layout Layout; FX []string; Fonts []Font; Background *Background; CSS, Preview string }` (json tags as in the spec: `schema,name,version,author,colorScheme,vars,layout,fx,fonts,background,css,preview`)
  - `type Layout struct { Nav, Board, Chat, Card, Density string }` (json `nav,board,chat,card,density`, omitempty)
  - `type Font struct { Family, File, Weight, Use string }` (`use` ∈ text|display|mono)
  - `type Background struct { Image string; Opacity, Blur float64; Fit string }` (`fit` ∈ cover|contain|tile; opacity 0..1, blur 0..40)
  - `var Zones = map[string][]string{"nav":{"top","side","rail"}, "board":{"columns","list","grid"}, "chat":{"drawer","docked","floating"}, "card":{"normal","compact","large"}, "density":{"normal","compact","airy"}}`; `var Effects = []string{"glow","stars","petals","scanlines","grain"}`
  - `var Vars` = the palette list of `static/js/theme-logic.js` THEME_VARS plus `--sans --display --mono --radius-sm --border-w --shadow --glow`
  - `func Parse(raw []byte) (*Manifest, error)` — accepts schema 1 (only name/colorScheme/vars) and 2; trims; returns `*ManifestError{Field, Msg}` with readable English messages.
  - `func (m *Manifest) Files() []string` — every file the manifest references (fonts, background image, css, preview).
  - `func Slug(name string) string` — lowercase, `[a-z0-9-]`, collapse dashes, max 40, "" if nothing left.

- [ ] **Step 1: Write failing tests** `TestParseSchema1`, `TestParseSchema2Full`, `TestParseRefuses` (table: bad JSON, schema 3, empty name, name 41 chars, name "Default", colorScheme "blue", unknown var `--foo`, `--bg: red`, `--bg: url(x)`, `--radius: 1em`, layout nav "bottom", unknown zone key, fx "fire", font use "body", font file with `/` or `..`, background opacity 2, css "../x.css"), `TestSlug` ("Neon night"→"neon-night", "  ##"→"").
  Value rules: colors = `#rgb|#rgba|#rrggbb|#rrggbbaa` or `rgb()/rgba()` with numbers only (same regexes as theme-logic.js); `--radius`, `--radius-sm`, `--border-w` = `^\d{1,2}px$`; `--shadow` ∈ none|soft|deep; `--glow` a color; `--sans/--display/--mono` = a family declared in `fonts` or one of `system-ui`, `serif`, `monospace`, `rounded` (rounded = `ui-rounded, system-ui`). File references: a plain file name or `dir/name`, no `..`, no leading `/`, no `\`, extension from the allowed list.
- [ ] **Step 2: Run** `go test ./internal/themes/` — FAIL (undefined).
- [ ] **Step 3: Implement** `manifest.go`.
- [ ] **Step 4: Run** `go test ./internal/themes/` — PASS.
- [ ] **Step 5: Commit** `themes: theme.json manifest (schema 1 and 2)`.

### Task 2: theme.css checker (Go)

**Files:**
- Create: `internal/themes/css.go`, `internal/themes/css_test.go`

**Interfaces:**
- Produces: `func CheckCSS(css []byte, has func(path string) bool) error` — returns `*CSSError{Line int; Msg string}`; `has` tells whether a relative path is a file of the theme.

- [ ] **Step 1: Write failing tests** `TestCheckCSSAccepts` (`.board{gap:4px}`, `url(bg.webp)`, `url("img/a.png")`, `@font-face{src:url(f.woff2)}`, `content:"a"`) and `TestCheckCSSRefuses` with the line in the error: `@import "x.css"`, `@IMPORT url(x)`, `u\rl(http://x)`, `url(http://x/a.png)`, `url(//x/a.png)`, `url(/etc/a.png)`, `url(../a.png)`, `url(missing.png)` (has=false), `image-set("https://x/a.png" 1x)`, `-webkit-image-set(url(https://x) 1x)`, `src("https://x")`, `width: expression(1)`, `behavior: url(x.htc)`, `-moz-binding: url(x)`, `url(data:image/png;base64,AAA)`, a 200 KB+1 file.
- [ ] **Step 2: Run** `go test ./internal/themes/ -run CSS` — FAIL.
- [ ] **Step 3: Implement**: refuse any `\` first; strip `/* */` comments (keep line count); case-insensitive scan for the forbidden tokens; for every `url(`, `image-set(`, `-webkit-image-set(`, `src(` extract each argument (quoted or bare, including strings inside image-set) and require a relative theme file.
- [ ] **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** `themes: theme.css checker`.

### Task 3: theme storage — import, list, delete, export (Go)

**Files:**
- Create: `internal/themes/store.go`, `internal/themes/store_test.go`

**Interfaces:**
- Consumes: Task 1 `Parse`, `Slug`, `Files`; Task 2 `CheckCSS`.
- Produces:
  - `type Theme struct { Slug string; Builtin bool; Manifest *Manifest; CustomCSS bool }`
  - `type Store struct{...}`; `func New(dir string, builtin fs.FS) *Store` (`builtin` = an FS whose top folders are slugs, each with theme.json)
  - `func (s *Store) List() ([]Theme, error)` — built-ins first in the order default, neon-night, sakura, then imported by name; an imported folder that no longer parses is skipped (logged).
  - `func (s *Store) Get(slug string) (*Theme, error)`; `ErrNotFound`
  - `func (s *Store) Open(slug, file string) (fs.File, error)` — built-in from the FS, imported through `os.OpenRoot(<dir>/<slug>)`; only files in the theme's allowed extensions.
  - `func (s *Store) ImportZip(r io.ReaderAt, size int64) (*Theme, error)`, `func (s *Store) ImportFiles(files map[string][]byte) (*Theme, error)` (a folder upload: relative path → content; a single top folder prefix is stripped), `func (s *Store) ImportJSON(raw []byte) (*Theme, error)`
  - `func (s *Store) Delete(slug string) error` (`ErrBuiltin` for built-ins)
  - `func (s *Store) Export(slug string, w io.Writer) error` (zip of the theme folder, built-ins too)
  - Errors for limits / refused files are `*ImportError{Msg}` (readable).
- Rules: the slug comes from the manifest name; a built-in slug = `ImportError "\"Neon night\" is a built-in theme; rename yours"`; an existing imported slug is replaced (staging folder `<dir>/.staging-*` + rename; the old folder removed after). Every file referenced by the manifest must exist; theme.css checked with `has` = files in the upload; zip entries: refuse absolute, `..`, `\`, symlinks (mode), directories ignored, sum of uncompressed sizes read with `io.LimitReader` and counted (never trust the header), the limits from Global Constraints.

- [ ] **Step 1: Write failing tests** `TestImportZip`, `TestImportFolderStripsTop`, `TestImportJSONSchema1`, `TestImportReplaces`, `TestImportRefuses` (table: zip-slip `../x`, absolute `/x`, symlink entry, 51 files, 11 MB uncompressed with a lying header, a 3 MB file, `.exe` file, missing referenced font, bad theme.css, built-in name), `TestListOrder`, `TestDeleteBuiltin`, `TestOpenOnlyAllowed` (`theme.json` ok, `../app.json` refused), `TestExportRoundTrip`.
- [ ] **Step 2: Run** `go test ./internal/themes/` — FAIL.
- [ ] **Step 3: Implement** `store.go`.
- [ ] **Step 4: Run** `go test -race ./internal/themes/` — PASS.
- [ ] **Step 5: Commit** `themes: import, list, delete and export themes`.

### Task 4: appearance prefs, HTTP API, theme file serving, event (Go)

**Files:**
- Modify: `internal/appprefs/appprefs.go` (fields), `internal/events/hub.go` (+ `PublishAll`), `internal/web/server.go` (Dirs.Themes, routes), `cmd/hobstack/main.go` (themes dir `<data>/themes`, built-in FS)
- Create: `internal/web/api_themes.go`, `internal/web/api_themes_test.go`, `internal/web/static/themes/default/theme.json` (name "Default", schema 2, no vars, layout all defaults)

**Interfaces:**
- Consumes: Task 3 `themes.Store`.
- Produces:
  - appprefs: `Theme string \`json:"theme,omitempty"\``, `Appearance *Appearance \`json:"appearance,omitempty"\``; `type Appearance struct { Nav, Board, Chat, Card, Density string; FX map[string]bool }` (json `nav,board,chat,card,density,fx`, omitempty).
  - `func (h *Hub) PublishAll(typ string, data any)` — to every project's subscribers.
  - `GET /api/themes` → `[{slug, builtin, customCss, manifest, previewUrl}]` (previewUrl `/themes/<slug>/<preview>` or "")
  - `POST /api/themes` multipart: field `zip` (one file), or `json` (one file), or `files` (many, filename = relative path) → 200 theme / 400 `{error}`; max body 12 MB.
  - `DELETE /api/themes/{slug}` (409 built-in; if it was active, theme becomes "")
  - `GET /api/themes/{slug}/export` → zip download `<slug>.zip`
  - `GET /themes/{slug}/{file...}` → the file, MIME by extension (`text/css`, `font/woff2`, `image/svg+xml`, …), `X-Content-Type-Options: nosniff`, `Cache-Control: no-cache`; 404 otherwise.
  - `GET /api/appearance` → `{theme: <slug or "">, overrides: Appearance, active: Theme|null}`; an active slug that no longer exists = theme "" in the response.
  - `PUT /api/appearance {theme?: string, overrides?: Appearance}` — validates slug exists and every override value against `themes.Zones` / `themes.Effects` (400 otherwise); empty strings = from theme; then `PublishAll("appearance", nil)`.
  - `POST /api/appearance/migrate {themes: [schema1 objects], active: string}` — imports each (skipping built-in names and invalid ones, never replacing an existing imported slug), sets theme only while theme == "" and overrides empty; an active name matching a built-in = that built-in. Returns `{imported: n, theme}`.
  - Without `SetApp` (tests), appearance endpoints use a temp prefs root given in the test env; follow `prefsRoot()`.

- [ ] **Step 1: Write failing tests** `TestThemesAPIImportListDelete`, `TestThemeFileServing` (css MIME + nosniff, `..` 404, unknown ext 404), `TestAppearancePutValidates` (nav "bottom" 400, unknown theme 400, fx {"fire":true} 400), `TestAppearanceMissingThemeFallsBack`, `TestAppearanceEvent` (subscriber of project 1 gets `appearance`), `TestMigrate` (built-in name mapped, active only when empty).
- [ ] **Step 2: Run** `go test ./internal/web/ -run 'Theme|Appearance|Migrate'` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./internal/... ` — PASS; cross-compiles pass.
- [ ] **Step 5: Commit** `web: themes API, theme files and appearance prefs`.

### Task 5: apply the appearance in the UI + layout foundation

**Files:**
- Modify: `internal/web/static/js/theme-logic.js` (rewrite), `internal/web/static/js/theme.js` (rewrite), `internal/web/static/index.html`, `internal/web/static/js/app.js`, `internal/web/static/js/workspace.js` (SSE `appearance`), `internal/web/static/app.css` (offsets through variables), `scripts/jstest/theme.test.mjs` (rewrite)
- Create: `internal/web/static/layouts.css` (foundation only in this task)

**Interfaces:**
- Consumes: Task 4 endpoints.
- Produces:
  - theme-logic.js: `export const ZONES` (same as Go), `export const EFFECTS`, `export function mergeAppearance(manifest, overrides, forceDefault) -> {attrs: {"data-nav":…, "data-board":…, "data-chat":…, "data-card":…, "data-density":…, "data-fx": "glow stars", "data-theme": slug}, vars: {...}, colorScheme}` (unknown values → defaults; forceDefault → all defaults, vars {}), `export function fontFaceCSS(slug, fonts) -> string`, `export function backgroundCSS(slug, bg) -> string`. Remove parseTheme/upsertTheme (Go validates now).
  - theme.js: `export async function loadAppearance()` (fetch `/api/appearance` + apply + cache in localStorage `hobstack-appearance`), `export function applyCached()` (sync, used by the bootstrap), `export function applyAppearance(state)`, `export async function setAppearance(patch)` (PUT then apply), `export function defaultForced()` (URL has `theme=default` in search or hash query), `export async function migrateLocalThemes()` (once: reads `hobstack-themes` / `hobstack-theme`, POSTs migrate, removes the keys).
  - Applying: set the attributes on `document.documentElement`, the vars as inline properties (clearing previous ones), `color-scheme`; a `<style id="theme-assets">` with fontFaceCSS + backgroundCSS; a `<link id="theme-css" rel="stylesheet" href="/themes/<slug>/theme.css">` after layouts.css when `customCss`.
  - index.html: `<link rel="stylesheet" href="layouts.css">` after app.css, and an inline `<script>` before the module that copies the cached attrs/vars from `hobstack-appearance` onto `<html>` unless the URL has `theme=default` (no flash).
  - app.js: call `loadAppearance()` + `migrateLocalThemes()` at start; refetch on `focus` / `visibilitychange`; with `defaultForced()` render the fixed bar (`.theme-default-bar`) "Showing the default look" + button "Reset appearance to Default" (PUT `{theme:"", overrides:{}}` then reload without the query).
  - workspace.js: on SSE `appearance` → `loadAppearance()`.
  - CSS foundation: in app.css replace every `var(--topbar-h)`-based sticky/fixed offset listed by the code (`.console`, the `calc(100vh - var(--topbar-h))` heights, wizard-side, hobstack-chat, np-side, lib-panel, lib-side, settings-nav, mem-inspector, sh-side, map.css `.map-canvas`) so they also respect `--nav-w` (default `0px`, defined in `:root`); introduce density variables `--sp-1..--sp-4` used only in the density scope of the spec (board, cards, chat/drawer, Projects and Memory tables, Settings rows, modals) with values equal to today's numbers.

- [ ] **Step 1: Write failing node tests** in `theme.test.mjs`: `mergeAppearance` (theme layout + overrides win + unknown value → default + forceDefault + fx map merge on/off), `fontFaceCSS` (family + `/themes/<slug>/<file>` + weight), `backgroundCSS` (opacity/blur/fit).
- [ ] **Step 2: Run** `node --test scripts/jstest/theme.test.mjs` — FAIL.
- [ ] **Step 3: Implement** the files above.
- [ ] **Step 4: Verify**: node tests pass; `node --check` on .mjs copies; before your CSS change take default screenshots (Projects, a project board with the drawer open, Settings, Library, a task modal) on the isolated instance at 1440×900, and again after — they must be pixel-identical (compare with a small node script on the PNG bytes, or `cmp`); with `?theme=default` the bar shows.
- [ ] **Step 5: Commit** `ui: apply themes and appearance; layout foundation`.

### Task 6: nav variants `side` and `rail`

**Files:**
- Modify: `internal/web/static/layouts.css`, `internal/web/static/js/ui.js` (only hook classes if needed), `internal/web/static/js/project-tabs.js` (tab label element must exist for vertical display), `internal/web/static/js/recent-rail.js` (hidden when nav ≠ top)

**Interfaces:**
- Consumes: `data-nav` from Task 5.
- Behavior: `side` — `.tb-row1` becomes a fixed left column (`--nav-w: 232px`): logo, `+`, the project tabs as a vertical list with names, the team (root chip + avatars) and Start/Stop at the bottom; `.tb-row2` stays as the top bar (`--topbar-h: 61px`), placed right of the sidebar. `rail` — the same with `--nav-w: 64px`, tabs as initials only (name as tooltip), team as stacked avatars. All pages (Projects, project, Settings, Library, Gallery, wizard, New agent, map full screen) offset by `--nav-w`. Under 1100 px: as `top`. Recent rail hidden in side/rail.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** with screenshots on the isolated instance (set the override with `PUT /api/appearance`): each page above in `side` and `rail` at 1440×900, plus a project at 1000×800 (falls back to top); Cmd/Ctrl+K focuses the omnibox; a modal still covers everything; `top` screenshots unchanged vs Task 5.
- [ ] **Step 3: Commit** `ui: side and rail navigation variants`.

### Task 7: chat variants `docked` and `floating`

**Files:**
- Modify: `internal/web/static/layouts.css`, `internal/web/static/js/workspace.js` (only if a hook class is missing)

**Interfaces:**
- Behavior: `docked` — `.ws-body` becomes `grid-template-columns: minmax(0,1fr) var(--chat-w)` while `.ws.drawer-open`, the `.console` sits in the grid (static, full height under the top bar, no overlay shadow), board shrinks. `floating` — `.console` fixed bottom-right, `width: min(440px, 100vw - 32px)`, `height: min(640px, 100vh - var(--topbar-h) - 32px)`, radius, shadow, 16 px from the edges. Under 1100 px: as `drawer`. Open/close state unchanged ("hobstack-drawer").

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** screenshots of a project with the chat open in each variant × nav `top` and `side`, sending a message works, closing restores the board width in `docked`.
- [ ] **Step 3: Commit** `ui: docked and floating chat variants`.

### Task 8: board `list` / `grid`, card and density variants

**Files:**
- Modify: `internal/web/static/layouts.css`, `internal/web/static/app.css` (only to move hardcoded values into the Task 5 variables)

**Interfaces:**
- Behavior: `list` — `.board` becomes a vertical stack of full-width `.col` sections, cards as full-width rows (title left, meta right); `grid` — each `.col` full width, `.col-cards` a grid `repeat(auto-fill, minmax(260px, 1fr))`; in both, `.needs-you` above the board (`.board-row` becomes a column flex) and stage-reorder indicators `col-drop-before/after` become top/bottom lines. Card `compact` hides `.task-line`, smaller paddings; `large` bigger title/avatar/padding. Density `compact`/`airy` scale `--sp-*` (×0.75 / ×1.3).

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** screenshots for each board × card variant; with CDP dispatch a real drag of a task card from Queued to another column in `list` and in `grid` (Input.dispatchDragEvent or HTML5 drag via mouse events) and confirm the task status changed via `GET /api/tasks/{id}`; reorder a stage column in `grid`. Density compact/airy screenshots of board, Projects table, Settings.
- [ ] **Step 3: Commit** `ui: list and grid board, card sizes and density`.

### Task 9: effects

**Files:**
- Modify: `internal/web/static/layouts.css`

**Interfaces:**
- Behavior (selectors on `[data-fx~="<name>"]`): `glow` — `box-shadow: 0 0 12px var(--glow, var(--amber))` on `.btn.primary`, focused inputs, the working-agent dot and `.task` hover; `stars` — a fixed `body::before` layer of small radial-gradient dots slowly drifting; `petals` — `body::after` with a few CSS-drawn petals falling (pure CSS, no images); `scanlines` — repeating-linear-gradient overlay at low opacity; `grain` — an SVG-noise data URI is NOT allowed in themes but is fine in our own CSS. All layers `pointer-events: none; z-index` below modals and above the page background only; all animation `none` under `prefers-reduced-motion: reduce`.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** screenshots with each effect; clicking a card still opens the modal with every effect on; reduced-motion emulation (`Emulation.setEmulatedMedia` prefers-reduced-motion) stops the animation.
- [ ] **Step 3: Commit** `ui: decorative effects`.

### Task 10: Settings > Appearance

**Files:**
- Create: `internal/web/static/js/appearance-settings.js`
- Modify: `internal/web/static/js/settings.js` (new section `appearance` after `interface`), `internal/web/static/js/app-settings.js` (remove `themeRow` and its imports), `internal/web/static/app.css`, `internal/web/static/js/onboarding-logic.js` + `scripts/jstest/onboarding.test.mjs` only if a route mapping test needs `#/settings/appearance`

**Interfaces:**
- Consumes: Task 4 API, Task 5 `setAppearance`, `loadAppearance`, `ZONES`, `EFFECTS`.
- Behavior: `#/settings/appearance`. **Themes**: cards (preview image or 6 palette swatches from vars, name, author, labels "Built-in" / "Uses custom CSS", active outline); click = `setAppearance({theme: slug})`. Buttons: "Import theme…" with a menu Folder / .zip / .json (input `webkitdirectory` for folder, sending `files` with `webkitRelativePath`), Export (link to `/api/themes/{slug}/export` with download), Remove (imported only, confirm). Replacing an existing imported theme asks for confirmation first (check names from the list). **Layout**: one row per zone: segmented buttons "From theme (<variant>)" + each variant with a small schematic (inline SVG drawn by a function per variant). **Effects**: a row per effect with a 3-state segmented control From theme / On / Off. **Reset to theme** clears overrides. All changes live.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** screenshots of the section; import a folder theme, a .zip and the old `docs/themes/neon-night.json`-style JSON through the UI file inputs on the isolated instance (CDP `DOM.setFileInputFiles`); errors from the server show as a toast; Remove works; `node --check`, node tests pass.
- [ ] **Step 3: Commit** `settings: Appearance section`.

### Task 11: built-in themes, docs, CLAUDE.md

**Files:**
- Create: `internal/web/static/themes/neon-night/` (theme.json, theme.css, bg.svg, a display font woff2 + OFL.txt, preview.png), `internal/web/static/themes/sakura/` (theme.json, theme.css, bg.svg, preview.png), `docs/themes.md`
- Delete: `docs/themes/neon-night.json`
- Modify: `CLAUDE.md` (a "Done (themes with layout …)" Status entry, in the style of the others)

**Interfaces:**
- Neon night: palette = the deleted neon-night.json vars; layout nav `side`, board `grid`, chat `docked`, card `large`, density `normal`; fx `glow`, `stars`; display font Orbitron (OFL, from github.com/google/fonts `ofl/orbitron`, subset not required, ≤ 2 MB; include OFL.txt; if the download is not possible use `--display: system-ui` and say so in the report); bg.svg = our own night-city skyline silhouettes with neon windows, opacity 0.25; theme.css: neon borders on `.col`, `.task:hover`, `.modal`.
- Sakura: light palette (cream `#fff6f9` bg, white cards, text `#3a2b3f`, accent sakura `#ff6fa3`, lavender `#a88bff`, teal `#5cc8c0`), colorScheme light; nav `rail`, board `list`, chat `floating`, density `airy`, card `normal`; fx `petals`; `--radius: 18px`; bg.svg = soft branch silhouette with blossoms; theme.css small touches.
- preview.png: a 640×400 screenshot of the theme on the isolated instance (demo data from `.demo/seed` not available here: create one project with a few tasks through the API).
- docs/themes.md: the format, the zones and variants, the stable contract (attributes, variables, hook classes: `.topbar .tb-row1 .tb-row2 .ws .ws-main .console .board .col .col-head .col-cards .task .task-title .needs-you .modal .btn .btn.primary .card .page .chat .msg` — adjust to what exists), the theme.css rules and limits, how to make a theme (copy a built-in with Export).

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Verify** the built-ins pass `themes` validation (`go test ./internal/themes/ -run Builtin` — add `TestBuiltinThemesValid` reading `static/themes` through the embed FS); screenshots of the board, chat and Settings in each built-in; all tests, vet, race build, cross-compiles, node checks.
- [ ] **Step 3: Commit** `themes: Neon night and Sakura, docs/themes.md`.
