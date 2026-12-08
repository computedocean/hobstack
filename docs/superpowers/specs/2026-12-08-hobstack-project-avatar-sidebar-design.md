# Project avatars and a theme-driven sidebar (brand name, main menu at the bottom)

## Intent

Two things the user asked for together, so HobStack feels more like their own:

1. **A project avatar.** Each project can have a picture of its own (an uploaded image or an emoji) that replaces
   the colored initial wherever a project is shown with one. A project without an avatar keeps the initial exactly
   as today. This belongs to the project, not to the theme.
2. **A richer sidebar, chosen by the theme.** With the sidebar navigation (`nav` `side` / `rail`), a theme can ask
   for (a) the name "HobStack" next to the logo and (b) the main menu (Projects, Library, Gallery, Settings) at the
   bottom of the sidebar instead of on row 2 of the top bar. These are two new layout zones, decided by the theme
   and overridable in Settings > Appearance like every other zone.

## Goals

- Upload an image (png, jpg, webp, gif, avif, svg) or pick / type an emoji as a project's avatar; remove it again.
- The avatar shows in every place that draws a project's colored initial today, plus the Projects table.
- Two new layout zones, `brand` and `menu`, with the same life as the existing zones (theme.json `layout`, html
  attributes, overrides, Settings rows, "From theme", Reset to theme, docs).
- The built-in themes use them where it suits them.

## Non-goals

- No avatar in the omnibox results, the Map, notifications, packages or the wizard. Not exported in a package.
- No avatar on New project / the wizard: it is set after creation, in Instructions.
- No image editing beyond a centered square crop (no zoom / drag cropper).
- No new place for the team block on the sidebar; it keeps its spot.
- No change for `nav` `top` beyond the brand name (see below); `menu` `side` needs a sidebar.

## Anti-goals

- An avatar must never make a project harder to recognize than today: no avatar = the same initial, same colors.
- The zones must not move or break anything for a theme that does not set them: the defaults (`icon`, `top`) are
  pixel-identical to today.
- An uploaded file is never served as anything but a PNG the server checked (no SVG or HTML from an upload is
  ever served).

## Part 1: project avatars

### Data

- Migration `051_project_avatar.sql`: `ALTER TABLE projects ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`.
- `store.Project.Avatar string` (json `avatar`), in `projectCols` / `scanProject`. Values:
  - `""`: none (the initial);
  - `"emoji:<text>"`: an emoji;
  - `"image:<name>.png"`: an image, `<name>` = the first 16 hex characters of the SHA-256 of the PNG bytes.
- Changed only through a dedicated store method (`SetProjectAvatar(id, value string) error`), like `SetFavorite`;
  `UpdateProject` and the project form never touch it.
- The image file lives in `<data>/projects/<pid>/avatar/<name>.png`. Only the current file is kept: on a new image
  or emoji or removal, the folder's other files are deleted after the row is saved. Deleting the project already
  removes `<data>/projects/<pid>` (api_projects.go), which takes the avatar with it.

### API

