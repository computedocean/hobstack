# Example themes and mods

Ready-made themes and mods for HobStack. Each folder imports as it is:

- **Themes** (`themes/<slug>/`): Settings > Appearance > Import theme…, or drop the folder (or a zip of it) on the
  section. The format is in [docs/themes.md](../docs/themes.md).
- **Mods** (`mods/<slug>/`): Gallery > Mods. Paste `vladutt/hobstack/examples/mods/<slug>` in the GitHub field, choose
  a zip of the folder, or drop the folder on the tab. The format is in [docs/mods.md](../docs/mods.md).

Each release attaches every folder as `theme-<slug>.zip` / `mod-<slug>.zip` (scripts/build-examples.sh), and the landing
page's Gallery reads the latest release from GitHub in the browser, so a change here reaches the site with the next
release, with no rebuild of the site. `go test ./internal/web -run TestExample` checks that every folder imports.

Fonts are bundled under the SIL Open Font License (`OFL.txt` next to them).
