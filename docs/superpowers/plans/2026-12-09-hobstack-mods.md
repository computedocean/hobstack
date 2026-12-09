# HobStack Mods Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let folders of trusted JavaScript ("mods") add tabs, panels, commands and automations to HobStack, installed
from a zip, a folder, GitHub, the Gallery or an agent's proposal, reloaded live while developed.

**Architecture:** A new Go package `internal/mods` (manifest + file store, modeled on `internal/themes`), a `mods` /
`mod_requests` table pair, `internal/web/api_mods.go` (install, files, host endpoints exec / fetch / data / notify), a new
app-level SSE stream, an MCP tool `propose_mod`, and in the browser a loader (`mods.js`) that imports each enabled mod's
`main.js`, calls `activate(hs)` and feeds the registered places into the existing UI.

**Tech Stack:** Go (stdlib, modernc sqlite), vanilla JS ES modules, SSE, `node --test` for pure JS logic.

**Spec:** `docs/superpowers/specs/2026-12-09-hobstack-mods-design.md` (read it first; this plan only adds the decisions it
leaves open).

## Global Constraints

- Everything in the project is written in English (UI text, errors, comments, docs, commit messages).
- `go vet ./...` and `go build -race ./...` pass; `GOOS=darwin GOARCH=arm64 go build ./cmd/hobstack` and
  `GOOS=windows go build ./cmd/hobstack` build.
- JS syntax is checked by copying a file to `.mjs` and running `node --check`; pure logic is tested with
  `node --test scripts/jstest/*.test.mjs` (Node 22; a directory argument does not work).
- No new Go or JS dependencies.
- State-changing `/api/` requests are JSON or multipart with `X-HobStack: 1` (existing guard in `internal/web/server.go`).
- Limits: 200 files, 10 MB total, 2 MB per file per mod; slug `[a-z0-9-]`, max 40; data.json max 5 MB; exec timeout
  default 30 s, max 600 s, output 1 MB per stream; fetch 30 s, 10 MB; max 3 open `propose_mod` requests per project;
  staged previews expire after 30 min; `activate` budget 5 s (warning only); linked-folder poll every 1 s.
- Settings / data files are written with mode 0600.
- An agent's mod is installed only after the user approves it, even with Full autonomy.
- Do not restart the user's running HobStack; verify on the isolated test instance (port 7799) only.

## Review Focus

1. **A broken reload of a linked mod** (syntax error while the developer is mid-edit): the previous version keeps
   running and the error shows; the page does not go blank. Checked in Task 10 Step 3 on the test instance (the `reloadKeepsOld` behavior).
2. **Path escapes in mod files** (`../`, absolute paths, symlinks out of a linked folder, `.git/`): the file route and
   the importer refuse them. Tests owned by Tasks 2 and 5.
3. **exec cwd / fetch target outside what is allowed** (cwd in `/etc`, a redirect or DNS answer to 127.0.0.1 /
   10.x when the host was not declared literally): refused, including after redirects. Tests owned by Task 6.
4. **Two HobStack pages open** (app window + browser tab): `hs.background` work runs in exactly one. Test owned by
   Task 9 (pure lock wrapper with a fake `locks`).
5. **A secret setting** is never sent to the page (GET settings returns `{set: true}`), yet `${setting:key}` reaches exec
   env and fetch headers. Tests owned by Task 6.

---

### Task 1: Manifest and Parse (`internal/mods`)

**Files:**
- Create: `internal/mods/manifest.go`, `internal/mods/manifest_test.go`

**Interfaces:**
- Produces:
  - `type Setting struct { Key, Label, Type string; Options []string; Default any }` (Type: text | secret | bool | select | number)
  - `type Manifest struct { Schema int; Name, Slug, Version, Author, Description, MinHobstack string; Permissions []string; Network []string; Places []string; Settings []Setting; Preview string }` (JSON names as in the spec)
  - `func Parse(raw []byte, appVersion string) (*Manifest, error)` — the only validator. `appVersion == "dev"` skips the minHobstack check.
  - `var Permissions = []string{"exec", "network", "data", "notify", "clipboard"}`, `var Places = []string{"project-tab", "task-tab", "sidebar", "command", "key", "link", "needs", "page"}`
  - `func HasPermission(m *Manifest, p string) bool`, `func HostAllowed(m *Manifest, host string) bool` (exact or `*.suffix`, case-insensitive)
  - `type ImportError struct{ Msg string }` (user-facing, 400)

