---
name: hobstack-mods
description: "Write HobStack mods: tabs, panels, commands and automations for the HobStack UI"
---

# Writing a HobStack mod

Use this when the user asks for a new tab, panel, command, shortcut or automation in the HobStack UI.

## Workflow

1. Write the mod in **your own folder** (for example `mods/<slug>/`): `mod.json`, `main.js` and an optional
   `style.css` / `README.md`. Do not write anywhere else.
2. Keep `permissions` and `network` as small as possible and list every place you use in `places`.
3. Check the syntax: copy `main.js` to `main.mjs` and run `node --check main.mjs` (a plain `.js` file is not checked
   as a module), then delete the copy.
4. Call the MCP tool `propose_mod` with `path` (the mod's folder relative to your folder) and a short `note`. The
   folder is checked at once; fix what it reports and propose again. The user then sees the files in "Needs you" and
   installs or declines it. You cannot install a mod yourself, even with Full autonomy.
5. To update a mod you proposed before, change its folder and call `propose_mod` again with the same slug.

The contract follows (the same text as docs/mods.md in the HobStack repository).

# HobStack mods

A mod is a folder of JavaScript that adds a feature to the HobStack web UI: a tab on every project, a tab in the
task modal, a block in the sidebar, a command in the Cmd/Ctrl+K field, a keyboard shortcut, a link handler for chat
messages, a card in "Needs you", a page of its own. A mod can also run programs on your computer, call web APIs,
keep its own data and send system notifications, if its `mod.json` says so and you accept it when you install it.

Mods are installed in the **Gallery > Mods** tab (the community's mods, GitHub, a `.zip`, a folder, a folder dropped on
the tab, or a linked folder for development) and managed in **Settings > Mods** (turn on and off, update, export,
remove, the settings form of each mod and its last errors). A mod can also be proposed by
an agent with the MCP tool `propose_mod`; it is installed only after you approve it in "Needs you", even with Full
autonomy.

## Trust: read this first

**A mod is trusted code.** It runs inside the HobStack page with your access to HobStack: it can read and change
everything the UI can (projects, tasks, chat, memory), through `hs.api` and plain `fetch("/api/...")`.

The `permissions` in `mod.json` are a **disclosure, not a sandbox**. They are what the mod tells you it will do, and
what the host endpoints (`hs.exec`, `hs.fetch`, `hs.notify`, `hs.data`) check before they answer. They do not stop
mod code from calling any other `/api/` route of HobStack, and any agent that has Shell can call the same localhost
API (the same class of access as every "Needs you" approval). Install mods you trust, read the files on the install
screen (`main.js` is shown colored), and treat an update like a new install (the screen shows the diff).

A folder copied by hand into the mods folder (`<data>/mods/<slug>/`) never went through the install screen, so it
starts **off**: it shows in Settings > Mods with its switch off, and runs only after you turn it on.

## Layout of a mod

```
my-mod/
  mod.json      required: what the mod is and what it asks for
  main.js       required: exports activate(hs)
  style.css     optional: loaded with hs.css("style.css")
  README.md     optional: shown on the install screen
  preview.png   optional: a picture for the Gallery (mod.json "preview", 1600x1000)
```

Limits: at most 200 files, 10 MB in all, 2 MB per file. Hidden files and folders (`.git`, `.DS_Store`...) are
skipped. A mod's files are served from `/mods/<slug>/<rev>/<file>`, where `rev` is a hash of the content, so a
changed file is always fetched again.

The working example is in [docs/examples/mods/hello](examples/mods/hello): a "Hello" project tab with the last
commits of the project's first folder, and a "Say hello" command. To try it: Gallery > Mods > Choose a .zip or files…, or drop the folder on the tab.

## mod.json

```json
{
  "schema": 1,
  "name": "Open PRs",
  "slug": "open-prs",
  "version": "1.0.0",
  "author": "You",
  "description": "Open pull requests of the project, from GitHub.",
  "minHobstack": "1.4.0",
  "permissions": ["network", "data"],
  "network": ["api.github.com"],
  "places": ["project-tab", "command"],
  "settings": [
    { "key": "token", "label": "GitHub token", "type": "secret" },
    { "key": "state", "label": "State", "type": "select", "options": ["open", "closed"], "default": "open" }
  ],
  "preview": "preview.png"
}
```

| Field | Rules |
| --- | --- |
| `schema` | Required, `1`. |
| `name` | Required, 1 to 60 characters. |
| `slug` | Required, 1 to 40 characters of `a-z`, `0-9`, `-`. It names the mod's folder and URLs. Reserved (refused): `tasks`, `team`, `files`, `memory`, `map`, `brainstorm`, `stats`, `settings`, `library`, `gallery`, `mods`, `staged`, `install`, `link`. |
| `version` | Optional, `1.2.3` (a leading `v` is allowed). Shown to the user and used by update checks. |
| `author`, `description` | Optional text. |
| `minHobstack` | Optional version, `1.4.0`. A mod that needs a newer HobStack is refused (local `dev` builds skip the check). |
| `permissions` | Any of `exec`, `network`, `data`, `notify`, `clipboard` (below). Unknown values are refused. |
| `network` | Hosts for `hs.fetch`: `api.github.com`, or `*.example.com` (subdomains only, not the bare domain; at least two labels after `*.`, so `*.com` is refused). Required when `permissions` has `network`. No scheme, no path. |
| `places` | Where the mod puts things: any of `project-tab`, `task-tab`, `sidebar`, `command`, `key`, `link`, `needs`, `page`. A place the mod registers but did not list only logs a console warning. |
| `settings` | A form shown in Settings > Mods > the mod (below). |
| `preview` | A picture in the mod's folder, shown in the Gallery. |

### The preview image

`preview` shows the mod at work. HobStack's Gallery shows it as a wide strip, up to 160 px high, across the mod's card
(cut from the middle); the website's Gallery puts it in an 8:5 frame filled from the top, and large in the mod's
details.

- **Size: 1600 x 1000 px (8:5).** Take it from a 1440 x 900 window at 2x and scale it down.
- **Format:** PNG for the UI; WebP or JPEG only for photos. Keep it under 500 KB (a file can be 2 MB at most).
- **What it shows:** what the mod adds (its tab, panel, card or page) in a real HobStack page. Put it in the
  middle band, from left to right: the strip in HobStack keeps only the middle, the website keeps the top.
- **No real data:** use a demo project, with no names, paths or tokens of your own.

### Permissions

| Permission | What it lets the mod do | What the user is told |
| --- | --- | --- |
| `exec` | `hs.exec(cmd, args)`: run a program (no shell) in a project folder or the mod's own files folder. | Runs programs on your computer |
| `network` | `hs.fetch(url)` to the hosts in `network`. | Talks to: the hosts |
| `data` | Declares that the mod keeps its own data with `hs.data`. | Keeps its own data |
| `notify` | `hs.notify(...)`: a system notification. | Sends system notifications |
| `clipboard` | `hs.clipboard.write(text)`. | Writes to your clipboard |

A host endpoint answers 403 when the mod did not declare its permission, or when the mod is turned off.

### Settings

Each setting is `{key, label, type, options?, default?}`. Types: `text`, `secret`, `bool`, `select` (needs
`options`), `number`. Keys are unique. A `default` has the setting's type (a boolean, a number, one of the
`options`, a string for `text` / `secret`). The user fills the form in Settings > Mods; values are stored in the mod's
`settings.json` (mode 0600, max 64 KB).