- `PUT /api/projects/{id}/avatar`:
  - multipart with one file field `image`: at most 512 KB, must sniff as `image/png` (`http.DetectContentType`)
    and fully decode with stdlib `image/png` (`png.Decode`), at most 1024 x 1024 px. The server re-encodes the
    decoded image with `png.Encode` and stores that (so only bytes it produced itself are ever served); `<name>`
    is the hash of the re-encoded bytes. Row set to `image:<name>.png`. (My call: re-encode, from the builder
    check.)
  - or JSON `{"emoji": "🦊"}`: valid UTF-8, 1 to 32 bytes, no ASCII characters (so no letters, digits,
    whitespace or controls; ZWJ sequences and variation selectors pass). Keycap emoji (1️⃣, #️⃣) contain ASCII and
    are refused; that is accepted (my call). Row set to `emoji:<text>`.
  - Avatar changes of one project are serialized (a per-project lock in the handler), so two quick uploads cannot
    delete each other's file.
  - Anything else: 400 with a message. Unknown project: 404.
  - Answers with the project's avatar view (below).
- `DELETE /api/projects/{id}/avatar`: row set to `""`, the folder emptied. 204.
- `GET /api/projects/{id}/avatar/{file}`: serves the file only when `{file}` equals the row's current image name;
  `Content-Type: image/png`, `X-Content-Type-Options: nosniff`, `Cache-Control: public, max-age=31536000,
  immutable` (the name changes with the content). Otherwise 404.
- The project JSON everywhere (`/api/projects`, `/api/projects/{id}`) carries `avatar` as stored. The client builds
  the image URL from it (`/api/projects/<id>/avatar/<name>.png`).
- Under `/api/projects*`, so the client project cache (project-cache.js) refreshes after a change as it does for
  any non-GET there.

### UI

- `static/js/project-mark.js` (new), `projectMark(p, cls)`: the one function that draws a project's mark. It
  returns a `span` with the given class (`ptab-ini`, `proj-ini`, `rr-ini`...) holding:
  - an `img` (`alt=""`, `draggable=false`, `object-fit: cover`) for `image:`;
  - the emoji text for `emoji:` (sized by the class, no tone background: a neutral `var(--card)` tile);
  - otherwise the initial on `toneOf(p.name)` exactly as today.
  The pure part (parsing the stored value into `{kind, emoji|url}`) is in `project-mark-logic.js`, tested with
  `node --test` (none / emoji / image / garbage = none).
- Used in: project-tabs.js (row 1 tabs and the side / rail list), projects.js `projectInitial` (cards, list) and
  a new small mark before the name in the Projects table row, recent-rail.js (`.rr-item`; today the initial is
  drawn through `--tone` / `--ink` on the item, it gets a child mark instead). Each place keeps its current size;
  the image / emoji fill the same square.
- Editing: Instructions > General, a new "Avatar" field at the top of the first column: the current mark (64 px),
  then **Upload image…**, **Emoji…** and **Remove** (only when set). Saved at once (its own request), not by the
  form's Save, with a toast on error.
  - Upload: a file input (`accept="image/*"`). The browser loads the file into an `img` (object URL), draws it
    into a 256 x 256 canvas with a centered square crop ("cover"), and sends `canvas.toBlob("image/png")`.
    An SVG goes through the same path (rasterized). A file the browser cannot decode: toast "That image could not
    be read.".
  - Emoji: a small popover with a grid of about 48 curated emoji (projects-ish: tools, animals, objects, symbols)
    and a text field "or type / paste one"; the first grapheme of the field (Intl.Segmenter) is what is sent.
  - Paste (Cmd+V) of an image while the Avatar field has focus is a plus, left to the builder.
- The avatar also shows at once in the tabs and sidebar of the open page after a change (re-read the project list
  through the cache, as after favorite).

## Part 2: theme-driven sidebar

### Two new zones

| Zone | Variants (first = default) | What changes |
|---|---|---|
| `brand` | `icon` · `name` | `name`: "HobStack" next to the logo in `--display`, with `nav` `side` and `top`. `rail` has no room: always the icon. |
| `menu` | `top` · `side` | `side`: with `nav` `side` / `rail`, the main menu (Projects, Library, Gallery, Settings) is a block at the bottom of the sidebar, on every page (project pages too), and row 2 no longer shows it. With `nav` `top` (and under 1100 px, where `nav` falls back to top) it stays on row 2. |

- Plumbing, the same as the `projects` zone added before: `themes.Zones` (+ manifest `Layout.Brand` / `Layout.Menu`
  and their validation), appprefs overrides, `checkAppearance`, theme-logic.js `ZONES`, the attribute lists in
  theme.js and the inline bootstrap in index.html (`data-brand`, `data-menu`), Settings > Appearance rows with
  schematic tiles and text, docs/themes.md (zones table, attribute list, stable contract classes).
- Markup (ui.js): row 1 always holds the brand name (`span.logo-name`, text = the app's display name, "HobStack")
  next to `.logo`, and a `nav.side-menu` with the four links (each an inline SVG icon + label, `aria-current` on the
  active one); CSS shows them only when their attributes ask for it (`html[data-brand="name"]` with nav side / top;
  `html[data-menu="side"][data-nav="side"|"rail"]`), and then hides `.tb-row2 .mainnav`. The active link comes
  from the route, so the breadcrumb sub-pages light their section too (my call, from the builder check): a pure
  `menuSection(hash)` (tested) maps `#/` and `#/setup*` / `#/new` to projects, `#/library*` to library,
  `#/gallery*` to gallery, `#/settings*` to settings, and project pages (`#/p/...`) to none. `topbar()` keeps its
  signature.
- With `brand` `name` and `nav` `top`, the name hides when row 1 gets tight (a width the builder picks), so the
  project tabs keep their room.
- Sidebar order, `menu` `side`: logo / brand, project tabs (they scroll), team block (project pages), the menu
  block pinned at the bottom, the update badge above it. In `rail` the links are icons with a tooltip (`title`).
- Row 2 with `menu` `side` on the four main pages: the left part is empty (the page's own search / buttons stay);
  the breadcrumb pages and project pages are unchanged.

### Built-in themes

- Default: unchanged (`icon`, `top`).
- Neon night (`side`): `brand` `name`, `menu` `side`.
- Sakura (`rail`): `menu` `side` (icons).
- TestBuiltinThemesValid keeps importing them.
- The user's own themes (Arcane Grimoire, Pixel Quest in ~/HobStack/themes, outside the repo) get the same lines
  in their theme.json after the feature lands; not part of this branch.

## Constraints

- Go stdlib only for images (`image`, `image/png`); no new dependency.
- Everything in English (UI, code, docs); CLAUDE.md gets a "Done" entry.
- Conventions: `go vet ./...`, `go build -race`, `node --check` on the touched modules as .mjs, the jstest suite,
  cross-compile checks.
- UI verified with headless Chrome screenshots on an isolated instance, never on port 7777.

## Left to the builder

- The exact curated emoji list, the icons of the four menu links, sizes and spacing of the menu block and the
  brand name, the Settings tiles' drawings.
- Whether paste-to-avatar is included.
- Splitting the work into tasks (avatar backend, avatar UI, zones plumbing, sidebar markup / CSS, built-ins + docs
  is the natural order).