- [ ] **Step 1: Write failing tests** `TestParseValid`, `TestParseRefuses` (table: schema != 1; slug "Bad Slug", 41 chars, reserved `tasks`/`settings`/`gallery`; unknown permission `root`; `network` permission with empty `network`; host `https://x.com` or `x.com/path`; unknown place; setting type `color`; select without options; duplicate setting key; `minHobstack` "9.0.0" with app "1.4.0" → message `Needs HobStack 9.0.0 or newer.`; name empty / > 60), `TestHostAllowed` (`*.github.com` allows `api.github.com`, not `github.com.evil.io`).
- [ ] **Step 2: Run** `go test ./internal/mods/` — FAIL (package missing).
- [ ] **Step 3: Implement** in `manifest.go`. Reserved slugs: `tasks team files memory map brainstorm stats settings library gallery mods`. Semver compare: reuse `selfupdate` version comparison if exported, else a small `newerOrEqual(a, b string) bool` here.
- [ ] **Step 4: Run** `go test ./internal/mods/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "mods: manifest and Parse"`

### Task 2: File store (`internal/mods/store.go`)

**Files:**
- Create: `internal/mods/store.go`, `internal/mods/store_test.go`
- Modify: `internal/themes/store.go` only if you move `ignoredEntry` to a shared helper (optional; copying the 15 lines is fine)

**Interfaces:**
- Consumes: `Parse` (Task 1).
- Produces:
  - `type Mod struct { Slug string; Manifest *Manifest; Rev string; Linked string /* abs path, "" = copied */ }`
  - `func New(dir, appVersion string) *Store` (dir = `<data>/mods`; data at `<data>/mods-data`, i.e. `filepath.Join(filepath.Dir(dir), "mods-data")`)
  - `func (s *Store) List() ([]Mod, error)`, `Get(slug) (*Mod, error)`, `Open(slug, file string) (fs.File, error)` (through `os.OpenRoot` on the copy or the linked folder; refuses hidden / `..` / non-regular)
  - `func (s *Store) Stage(files map[string][]byte) (token string, m *Manifest, err error)` — validates limits + Parse, writes `<dir>/.staging-<token>/`; `StageZip(r io.ReaderAt, size int64)` same via the zip; both strip a single top folder like `themes.stripTop`.
  - `func (s *Store) StagedFiles(token string) (map[string][]byte, *Manifest, error)` (for the install screen and the diff)
  - `func (s *Store) Install(token string) (*Mod, error)` (rename into `<dir>/<slug>`, replacing an existing copy; removes a `.link`), `Delete(slug string, keepData bool) error`, `Export(slug string, w io.Writer) error`
  - `func (s *Store) Link(path string) (*Mod, error)` (writes `<dir>/<slug>.link`; refuses a slug already used by a copied mod: `ImportError`)
  - `func (s *Store) Changed() []string` — re-stats linked mods (mtime+size of up to 200 files), updates their Rev, returns slugs whose Rev changed since the last call. Rev = first 12 hex of sha256 over sorted `path|size|mtime` (linked) or over file contents at install (copied, cached in memory).
  - `func (s *Store) Settings(slug string) (map[string]any, error)`, `SetSettings(slug string, vals map[string]any) error` (`settings.json`, 0600), `Data(slug) (map[string]json.RawMessage, error)`, `SetData(slug, key string, v json.RawMessage) error` (refuses > 5 MB total), `DeleteData(slug, key string) error`
  - `func (s *Store) DataDir(slug string) string` (created on demand; used as default exec cwd)
  - `func PurgeStaging(dir string, olderThan time.Duration)` (called at startup and hourly).

