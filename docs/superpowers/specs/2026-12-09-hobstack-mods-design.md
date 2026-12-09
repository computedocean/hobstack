# HobStack mods: new features from folders of code

Date: 2026-12-09. Status: design, approved approach "trusted, like Herdr".

## Intent

Today a theme changes how HobStack looks and a community package configures what already exists (agents, stages,
recurring tasks, rules). Neither can add a feature. The user wants HobStack to work like Herdr's mods
(herdr.dev/gallery): a folder of JavaScript that gets a place in the window (a tab, a panel, a command) and a live API,
installed from a gallery or written by an agent, reloaded live while it is edited.

Examples of what people should be able to build without a HobStack release:
- an "Open PRs" tab on a project that lists the GitHub PRs of its folders and creates a review task with one click;
- a sidebar block with the spend of the day per project;
- a "Jira" tab on the task modal that shows the linked issue;
- a ⌘K command "Deploy staging" that runs a script in the project folder and posts the output as a comment;
- "when something lands in Needs you, push a notification to my phone with ntfy".

## Goals

- A mod is a folder: `mod.json` + `main.js` (ES module) + its own assets. Installed from a zip, a folder, a GitHub URL
  or the Gallery; removable; on/off per mod.
- Mods get **places** (extension points) in the existing UI and a **stable JS API** (`hs`) for live data and actions.
- Mods can reach the machine through **host endpoints** on the server (run a command, fetch a URL, keep data), each
  only when the mod declares it in `mod.json`.
- Agents can write mods: a guide (the API reference) they can read, and an MCP tool to propose installing one.
- Live reload while developing, errors shown on the mod, and a safe mode that loads nothing.

## Non-goals (v1)

- Sandboxing. Mods are **trusted code** that runs inside the HobStack page, like Herdr's. See "Trust" below.
- Server-side mods (Go plugins, background processes). A mod runs only while a HobStack page is open (the app window
  keeps its page loaded while hidden; in Browser mode, a closed tab means no mods running). Saved idea for later.
- Mods inside community packages (a package that brings a mod). Later; v1 keeps the two separate.
- Changing agent prompts, MCP tools of agents, or the scheduler from a mod. Agents' capabilities stay in Library
  (skills, MCP servers).
- A paid / signed marketplace.

## Anti-goals

- A mod that breaks HobStack so the user cannot get back in. Safe mode must always work.
- A mod changing silently: GitHub mods are pinned to a commit and an update is shown with its diff before it applies.
- Pretending the permissions are a security boundary. They are a disclosure (see "Trust").

## Approaches considered

1. **Trusted in-page code (chosen).** `main.js` is imported into the HobStack page with full DOM and API access.
   Simple to write, can do anything the UI can, same model as Herdr. Risk is handled by trust at install time
   (show code + permissions, pinned commits), not by isolation.
2. **Sandboxed iframes.** Each mod in an opaque-origin iframe that talks through a postMessage bridge with enforced
   permissions. Safe, but a mod can only draw inside its own box, every feature needs a bridge method, and mods are
   much harder to write. Rejected by the user for v1.
3. **Server-side processes (Herdr-core style).** A binary per mod talking JSON over stdio. Most powerful (works with
   no page open) and riskiest; does not cover UI. Deferred.

## Trust

- The page has no CSP and the API has no authentication (localhost only). In-page code can call any `/api/...`
  endpoint with `fetch` exactly as the UI does. So **a mod can do anything the user can do in HobStack**, and the
  declared permissions cannot be enforced against a mod that wants to cheat.
- What the permissions do: the host endpoints (`/api/mods/{slug}/exec|fetch|data`) refuse a mod whose `mod.json`
  does not declare the matching permission. That stops honest mistakes and makes the install screen truthful for
  mods that use the `hs` API as intended. The install screen says this plainly: "Mods run with your access to
  HobStack. Install only mods you trust."
- Install screen (Gallery, URL, zip, folder, agent request) always shows: name, author, source (repo@commit),
  the permissions with one line each, the file list with `main.js` viewable (colored, highlight.js), and
  Install / Cancel. Same for an update, plus a diff of the files.
- GitHub mods are fetched pinned to a commit (reuse `skillsrc.Remote` like skills and packages); an update check
  works like packages (hourly loop, once per 24 h per mod), shown as "Update available", never applied by itself.