- `await hs.settings()` returns the values as an object. A `secret` is never sent to the page: you get
  `{set: true}` or `{set: false}`.
- To use a secret, write `${setting:key}` in the arguments or environment of `hs.exec` and in the URL-free parts
  of `hs.fetch` (headers). The server replaces it with the saved value, so the secret never passes through the
  page. An unknown key becomes an empty string.
- Custom headers set from settings follow redirects: a redirect to another host you declared in `network` carries
  them too. Declare only hosts you trust with the secret.

## The `hs` object

`export function activate(hs) { ... }` in `main.js` gets `hs`. `activate` may be async and may return a cleanup
function. It is called once per load of the mod; a slow `activate` (over 5 seconds) only logs a warning. If
`activate` throws, the mod is "failed": the error is shown in Settings > Mods and in a toast, and the registrations
made before the error are dropped. A throw inside a `render` or `run` shows an error box (with Reload) in that place
and is reported too; it never breaks the page.

`hs.slug` is the mod's slug.

### Places

Each place function returns an *unregister* function. Every item needs an `id` (a string without `/` or `.`,
unique per place inside the mod).

| Function | Item fields | Where it shows |
| --- | --- | --- |
| `hs.projectTab({id, title, render(box, ctx), badge?(ctx)})` | `ctx = {project, rest, setRoute(rest)}` | A tab after Stats on every project, at `#/p/<pid>/mod/<slug>.<id>[/rest]`. `badge` returns a number or text shown on the tab. `rest` is the part of the address after the tab, `setRoute("a/b")` changes it. |
| `hs.taskTab({id, title, render(box, ctx), when?(task)})` | `ctx = {task}` | A tab after Flow in the task modal. With `when`, the tab shows only for tasks where it returns true. |
| `hs.sidebarBlock({id, render(box, ctx)})` | `ctx = {project}` (null off a project) | A block above the team in the side / rail navigation; with the top navigation a "Mods" button opens the blocks in a small panel. |
| `hs.command({id, title, words?, scope?, run(ctx)})` | `run` gets `{projectId, taskId, route, project}`; `scope` is `"project"` (only on a project), `"task"` (only with a task open) or omitted | A row in the Cmd/Ctrl+K field. `words` are extra search words. |
| `hs.key(spec, commandId)` | | A keyboard shortcut that runs a command of the same mod (`"id"`) or another (`"slug.id"`). |
| `hs.needsCard({id, render(box, ctx)})` | `ctx = {project}` | A block at the end of the Needs you column. `render` returns true (or a promise of true) when it has something to show; false hides it. |
| `hs.page({id, title, render(box, ctx)})` | `ctx = {rest, setRoute(rest)}` | A page at `#/mod/<slug>.<id>[/rest]`, reached from the "Mods" item of the main navigation (shown while a mod has a page). |
| `hs.linkHandler({pattern, kind?, open(match, ctx)})` | `pattern` is a RegExp; `kind` is `"path"` (default) or `"url"` | In chat messages, text that matches becomes a link. `open(match, ctx)` runs on click; returning `"pass"` gives the click back to the default (a path opens as usual, a URL opens in the browser). Earlier handlers win over later ones on overlapping matches. |