- [ ] **Step 1: Write failing tests**: `TestStageAndInstall` (zip with a top folder; Rev non-empty; Open("main.js") works), `TestStageRefuses` (201 files; 3 MB file; `../x.js`; `/abs.js`; no mod.json; bad manifest message passes through), `TestStageSkipsHidden` (`.git/config`, `.DS_Store` ignored, not counted), `TestOpenRefusesEscape` (linked folder with a symlink to `/etc/hosts` → error; `a/../../x` → error), `TestLinkedChanged` (edit a file → `Changed()` returns slug once, then empty), `TestSettingsMode0600`, `TestDataLimit`.
- [ ] **Step 2: Run** `go test ./internal/mods/` — FAIL.
- [ ] **Step 3: Implement** `store.go`.
- [ ] **Step 4: Run** `go test ./internal/mods/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "mods: file store with staging, linked folders and per-mod data"`

### Task 3: Migration 053 and store rows

**Files:**
- Create: `internal/store/migrations/053_mods.sql`, `internal/store/mods.go`, `internal/store/mods_test.go`

**Interfaces:**
- Produces (store package):
  - `type ModRow struct { Slug, Source, Repo, Path, Ref, Version string; Enabled bool; MadeByAgent, MadeInProject *int64; InstalledAt time.Time; CheckedAt *time.Time; Latest, LatestVersion string; LastError string; LastErrorAt *time.Time; LastErrorRev string }` (Source: zip | folder | github | link | agent)
  - `UpsertMod(r ModRow) error`, `GetMod(slug) (ModRow, error)` (ErrNotFound), `ListMods() ([]ModRow, error)`, `SetModEnabled(slug string, on bool) error`, `DeleteMod(slug) error`, `SetModError(slug, rev, msg string) error`, `ClearModError(slug, rev string) error` (clears only when `rev` differs from LastErrorRev or equals the current one reported ok), `SetModLatest(slug, latest, latestVersion string) error`
  - `type ModRequest struct { ID, ProjectID, AgentID int64; TaskID *int64; Slug, Name, Version, Token, Note, Status string; Update bool; CreatedAt time.Time }` (Status open | installed | declined)
  - `AddModRequest(r ModRequest) (int64, error)`, `GetModRequest(id) (ModRequest, error)`, `OpenModRequests(projectID int64) ([]ModRequest, error)`, `CountOpenModRequests(projectID int64) (int, error)`, `CloseModRequest(id int64, status string) error`
- SQL: `mods(slug TEXT PRIMARY KEY, source TEXT NOT NULL, repo TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '', ref TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1, made_by_agent INTEGER, made_in_project INTEGER, installed_at TEXT NOT NULL, checked_at TEXT, latest TEXT NOT NULL DEFAULT '', latest_version TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '', last_error_at TEXT, last_error_rev TEXT NOT NULL DEFAULT '')`; `mod_requests(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, agent_id INTEGER NOT NULL, task_id INTEGER, slug TEXT NOT NULL, name TEXT NOT NULL, version TEXT NOT NULL, token TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', is_update INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'open', created_at TEXT NOT NULL, closed_at TEXT)`. Follow the time format and scan helpers of `internal/store/mcp_requests.go`.

- [ ] **Step 1: Write failing tests** `TestModRowsRoundTrip`, `TestModRequestsOpenCount`, `TestModErrorClearedByNewRev`.
- [ ] **Step 2: Run** `go test ./internal/store/ -run Mod` — FAIL.
- [ ] **Step 3: Implement** migration + `mods.go`.
- [ ] **Step 4: Run** `go test ./internal/store/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "store: mods and mod_requests (migration 053)"`

### Task 4: App-level SSE stream and the `projects` event

**Files:**
- Modify: `internal/events/hub.go`, `internal/events/hub_test.go`, `internal/web/sse.go`, `internal/web/server.go` (route)

**Interfaces:**
- Produces:
  - `const AppStream int64 = 0` in `events`; `func (h *Hub) PublishApp(typ string, data any)` = `Publish(AppStream, ...)`. `PublishAll` already reaches stream 0, so `appearance` arrives there with no change.
  - Coalesced `projects` event: `Publish(pid>0, typ, …)` for `typ` in `project task agent access question mcp_request agent_request` schedules one `PublishApp("projects", {"projectId": pid})` per project within 1 s (a `time.AfterFunc` per pending pid under `h.mu`).
  - `GET /api/events` → `s.appEvents`; `projectEvents` and `appEvents` share `func (s *Server) streamLoop(w http.ResponseWriter, r *http.Request, ch <-chan []byte)` (the existing ping/flush loop moved out of `projectEvents`).