- Safe mode: `?mods=off` loads no mod for that page load and shows a bar "Mods are off for this page · Turn them
  back on", like `?theme=default`. Settings > Mods also has a global "Load mods" switch.
- A mod whose `activate` throws, or whose import fails, is marked failed for this page load (error shown in
  Settings > Mods and as a toast once); the rest keep running. A mod that throws in a render callback shows the error
  inside its own place ("<mod> failed: <message> · Reload"), not a broken page.

## The mod folder

```
<data>/mods/<slug>/
  mod.json        required
  main.js         required, an ES module
  *.js *.css *.svg *.png *.woff2 ...   optional, imported / referenced relatively
  README.md, LICENSE*                  shown on the install screen / kept, not served as code
```

Served at `GET /mods/<slug>/<rev>/<file>` (the rev in the path so relative imports inside the mod also bust the cache
on reload; `<rev>` = a hash of the folder like `themes.Store` Rev). Allowed types: js/mjs (`text/javascript`), css,
json, svg (sandbox CSP, as themes do), png, jpg, webp, gif, woff2, txt, md. nosniff. Same limits pattern as themes:
200 files, 10 MB total, 2 MB per file; hidden entries and `.git/` skipped (reuse `themes.ignoredEntry` logic, move it
to a shared helper if needed).

### mod.json (schema 1)

```json
{
  "schema": 1,
  "name": "Open PRs",
  "slug": "open-prs",
  "version": "1.2.0",
  "author": "someone",
  "description": "GitHub pull requests of the project's folders, with one-click review tasks.",
  "minHobstack": "1.4.0",
  "permissions": ["exec", "network", "data"],
  "network": ["api.github.com"],
  "places": ["project-tab", "command"],
  "settings": [
    { "key": "token", "label": "GitHub token", "type": "secret" },
    { "key": "repoOwner", "label": "Owner", "type": "text", "default": "" }
  ],
  "preview": "preview.png"
}
```

- `slug`: `[a-z0-9-]`, max 40; the folder name. Built-in names and core section ids (`tasks`, `team`, `files`,
  `memory`, `map`, `brainstorm`, `stats`, `settings`, `library`, `gallery`) are reserved.
- `permissions`: subset of `exec`, `network`, `data`, `notify`, `clipboard`. Unknown = refused at import.
- `network`: required with `network`; host names (no scheme, no path; `*.example.com` allowed). The fetch proxy
  only reaches these.
- `places`: informational for the install screen and Gallery filters; the real registration happens in `activate`.
  Registering a place not listed logs a console warning only.
- `settings`: a small declared form shown in Settings > Mods > <mod>. Types `text`, `secret`, `bool`, `select`
  (`options`), `number`. Values stored server-side per mod (secrets never returned to the page in clear: the page
  gets `"set": true`; the exec and fetch proxies can inject them, see below).
- Parse is the only validator (like `themes.Parse`), shared by import, Gallery indexing and the agent tool.

### main.js

```js
export function activate(hs) {
  hs.projectTab({ id: "prs", title: "PRs", render(el, ctx) { /* draw into el; ctx.project */ } });
  hs.command({ id: "deploy", title: "Deploy staging", run: async (ctx) => { /* ... */ } });
  return () => { /* optional cleanup on unload / reload */ };
}
```

One entry point: `activate(hs)`. `hs` is a per-mod object (it knows its slug), so every call is attributed to the mod.

## Places (v1)

Each place has a register function returning an unregister function. All of them are removed automatically when the
mod is unloaded / reloaded.

| Place | Register | Where it shows |
|---|---|---|
| Project tab | `hs.projectTab({id, title, icon?, render(el, ctx), badge?(ctx)})` | Row 2 project sections, after Stats, route `#/p/<pid>/mod/<slug>.<id>[/rest]`; `ctx` = {project, route rest, setRoute(rest)}. `badge` returns a number/string shown like the Brainstorm badge. |
| Task modal tab | `hs.taskTab({id, title, render(el, ctx), when?(task)})` | After Flow in the task modal tabs; `ctx.task` is the full task. `when` hides it per task. |
| Sidebar block | `hs.sidebarBlock({id, render(el, ctx)})` | With nav side/rail: above the team block; with nav top: inside a "Mods" popover on row 1. `ctx.project` may be null (not on a project page). |
| Command | `hs.command({id, title, words?, scope: "app"|"project"|"task", run(ctx)})` | In the ⌘K omnibox results (a "Commands" group), and bindable to keys. |
| Key | `hs.key("mod+shift+g", commandId)` | Global keydown; `mod` = Cmd on macOS, Ctrl elsewhere (reuse `modKey`). Core shortcuts win; a clash is logged and listed in Settings > Mods. |
| Chat link handler | `hs.linkHandler({kind: "url"|"path", pattern: RegExp, open(match, ctx)})` | In chat messages (paths.js / md.js links): a match is drawn as a link that calls `open`; returning `"pass"` falls back to the default. |
| Needs you card | `hs.needsCard({id, render(el, ctx)})` | A block at the end of the Needs you column of the current project; `render` returns whether it has something (`true` shows the column even when the core list is empty). Page-only: it does not count in the tabs' "need you" number or in system notifications (a mod that wants a notification calls `hs.notify`). |
| Page | `hs.page({id, title, render(el, ctx)})` | An app-level page `#/mod/<slug>.<id>` with a link in the main nav under a "Mods" item (only when at least one page exists). |

