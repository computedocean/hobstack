# Community packages (team templates + workflows) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Packages (`hobstack.json` in a GitHub repo or a folder) carrying a team and/or a role-based workflow, a Gallery fed by a static `index.json`, apply to a new or existing project with a full preview, Share as template, Publish to GitHub through `gh`, and an "update available" notice.

**Architecture:** A new Go package `internal/pkgs` holds the manifest, fetching, the gallery client, the apply planner (pure: manifest + project state + choices -> preview and a store bundle), share/export and publish. `internal/store` gains three tables and two one-transaction writers (`ApplyBundle`, `CreateProjectWithBundle`). `internal/web` exposes it; `internal/setup` gains a package-made session. The UI adds `gallery.js`, `package-apply.js`, `package-share.js` and small changes to the nav, the wizard and Instructions. `cmd/hobstack-gallery` builds the index for the gallery repo's Action.

**Tech Stack:** Go 1.26 stdlib + existing deps (no new dependency), SQLite migrations, vanilla JS modules, `node --test`.

**Spec:** `docs/superpowers/specs/2026-12-07-hobstack-community-packages-design.md` (read it first; this plan does not repeat its rules).

## Global Constraints

- No new third-party dependency; the manifest is JSON.
- Everything in English: UI copy, errors, comments, docs, commit messages.
- `schema` = 1; a higher major is refused with "This package needs a newer HobStack". `minHobstack` newer than `config.Version` is refused the same way; `config.Version == "dev"` accepts everything. Compare with `selfupdate.Newer`.
- Limits (copy exactly): agents 12, roles 12 (id `^[a-z][a-z0-9-]{0,30}$`, title 40, description 300, match 8 words), stages 12 (name 40, kind work|check), recurring 20 (title 200, description 10000), commandRules 50, memory 50 (store key/summary 140/body 4000 rules), name 80, brief.goal 2000, brief.context 20000; files: `hobstack.json` 256 KB, `README.md` 256 KB, `screenshot.png|jpg|webp` 2 MB.
- Agent tools may be any of `prompt.ValidTools`; `shell`, `packages`, `web` are flagged in previews.
- Rule strictness: block > ask > allow. Package rules that loosen the effective rule, and any `allow` on a prefix with no effective rule, are flagged and unchecked by default.
- Gallery URL default `https://raw.githubusercontent.com/vladutt/hobstack-gallery/main/index.json`, override `HOBSTACK_GALLERY_URL` (http/https only); in-memory cache 10 min; last good copy on disk.
- Browsing cache: `<data>/packages/cache/`, keep the 50 most recent; installed packages in `<data>/packages/<id>/`; all file writes through `os.OpenRoot`.
- Topic `hobstack-package`; gallery Action cron `*/30 * * * *`.
- Checks before every commit that touches Go: `go vet ./...`, `go build -race ./...`; JS: copy to `.mjs` in the scratch dir and `node --check`; `node --test scripts/jstest/*.test.mjs`. Final task also: `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack` and `GOOS=windows go build ./cmd/hobstack`.

## Review Focus

1. A manifest whose workflow uses a role that the user leaves unmapped: the items using it are skipped and listed, nothing half-applied (test in Task 5: `TestBuildSkipsUnmappedRole`).
2. Applying to a project whose agents/stages changed since the preview was drawn (agent deleted, stage name now taken): apply re-plans server-side from the posted choices and fails with 409 + a fresh preview instead of writing stale ids (test in Task 7: `TestApplyStaleChoicesConflict`).
3. A hostile `hobstack.json`: wrong types, 10 000 agents, a `../` path in `Install from URL`, a symlinked file in Import from folder — refused with a readable error, nothing written (tests in Tasks 1 and 2).
4. Share on a project whose agent instructions contain `/Users/<me>/...` and a `ghp_` token: both reported as warnings with field + line; nothing silently changed (test in Task 9).
5. Publishing again with the same or a lower version, or with `gh` logged out mid-way: refused before any git command / reported with gh's output, `published_packages` unchanged (test in Task 10).

---

### Task 1: Manifest types and validation

**Files:**
- Create: `internal/pkgs/manifest.go`
- Test: `internal/pkgs/manifest_test.go`
- Modify: `internal/selfupdate/selfupdate.go` (none if `Newer` already fits; do not change its behaviour)

