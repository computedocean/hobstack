# Project avatars and a theme-driven sidebar: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a project can have an avatar (an uploaded image or an emoji) that replaces its colored initial, and two new layout zones, `brand` (`icon` · `name`) and `menu` (`top` · `side`), let a theme put "HobStack" next to the logo and the main menu at the bottom of the sidebar.

**Architecture:** the avatar is a `projects.avatar` column (`""` / `emoji:<text>` / `image:<hash>.png`) set through its own endpoint; the PNG lives in `<data>/projects/<pid>/avatar/`, re-encoded by the server. One JS function, `projectMark`, draws a project's mark everywhere. The two zones go through the same pipeline as the `projects` zone (Go validation, appprefs overrides, theme-logic.js, html attributes); ui.js always renders the brand name and the side menu in row 1, and layouts.css shows them only when the attributes ask.

**Tech Stack:** Go (stdlib, `image/png`), SQLite migration, vanilla JS modules, CSS (static/app.css, static/layouts.css).

**Spec:** docs/superpowers/specs/2026-12-08-hobstack-project-avatar-sidebar-design.md (the zones and theme format: docs/themes.md; the precedent zone: docs/superpowers/specs/2026-12-07-hobstack-projects-layout-design.md)

## Global Constraints

- Everything in English: UI text, comments, docs, commit messages.
- No new dependencies; images with Go stdlib only.
- Before committing:
  - `go vet ./...` and `go build -race ./...` pass; `go test ./...` for the touched packages passes;
  - the cross builds `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack` and `GOOS=windows go build ./cmd/hobstack` pass;
  - each changed .js file, copied to the scratchpad as .mjs, passes `node --check`;
  - `node --test scripts/jstest/*.test.mjs` passes.
- Defaults are pixel-identical to today: a project without avatar, and `brand` `icon` / `menu` `top`, must not change a pixel (check with `cmp` on before/after screenshots in Default).
- The JS and Go zone lists stay identical (same keys, same order: nav, board, chat, card, density, projects, brand, menu).
- An uploaded avatar is never served as sent: only PNG bytes the server encoded itself, `Content-Type: image/png`, `nosniff`.
- UI checks run only on an isolated instance (own HOME, port ≠ 7777) with headless Chrome over CDP. Never touch port 7777.

## Review Focus

- An upload that sniffs as PNG but is truncated / corrupt (header fine, body broken): refused with 400, nothing stored, the previous avatar kept. Test in Task 1.
- Replacing an image avatar with an emoji, then removing it: the avatar folder ends empty, the old image URL answers 404. Test in Task 1.
- A project with an avatar is deleted: its avatar folder goes with `<data>/projects/<pid>`. Test in Task 1.
- `menu` `side` with `nav` `top` (and a window under 1100 px with `nav` `side`): the main menu stays on row 2 and is shown exactly once. Checked in Task 4 (screenshots at 1440 and 1000 px).
- A long project list in the sidebar with `menu` `side`: the tabs scroll, the menu block stays pinned and visible at the bottom. Checked in Task 4 (seed 12+ projects or open 8 tabs, 900 px tall window).

---

### Task 1: avatar storage and API

**Files:**
- Create: `internal/store/migrations/051_project_avatar.sql` (`ALTER TABLE projects ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`), `internal/web/api_avatar.go`, `internal/web/avatar_test.go`.
- Modify: `internal/store/projects.go` (`Project.Avatar` json `avatar`, `projectCols`, `scanProject`, `SetProjectAvatar`), `internal/web/server.go` (routes), a store test next to the favorite test.

**Interfaces:**
- Produces:
  - `func (s *Store) SetProjectAvatar(id int64, value string) error` (ErrNotFound for an unknown id; no validation of the value: the handler validates);
  - `PUT /api/projects/{id}/avatar`: multipart field `image` or JSON `{"emoji": "..."}`; 200 with `{"avatar": "<stored value>"}`;
  - `DELETE /api/projects/{id}/avatar`: 204;
  - `GET /api/projects/{id}/avatar/{file}`: the current PNG only;
  - the project JSON field `avatar` (`""`, `emoji:<text>`, `image:<16 hex>.png`).

- [ ] **Step 1: Failing tests** (`internal/web/avatar_test.go`, with the existing test server helpers):
  - a 300x200 PNG made with `image/png` uploads: 200; the stored value matches `^image:[0-9a-f]{16}\.png$`; GET of that URL is 200 with `image/png`, `nosniff` and `immutable` in Cache-Control, and its body decodes to 300x200;
  - a JPEG body, a PNG over 512 KB, a PNG of 1025x10, and the first 100 bytes of a valid PNG: each 400, the previous avatar unchanged;
  - `{"emoji":"🦊"}` → `emoji:🦊`; `{"emoji":"👩‍💻"}` passes; `{"emoji":"a"}`, `{"emoji":"1️⃣"}`, `{"emoji":""}`, a 33-byte emoji string: 400;
  - image, then emoji: the avatar folder has no file and the old image URL is 404; then DELETE: 204, `avatar` is `""`;
  - GET with a file name that is not the current one: 404; unknown project on each route: 404;
  - DELETE /api/projects/{id} of a project with an image avatar removes `<data>/projects/<pid>`.