Rendering contract: `render` is called when the place appears and again when `ctx` changes (another project /
task). The mod owns `el` until the place is torn down (`render` may return a cleanup function). HobStack never
re-renders a mod for data changes; mods subscribe to data with `hs.on` (below). Mods use plain DOM; `hs.ui` exposes
the core helpers (`el`, `button`, `toast`, `confirm`, `avatar`, `md`, `highlight`) so they look native and follow the
theme (the CSS variables of docs/themes.md are part of the contract).

A mod can also ship CSS: `hs.css("style.css")` adds a `<link>` scoped to nothing (mods are trusted); removed on unload.

## The `hs` API (v1, stable under `"schema": 1`)

Data (all async, all JSON, no internal ids hidden; they reuse the existing endpoints):
- `hs.projects()`, `hs.project(pid)` (with folders, agents, open questions), `hs.tasks(pid, {status?, q?})`,
  `hs.task(id)` (full), `hs.agents(pid)`, `hs.memory(pid)`, `hs.needs(pid)` (the same items as the Needs you column),
  `hs.current()` → `{projectId, taskId, route}`.
- `hs.on(event, fn)` → unsubscribe. The events are the ones the server already publishes, with the payload it sends
  (documented in docs/mods.md as part of schema 1): on the current project's stream `project` (generic: something in
  the project changed, refetch what you show), `task`, `agent`, `message`, `memory`, `files`, `stages`, `access`,
  `brainstorm`, `map`; on the new app stream (below) `mods`, `appearance`, `projects` (a project's status / need-you
  count changed, payload `{projectId}`); and `route` from the page itself. No new finer events in v1 (a question or a
  run shows up as `project` / `agent`); a mod that needs exact changes refetches and compares. When the page leaves a
  project, the project events stop until another project opens.
- `hs.background(fn)`: work with side effects that must run once even with several HobStack pages open (the app window
  and browser tabs). Implemented with `navigator.locks.request("hobstack-mod-<slug>", ...)`: one page holds the lock
  and runs `fn(signal)`; when that page closes, another page takes over. `hs.on` handlers run in every page (for UI);
  the docs tell mods to put notifications, exec and data writes driven by events inside `hs.background`.

Actions (thin wrappers over existing endpoints, same rules as the UI):
- `hs.createTask(pid, {title, description, assignee?, stage?})`, `hs.comment(taskId, text)`,
  `hs.sendMessage(agentId, text)`, `hs.answer(questionId, text)`, `hs.remember(pid, {key, summary, body?})`,
  `hs.open(route)` (navigates), `hs.openTask(id)`, `hs.toast(text, {kind?})`.

Host (server endpoints, permission-checked, see next section):
- `hs.exec(cmd, args, {cwd?, timeout?, env?})` → `{code, stdout, stderr}` (permission `exec`).
- `hs.fetch(url, {method, headers, body})` → `{status, headers, body}` (permission `network`, host in `network`).
- `hs.data.get(key)`, `hs.data.set(key, value)`, `hs.data.list()` (permission `data`; JSON per mod, server-side, survives
  browsers / the app window).
- `hs.settings()` → the declared settings (secrets as `{set: true}`).
- `hs.notify({title, body, projectId?})` (permission `notify`) → a system notification through the existing notify loop.
- `hs.clipboard.write(text)` (permission `clipboard`).

`hs.api(path, opts)` is also exposed as an escape hatch to any `/api/...` route, documented as **unstable**
(no compatibility promise across HobStack versions).

