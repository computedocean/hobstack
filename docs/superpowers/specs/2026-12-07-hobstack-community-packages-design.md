# HobStack community packages: team templates and workflows (design)

Date: 2026-12-07. Branch: `community-packages`.

## Intent

HobStack should grow a community around it. People share what makes their HobStack setup good: the team
(agents, hierarchy, reviewers, instructions, tools) and the way the team works (own columns, recurring tasks,
command rules, starting memory, brief). Later the same channel carries themes and plugins.

This is the first of four sub-projects, in this order:
1. **This design**: the package format, the gallery, install / apply, Share as template and Publish to GitHub,
   with two kinds of content: `team` and `workflow`.
2. Themes (component-based UI, WordPress-style templates with `<hs-...>` tags; the current UI becomes the
   `default` theme).
3. Plugins with code (permissions, isolation, UI slots in themes).

Sub-project 1 has to make publishing cheap (one click) and applying safe (you see everything before it lands),
and it has to be shaped so themes and plugins fit later without a rewrite.

Prior art: Herdr (herdr.dev) indexes public GitHub repos tagged `herdr-plugin` that carry a manifest, every
30 minutes, with no review queue; install is `herdr plugin install owner/repo`, with `min_herdr_version` and a
pinned ref. We take the zero-friction discovery and the version gate. Herdr has no safety model; HobStack
needs one because its agents have Shell.

## Goals

- A package is a public GitHub repo (or a subfolder of one) with `hobstack.json` + `README.md` (+ optional
  screenshot). It carries a `team`, a `workflow`, or both.
- A workflow can stand alone: it declares **roles**; when applied, each role is mapped to an agent of the target
  project (suggested automatically, editable).
- The **Gallery** page lists the community packages from a single `index.json` built by a GitHub Action every
  30 minutes from repos tagged `hobstack-package`. Search, filter by kind, sort.