**Interfaces:**
- Produces:
  ```go
  type Manifest struct {
      Schema int; Name, Version, MinHobstack, Description, Author, License string; Tags []string
      Roles []Role; Team *TeamPart; Workflow *WorkflowPart
  }
  type Role struct{ ID, Title, Description, Agent string; Match []string }
  type TeamPart struct{ Agents []setup.ProposedAgent }          // Folder must be ""
  type WorkflowPart struct {
      Brief *Brief; Stages []StagePart; Recurring []RecurringPart
      CommandRules []store.CommandRule; Memory []MemoryPart
  }
  type Brief struct{ Goal, Context string }
  type StagePart struct{ Name, Kind string; Roles []string }
  type RecurringPart struct{ Title, Description, Role string; Schedule SchedulePart; AutoAccept bool }
  type SchedulePart struct{ Kind string; EveryHours int; At string; Weekdays []string } // "mon".."sun"
  type MemoryPart struct{ Key, Summary, Body string }
  type ManifestError string // user-facing; Error() returns it
  func Parse(data []byte) (*Manifest, error)   // size cap, JSON decode (unknown fields ignored), Validate
  func (m *Manifest) Validate() error
  func (s SchedulePart) Spec() (schedule.Spec, error)
  func (m *Manifest) Kinds() []string          // "team", "workflow" in that order
  ```
  JSON field names are the camelCase ones in the spec example (`minHobstack`, `reportsTo`, `commandRules`, `autoAccept`, `everyHours`).

- [ ] **Step 1: Write the failing tests** (table test `TestValidate` with one row per rule):
  valid full example from the spec -> nil; `schema: 2` -> error containing "needs a newer HobStack"; `minHobstack: "99.0.0"` with `config.Version = "1.0.0"` -> same; with `config.Version = "dev"` -> nil; no team and no workflow -> error; 13 agents -> error; agent `folder: "x"` -> error; agent `tools: ["root"]` -> error; role id `Bad` -> error; duplicate role id -> error; role `agent: "Nobody"` -> error; stage uses undeclared role -> error; 13 stages -> error; recurring weekdays `["funday"]` -> error; 21 recurring -> error; rule mode `maybe` -> error; memory key `Bad Key!` -> error; 51 memory -> error; `version: "1.2"` -> error (semver x.y.z). `TestParseTooLarge`: 257 KB -> error. `TestParseWrongTypes`: `{"schema":"1"}` -> error, no panic. `TestKinds`.
- [ ] **Step 2: Run** `go test ./internal/pkgs/ -run 'TestValidate|TestParse|TestKinds'` — Expected: FAIL (package does not exist).
- [ ] **Step 3: Implement** `manifest.go`. Team validation: build a `setup.Proposal{Name: m.Name, Agents: ...}` and call `setup.ValidateProposal(&p, false, nil)`; reject `Folder != ""` first. Rules: `prompt.ValidateRules`. Memory: `store.NormalizeMemoryKey` + the store limits. Schedule: `Spec()` maps weekdays to the bitmask `1<<time.Weekday` then `schedule.Spec.Validate()`. Semver `x.y.z` via a regexp; comparison via `selfupdate.Newer`.
- [ ] **Step 4: Run** the same command — Expected: PASS. Then `go vet ./internal/pkgs/`.
- [ ] **Step 5: Commit** `git add internal/pkgs && git commit -m "Packages: manifest format and validation"`

### Task 2: Sources and fetching (GitHub, local folder)

**Files:**
- Create: `internal/pkgs/source.go`, `internal/pkgs/fetch.go`
- Modify: `internal/skillsrc/remote.go` (add `RawFile`)
- Test: `internal/pkgs/fetch_test.go`, `internal/skillsrc/remote_test.go` (add a case)

**Interfaces:**
- Consumes: `Parse` (Task 1); `skillsrc.Remote`, `skillsrc.ValidRepo`, `HeadCommit`, `PathCommit`.
- Produces:
  ```go
  // skillsrc
  func (r *Remote) RawFile(ctx context.Context, repo, sha, path string, max int64) ([]byte, error) // ErrNotFound on 404, ErrTooLarge over max
  // pkgs
  type Source struct{ Repo, Path string }         // Path "" = repo root
  func ParseSource(s string) (Source, error)       // "owner/repo", "owner/repo/sub/dir", "https://github.com/owner/repo[/tree/<ref>/sub/dir]"
  type Fetched struct{ Manifest *Manifest; Readme []byte; Screenshot string; Commit string } // Screenshot = file name or ""
  type Fetcher struct{ Remote *skillsrc.Remote }
  func (f *Fetcher) Latest(ctx context.Context, src Source) (string, error) // PathCommit (HeadCommit when Path == "")
  func (f *Fetcher) GitHub(ctx context.Context, src Source, sha, destDir string) (*Fetched, error)
  func ReadFolder(dir, destDir string) (*Fetched, error)                     // Commit = ""
  ```
