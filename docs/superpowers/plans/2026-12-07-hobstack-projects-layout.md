# Projects page layout from the theme: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a sixth layout zone, `projects` (`table` · `cards` · `list`), chosen by the theme or overridden in Settings > Appearance, decides how the Projects page shows the projects.

**Architecture:** the zone goes through the same pipeline as the other five: Go validates it (themes.Zones, Manifest.Layout, appprefs.Appearance, PUT /api/appearance), theme-logic.js merges it, and the bootstrap sets `data-projects` on `<html>`. projects.js reads the attribute and renders one of three views from the same data. It redraws when the attribute changes (MutationObserver).

**Tech Stack:** Go (stdlib), vanilla JS modules, CSS (static/app.css, static/layouts.css).

**Spec:** docs/superpowers/specs/2026-12-07-hobstack-projects-layout-design.md (the zones and theme format are in docs/themes.md and docs/superpowers/specs/2026-12-07-hobstack-themes-layout-design.md)

## Global Constraints

- Everything in English: UI text, comments, docs, commit messages.
- No new dependencies.
- Before committing:
  - `go vet ./...` and `go build -race ./...` pass;
  - the cross builds `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack` and `GOOS=windows go build ./cmd/hobstack` pass;
  - each changed .js file, copied to the scratchpad as .mjs, passes `node --check`;
  - `node --test scripts/jstest/*.test.mjs` passes.
- `table` is the default and the first variant. With `table` (no theme, Default) the Projects page stays pixel-identical: check it with `cmp` on before/after screenshots.
- UI checks run only on an isolated instance (own HOME, port ≠ 7777) with headless Chrome over CDP. Never touch port 7777.
- The JS and Go zone lists stay identical (same keys, same order).

## Review Focus

- A theme with `"projects": "cards"` switched while the Projects page is open: the page redraws in the new view and keeps the search text, the category filter and the setup cards. Covered in Task 2.
- Star toggled in cards/list: it saves and repaints exactly like in the table. Covered in Task 2.
- Category label click inside a card: it filters, and does not open the project. Covered in Task 2.
- Narrow windows (700 px): cards reflow to one column and list rows wrap without horizontal scroll. Covered in Task 2.
- A user theme with an unknown `layout.projects` value: the import is refused with an error that names the zone. Covered in Task 1.

---

### Task 1: the `projects` zone through the pipeline

**Files:**
- Modify:
  - `internal/themes/manifest.go`: `Layout.Projects`, Zones `"projects": {"table","cards","list"}`, the validation map;
  - `internal/appprefs/appprefs.go`: `Appearance.Projects`, `Empty()`;
  - `internal/web/api_themes.go`: wherever the zones are listed for PUT validation or the view;
  - `internal/web/static/js/theme-logic.js`: ZONES;
  - `internal/web/static/index.html`: bootstrap ATTRS gets `data-projects`;
  - `internal/web/static/js/appearance-settings.js`: ZONE_TEXT `projects: ["Projects page", "How the list of projects is shown.", {table:"Table", cards:"Cards", list:"List"}]` and three schematics.
- Test: `internal/themes/manifest_test.go`, `internal/web/api_themes_test.go`, `internal/appprefs/*_test.go`, `scripts/jstest/theme.test.mjs`. If the bootstrap-parity test checks ATTRS, it must still pass.

**Interfaces:**
- Produces:
  - `<html data-projects="table|cards|list">`, always set by applyAppearance and the bootstrap (default `table`);
  - `ZONES.projects` in theme-logic.js;
  - `themes.Zones["projects"]`.

- [ ] **Step 1: Failing tests.**
  - `Parse` accepts `layout.projects` = `cards` and refuses `"projects":"tiles"` with a ManifestError whose text contains `projects`.
  - PUT /api/appearance accepts `overrides.projects` = `list` and refuses `grid` with 400.
  - `Appearance{Projects:"cards"}.Empty()` is false.
  - In JS, `mergeAppearance` with a manifest `layout.projects: "cards"` gives attrs `data-projects` = `cards`, and an override `list` wins.
  - `ZONES.projects` deep-equals `["table","cards","list"]`.