- [ ] **Step 2: Run** `go test ./internal/web/ -run Avatar` and see them fail.
- [ ] **Step 3: Implement.**
  - Migration and store as under Interfaces.
  - The handler: `http.MaxBytesReader` at 512 KB + multipart overhead; `http.DetectContentType` == `image/png`; `png.Decode` (full decode, so a truncated body fails); bounds ≤ 1024 x 1024; `png.Encode` into a buffer; name = first 16 hex of SHA-256 of the encoded bytes; write to `<data>/projects/<pid>/avatar/<name>.png` through a temp file + rename; save the row; then remove the folder's other files.
  - Emoji: `utf8.ValidString`, 1..32 bytes, every byte ≥ 0x80.
  - One `sync.Mutex` per project id (a map guarded by a mutex on the Server) around each PUT / DELETE.
  - GET compares `{file}` with the name in the row before opening anything.
- [ ] **Step 4: Run all checks** (Global Constraints).
- [ ] **Step 5: Commit** `projects: an avatar per project (image or emoji)`.

### Task 2: avatar UI

**Files:**
- Create: `internal/web/static/js/project-mark-logic.js`, `internal/web/static/js/project-mark.js`, `internal/web/static/js/avatar-field.js`, `scripts/jstest/project-mark.test.mjs`.
- Modify: `internal/web/static/js/project-tabs.js`, `internal/web/static/js/projects.js` (`projectInitial`, `projectRow`, `projectFormView` General pane), `internal/web/static/js/recent-rail.js`, `internal/web/static/app.css`.

**Interfaces:**
- Consumes: Task 1's API and the `avatar` field.
- Produces:
  - `parseAvatar(value, projectId) -> {kind: "none"} | {kind: "emoji", emoji} | {kind: "image", url}` (url = `/api/projects/<id>/avatar/<name>.png`; anything unrecognized = none);
  - `projectMark(p, cls) -> HTMLElement`: a `span` with class `cls` (plus `pm-image` / `pm-emoji` for those kinds) holding an `img` (alt "", draggable false), the emoji text, or the initial on `toneOf(p.name)` exactly as today's markup for that place;
  - `avatarField(project, onChange) -> HTMLElement` for Instructions > General.

- [ ] **Step 1: Failing tests** in `scripts/jstest/project-mark.test.mjs` for `parseAvatar`: `""` → none; `emoji:🦊` → emoji 🦊; `image:0123456789abcdef.png` with id 5 → url `/api/projects/5/avatar/0123456789abcdef.png`; `image:../x.png`, `image:ABC.png`, `emoji:`, `foo` → none.
- [ ] **Step 2: Run** `node --test scripts/jstest/project-mark.test.mjs` and see them fail.
- [ ] **Step 3: Implement** `parseAvatar` and `projectMark`; switch the three initial sites to `projectMark` (project-tabs.js `ptab-ini`; projects.js `projectInitial` → `proj-ini`; recent-rail.js: the letter becomes a child `span.rr-ini` from `projectMark`, the item keeps `--tone`/`--ink` only for the no-avatar case and its dot / name). Add a 20 px mark before the name in the Projects table row (`proj-ini small`, new). CSS: `img` fills the square with `object-fit: cover`; `pm-emoji` centers the emoji on `var(--card)` with a font size ≈ 70 % of the square. A project without avatar renders the same DOM and styles as before (except the new table mark).
- [ ] **Step 4: The Avatar field** at the top of the General pane's first column, only when editing an existing project: a 64 px mark, **Upload image…** (hidden `input type=file accept="image/*"`: load into an `img` via object URL, draw a centered square "cover" crop into a 256x256 canvas, `toBlob("image/png")`, PUT multipart `image`), **Emoji…** (a popover with ~48 curated emoji and an input "or type / paste one"; the first grapheme via `Intl.Segmenter` is sent as JSON), **Remove** (only when set; DELETE). Each saves at once, updates the field, refreshes the project cache (project-cache.js) and repaints the tabs; errors toast. A file the browser cannot decode: toast "That image could not be read."
- [ ] **Step 5: Verify on an isolated instance:** upload a real photo (non-square) and an SVG, pick an emoji, remove; screenshots of the tabs (top and side nav), Projects cards / list / table, the rail, and the field. `cmp` the Projects table page and a project page in Default without avatars before/after: identical except the new table mark (compare with the table mark hidden via CSS injected in the page, or accept that difference and say so).
- [ ] **Step 6: Run all checks**, **commit** `ui: project avatars in tabs, Projects and the rail; set in Instructions`.

### Task 3: the `brand` and `menu` zones through the pipeline

**Files:**
- Modify: `internal/themes/manifest.go` (`Layout.Brand`, `Layout.Menu`, `Zones`), `internal/appprefs/appprefs.go`, `internal/web/api_themes.go`, `internal/web/static/js/theme-logic.js` (ZONES), `internal/web/static/js/theme.js` and `internal/web/static/index.html` (ATTRS: `data-brand`, `data-menu`), `internal/web/static/js/appearance-settings.js` (ZONE_TEXT + schematics).
- Test: `internal/themes/manifest_test.go`, `internal/web/api_themes_test.go`, `internal/appprefs/*_test.go`, `scripts/jstest/theme.test.mjs`.