- [ ] **Step 1: Write failing tests** `TestPublishAppReachesOnlyStreamZero`, `TestProjectsEventCoalesced` (3 publishes on project 5 in 100 ms → exactly one `projects` with projectId 5 on stream 0 within 1.5 s), web `TestAppEventsStream` (GET /api/events receives a `mods` event published with PublishApp).
- [ ] **Step 2: Run** `go test ./internal/events/ ./internal/web/ -run 'App|Projects'` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/events/ ./internal/web/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "events: app-level stream /api/events with coalesced projects events"`

### Task 5: Mods API: install, list, files, errors, live reload

**Files:**
- Create: `internal/web/api_mods.go`, `internal/web/mods_test.go`
- Modify: `internal/web/server.go` (fields `mods *mods.Store`, routes), `internal/appprefs/appprefs.go` (`ModsOff *bool \`json:"modsOff,omitempty"\``), `cmd/hobstack/main.go` (`srv.SetMods(mods.New(filepath.Join(dataDir, "mods"), config.Version))`, start `srv.WatchMods(ctx)`, call `mods.PurgeStaging` at startup and hourly)

**Interfaces:**
- Consumes: Task 1–4.
- Produces (routes; JSON shapes used by Tasks 9–12):
  - `GET /api/mods` → `{load: bool, mods: [modView]}`; `modView = {slug, name, version, author, description, permissions, network, places, settings:[{key,label,type,options,default,set?}], preview?, rev, enabled, source, repo, path, ref, madeBy?: {agentId, agentName, projectId}, latestVersion?, lastError?: {at, rev, message}, linked: bool}`
  - `PUT /api/mods` `{load: bool}` (global switch, app.json `modsOff`)
  - `POST /api/mods` multipart `zip` | `files` (+ `X-HobStack: 1`) or JSON `{url}` (GitHub, Task 7) → `stagedView = {token, manifest, files: [{path, size}], mainJs: string, readme?: string, replaces?: modView, diff?: [{path, status: added|changed|removed, before?, after?}]}`; text files ≤ 200 KB included for the diff.
  - `GET /api/mods/staged/{token}/file?path=` → text of a staged file (install screen viewer)
  - `POST /api/mods/install` `{token}` → `modView`; writes the row (source from the staging: zip | folder | github), `PublishApp("mods", {slug})`
  - `PUT /api/mods/{slug}` `{enabled}`; `DELETE /api/mods/{slug}?keepData=1`; `GET /api/mods/{slug}/export` (zip)
  - `POST /api/mods/link` `{path}` → `modView` (source link)
  - `GET /api/mods/{slug}/settings` → `{values: {...}}` with secrets as `{set: true}`; `PUT` `{values}` (a secret `""` keeps the old value, `null` clears it)
  - `POST /api/mods/{slug}/error` `{rev, message, stack}`; `POST /api/mods/{slug}/ok` `{rev}`
  - `GET /mods/{slug}/{rev}/{file...}` — only enabled mods; a stale rev still serves the current files (no 404 during reload); types per spec; `Cache-Control: no-cache` for linked, `immutable` for copied; `X-Content-Type-Options: nosniff`; SVG gets the theme route's sandbox CSP.
  - `func (s *Server) WatchMods(ctx context.Context)` — every 1 s `Store.Changed()` → `PublishApp("mods", {slug})`.

