# Example themes and mods

Ready-made themes and mods for HobStack. Each folder imports as it is:

- **Themes** (`themes/<slug>/`): Settings > Appearance > Import theme…, or drop the folder (or a zip of it) on the
  section. The format is in [docs/themes.md](../docs/themes.md).
- **Mods** (`mods/<slug>/`): Gallery > Mods. Paste `vladutt/hobstack/examples/mods/<slug>` in the GitHub field, choose
  a zip of the folder, or drop the folder on the tab. The format is in [docs/mods.md](../docs/mods.md).

The landing page (hobstack.app) builds its downloads from these folders at the latest release tag, so a change here
reaches the site with the next release. `go test ./internal/web -run TestExample` checks that every folder imports.

Fonts are bundled under the SIL Open Font License (`OFL.txt` next to them).