**Interfaces:**
- Produces: `<html data-brand="icon|name" data-menu="top|side">`, always set (defaults `icon`, `top`); `ZONES.brand = ["icon","name"]`, `ZONES.menu = ["top","side"]`; `themes.Zones["brand"]`, `["menu"]`.

- [ ] **Step 1: Failing tests:** Parse accepts `layout.brand` `name` / `layout.menu` `side` and refuses `"brand":"logo"` and `"menu":"bottom"` with an error naming the zone; PUT /api/appearance accepts `overrides.menu` `side`, refuses `left` with 400; `Appearance{Brand:"name"}.Empty()` is false; `mergeAppearance` gives `data-brand` / `data-menu` from the manifest and an override wins; the ZONES keys in JS equal the Go keys in the same order (if a parity test exists, extend it).
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement** following each file's pattern for `projects`. ZONE_TEXT: `brand: ["Logo", "With the sidebar or the top bar, the name next to the logo. The narrow rail always shows the logo alone.", {icon: "Logo", name: "Logo and name"}]`, `menu: ["Main menu", "Where Projects, Library, Gallery and Settings sit when the navigation is a sidebar or a rail.", {top: "Top bar", side: "Bottom of the sidebar"}]`. Two 48×32 schematics each, built with svg() like the others.
- [ ] **Step 4: Run all checks**, **commit** `themes: brand and menu zones`.

### Task 4: sidebar markup and CSS, built-ins, docs

**Files:**
- Create: `internal/web/static/js/menu-logic.js`, `scripts/jstest/menu.test.mjs`.
- Modify: `internal/web/static/js/ui.js` (`barRow1`, the main nav list shared by row 2 and the side menu), `internal/web/static/layouts.css`, `internal/web/static/themes/neon-night/theme.json` (`"brand": "name", "menu": "side"`), `internal/web/static/themes/sakura/theme.json` (`"menu": "side"`), `docs/themes.md`, `CLAUDE.md`.

**Interfaces:**
- Consumes: `data-brand`, `data-menu` from Task 3.
- Produces: `menuSection(hash) -> "projects" | "library" | "gallery" | "settings" | ""`; the classes `.logo-name` and `.side-menu` (stable contract in docs/themes.md).

- [ ] **Step 1: Failing tests** for `menuSection`: `#/` and `""` → projects; `#/setup`, `#/setup/package/3`, `#/new` → projects; `#/library/tools`, `#/library/skill/add?project=2` → library; `#/gallery`, `#/gallery/x` → gallery; `#/settings/appearance` → settings; `#/p/4/tasks` → "".
- [ ] **Step 2: Run and see them fail; implement** `menuSection`.
- [ ] **Step 3: Markup.** Row 1 always gets `span.logo-name` (text "HobStack", the app's display name; `aria-hidden` since the logo link has the label) after `.logo`, and at its end a `nav.side-menu` (aria-label "Main") with the four links (same hrefs and labels as row 2's mainnav, each an inline 16 px SVG icon + `span` label, `title` = label, `aria-current="page"` on `menuSection(location.hash)`), re-evaluated on every topbar build. Defaults hide both (`display: none`), so `icon` / `top` change nothing.
- [ ] **Step 4: CSS** in layouts.css:
  - `html[data-brand="name"]` with nav `side`: the name beside the logo in `var(--display)`, 600, ~17 px, ellipsis; with nav `top`: the same in row 1, hidden under a width you pick so the tabs keep room; with nav `rail`: hidden.
  - `html[data-menu="side"][data-nav="side"]` / `[data-nav="rail"]` at ≥ 1100 px: `.side-menu` is the last grid row of the sidebar, pinned at the bottom (the tabs row takes the free space and scrolls), links as rows with icon + label (side) or centered icons with the label hidden (rail); the update badge sits above it; `.tb-row2 .mainnav` hidden. Under 1100 px (nav falls back to top) nothing of this applies.
  - Active link styled like the current project tab; hover like the tabs.
- [ ] **Step 5: Built-ins, docs, CLAUDE.md.** docs/themes.md: the two rows in the zones table, the attribute list, the theme.json example layout, `.logo-name` / `.side-menu` in the stable contract. CLAUDE.md: a "Done (project avatars and the theme-driven sidebar, spec in …)" entry and the zones list in the themes entry. `TestBuiltinThemesValid` must pass.
- [ ] **Step 6: Verify on an isolated instance** (Review Focus items): Default before/after `cmp` (identical); Neon night (side + name + menu side) and Sakura (rail + menu side) on Projects, a project board, Library item page (Library active), Settings; nav top with menu side (menu on row 2 once); 1000 px wide with Neon night; 12+ projects / 8 tabs at 900 px tall (menu pinned). Real CDP clicks on each side-menu link navigate.
- [ ] **Step 7: Run all checks**, **commit** `ui: brand name and the main menu in the sidebar, from the theme`.