- **Use** a package: on a **new project** (the wizard's review step, prefilled, no analysis) or on an
  **existing project** (team under an agent you pick, workflow merged in). Everything applied is a copy owned by
  the project; the project remembers which package and version it came from.
- **Install from URL** (`owner/repo`, `owner/repo/sub/path`, a github.com URL) and **Import from folder**
  (local packages, testing your own).
- **Share as template** on a project: pick what goes in, HobStack strips what is personal, proposes roles, shows
  the resulting `hobstack.json`; then **Save to folder** or **Publish to GitHub** (through `gh`: create the
  public repo, push, add the topic). Re-publishing a new version pushes to the same repo.
- **Update available**: the project shows when a newer version of the package it came from exists, with what
  changed. Nothing is changed automatically.

## Non-goals (this sub-project)

- Themes and plugins (sub-projects 2 and 3); `skill` / `mcp` content in packages (Library already covers it;
  a later version can route those kinds to Library).
- Merging package updates into a project (only the notice + the diff).
- Ratings, comments, moderation, accounts, a hosted server. The gallery is a static file.
- Private repos, GitHub tokens on the user's side, hosts other than GitHub.
- Several packages per repo in the gallery (a repo = one package; Install from URL accepts a subfolder).
- Project folders in templates (paths are personal; the team goes into one folder the user picks).

## Anti-goals (a failure even if it works)

- Applying a package changes something the user did not see in the preview.
- A package gives an agent Shell / packages / web, or a command `allow` rule, without it being pointed out.
- Share as template leaks absolute paths, folder names, account ids, secrets, or memory the user did not pick.
- A broken or hostile `hobstack.json` crashes a page, or a package from the gallery can make HobStack fetch or
  write outside its own folders.
- Publishing needs more than HobStack + a logged-in `gh`.

## Constraints

- Minimal dependencies: the manifest is JSON (no TOML library). No new third-party dependency anywhere; the
  gallery builder may link the app's existing packages (and so its existing dependencies) to share validation.
- Go module is `hobstack` (not go-gettable): the gallery Action checks out `vladutt/hobstack` and runs the
  builder from there.
- Everything in English (UI, errors, docs, comments).
- Reuse, do not duplicate: GitHub download / archive walking / commit lookup from `internal/skillsrc`
  (`Remote`, `download`, `walkArchive`, `writeEntry`, `HeadCommit`, `PathCommit[At]`, error kinds); the team
  shape and validation from `internal/setup` (`Proposal`, `ProposedAgent`, `ValidateProposal`, `Members`,
  `MembersIn`); store functions `CreateProjectWithTeam`, `AddAgents`, `SaveStages`, `team.CreateRecurring`,
  `SetCommandRules`, `CreateMemory`, `UpdateProject`.
- `go vet ./...`, `go build -race`, the cross-compiles and `node --test scripts/jstest/*.test.mjs` pass; JS is
  checked with `node --check` on an `.mjs` copy.

## Approaches considered

- **A. New kinds in Library** (`team`, `workflow` in `library_items`): reuses versions, sources, the item page.
  But Library means "installed and loaded into every run"; a template is applied once and copied, so most of
  Library's logic does not fit, and the `kind` CHECK forces a table rebuild.
- **B. A new package layer above Library (chosen).** A `packages` store for downloaded packages; what "install"
  means depends on the kind: team / workflow are applied to a project as a copy; later theme = activated, plugin
  = installed with permissions, skill / mcp = handed to Library. Reuses `skillsrc` for fetching and
  `setup.Proposal` for teams. More code up front, but the only option where themes and plugins fit later.
- **C. No local store**, apply straight from GitHub and remember only the source: simplest, but no list of
  what you have, no update notice, no offline, no room for themes / plugins.

The user picked B.

## Design

### 1. The package (`hobstack.json`)

```json
{
  "schema": 1,
  "name": "Laravel API team",
  "version": "1.2.0",
  "minHobstack": "1.6.0",
  "description": "A lead, two backend devs and a reviewer for Laravel APIs.",
  "author": "someone",
  "license": "MIT",
  "tags": ["laravel", "php", "api"],

  "roles": [
    { "id": "lead", "title": "Lead", "description": "Splits the work", "agent": "Ana", "match": ["lead"] },
    { "id": "qa", "title": "QA", "description": "Tests every change", "match": ["qa", "test", "review"] }
  ],

  "team": {
    "agents": [
      { "name": "Ana", "role": "Tech lead", "model": "opus", "responsibilities": "...",
        "reportsTo": "", "reviewedBy": "", "background": "...", "instructions": "...",
        "doneDef": "...", "tools": ["write", "shell", "git"] }
    ]
  },

  "workflow": {
    "brief": { "goal": "...", "context": "..." },
    "stages": [ { "name": "QA", "kind": "check", "roles": ["qa"] } ],
    "recurring": [
      { "title": "Weekly dependency audit", "description": "...", "role": "lead",
        "schedule": { "kind": "weekly", "at": "09:00", "weekdays": ["mon"] }, "autoAccept": false }
    ],
    "commandRules": [ { "prefix": "php artisan migrate:fresh", "mode": "block" } ],
    "memory": [ { "key": "conventions.api", "summary": "...", "body": "..." } ]
  }
}
```

Rules:
- `schema` is required; a major the app does not know = refused ("This package needs a newer HobStack").
  Unknown fields are ignored.
- Required: `schema`, `name` (max 80), `version` (semver), and at least one of `team` / `workflow`.
  `minHobstack` (semver) newer than `config.Version` = refused; `dev` builds accept everything.
- `team.agents`: the `setup.ProposedAgent` fields without `folder`; links by name; validated like the wizard
  (max 12 agents, same length limits, no cycles, at least one root, unique names, not "You", unknown model =
  sonnet). Tools may be any of `prompt.ValidTools` (write, shell, packages, git, web), not only the wizard's
  safe set; the preview flags shell / packages / web.
- `roles`: id `^[a-z][a-z0-9-]{0,30}$`, unique, max 12; `title` max 40, `description` max 300. `agent` binds the
  role to an agent of the package's own team (must exist there). `match`: words used to suggest an agent of the
  target project (max 8).
- `workflow` refers to agents **only through roles** (`stages[].roles`, `recurring[].role`); every role used
  must be declared. A recurring task without `role` goes to the first stage (as today, the project must then
  have stages).
- `stages`: max 12, name max 40, kind work / check (as `saveStages`). `recurring`: max 20, title / description
  as `team.RecurringInput.clean`, schedule as `schedule.Spec` (weekdays as `mon`..`sun`, at `HH:MM`).
  `commandRules`: max 50, through `prompt.ValidateRules`. `memory`: max 50, through `NormalizeMemoryKey` and the
  memory limits. `brief.goal` max 2000, `brief.context` max 20000.
- Package files that are read: `hobstack.json` (max 256 KB), `README.md` (max 256 KB), `screenshot.png|jpg|webp`
  (max 2 MB). Everything else in the folder is ignored. Total download capped as in `skillsrc` (50 MB archive).
- Validation lives in one Go package (`internal/pkgs`) shared by the app and the gallery builder.

### 2. Store

Migration 049:
- `packages`: id, `source` ('github' | 'local'), repo, path, ref (commit), version, name, description,
  author, manifest (the JSON as fetched), dir (copy on disk), latest (latest known commit), latest_version,
  checked_at, fetched_at. UNIQUE(source, repo, path, version).
- `project_packages`: project_id, package_id, applied_at, parts (JSON: which of team / workflow / items were
  applied, and the role -> agent mapping). One row per application (a project can apply several packages).
- `published_packages`: project_id, repo, path, version, published_at (to re-publish to the same repo).

Files: `~/.hobstack/packages/<id>/` holds the fetched `hobstack.json`, README and screenshot (through
`os.OpenRoot`, like Library).

### 3. Fetching (`internal/pkgs`)

- GitHub: `HeadCommit` / `PathCommit`, then the codeload tarball at that commit through `skillsrc`'s
  `download` + `walkArchive`, keeping only the files listed above from the package folder. `skillsrc.fetch` is
  skill-specific (SKILL.md picking); generalize the archive part into a function both use, without changing
  skill behaviour.
- Local: Import from folder reads the same files from a folder the user picks (the app window's file picker or
  a path field), `source = local`.
- Update check: for applied / installed GitHub packages, hourly next to `syncSkillSources`, at most once per
  24 h per package, as `CheckSource` (path commit); when the commit changed, fetch only `hobstack.json` to read
  `latest_version`. Rate limit stops the loop, as today.

### 4. The gallery

- **Index** (`index.json`, served from the gallery repo through raw.githubusercontent):
  `{ "schema": 1, "generated": "<RFC3339>", "packages": [ { "repo", "path": "", "name", "description",
  "author", "version", "tags", "kinds": ["team","workflow"], "agents": N, "roles": N, "stars", "updatedAt",
  "minHobstack", "commit" } ] }`.
- **Builder**: `cmd/hobstack-gallery` (stdlib): GitHub search `topic:hobstack-package` (token from the Action),
  paginated up to the API's 1000; for each repo fetch `hobstack.json` from the default branch, validate with
  `internal/pkgs`, skip invalid ones (logged), write `index.json`. `scripts/gallery/` holds the Action
  (`*/30 * * * *`, checks out `vladutt/hobstack` and the gallery repo, runs the builder, commits `index.json`
  only when it changed) and a README for setting up `vladutt/hobstack-gallery`. The user creates that repo.
- **App**: `config.GalleryURL` (default the raw URL of `vladutt/hobstack-gallery/main/index.json`, overridable
  with `HOBSTACK_GALLERY_URL`, http/https only); fetched with a timeout, cached 10 min in memory, last good copy
  kept on disk for offline. Search (name, description, tags, author; no diacritics / case), filter All / Teams /
  Workflows, sort Popular (stars) / New / Updated.

### 5. UI

- Main nav: Projects, Library, **Gallery**, Settings. `#/gallery` (cards: name, kinds, agents / roles counts,
  stars, author, version; a badge "Used in N projects" for packages already applied). Buttons: Install from
  URL, Import from folder.
- Opening a gallery card does **not** install anything (decided after the builder check): the server fetches
  the package at the index's `commit` into a cache keyed by repo + path + commit
  (`~/.hobstack/packages/cache/`, pruned to the 50 most recent), and the page is addressed by the source,
  `#/gallery/<owner>/<repo>[/<path>]`. Only Use (apply / new project) or Install from URL / Import from folder
  writes a `packages` row (copied from the cache). Installed packages are listed under a "Your packages" filter
  on the Gallery page, with Remove (the row and its files; projects keep what was applied and the origin
  label turns plain text). The hourly update check covers only `packages` rows.
- The package page: README (md-doc.js), screenshot, what it contains (agents with tools, roles,
  stages, recurring with schedule in words, command rules, memory keys), source link, version, `minHobstack`.
  **Use on a new project** / **Use on a project…**.
- **New project** (decided after the builder check): the wizard starts at step 1 as usual (folder(s), account,
  category), with a "From package <name>" banner and **no analysis**: Next creates a setup session already
  Ready, with the proposal from `team` (name / goal / context from the package and the brief), and lands on
  step 3. The workflow parts sit **beside** the proposal (not inside `Proposal`, not in Undo): an extra section
  at step 3 with the same checkboxes and role table as on an existing project (roles bound to package agents are
  prefilled). Create = the project, the team and the workflow in one transaction; on error nothing is created.
  The HobStack chat panel at step 3: a session from a package has no Claude session, so the first chat message
  starts a fresh analyst run (read-only, on the chosen folders, the account from step 1) whose turn includes
  the current proposal and the request ("adapt this team to the code"); from then on chat resumes that session
  as today. Chat changes only the team proposal; the workflow section is edited by hand.
- **Existing project** `#/p/<pid>/apply/<packageId>`, one page:
  - Team: "Add under" (an agent of the project, or "as roots"); name clashes get " 2" (editable).
  - Roles: a table role -> agent (select), suggested by `match` words against agent name / role /
    responsibilities, then the package's own agents if the team is applied too; a role left unmapped skips the
    items that use it (shown).
  - Workflow items, each with a checkbox (all on): stages (appended; a name clash = skipped, shown), recurring
    tasks, command rules (compared with the project's **effective** rules, global included: a rule that is the
    same or stricter than the effective one is added as a project override and checked; a rule that would
    loosen it, e.g. `allow` over a global `ask`, and any `allow` on a prefix with no rule, is flagged and
    **unchecked by default**: the user must tick it; strictness order: block > ask > allow), memory
    (create-only; an existing key is skipped, shown; author "Package <name>"), brief (only fills empty fields).
  - **Flagged** (amber, always visible): agents with shell / packages / web, `allow` rules, and the full
    instructions of every agent (collapsed blocks, but counted: "3 agents with instructions — read them").
  - Apply = one transaction (store), then the usual SSE refresh; a toast with "Open project".
- Project: Instructions > General shows "From <package> v1.2" (link) and, when known, "v1.3 available" with the
  changes (a diff of the two manifests, by section). No apply button for updates in this version.
- **Share as template** (`#/p/<pid>/share`, from the project's Open menu and Instructions):
  - Fields: name, description, version (bumped from the last publish), tags, license (default MIT), author
    (from `gh`, editable).
  - Pick: agents (all on; links to unpicked agents dropped), stages, recurring tasks, command rules (the
    project's own override only), brief (off by default), memory (off by default, then per key).
  - Every agent referenced by a picked stage / recurring task becomes a role (id from its name, editable title),
    bound to the agent when the agent is in the package too.
  - Stripped always: folder paths and names, account, budget / autonomy / parallel settings, sessions, task
    history, secrets. Instructions, background and memory bodies are scanned for absolute paths under the
    user's home and for token-like strings (`sk-`, `ghp_`, `github_pat_`, `AKIA`, `xox[bp]-`, private key
    headers): shown as warnings with the line, not removed silently.
  - Preview: the exact `hobstack.json` and a generated `README.md` (description + what it contains), editable
    before saving.
  - **Save to folder** (default `~/HobStack/packages/<slug>/`, revealed in Finder / Explorer).
  - **Publish to GitHub**: shown when `gh` is found (PATH, Homebrew, the usual places) and `gh auth status`
    passes; otherwise a line explaining how (install `gh`, `gh auth login`) and only Save to folder. First
    publish: `gh repo create <owner>/<slug> --public --source <dir> --push --description ...`, then
    `gh repo edit --add-topic hobstack-package`. Later publishes to the same repo (from `published_packages`):
    commit "v<version>" and push; the version must be higher than the last published one. Commands are run
    without a shell, with their output shown live; the gallery picks it up within 30 minutes (said in the UI).

### 6. API (sketch; final names are the builder's)

`GET /api/gallery` (index + status), `GET/POST /api/packages` (list, install from URL / folder),
`GET /api/packages/{id}`, `POST /api/packages/{id}/preview` (project id + choices -> what would change, flags),
`POST /api/packages/{id}/apply`, `POST /api/packages/{id}/new-project` (creates the setup session),
`GET /api/projects/{id}/share` (draft), `POST /api/projects/{id}/share/save`, `POST /api/projects/{id}/share/publish`,
`GET /api/gh/status`. Non-GET requests follow the existing JSON / X-HobStack rule.

## Left to the builder

- Exact Go package boundaries inside `internal/pkgs` (manifest, fetch, apply, share), names of endpoints and JS
  files, the shape of the wizard change that accepts a package-made session.
- How the role suggestion scores matches (simple word overlap is enough).
- The manifest diff presentation for "update available".
- Gallery page layout details, following the current UI (cards like Library, the existing theme).
- Tests: manifest validation (table tests), role suggestion, apply in one transaction (rollback on error),
  share stripping and the secret scan, the gallery builder against a fake GitHub (`HOBSTACK_*` URL overrides as
  in `skillsrc`), `gh` calls behind an interface.