## Server

### Package `internal/mods`

Modeled on `internal/themes`: `Manifest` + `Parse`, `Store` (dir `<data>/mods/`, staging write, `Rev`, `List`,
`Get`, `Open(slug, file)`, `ImportZip`, `ImportFiles`, `Delete`, `Export`), plus:
- `Linked` mods: a dev mode where the mod is **a path to a folder** (no copy). `<data>/mods/<slug>.link` holds the
  absolute path. Served from there through `os.OpenRoot`. A poll every 1 s (mtime + size of the files, max 200)
  updates `Rev` and emits the SSE event `mods` → the pages reload that mod (unload → import new rev → activate).
- State: the per-mod on/off lives in the `mods` table (`enabled`); the global "Load mods" switch in app.json
  (`internal/appprefs`, `modsOff`); settings values in
  `<data>/mods-data/<slug>/settings.json` (0600), data in `<data>/mods-data/<slug>/data.json` (0600, max 5 MB).
  Deleting a mod asks whether to keep its data.
- Table `mods` (migration 053): slug (primary key), source (`zip` | `folder` | `github` | `link` | `agent`), repo, path,
  ref (commit), version, made_by_agent (agent id, NULL), made_in_project, installed_at, checked_at, latest,
  latest_version, last_error, last_error_at, last_error_rev. The files stay on disk; the row is the bookkeeping.
  Reuse `skillsrc.Remote` fetch pinned to a commit and the package update loop pattern for `github`.
- Slug ownership: the slug always comes from `mod.json` (a linked folder's name does not matter; the `.link` file is
  named by the manifest slug, and a changed slug in a linked folder is refused with "unlink and link again"). Installing
  over an existing slug from the user (zip, folder, URL, Gallery) shows the install screen as an update with a diff and
  "Replaces <source>"; the row's source becomes the new one (a GitHub pin is dropped when a zip replaces it). An agent's
  `propose_mod` on an existing slug is an update only when `made_by_agent` is that agent; otherwise the tool answers
  "the slug <x> is taken by another mod, pick another".

### Routes (internal/web/api_mods.go)

- `GET /api/mods` (list: manifest, enabled, failed?, source, update), `POST /api/mods` (zip / files / `{url}` for
  GitHub, returns a **staged preview** with a token like skills, 30 min), `POST /api/mods/install {token}`,
  `PUT /api/mods/{slug}` `{enabled?}`, `DELETE /api/mods/{slug}?keepData=1`, `GET /api/mods/{slug}/export`,
  `POST /api/mods/link {path}` (dev), `GET/PUT /api/mods/{slug}/settings`, `POST /api/mods/{slug}/update/check|prepare`.
- `GET /mods/{slug}/{rev}/{file...}`: the files (see above). Only enabled mods are served; the install preview never runs
  code, it only shows the files as text.
- Host:
  - `POST /api/mods/{slug}/exec` `{cmd, args, cwd, timeout, env}`: refused without `exec`. `cwd` must be inside a
    project folder or the mod's data folder; default the mod data folder. Timeout default 30 s, max 600 s. Output
    capped at 1 MB each. Runs with the same PATH logic as agents (login shell PATH on macOS). `env` may reference
    settings as `"${setting:token}"`; the server substitutes, so a secret never passes through the page. Logged
    (`mod <slug> exec <cmd>`) in hobstack.log.
  - `POST /api/mods/{slug}/fetch` `{url, method, headers, body}`: refused without `network` or for a host not in
    `network`; https/http only; no localhost / private ranges unless the host is literally declared; 30 s; 10 MB.
    Headers may reference `${setting:key}`.
  - `GET/PUT/DELETE /api/mods/{slug}/data[/key]`: refused without `data`.
  - `POST /api/mods/{slug}/notify`: refused without `notify`.
  The slug in the URL is how the server knows which manifest to check (honest mods only; see Trust).
- App stream (new): `GET /api/events` — one SSE stream per page for app-level events, independent of the project
  stream, with the same ping (15 s) / resync (45 s) rules as the project stream (shared code in workspace.js moved to a
  small `sse.js`). It carries `mods` `{slug?}` (install / remove / enable / linked reload), `appearance` (moved here too;
  project streams keep sending it for older pages until the next release) and `projects` `{projectId}` (sent where
  the project list's status / need-you number changes: the same places that today make the tabs re-read, plus a
  coalescing of 1 s). Opened by app.js on every page, so Settings > Mods reloads a linked mod live.
