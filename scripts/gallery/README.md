# HobStack gallery

The gallery is a small GitHub repo, `vladutt/hobstack-gallery`, that holds one file: `index.json`.
A scheduled GitHub Action rebuilds it every 30 minutes from every public repo that has the topic
`hobstack-package` and a valid `hobstack.json` at its root. HobStack reads that file.

## Set it up

1. Create the public repo `vladutt/hobstack-gallery`.
2. Copy `index.yml` from this folder to `.github/workflows/index.yml` in that repo.
3. In the repo's Settings > Actions > General > Workflow permissions, choose "Read and write permissions".
4. Run the workflow once by hand (Actions > Build gallery index > Run workflow). It commits `index.json`.

## How it works

- The builder is `cmd/hobstack-gallery` in the HobStack repo (`internal/pkgs/indexbuild.go`); the Action checks
  HobStack out and runs `go run ./cmd/hobstack-gallery -out ../index.json`.
- Repos with an invalid or missing `hobstack.json` are logged and left out.
- `index.json` is rewritten only when the list of packages changes (the `generated` time is ignored), so there is
  no commit when nothing changed.
- GitHub turns scheduled workflows off in a public repo after 60 days without activity. Because `index.json` is
  committed only on change, the workflow makes an empty "Keep the scheduled index alive" commit when the last commit is
  older than 50 days.
- The `vladutt/hobstack` repo must be public: the second checkout is unauthenticated.
- If GitHub's search is rate limited the run fails and the previous `index.json` stays.