- [ ] **Step 1: Write failing tests**: `TestModInstallFlow` (stage zip → install → list shows it enabled → file route serves main.js as `text/javascript`), `TestModFileRouteRefuses` (`/mods/x/r/../../app.json`, `.git/config`, disabled mod → 404), `TestModReplaceShowsDiff` (second stage of same slug has `replaces` and a `changed` entry), `TestModSettingsSecretHidden`, `TestModErrorReport` (error then ok with newer rev clears), `TestModsLoadSwitch`, `TestLinkedModReloadEvent` (edit file in linked folder → `mods` event on /api/events within 3 s).
- [ ] **Step 2: Run** `go test ./internal/web/ -run Mod` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/web/` — PASS; `go vet ./...`.
- [ ] **Step 5: Commit** `git commit -m "web: mods API (install, files, settings, errors, live reload)"`

### Task 6: Host endpoints (exec, fetch, data, notify)

**Files:**
- Create: `internal/web/api_mods_host.go`, `internal/web/mods_host_test.go`
- Modify: `internal/web/server.go` (routes, `SetModNotifier(func(title, body string, projectID int64))`), `cmd/hobstack/notify_loop.go` / `main.go` (wire `SetModNotifier` to `sendNotification` + `notifyURL`)

**Interfaces:**
- Consumes: `HasPermission`, `HostAllowed`, `Store.Settings/Data/DataDir`.
- Produces:
  - `POST /api/mods/{slug}/exec` `{cmd, args, cwd, timeout, env}` → `{code, stdout, stderr, timedOut}`; 403 `This mod did not declare "exec".`; cwd must be under a folder of any project (`store` folders) or `DataDir(slug)`; no shell (argv); own process group, killed on timeout; PATH as the agents' runs get it (reuse the runner's env helper); each value of `env` and of `args` substitutes `${setting:key}`; logs `mod <slug> exec <cmd>`.
  - `POST /api/mods/{slug}/fetch` `{url, method, headers, body}` → `{status, headers, body}` (body as text; base64 with `bodyBase64: true` for non-text); http/https only; the host must pass `HostAllowed`; a dialer `Control` hook refuses loopback / private / link-local IPs unless the host is declared literally as an IP or `localhost`; the same check on each redirect (max 5); 30 s; 10 MB; headers substitute `${setting:key}`.
  - `GET /api/mods/{slug}/data`, `GET/PUT/DELETE /api/mods/{slug}/data/{key}` (403 without `data`).
  - `POST /api/mods/{slug}/notify` `{title, body, projectId}` (403 without `notify`; 503 when no notifier).
  - `func substituteSettings(s string, vals map[string]any) string` (unknown key → empty string).

- [ ] **Step 1: Write failing tests**: `TestExecNeedsPermission`, `TestExecCwdRefused` (`/etc` → 400 `The command must run in a project folder or the mod's data folder.`), `TestExecTimeoutKillsGroup` (`sh -c "sleep 30"` with timeout 1 → timedOut true, returns < 3 s), `TestExecSettingInEnv` (secret reaches `env` output via `sh -c 'printf %s "$T"'`, never in GET settings), `TestFetchHostNotDeclared`, `TestFetchRedirectToLoopbackRefused` (httptest server declared as `127.0.0.1` literally works; a declared public-looking host redirecting to 127.0.0.1 refused — use a fake resolver hook), `TestFetchSettingInHeader`, `TestDataRoundTrip`, `TestNotifyCallsNotifier`.
- [ ] **Step 2: Run** `go test ./internal/web/ -run 'Exec|Fetch|Data|Notify'` — FAIL.
- [ ] **Step 3: Implement** (expose a resolver/dialer hook on Server for tests, like `s.clip`).
- [ ] **Step 4: Run** `go test ./internal/web/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "web: mod host endpoints exec, fetch, data, notify"`

### Task 7: GitHub source and update checks

**Files:**
- Modify: `internal/skillsrc/archive.go` (generalize `fetch` to take the marker file name; add `func (r *Remote) FetchFolder(ctx context.Context, repo, sha, dir, marker, destDir string) error`; `Fetch` / `FetchPath` keep calling it with `"SKILL.md"`), `internal/web/api_mods.go`
- Create: `internal/web/mods_github_test.go`
- Modify: `cmd/hobstack/main.go` (hourly `srv.CheckModUpdates(ctx)`)