`render(box, ctx)` draws into `box` and may return a cleanup function (or a promise of one). It is called again when
the mod reloads. Use `hs.ui.el` or plain DOM; build text with `textContent` / `el()` rather than `innerHTML` for
anything that comes from outside.

**Key specs** (`hs.key`): parts joined with `+`, the last is the key: `"mod+shift+g"`, `"alt+n"`, `"mod+enter"`,
`"space"`. Modifiers: `mod` (Cmd on macOS, Ctrl elsewhere), `ctrl`, `meta`, `shift`, `alt`. The key is compared with
`event.key` in lower case, and modifiers must match exactly. Two limits: `+` itself cannot be bound, and `shift` with
a digit never matches (with shift, `event.key` is the symbol, such as `!`, not `1`). A key without Cmd / Ctrl / Alt is
ignored while the user types in a field. HobStack's own shortcuts (`mod+k`, `mod+p`, `mod+f`, `mod+c`,
`mod+shift+c`, `mod+enter`, `mod+,`, `escape`, `mod+1` to `mod+9`) always win; a mod key on one of them is listed
in Settings > Mods as a clash.

**Commands in Cmd/Ctrl+K** are available on pages that have the shared field (a project, Library, Settings...), not
on Projects and Gallery, which keep their own search.

### Events

`hs.on(event, fn)` listens and returns the unsubscribe function. `fn(data)` may be async; a throw is reported, not
fatal.

**Project events reach a page only for the project that page has open.** A page on project 5 gets the events of
project 5; a page on Projects, Library or Settings gets none, and no page gets the events of the other projects.
The app-level events (`route`, `projects`, `mods`, `appearance`) reach every page.

| Event | Data | When |
| --- | --- | --- |
| `route` | `{route}` | The page changed (the hash). Page-level, everywhere. |
| `projects` | `{projectId}` | Something a project list shows changed in **any** project (status, tasks, agents, "needs you"); gathered, at most about one per project per second. App-level, everywhere. |
| `mods` | `{slug}` | A mod was installed, updated, turned on or off. App-level, everywhere. |
| `appearance` | | The theme or layout changed. App-level, everywhere. |
| `task` | the task | A task of the open project changed (created, moved, decided, archived...). |
| `message` | the chat message | A chat message was added in the open project. |
| `agent` | `{id}` | An agent was added or changed. |
| `project` | `{id}` | The open project changed (settings, library, requests...). |
| `question`, `access`, `agent_request`, `project_request`, `mcp_request`, `mod_request`, `library` | a small object | A "needs you" item of the open project appeared or closed. |
| `files`, `memory`, `stages`, `recurring`, `map`, `brainstorm`, `mcp_auth` | a small object (usually `{id}`) | The same events the project page's own stream carries. |

