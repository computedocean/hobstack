# Example themes and mods

Ready-made themes and mods for HobStack. Each folder imports as it is:

- **Themes** (`themes/<slug>/`): Settings > Appearance > From GitHub with `vladutt/hobstack/examples/themes/<slug>`
  (or a github.com link to the folder), Import theme… with a zip of the folder, or drop the folder on the section. The
  format is in [docs/themes.md](../docs/themes.md).
- **Mods** (`mods/<slug>/`): Gallery > Mods. Paste `vladutt/hobstack/examples/mods/<slug>` in the GitHub field, choose
  a zip of the folder, or drop the folder on the tab. The format is in [docs/mods.md](../docs/mods.md).

The landing page's Gallery reads this folder from GitHub in the browser (main branch), links each card to its folder
here and gives a prompt that has an agent install it through HobStack's API, so a change pushed here shows on the site
at once. `go test ./internal/web -run TestExample` checks that every folder imports.

Fonts are bundled under the SIL Open Font License (`OFL.txt` next to them).