- [ ] **Step 2: Run them and see them fail.** `go test ./internal/themes/ ./internal/web/ ./internal/appprefs/` and `node --test scripts/jstest/theme.test.mjs`.
- [ ] **Step 3: Implement** in the files above, following each file's existing pattern for `density`. The schematics are 48×32 currentColor drawings built with svg() like the others:
  - table = a header line plus rows with column ticks;
  - cards = a 3×2 grid of small rects;
  - list = stacked rounded bars.
- [ ] **Step 4: Run all checks** (Global Constraints) and see them pass.
- [ ] **Step 5: Commit** `themes: a projects zone (table, cards, list)`.

### Task 2: the cards and list views, built-ins, docs

**Files:**
- Modify:
  - `internal/web/static/js/projects.js`;
  - `internal/web/static/layouts.css`: the `.proj-cards` / `.proj-card` / `.proj-list` styles; all scoped by class, so they are inert with `table`;
  - `internal/web/static/themes/neon-night/theme.json`: `"projects": "cards"`;
  - `internal/web/static/themes/sakura/theme.json`: `"projects": "list"`;
  - `docs/themes.md`: the zones table, the theme.json example and the stable contract classes;
  - `CLAUDE.md`: the "Done (themes with layout …)" entry gets the projects zone.
- Outside the repo: `~/HobStack/themes/arcane-grimoire/theme.json` gets `"projects": "cards"`. Re-zip it as `~/HobStack/themes/arcane-grimoire.zip` (excluding .DS_Store).

**Interfaces:**
- Consumes: `document.documentElement.dataset.projects` from Task 1.
- Produces: the classes `.proj-cards` (the grid), `.proj-card` (a tile), `.proj-list` (the list), `.proj-row` (a list row).

- [ ] **Step 1: Refactor projectsView.**
  - Keep data loading, setups, the chips, the search and the empty state.
  - Build a `view()` that returns the table (today's code, unchanged markup), the cards grid or the list for the current `data-projects`. Unknown or absent values fall back to `table`.
  - The rows array keeps `{p, node}` so `filter()` hides nodes the same way in every view. The "No project matches." line exists in each view.
  - A MutationObserver on `document.documentElement` (attributeFilter `["data-projects"]`) rebuilds the view in place, then runs `filter()`, so the search and the category survive. It is disconnected in the teardown function the view already returns.
- [ ] **Step 2: The two views reuse projectRow's pieces.** Extract small helpers instead of duplicating: the star button with its save/rollback, the badges, the team stack, the progress bar, the activity sparkline and the cost.
  - **Card:**
    - a top row with the colored initial (same color as the project tabs; reuse its helper) and the name with its badges, plus the star;
    - the status line with the goal (one line, ellipsis);
    - the category label (click = filter, stopPropagation);
    - lead and team avatars;
    - the progress bar with done/total;
    - the sparkline and the cost on the bottom row;
    - a click anywhere that is not a link/button opens the project, like the row;
    - `needs-you` styling with the amber border, like the row's `needs-you-row`.
  - **List row:** a single flex row with the initial, the name with its status and badges (grows), the team stack, the progress and the cost on the right. It wraps under 700 px.
  - **Grid:** `repeat(auto-fill, minmax(280px, 1fr))` with gap `var(--sp-3)`. Colors come only from theme variables; use `--radius` / `--radius-sm` / `--border-w` / `--shadow` like the other surfaces.
- [ ] **Step 3: Verify on an isolated instance** with 4+ projects (seed through the API; one with a category, one with a pending question if you can, one with cost/activity if the seed allows).
  - Before/after `cmp` of the Projects page in Default (`table`): it must be byte-identical.
  - Screenshots of cards and list under Default, Neon night, Sakura and the user's Arcane Grimoire (import it from ~/HobStack/themes/arcane-grimoire through the API, as a folder upload with `X-HobStack: 1`). Add 700 px shots.
  - Real CDP clicks:
    - the star in a card toggles, and GET /api/projects shows the change;
    - a category label in a card filters without navigating;
    - a card click navigates to `#/p/<id>`.
  - Switch `overrides.projects` with PUT /api/appearance while the page is open. Confirm the redraw keeps the typed search.
- [ ] **Step 4: Built-ins, docs and the user's theme** as listed under Files. `TestBuiltinThemesValid` must still pass.
- [ ] **Step 5: Run all checks** (Global Constraints).
- [ ] **Step 6: Commit** `ui: projects as cards or a list, from the theme`.