Treat the payload as a hint: when you need the data, read it with `hs.task(id)` / `hs.project(pid)`.

**Side effects driven by events go inside `hs.background`.** Every open HobStack page (browser tab, app window)
loads the mods, so an `hs.on` handler that creates a task or sends a notification would run once per page.
`hs.background(fn)` runs `fn(signal)` in **one page only** (a lock shared by the pages); `signal` is aborted when the
mod unloads or reloads. That page may show any project, or none, so the project events (`task`, ...) are no good
for an automation that must see every project: listen to the app-level `projects` event and read again what you
need (`hs.project(id)`, `hs.tasks(id)`, `hs.needs(id)`), or poll on a timer.

```js
hs.background((signal) => {
  const done = new Map(); // projectId -> ids of its Done tasks already seen (a real mod could keep them in hs.data)
  hs.on("projects", async ({ projectId }) => {
    const known = done.get(projectId);
    const now = await hs.tasks(projectId, { status: "done" });
    done.set(projectId, new Set(now.map((t) => t.id)));
    if (!known) return; // the first look at a project only learns what is already done
    for (const t of now) if (!known.has(t.id)) await hs.notify({ title: "Done: " + t.title, projectId });
  });
  return new Promise((resolve) => signal.addEventListener("abort", resolve)); // keep the lock while the mod is loaded
});
```

Listeners that only redraw the mod's own panel do not need it.

### Reading data

All of these return promises.

| Function | Returns |
| --- | --- |
| `hs.projects()` | The projects (as `GET /api/projects`). |
| `hs.project(pid)` | One project with its agents, folders (`folders[].path`), tasks (without long text), stages. |
| `hs.tasks(pid, {status?, q?})` | The project's tasks from the light list (no description, result or feedback), filtered by status and by the board's search rule (title without diacritics, or `T-12` / `12`). |
| `hs.task(id)` | The whole task (`{task, ...}`: description, result, feedback, events...). |
| `hs.agents(pid)` | The project's agents. |
| `hs.memory(pid)` | The project's memory entries. |
| `hs.needs(pid)` | The Needs you lists: `questions, stuck, access, agentRequests, workRequests, fillIns, libraryProposals, mcpRequests, modRequests, accountError`. |
| `hs.current()` | (sync) `{projectId, taskId, route}` of the page now. |
| `hs.settings()` | The mod's settings (secrets as `{set}`). |

### Actions