- Decision (deviation from the spec's "codeload tarball"): only three named files are needed, so fetch them with `RawFile` at the pinned commit (`{RawURL}/{repo}/{sha}/{path}/{file}`) instead of the archive; no change to the skill archive code. The validity rules for `Path` reuse `validRepoPath` (export it as `ValidRepoPath`).

- [ ] **Step 1: Write the failing tests**: `TestParseSource` (the three forms OK; `owner/repo/../x`, `owner`, `http://evil.com/a/b`, `owner/repo/.git` -> error). `TestFetchGitHub` with an `httptest` server serving raw files: writes `hobstack.json`, `README.md`, `screenshot.png` into destDir and nothing else; missing README is fine; missing `hobstack.json` -> error containing "no hobstack.json"; 3 MB screenshot -> ignored with no error; invalid manifest -> the `ManifestError`. `TestReadFolder`: a symlinked `hobstack.json` -> error; a file `other.sh` is not copied. `TestRawFileTooLarge` in skillsrc.
- [ ] **Step 2: Run** `go test ./internal/pkgs/ ./internal/skillsrc/ -run 'Source|Fetch|ReadFolder|RawFile'` — Expected: FAIL.
- [ ] **Step 3: Implement.** Writes into destDir through `os.OpenRoot`; screenshot preference png, jpg, webp (first present within 2 MB). `ReadFolder` opens the source with `os.OpenRoot` and refuses non-regular files (`Lstat`).
- [ ] **Step 4: Run** the same command — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: sources and fetching from GitHub or a folder"`

### Task 3: Store — packages, applications, publishes

**Files:**
- Create: `internal/store/migrations/049_packages.sql`, `internal/store/packages.go`
- Test: `internal/store/packages_test.go`

**Interfaces:**
- Produces:
  ```go
  type Package struct {
      ID int64; Source, Repo, Path, Ref, Version, Name, Description, Author string
      Manifest json.RawMessage; Dir, Latest, LatestVersion string
      CheckedAt, FetchedAt *time.Time
  }
  type ProjectPackage struct{ ProjectID, PackageID int64; Version string; AppliedAt time.Time; Parts json.RawMessage }
  type PublishedPackage struct{ ProjectID int64; Repo, Path, Version string; PublishedAt time.Time }
  func (s *Store) AddPackage(p *Package) error                 // UNIQUE(source, repo, path, version): returns the existing row's id instead of failing
  func (s *Store) GetPackage(id int64) (Package, error)
  func (s *Store) ListPackages() ([]Package, error)
  func (s *Store) DeletePackage(id int64) error                // project_packages rows keep package_id (no FK) so the origin label survives as text
  func (s *Store) SetPackageLatest(id int64, commit, version string, at time.Time) error
  func (s *Store) ProjectPackages(projectID int64) ([]ProjectPackage, error)
  func (s *Store) PackageUses(packageID int64) (int, error)    // number of projects
  func (s *Store) LastPublished(projectID int64) (*PublishedPackage, error) // nil when none
  func (s *Store) RecordPublished(p PublishedPackage) error
  ```
  `project_packages` also stores `name` and `version` (so the label survives a deleted package). `DeleteProject` deletes its `project_packages` / `published_packages` rows.

- [ ] **Step 1: Write the failing tests**: add/get/list round trip; adding the same (source, repo, path, version) twice returns the same id; `DeletePackage` keeps `ProjectPackages` rows with name/version; `LastPublished` nil then the latest by `published_at`; `DeleteProject` removes both kinds of rows.
- [ ] **Step 2: Run** `go test ./internal/store/ -run Package` — Expected: FAIL.
- [ ] **Step 3: Write the migration and `packages.go`** following `library_sources.go` style.
- [ ] **Step 4: Run** `go test ./internal/store/` — Expected: PASS (all store tests, migrations included).
- [ ] **Step 5: Commit** `"Packages: store tables"`

### Task 4: Store — apply a bundle in one transaction

**Files:**
- Create: `internal/store/package_apply.go`
- Modify: `internal/store/stages.go`, `internal/store/recurring.go`, `internal/store/memory.go`, `internal/store/commands.go`, `internal/store/projects.go`, `internal/store/agents.go` — extract tx-level helpers used by both the old functions and the new one, without changing the old functions' behaviour.
- Test: `internal/store/package_apply_test.go`

**Interfaces:**
- Produces:
  ```go
  type AgentRef struct{ New int; ID int64 } // New >= 0: index in Bundle.Agents; otherwise ID of an existing agent
  type BundleStage struct{ Name, Kind string; Agents []AgentRef }
  type BundleRecurring struct{ Task RecurringTask; Assignee *AgentRef } // Task.NextRunAt set by the caller
  type PackageBundle struct {
      Agents    []NewMember        // as AddAgents (existing project) or CreateProjectWithTeam (new)
      Stages    []BundleStage      // appended after the existing stages
      Recurring []BundleRecurring
      Rules     []CommandRule      // upserted into the project's own rules
      Memory    []MemoryWrite      // create-only
      Goal, Context *string        // set only when the project's field is empty
      Record    ProjectPackage     // ProjectID filled by the writer
  }
  func (s *Store) ApplyBundle(projectID int64, b PackageBundle) ([]Agent, error)
  func (s *Store) CreateProjectWithBundle(p *Project, b PackageBundle) ([]Agent, error)
  ```
  Errors inside (stage name taken, memory key exists, memory full, 12-stage limit) roll everything back and return a typed `BundleConflictError{What string}`.

- [ ] **Step 1: Write the failing tests**: `TestApplyBundleAll` (2 new agents under an existing one, a stage using a new and an existing agent, a recurring task assigned to a new agent, a rule, a memory entry, Goal filled because empty, Context not touched because set, record written); `TestApplyBundleRollback` (memory key already exists -> `BundleConflictError`, and no agents/stages/recurring/rules/record left); `TestCreateProjectWithBundle` (project + team + workflow, then a forced failure rolls back the project row too).
- [ ] **Step 2: Run** `go test ./internal/store/ -run Bundle` — Expected: FAIL.
- [ ] **Step 3: Implement**, reusing `insertAgent`, the link logic of `AddAgents` / `CreateProjectWithTeam`, and the extracted `*Tx` helpers.
- [ ] **Step 4: Run** `go test ./internal/store/` — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: apply a bundle in one transaction"`

### Task 5: Apply planner (preview + bundle)

**Files:**
- Create: `internal/pkgs/plan.go`
- Test: `internal/pkgs/plan_test.go`

**Interfaces:**
- Consumes: `Manifest` (Task 1), `store.PackageBundle`, `store.AgentRef` (Task 4), `prompt.EffectiveRules`.
- Produces:
  ```go
  type Target struct {
      Project store.Project; Agents []store.Agent; Stages []store.Stage
      ProjectRules, GlobalRules []store.CommandRule; MemoryKeys map[string]bool; NewProject bool
  }
  type Choices struct {
      Team bool; Under *int64                  // nil = as roots
      Renames map[string]string                // package agent name -> final name
      Roles map[string]int64                   // role -> existing agent id; 0 = the package agent bound to it; -1 = unmapped
      SkipStages, SkipRecurring []int; SkipMemory []string
      AcceptRules []string                     // flagged prefixes the user ticked
      SkipRules []string; Brief bool
  }
  type Preview struct {
      Agents []PreviewAgent; Roles []PreviewRole; Stages, Recurring, Memory []PreviewItem
      Rules []PreviewRule; Brief *PreviewItem; Flags int
  }
  type PreviewAgent struct{ Name, FinalName, Role string; Tools, FlaggedTools []string; Instructions string }
  type PreviewRole struct{ ID, Title, Description string; Suggested int64; Bound string } // Bound = package agent name
  type PreviewItem struct{ Index int; Label, Detail, Skip string } // Skip = reason, "" = will apply
  type PreviewRule struct{ Prefix, Mode, Effective, Flag string; Checked bool } // Flag "", "allow", "loosens"
  func SuggestRoles(roles []Role, agents []store.Agent) map[string]int64 // word overlap of Match with name/role/responsibilities; 0 = none
  func Plan(m *Manifest, t Target, c Choices) Preview
  func Build(m *Manifest, t Target, c Choices, now time.Time) (store.PackageBundle, error)
  ```
  Default `Choices` (what the UI sends first): `DefaultChoices(m, t) Choices` — Team on, Under nil, renames with " 2" on clashes, roles from `SuggestRoles` (or 0 when bound and the team is applied), nothing skipped, AcceptRules empty, Brief = NewProject.

- [ ] **Step 1: Write the failing tests**: `TestSuggestRoles` (role match `["qa","test"]` picks the agent with role "QA engineer"; no match -> 0); `TestPlanFlags` (agent with shell flagged; rule `git push: allow` over global ask -> Flag "loosens", Checked false; `curl: allow` with no rule -> Flag "allow", unchecked; `rm -rf: block` -> Checked, no flag); `TestPlanSkips` (stage name taken -> Skip "a stage with this name exists"; memory key exists -> Skip; brief skipped when the project's goal is set); `TestBuildSkipsUnmappedRole` (role -1: its stage and recurring task are absent from the bundle and listed in the preview with Skip "role qa not mapped"); `TestBuildRenames`; `TestBuildNextRunAt` (weekly mon 09:00 from a fixed `now` -> expected time via `schedule.Spec.Next`).
- [ ] **Step 2: Run** `go test ./internal/pkgs/ -run 'Plan|Build|Suggest'` — Expected: FAIL.
- [ ] **Step 3: Implement.** Effective mode lookup: exact prefix in `prompt.EffectiveRules(global, project)`; no rule = "allow" for the comparison. Recurring without role -> nil assignee (first stage); if the target has no stages and none are added, Skip "needs a stage".
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: apply planner with preview and flags"`

### Task 6: Gallery client, browsing cache, update check

**Files:**
- Create: `internal/pkgs/gallery.go`, `internal/pkgs/cache.go`, `internal/pkgs/update.go`
- Modify: `internal/config/config.go` (add `GalleryURL`), `cmd/hobstack/main.go` (start `pkgs.SyncUpdates` next to `syncSkillSources`)
- Test: `internal/pkgs/gallery_test.go`, `internal/pkgs/update_test.go`

**Interfaces:**
- Produces:
  ```go
  type IndexEntry struct {
      Repo, Path, Name, Description, Author, Version, MinHobstack, Commit string
      Tags, Kinds []string; Agents, Roles, Stars int; UpdatedAt time.Time
  }
  type Index struct{ Schema int; Generated time.Time; Packages []IndexEntry }
  type GalleryStatus struct{ FetchedAt time.Time; Offline bool; Error string }
  type Gallery struct{ URL string; HTTP *http.Client; DiskPath string; Now func() time.Time }
  func NewGallery(dataDir string) *Gallery          // URL from config.GalleryURL / HOBSTACK_GALLERY_URL
  func (g *Gallery) Index(ctx context.Context) (Index, GalleryStatus, error)
  type Cache struct{ Dir string; Fetcher *Fetcher }
  func (c *Cache) Get(ctx context.Context, src Source, commit string) (*Fetched, string, error) // returns the cache dir; prunes to 50
  func CheckUpdates(ctx context.Context, st *store.Store, f *Fetcher, now time.Time) error   // 24 h per package, stops on ErrRateLimited
  func SyncUpdates(ctx context.Context, st *store.Store, f *Fetcher)                       // at start + hourly
  ```
- [ ] **Step 1: Write the failing tests**: index fetched once within 10 min (counter on the fake server); after the server fails, the disk copy is returned with `Offline: true`; an `HOBSTACK_GALLERY_URL` of `file:///x` is ignored; entries with invalid repo are dropped. Cache: 51 different commits -> 50 dirs remain, the oldest gone. `CheckUpdates`: new commit -> fetches only `hobstack.json`, stores `Latest` + `LatestVersion`; checked < 24 h ago -> no request; rate limited -> returns early without error state change.
- [ ] **Step 2: Run** `go test ./internal/pkgs/ -run 'Gallery|Cache|Update'` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — Expected: PASS; `go build ./cmd/hobstack`.
- [ ] **Step 5: Commit** `"Packages: gallery index, browsing cache and update check"`

### Task 7: Web API — gallery, packages, preview, apply

**Files:**
- Create: `internal/web/api_packages.go`
- Modify: `internal/web/server.go` (fields `gallery *pkgs.Gallery`, `pkgCache *pkgs.Cache`, `fetcher *pkgs.Fetcher`, `pkgDir string`; routes), `cmd/hobstack/main.go` (wire them)
- Test: `internal/web/packages_test.go`

**Interfaces:**
- Consumes: Tasks 1-6.
- Produces (JSON shapes the UI relies on):
  - `GET /api/gallery` -> `{index: Index, status: GalleryStatus, installed: [{id, repo, path, version, uses}]}`
  - `GET /api/gallery/package?repo=&path=&commit=` -> `{manifest, readme, screenshotUrl, kinds, source:{repo,path,commit}, installedId}` (from the browsing cache)
  - `GET /api/gallery/package/screenshot?repo=&path=&commit=` (image, `Content-Security-Policy: sandbox`)
  - `POST /api/packages` `{url}` or `{folder}` or `{repo,path,commit}` -> `{package}` (installs: copies into `<data>/packages/<id>/`)
  - `GET /api/packages` / `GET /api/packages/{id}` / `DELETE /api/packages/{id}`
  - `POST /api/packages/{id}/preview` `{projectId, choices?}` -> `{preview, choices}` (choices = `DefaultChoices` when absent)
  - `POST /api/packages/{id}/apply` `{projectId, choices, previewHash}` -> `{agents}`; 409 `{error, preview, choices}` when `previewHash` (sha256 of the preview JSON) no longer matches a fresh `Plan`
  - `GET /api/projects/{id}/packages` -> `[{name, version, packageId, appliedAt, latestVersion, changes}]` where `changes` = section-level diff `{added:[], removed:[], changed:[]}` between the applied and latest manifests (computed when the latest manifest is cached)
  After apply: publish the same SSE events the agents and stages handlers publish, and call the team wake-up those handlers call.
- [ ] **Step 1: Write the failing tests** (with `setup(t)` from `server_test.go` and a fake GitHub server): install from URL creates a row and files; preview returns flags; apply writes agents/stages and a `project_packages` row; `TestApplyStaleChoicesConflict` (delete the "under" agent between preview and apply -> 409 with a fresh preview, nothing written); `POST /api/packages {"url":"owner/repo/../x"}` -> 400; non-JSON POST -> 415 (existing rule).
- [ ] **Step 2: Run** `go test ./internal/web/ -run Package` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/web/` — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: web API for gallery, install, preview and apply"`

### Task 8: Wizard — new project from a package

**Files:**
- Modify: `internal/setup/manager.go` (package sessions, cold-start chat), `internal/web/api_setup.go` (start + create with workflow)
- Test: `internal/setup/manager_test.go`, `internal/web/setup_test.go` (add cases; use the existing fakes)

**Interfaces:**
- Consumes: `Manifest`, `Plan`, `Build`, `DefaultChoices` (Tasks 1, 5), `store.CreateProjectWithBundle` (Task 4).
- Produces:
  ```go
  // setup
  type PackageRef struct{ ID int64; Name string }
  // Session gains: Package *PackageRef `json:"package"`
  func (m *Manager) StartFromPackage(acct Account, workdirs []string, ref PackageRef, p Proposal) (Session, error) // Status ready, no run
  ```
  `Chat` on a session with `Package != nil` and no Claude session starts a fresh analyst run (read-only, `cwd`/`addDirs` from the chosen folders, the account's env) whose turn is the current proposal as JSON + the user's message + "Adapt this team to the code in these folders"; on finish it keeps `claudeSession` as today. Chat never touches workflow choices.
  - `POST /api/projects/setup/from-package` `{packageId, workdirs, accountId, category}` -> `{session}`.
  - `POST /api/projects/setup` gains optional `choices` (pkgs.Choices) used when the session has `Package`: builds the bundle with `Target{NewProject: true}` and calls `CreateProjectWithBundle`.
- [ ] **Step 1: Write the failing tests**: `StartFromPackage` returns a ready session with the package's agents and no run started (fake starter counts 0); first `Chat` starts a run whose args contain the folders and whose turn contains the proposal JSON; creating with choices makes the project, team, stages and the `project_packages` row in one call; an invalid choice (role mapped to a missing agent) -> 400 and no project.
- [ ] **Step 2: Run** `go test ./internal/setup/ ./internal/web/ -run 'Package|FromPackage'` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/setup/ ./internal/web/` — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: new project from a package in the wizard"`

### Task 9: Share as template (export, warnings, save to folder)

**Files:**
- Create: `internal/pkgs/share.go`
- Modify: `internal/web/api_packages.go` (share routes)
- Test: `internal/pkgs/share_test.go`, `internal/web/packages_test.go` (add)

**Interfaces:**
- Produces:
  ```go
  type ShareSource struct {
      Project store.Project; Agents []store.Agent; Stages []store.Stage
      Recurring []store.RecurringTask; Rules []store.CommandRule; Memory []store.Memory; Home string
  }
  type SharePicks struct {
      Name, Description, Version, License, Author string; Tags []string
      Agents, Stages, Recurring []int64; Rules, Brief bool; MemoryKeys []string
      RoleTitles map[string]string // role id -> title (editable)
  }
  type Warning struct{ Field string; Line int; Kind, Text string } // Kind "path" | "secret"
  func DefaultPicks(src ShareSource, last *store.PublishedPackage) SharePicks // all agents/stages/recurring, Rules on, Brief off, no memory, version = last+patch or "1.0.0", License "MIT"
  func Export(src ShareSource, p SharePicks) (*Manifest, []Warning, error)   // result passes Validate
  func Readme(m *Manifest) string
  func WritePackage(dir string, m *Manifest, readme string) error            // hobstack.json (2-space indent) + README.md, via os.OpenRoot
  ```
  Role ids: slug of the agent name (`^[a-z][a-z0-9-]{0,30}$`, "agent" prefix when it starts with a digit, "-2" on clashes). Links to agents not picked are dropped (`reportsTo`/`reviewedBy` = ""). Secret patterns: `sk-[A-Za-z0-9_-]{20,}`, `ghp_[A-Za-z0-9]{36}`, `github_pat_[A-Za-z0-9_]{20,}`, `AKIA[0-9A-Z]{16}`, `xox[bp]-[A-Za-z0-9-]{10,}`, `-----BEGIN [A-Z ]*PRIVATE KEY-----`; path pattern: `src.Home` + "/".
  - `GET /api/projects/{id}/share` -> `{picks, manifest, readme, warnings, gh: {found, login, error}}`
  - `POST /api/projects/{id}/share/preview` `{picks}` -> `{manifest, readme, warnings}`
  - `POST /api/projects/{id}/share/save` `{picks, readme, dir?}` -> `{dir}` (default `~/HobStack/packages/<slug>/`; revealed with the existing opener)
- [ ] **Step 1: Write the failing tests**: export of a 3-agent project with a stage and a recurring task -> manifest validates, roles created and bound, no folder/account/budget fields anywhere in the JSON; an unpicked reviewer link is dropped; instructions containing `<home>/code/x` and a `ghp_` token -> two warnings with field `agents[0].instructions` and the right lines, text unchanged; Brief off -> no `brief`; version from `last = 1.2.0` -> `1.2.1`; `WritePackage` refuses a dir that is a symlink.
- [ ] **Step 2: Run** `go test ./internal/pkgs/ ./internal/web/ -run Share` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: share a project as a template"`

### Task 10: Publish to GitHub through gh

**Files:**
- Create: `internal/pkgs/publish.go`
- Modify: `internal/web/api_packages.go`
- Test: `internal/pkgs/publish_test.go`

**Interfaces:**
- Produces:
  ```go
  type GH interface {
      Login(ctx context.Context) (string, error)                              // gh api user --jq .login
      Run(ctx context.Context, dir string, args ...string) (string, error)    // gh <args>, no shell, combined output
      Git(ctx context.Context, dir string, args ...string) (string, error)    // git <args>
  }
  func FindGH() string                                   // PATH, /opt/homebrew/bin/gh, /usr/local/bin/gh, %ProgramFiles%\GitHub CLI\gh.exe
  func NewGH(bin string) GH
  type PublishResult struct{ Repo, URL, Output string }
  func Publish(ctx context.Context, gh GH, dir string, m *Manifest, last *store.PublishedPackage) (PublishResult, error)
  ```
  First publish (`last == nil`): `git init -b main`, `git add -A`, `git commit -m "v<version>"`, `gh repo create <login>/<slug> --public --source . --push --description <description>`, `gh repo edit <repo> --add-topic hobstack-package`. Later: refuse unless `selfupdate.Newer(m.Version, last.Version)`, then `git add -A`, `git commit -m "v<version>"`, `git push`. Output of every command is concatenated into `Output` (shown in the UI when the call returns; no live streaming in this version).
  - `POST /api/projects/{id}/share/publish` `{picks, readme}` -> `{repo, url, output}`; saves first (Task 9) then publishes, then `RecordPublished`.
- [ ] **Step 1: Write the failing tests** with a fake `GH` recording calls: first publish issues exactly the commands above in order; second publish with the same version -> error "version must be higher than 1.2.0", no git call; `Login` error -> error mentioning `gh auth login`, no git call; a failing `gh repo create` returns its output in the error and no `RecordPublished` (web test).
- [ ] **Step 2: Run** `go test ./internal/pkgs/ ./internal/web/ -run Publish` — Expected: FAIL.
- [ ] **Step 3: Implement** with `exec.CommandContext` (no shell), `GIT_TERMINAL_PROMPT=0`.
- [ ] **Step 4: Run** — Expected: PASS.
- [ ] **Step 5: Commit** `"Packages: publish to GitHub through gh"`

### Task 11: Gallery index builder and Action

**Files:**
- Create: `internal/pkgs/indexbuild.go`, `cmd/hobstack-gallery/main.go`, `scripts/gallery/index.yml`, `scripts/gallery/README.md`
- Test: `internal/pkgs/indexbuild_test.go`

**Interfaces:**
- Produces:
  ```go
  type Builder struct{ APIURL, RawURL, Token string; HTTP *http.Client; Log func(string, ...any) }
  func (b *Builder) Build(ctx context.Context) (Index, error)
  ```
  Search `GET {api}/search/repositories?q=topic:hobstack-package&sort=stars&per_page=100&page=N` (stop at 10 pages or an empty page), `Authorization: Bearer <token>` when set; for each repo: default-branch head commit (`/repos/{repo}/commits/{branch}`), `hobstack.json` from raw at that commit, `Parse` (invalid -> logged, skipped), entry filled from the manifest + `stargazers_count`, `pushed_at`. Sorted by stars desc then name. `cmd/hobstack-gallery -out index.json` writes the file only when `packages` changed (compare without `generated`), exit 0 either way.
  The Action (`index.yml`): on `schedule: */30 * * * *` and `workflow_dispatch`; checks out the gallery repo and `vladutt/hobstack` (path `hobstack`), `actions/setup-go` with `hobstack/go.mod`, runs `go run ./cmd/hobstack-gallery -out ../index.json` in `hobstack` with `GITHUB_TOKEN`, commits `index.json` if changed. README explains: create `vladutt/hobstack-gallery`, copy `index.yml` to `.github/workflows/`, enable Actions write permission.
- [ ] **Step 1: Write the failing tests** with a fake API + raw server: two repos, one invalid -> index has one entry with stars and kinds; a 403 rate limit -> error; unchanged packages -> `main` does not rewrite the file (test the `changed(old, new Index) bool` helper).
- [ ] **Step 2: Run** `go test ./internal/pkgs/ -run IndexBuild` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — Expected: PASS; `go build ./cmd/hobstack-gallery`.
- [ ] **Step 5: Commit** `"Packages: gallery index builder and Action"`

### Task 12: UI — Gallery, package page, install, apply

**Files:**
- Create: `internal/web/static/js/gallery.js`, `internal/web/static/js/gallery-logic.js`, `internal/web/static/js/package-apply.js`
- Modify: `internal/web/static/js/ui.js` (nav: Projects, Library, Gallery, Settings), `internal/web/static/js/app.js` (routes `#/gallery`, `#/gallery/<owner>/<repo>[/<path>]`, `#/gallery/installed/<id>`, `#/p/<pid>/apply/<packageId>`), `internal/web/static/app.css`, `internal/web/static/js/onboarding.js` (a tip for the Gallery page)
- Test: `scripts/jstest/gallery.test.mjs`

**Interfaces:**
- Consumes: the API shapes of Task 7.
- Produces (`gallery-logic.js`, pure): `filterPackages(entries, {q, kind, installedIds, onlyInstalled}) -> entries` (q folded like `omnibox-logic.js`: no diacritics/case, over name/description/tags/author), `sortPackages(entries, "popular"|"new"|"updated") -> entries`, `describeSchedule(schedulePart) -> string` ("Every Monday at 09:00", "Every 4 hours", "Weekdays at 08:30").
- Gallery header: search, All / Teams / Workflows / Your packages, sort; Install from URL (a field) and Import from folder (the existing native folder picker when `canPick`, otherwise a path field); installed packages have Remove.
- Pages: cards like Library's (`library-cards.js` patterns); package page renders README with `md-doc.js`; "Use on a new project" goes to the wizard (Task 13); "Use on a project…" opens a project picker then `#/p/<pid>/apply/<id>`. The apply page draws the `Preview` (Task 5) with the agent "Add under" select, the role table, checkboxes per item, flagged items in amber with the full instructions collapsed but counted, and re-POSTs `/preview` on every change; Apply posts `previewHash`; on 409 it redraws with the returned preview and a toast "The project changed; check again".
- [ ] **Step 1: Write the failing tests** for `filterPackages`, `sortPackages`, `describeSchedule` (including "Weekdays" for mon-fri and diacritics in the query).
- [ ] **Step 2: Run** `node --test scripts/jstest/*.test.mjs` — Expected: FAIL.
- [ ] **Step 3: Implement** the logic and the pages.
- [ ] **Step 4: Run** the tests — PASS; `node --check` each new/changed JS file as `.mjs`; run the app against a temp data dir (`HOME=<scratch>`, a local folder package imported) and take Chrome headless screenshots of Gallery, the package page and the apply page with a flagged rule; check them.
- [ ] **Step 5: Commit** `"Packages: Gallery, package page and apply in the UI"`

### Task 13: UI — wizard from package, Share page, origin label

**Files:**
- Create: `internal/web/static/js/package-share.js`
- Modify: `internal/web/static/js/setup.js` (banner "From package <name>", skip analysis, workflow section at step 3 reusing the apply page's preview renderer exported from `package-apply.js`), `internal/web/static/js/projects.js` (Instructions > General: "From <package> v1.2", "v1.3 available" with the changes list), `internal/web/static/js/workspace.js` (Open menu: "Share as template"), `internal/web/static/js/app.js` (route `#/p/<pid>/share`), `internal/web/static/app.css`, `CLAUDE.md` (Status entry, as the other "Done (...)" entries: what exists, tables, routes, files)
- Test: `scripts/jstest/gallery.test.mjs` (add)

**Interfaces:**
- Consumes: Tasks 8, 9, 10 API shapes.
- Produces: the Share page: fields, pick lists, role titles, warnings (field + line, amber), live preview of `hobstack.json` (highlighted with `highlight.js`) and an editable README; buttons Save to folder and Publish to GitHub (disabled with the explanation when `gh.found` is false or not logged in; on success shows the repo link and "It will appear in the Gallery within 30 minutes"; on failure shows gh's output).
- `gallery-logic.js` adds `nextVersion(last) -> string` ("" -> "1.0.0", "1.2.0" -> "1.2.1").
- [ ] **Step 1: Write the failing test** for `nextVersion`.
- [ ] **Step 2: Run** `node --test scripts/jstest/*.test.mjs` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Verify**: tests PASS; `node --check`; screenshots of the wizard step 3 from a package, the Share page with a warning, and Instructions with "update available"; full checks: `go vet ./...`, `go build -race ./...`, `go test ./...`, `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack`, `GOOS=windows go build ./cmd/hobstack`.
- [ ] **Step 5: Commit** `"Packages: wizard from a package, Share page, origin label"`