**Interfaces:**
- Consumes: `pkgs.ParseSource`, `skillsrc.Remote.PathCommit`, `FetchFolder`, `Store.Stage`.
- Produces:
  - `POST /api/mods {url}` → stage at the folder's latest commit (`PathCommit`), the staging remembers `{source: github, repo, path, ref}` and Install writes them.
  - `POST /api/mods/{slug}/update/check` → `modView` (sets latest / latestVersion when the folder's commit differs); `POST /api/mods/{slug}/update/prepare` → `stagedView` with `replaces` + diff.
  - `func (s *Server) CheckModUpdates(ctx context.Context)` — once per 24 h per github mod (`checked_at`), stops on `skillsrc.ErrRateLimited`.

- [ ] **Step 1: Write failing tests** with the fake GitHub servers used by the skill install tests (`HOBSTACK_GITHUB_*` base URLs / the Remote fields): `TestModFromGitHubPinned` (ref = commit), `TestModUpdateAvailable` (new commit → latestVersion), `TestSkillFetchStillWorks` (existing skill tests pass unchanged).
- [ ] **Step 2: Run** `go test ./internal/skillsrc/ ./internal/web/ -run 'Mod|Skill'` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/skillsrc/ ./internal/web/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "mods: install from GitHub pinned to a commit, update checks"`

### Task 8: `propose_mod` for agents

**Files:**
- Create: `internal/team/mod_requests.go`, `internal/team/mod_requests_test.go`
- Modify: `internal/mcp/tools.go` (`proposeModTool`, appended next to `installMCPTool` at the `out = append(out, askUserTool, attachFilesTool, installMCPTool)` line), `internal/mcp/server.go` (Backend method + dispatch `case "propose_mod"`), `internal/web/api_mods.go` (approve / decline routes), `internal/web/api_projects.go` (`modRequests` on the project view and in the "need you" count), `internal/team/team.go` (`SetModStager`)

**Interfaces:**
- Consumes: `Store.Stage` (through a web-provided func), store ModRequest functions.
- Produces:
  - `type ModStager func(projectID, agentID int64, dir string) (token string, m *mods.Manifest, isUpdate bool, err error)`; `func (t *Team) SetModStager(f ModStager)`. Web's stager reads the agent folder files (`os.OpenRoot` on the agent's folder, `dir` relative to it), stages them, and decides ownership: existing slug with `made_by_agent == agentID` → update; existing slug otherwise → error `the slug <x> is taken by another mod, pick another`.
  - `func (t *Team) ProposeMod(c mcp.Caller, path, note string) (string, error)` — max 3 open per project; adds `ModRequest`, task event `mod_proposed` when on a task, `emit(pid, "mod_request", r)`; answer: `Sent "<name>" to the user for approval. You will get a note when they install or decline it.`
  - `func (t *Team) ModRequestInstalled(id int64) error`, `func (t *Team) DeclineModRequest(id int64) error` — note in the agent's queue + Kick, like `MCPRequestInstalled` / `DeclineMCPRequest`.
  - Routes: `GET /api/mod-requests/{id}` → `stagedView`; `POST /api/mod-requests/{id}/install` (installs token, row source `agent`, made_by_agent, made_in_project) ; `POST /api/mod-requests/{id}/decline`.
  - Tool schema: `path` (required, "The mod's folder, relative to your folder, e.g. mods/open-prs"), `note` (optional, max 300).

- [ ] **Step 1: Write failing tests**: `TestProposeModCreatesRequest`, `TestProposeModLimit` (4th → error), `TestProposeModSlugTaken`, `TestProposeModUpdateBySameAgent`, `TestProposeModAlwaysAsksEvenWithAutonomy`, `TestModRequestInstalledNotesAgent`, web `TestModRequestInstall`.
- [ ] **Step 2: Run** `go test ./internal/team/ ./internal/web/ -run Mod` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `git commit -m "team: propose_mod, approved by the user in Needs you"`

### Task 9: Pure JS logic (`mods-logic.js`)

**Files:**
- Create: `internal/web/static/js/mods-logic.js`, `scripts/jstest/mods-logic.test.mjs`

**Interfaces:**
- Produces:
  - `parseKey(spec, isMac) → {key, meta, ctrl, shift, alt}` (`"mod+shift+g"`; `mod` = meta on mac, ctrl elsewhere); `keyMatches(parsed, event) → bool`
  - `createRegistry() → {add(slug, place, item) → unregister, list(place) → items in install order, removeMod(slug)}` (ids unique per `slug.id`; a duplicate replaces)
  - `matchLinks(text, handlers) → [{start, end, handler, match}]` (first handler in order wins, no overlaps)
  - `permissionLabel(p) → string` (exec "Runs programs on your computer", network "Talks to: <hosts>", data "Keeps its own data", notify "Sends system notifications", clipboard "Writes to your clipboard")
  - `runOnce(locks, name, fn) → Promise` — wraps `locks.request(name, {mode: "exclusive"}, …)`; with no `locks` (old browser) runs `fn` directly.
  - `modRoute(hash) → {slug, id, rest} | null` for `#/p/<pid>/mod/<slug>.<id>[/rest]` and `#/mod/<slug>.<id>[/rest]`.

- [ ] **Step 1: Write failing tests** for each function, including `runOnce` with a fake `locks` that serializes two callers (second runs only after the first resolves) and `modRoute("#/p/3/mod/open-prs.prs/12")`.
- [ ] **Step 2: Run** `node --test scripts/jstest/*.test.mjs` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `node --test scripts/jstest/*.test.mjs` — PASS (all existing tests too).
- [ ] **Step 5: Commit** `git commit -m "mods: pure JS logic (keys, registry, links, routes, single-runner)"`

### Task 10: Loader, `hs` API, app stream and the places

**Files:**
- Create: `internal/web/static/js/mods.js` (loader + `hs`), `internal/web/static/js/sse.js` (shared open / ping / 45 s resync used by workspace.js and the app stream)
- Modify: `app.js` (open the app stream; start the loader after the first route; `?mods=off` bar like `defaultForced`), `workspace.js` (project tabs from `registry.list("project-tab")`, route `#/p/<pid>/mod/...`, Needs you block, emit project events to mods), `task-modal.js` (tabs after Flow), `ui.js` (sidebar block above the team; a "Mods" item in `MAIN_NAV` only when pages exist), `omnibox.js` + `omnibox-logic.js` (a "Commands" group, matched with `fold`), `paths.js` / `md.js` (link handlers before path marking), `app.css` (`.mod-error`, `.mod-block`)

**Interfaces:**
- Consumes: Task 5 routes, Task 9 logic.
- Produces: `export function startMods()`, `export const registry`, `export function modsEvent(type, data)` (called by both streams), `export function placeItems(place, ctx)`; each mod's `hs` exactly as in the spec ("The hs API" section) plus `hs.background(fn)` via `runOnce(navigator.locks, "hobstack-mod-" + slug, …)`.
- Behavior decided here: import URL `/mods/<slug>/<rev>/main.js`; on `mods {slug}`: fetch `/api/mods`, import the new rev **before** unloading the old one; if import or `activate` throws, keep the old registrations, report `/error`, toast once (`reloadKeepsOld`); on success unload old (cleanup fn, registrations, `hs.css` links), register new, report `/ok`, re-render affected places. Render errors are caught per place and drawn as `.mod-error` with Reload.

- [ ] **Step 1: Add an example mod** at `docs/examples/mods/hello/` (`mod.json` with places project-tab + command, permissions exec; `main.js` registers a "Hello" tab that runs `git log -5 --oneline` in the project's first folder and a ⌘K command that toasts).
- [ ] **Step 2: Implement** the files above. Check syntax: copy each changed JS file to a `.mjs` in the scratchpad and run `node --check` on it.
- [ ] **Step 3: Verify on the test instance** (port 7799, `hs-start.sh`-style isolated HOME): link `docs/examples/mods/hello`, open a project → "Hello" tab shows the git log; ⌘K "Hello" command toasts; edit main.js with a syntax error → previous tab still works, error toast, Settings later shows it; fix it → reloads live; `?mods=off` → no tab, bar shown. Headless Chrome screenshots via CDP of the tab and the error state.
- [ ] **Step 4: Run** `node --test scripts/jstest/*.test.mjs` and `go test ./internal/web/` — PASS.
- [ ] **Step 5: Commit** `git commit -m "mods: loader, hs API, app stream and UI places"`

### Task 11: Settings › Mods and the install screen

**Files:**
- Create: `internal/web/static/js/mods-settings.js`, `internal/web/static/js/mods-install.js`
- Modify: `settings.js` (`SETTINGS_SECTIONS` adds `["mods", "Mods", …]`), `workspace.js` + a `needs-mod-requests` list using `mods-install.js` for agent requests, `app.css`

**Interfaces:**
- Consumes: Task 5/7/8 routes, `permissionLabel`.
- Produces: `openInstallScreen(staged, {onInstall, onCancel, installLabel})` — shows name, author, source, `Replaces <source>`, permission rows, the warning text `Mods run with your access to HobStack. Install only mods you trust.`, the files list with `main.js` highlighted (`highlight.js` `highlightInto`), README rendered with `md-doc.js`, and for updates the per-file diff (reuse the skill update diff view).
- Settings rows: preview, name, version, author, source, places, permission chips, enabled switch, Settings (declared form; secrets as password fields showing "set"), Update available → install screen, Export, Remove (asks Keep data?), last error with "Seen <time> ago"; top: "Load mods" switch, "Install mod…" (zip / folder / GitHub URL; drag and drop on the section like themes, using `theme-logic.js importKind`), "Link a folder (dev)" (native picker when `canPickFolder`, else a path field).

- [ ] **Step 1: Implement**; `node --check` each file.
- [ ] **Step 2: Verify on the test instance**: install `docs/examples/mods/hello` as a zip through the screen; toggle off/on; settings form saves a secret and shows "set"; a `propose_mod` request (call the MCP tool with curl against the test instance's MCP endpoint, or insert through the API test helper) shows the card with Install / Decline. Screenshots of Settings › Mods and the install screen.
- [ ] **Step 3: Commit** `git commit -m "mods: Settings › Mods and the install screen"`

### Task 12: Gallery tab "Mods"

**Files:**
- Modify: `internal/pkgs/indexbuild.go` (also search `topic:hobstack-mod`; index entries with `kind: "mod"` built from `mod.json` through `mods.Parse` with appVersion "dev"), `internal/pkgs/gallery.go` (carry `kind`), `cmd/hobstack-gallery` (no flag change), `internal/web/static/js/gallery.js` + `gallery-logic.js` (tabs Packages / Mods; mod cards: preview, name, author, stars, places, permission chips; Install → `POST /api/mods {url}` → install screen)
- Test: `internal/pkgs/indexbuild_test.go`, `scripts/jstest/gallery-logic.test.mjs`

- [ ] **Step 1: Write failing tests**: `TestIndexIncludesMods` (fake GitHub search returns one repo with mod.json → entry kind mod), JS `filterPackages` by kind.
- [ ] **Step 2: Run** `go test ./internal/pkgs/` and `node --test scripts/jstest/*.test.mjs` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** both — PASS.
- [ ] **Step 5: Commit** `git commit -m "gallery: mods tab"`

### Task 13: Guide, Library skill, docs

**Files:**
- Create: `docs/mods.md` (the contract: mod.json, places, the full `hs` API with the event list and payloads, CSS variables reference to docs/themes.md, `hs.background` rule, limits, the example), `internal/web/library_seed_mods.go` (seed skill `hobstack-mods` once, like `SeedLibrary`'s Atlassian seed; SKILL.md body = docs/mods.md via `//go:embed` copy under `internal/web/seed/hobstack-mods/SKILL.md` plus the workflow: write in your folder, `node --check` a .mjs copy, call `propose_mod`)
- Modify: `internal/web/library_seed.go` (call the new seed), `CLAUDE.md` (a "Done (mods…)" paragraph under Status, matching the others' style)
- Test: `internal/web/library_seed_test.go` (`TestSeedModsSkillOnce`)

- [ ] **Step 1: Write failing test** `TestSeedModsSkillOnce` (seeded once; deleted by the user → not re-added).
- [ ] **Step 2: Run** `go test ./internal/web/ -run Seed` — FAIL.
- [ ] **Step 3: Implement** + write docs.
- [ ] **Step 4: Full verification**: `go vet ./...`, `go build -race ./...`, `go test ./...`, cross-compiles (darwin/arm64, windows), `node --test scripts/jstest/*.test.mjs`.
- [ ] **Step 5: Commit** `git commit -m "mods: guide, hobstack-mods skill, docs"`
