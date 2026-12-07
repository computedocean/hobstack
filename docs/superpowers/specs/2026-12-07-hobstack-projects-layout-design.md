# Projects page layout from the theme (short design)

## Intent
The Projects page is always the same table. The user wants a theme to decide how projects are shown, for example as
cards, the same way a theme already decides the board, the chat and the navigation.

## Approaches
- A. A new layout zone `projects` with `table` and `cards`.
- **B (chosen). The same zone with three variants: `table` · `cards` · `list`.**
- C. Only theme.css restyling the table into cards. Refused: a table does not reflow cleanly into cards and would
  break on any markup change.

## Design
- A new zone `projects`: `table` (default, today's look) · `cards` · `list`. It is everywhere the other zones are:
  - themes.Zones and the manifest's `layout.projects` (Go is the validator);
  - appprefs.Appearance.Projects, the user override;
  - theme-logic.js ZONES;
  - the bootstrap ATTRS whitelist in index.html, as `data-projects` on `<html>`;
  - a Layout row in Settings > Appearance with SVG schematics.
- The variants are rendered by JS, not by CSS: projects.js reads `data-projects` and builds one of three views from
  the same data. All three keep the star, the category filters, the search, the "needs you" badge and opening the
  project on click. A change of appearance while the page is open redraws it.
  - `table`: unchanged, pixel-identical.
  - `cards`: a responsive grid of tiles (`repeat(auto-fill, minmax(280px, 1fr))`). Each tile has the colored initial
    and the name, the star, the status and the need-you badge, the category, the goal (one line), the lead and team
    avatars, the progress bar with done/total, the 7-day activity sparkline and the total cost.
  - `list`: compact full-width rows with no table header: initial, name and status, need-you badge, team avatars,
    progress and cost aligned to the right.
- Built-in themes: Neon night → `cards`, Sakura → `list`, Default → `table`. The user's Arcane Grimoire
  (~/HobStack/themes) → `cards`, re-zipped.
- Stable contract: the classes `.proj-cards`, `.proj-card` and `.proj-list` are added to docs/themes.md, with the zone
  in the zones table. The CLAUDE.md themes entry is updated.

## Left to the builder
The exact tile styling within the existing look, the hover state, and how the category label and goal are truncated.