| Function | What it does |
| --- | --- |
| `hs.createTask(pid, {title, description?, assignee?, stage?})` | Creates a task like the + Task form (assignee / stage are ids). |
| `hs.comment(taskId, text)` | Comments on a task (wakes the assignee, like the user's comment). |
| `hs.sendMessage(agentId, text)` | A chat message to an agent. |
| `hs.answer(questionId, text)` | Answers a Needs you question. |
| `hs.remember(pid, {key, summary, body?})` | Saves a project memory entry. |
| `hs.open(route)` | Goes to a route (`"/p/3/tasks"` or `"#/p/3/tasks"`). |
| `hs.openTask(id)` | Opens a task's modal: over the mod's tab when called from a project tab of the same project (`?task=N` on the address; closing it stays on the tab), otherwise over the board. |
| `hs.toast(text, {kind?})` | A toast (`kind` `"ok"` or `"error"`). |
| `hs.clipboard.write(text)` | Needs the `clipboard` permission. |

### Host: programs, web, data, notifications

These go through the server, which checks the declared permission.

**`hs.exec(cmd, args = [], {cwd, timeout, env})`** needs `exec`. Returns `{code, stdout, stderr, timedOut}`
(`code` is -1 when the process was killed). There is no shell: `cmd` and each argument reach the program as they
are (use `["-c", "..."]` with `sh` yourself if you want a shell, and quote carefully). `cwd` must be an absolute path
inside a folder of any project, or empty for the mod's own files folder (`<data>/mods-data/<slug>/files`); symlinks
are resolved first. `timeout` is in seconds: 30 by default, 600 at most. `env` adds variables to HobStack's own
environment. `${setting:key}` works in `args` and `env`. Output is cut at 1 MB per stream (the response then has `truncated: true`). The process has its own process group and is killed on timeout or when the page goes away.

**`hs.fetch(url, {method, headers, body})`** needs `network`. Returns `{status, headers, body, bodyBase64}`; the body
is text, or base64 with `bodyBase64: true` when it is not UTF-8. An object `body` is sent as JSON text. Only `http` and
`https` to hosts in `network`, also after each redirect (at most 5). Timeout 30 s, at most 10 MB for the body. An
address on this machine or a private network (loopback, 10.x, 192.168.x, link-local, ...) is refused unless
`network` lists that IP or `localhost` literally; the check is made on the address actually connected to, so a name
that points inside is refused too. `${setting:key}` works in headers.

**`hs.data`** (declare `data`): a JSON key/value store of the mod, kept in `data.json` (5 MB at most).
`await hs.data.get(key)` (undefined when missing), `set(key, value)`, `delete(key)`, `list()` (all of them as an
object). A key is 1 to 200 characters; a value is any JSON.

**`hs.notify({title, body?, projectId?})`** needs `notify`: a system notification, like HobStack's own; with a
`projectId` a click opens that project.

### UI helpers: `hs.ui`

`el(tag, attrs, ...children)` (builds elements; `class`, `onclick` and other `on*` handlers work; text children are
safe), `button(label, onclick, {kind?, title?})`, `toast(text, kind?)`, `confirm(message)` (a promise of a boolean),
`avatar(...)` (the colored avatar as in the team), `md(text)` (markdown to DOM, as in chat), `highlight(node, text,
language)` (colored code into a node).

`hs.api(path, opts)` is the app's own request function, an escape hatch to any `/api/` route. It is **unstable**:
those routes are not a contract and may change between versions. Prefer the functions above.

### CSS

`hs.css("style.css")` adds a stylesheet of the mod (removed when the mod unloads) and returns the remove function.
Use HobStack's variables so the mod follows the theme: `--bg`, `--deep`, `--line`, `--mono`, `--radius`,
`--radius-sm`, `--border-w`... The list and the stable hooks are in [docs/themes.md](themes.md). Prefix your class
names with the mod's name (the example uses `.hello-*`) so they do not collide with the app's.

## Lifecycle

- **Load.** After the first page is drawn, each enabled mod's `main.js` is imported at its `rev` and `activate(hs)`
  is called. Mods load in install order, which is also the order of their tabs.
- **Reload.** When a mod changes (an update, a linked folder, turning it on), the **new version is imported and
  activated before the old one is unloaded**. During `activate` the new version's CSS and `hs.on` listeners are
  briefly live next to the old one's; then its registrations replace the old ones (the same place and `id` keep their
  position) and the old version's cleanup runs. If the new version fails, the old one **keeps running**, and the
  error is reported.
- **Unload.** The mod's cleanup function runs, then its CSS, listeners and registrations go and the signal of
  `hs.background` aborts. The mod's data stays unless the user removes the mod without "keep data".
- **Errors.** Errors are logged in the console, sent once per version and message to the server, and shown in
  Settings > Mods.
- **`?mods=off`.** Opening HobStack with `?mods=off` (or `#/...?mods=off`) skips every mod for that page load,
  with a bar to turn them back on. It is the way out when a mod breaks a page. Settings > Mods also has a global
  "Load mods" switch.
- **Linked folder (development).** Gallery > Mods > Link a folder (dev) loads a mod straight from a folder of yours: the
  folder is checked once a second and the mod reloads when a file changes. Remove the link to stop.

## Installing and sharing

Gallery > Mods installs from a `.zip`, a folder, a GitHub URL (`https://github.com/owner/repo`, optionally a
sub-folder; the folder with `mod.json` is the mod), and links a folder for development. Every install shows the same screen first: who made it,
where it comes from, what it asks for in plain words, its files and its README; an update adds the diff. A mod can be
exported as a `.zip` from its row. To list a mod in the **Gallery > Mods** tab, publish it on GitHub with the topic
`hobstack-mod`; the gallery index picks it up like the packages.

An agent proposes a mod with the MCP tool `propose_mod` (`path` = the mod's folder inside the agent's own folder,
`note` = what it does). The folder is checked right away, and the request appears in "Needs you" with the files; you
install or decline. Updating a mod the agent made before = the same slug again. At most 3 requests are open per
project.

## Making a mod: the short version

1. Make a folder with `mod.json` and `main.js` (copy the example).
2. Keep `permissions` and `network` as small as possible, and list the `places` you use.
3. Check the syntax: copy `main.js` to `main.mjs` and run `node --check main.mjs`.
4. Link the folder in Gallery > Mods (Link a folder (dev)) and edit it; it reloads by itself.
5. Put work that reacts to events inside `hs.background`.