- Errors: `POST /api/mods/{slug}/error {rev, message, stack}` from the loader when import / activate / a render fails;
  the server keeps the last one per mod (time + rev) and clears it when a page reports a successful activate of a
  newer rev (`POST /api/mods/{slug}/ok {rev}`). `GET /api/mods` returns `lastError {at, rev, message}`; Settings shows
  it with "Seen <time> ago". Two pages disagreeing: the newest report wins.

### MCP tool for agents: `propose_mod`

- For all agents (like `install_mcp`). Input: `path` (a folder inside the agent's folder), optional `note`.
- The server parses the folder (same Parse + limits), copies it to staging and creates a request in Needs you
  (`mod_requests`, migration 053 too; max 3 open per project): "<agent> made a mod: <name>" with the install screen
  (permissions, files, main.js) and Install / Decline. **Always the user's approval, even with Full autonomy.**
  The agent learns the result through a note in the queue (as for install_mcp).
- An update of a mod the agent made before (same slug, `made_by` agent) is the same request with the diff.
- The guide: `docs/mods.md` (the API reference, the places, the contract CSS variables, examples) is seeded into
  Library once as the skill `hobstack-mods` (like the Atlassian seed: web.SeedLibrary + seeds table), not a default,
  so a project turns it on when it wants agents to build mods. The skill's text tells the agent to write the mod in
  its folder, test syntax with `node --check` on a .mjs copy, and call `propose_mod`.

## UI

- **Settings > Mods** (new section `#/settings/mods`): the "Load mods" switch; one row per mod (preview, name,
  version, author, source, places, permissions as chips, enabled switch, Settings, Update available, Export, Remove,
  the last error); "Install mod…" (zip / folder / GitHub URL, drag and drop like themes) and "Link a folder (dev)".
- **Install screen** (`mods-install.js`, a modal): as in Trust above. Used by every install path, including the Needs
  you request and updates (with diff, reuse the skill update diff view).
- **Gallery**: a third tab "Mods" next to packages / themes (if themes are not in Gallery yet, just packages + mods).
  The gallery builder (`cmd/hobstack-gallery`) also searches the topic `hobstack-mod` and indexes `mod.json`
  (name, description, places, permissions, preview, stars). Cards → the mod page → Install (install screen).
- **Loader** (`static/js/mods.js`): after the first route, if mods load, imports each enabled mod's
  `/mods/<slug>/<rev>/main.js` in parallel (dynamic `import()`), calls `activate(hs)` with a 5 s budget per mod
  (slower = warning, not killed), catches errors per mod. Registries for each place, read by workspace.js (project tabs),
  task-modal.js (tabs), omnibox.js (commands), ui.js (sidebar block, main nav Mods item), paths.js/md.js (link handlers),
  the Needs you renderer. On the `mods` event: unload (call the cleanup, remove registrations, remove CSS) and
  re-import the new rev, then re-render the affected places.
- `?mods=off` and the global switch skip the loader entirely.

## Compatibility and versions

- `schema: 1` and the `hs` API listed above are the contract; additions are allowed in later HobStack versions,
  removals need `schema: 2`. `minHobstack` is checked at import ("Needs HobStack 1.5.0 or newer").
- The DOM of HobStack is not a contract (mods that poke it may break on update); the CSS variables and the hook
  classes of docs/themes.md are.

## Testing

- `internal/mods`: Parse (fields, reserved slugs, permissions, network hosts), import limits, Rev change on edit,
  linked mode reload detection, data/settings files mode 0600.
- `internal/web`: install via token, the file route (types, rev, nosniff), each host endpoint refused without the
  permission / host, exec cwd outside allowed folders refused, `${setting:...}` substitution, propose_mod request
  flow (approve / decline, note to the agent).
- JS: the pure logic (permission chips, the key parser, link handler matching, registries add/remove) in
  `mods-logic.js`, tested with `node --test scripts/jstest/*.test.mjs`.
- Manual: an example mod in `docs/examples/mods/hello` (project tab + command + exec of `git log -5`) installed in the
  isolated test instance; screenshots of the tab, the install screen and Settings > Mods.

## Left to the builder

- Exact visual design of the install screen and Settings > Mods rows (follow the Library item page style).
- How the sidebar block popover looks with nav top.
- The order of mod tabs among themselves (install order is fine).
- Whether `hs.ui` exposes more helpers than the list above.
