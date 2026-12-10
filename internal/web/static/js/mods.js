// mods.js: the loader of mods and the hs object each mod gets (docs/mods.md, spec 2026-12-09-hobstack-mods-design.md).
// After the first route, each enabled mod's /mods/<slug>/<rev>/main.js is imported and activate(hs) is called; what it
// registers (tabs, commands, blocks...) sits in `registry` by place, and the places of the page ask for it
// (workspace.js, task-modal.js, ui.js, omnibox.js, paths.js). On the app stream's "mods" event the list is read again:
// a changed mod is imported at its new rev BEFORE the old one is unloaded, so a broken edit keeps the old version working.
// The pure parts (keys, registry, link matching, routes) are in mods-logic.js.

import { api } from "./api.js";
import { el, toast, avatar, topbar, refreshMainNav } from "./ui.js";
import { renderMarkdown } from "./md.js";
import { highlightInto } from "./highlight.js";
import { cachedProjects } from "./project-cache.js";
import { taskMatcher } from "./omnibox-logic.js";
import { createRegistry, parseKey, keyMatches, matchLinks, runOnce, withoutModsParam, withTaskParam } from "./mods-logic.js";

const isMac = /Mac|iPhone|iPad/.test(navigator.platform);
const ACTIVATE_BUDGET_MS = 5000; // a slower activate() is only a console warning
// the core shortcuts: a mod key on one of them is logged (the core handler wins anyway: it calls preventDefault)
const CORE_KEYS = ["mod+k", "mod+p", "mod+f", "mod+c", "mod+shift+c", "mod+enter", "mod+,", "escape",
  ...[1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => `mod+${n}`)];

// registry: what the loaded mods registered, by place ("project-tab", "task-tab", "sidebar", "command", "key",
// "link", "needs", "page"). Each item carries its mod's slug.
export const registry = createRegistry();

const instances = new Map(); // slug -> the loaded instance of that mod
const views = new Map();     // slug -> the mod's row from GET /api/mods (name, rev, permissions...)
const failed = new Map();    // slug -> a rev that failed to load (not retried until it changes)
const listeners = new Map(); // event -> Set of {inst, fn} (hs.on)
const watchers = new Set();  // functions called when the registrations change (the places redraw)
const reported = new Set();  // "slug|rev|message" already sent to /error on this page
const keyClashes = [];       // {slug, spec} of mod keys that a core shortcut takes

let started = false;
let settled = false;         // the first load finished (or there is nothing to load)
let chain = Promise.resolve(); // the loads, one after the other

// ?mods=off (in the query, or in the hash where it would break the routes, so it leaves the hash) skips the loader
// for this page load.
const OFF = new URLSearchParams(location.search).get("mods") === "off" || /[?&]mods=off(&|$)/.test(location.hash);
if (OFF && location.hash.includes("mods=off")) {
  history.replaceState(null, "", location.pathname + location.search + withoutModsParam(location.hash));
}

// modsOff: this page was opened with ?mods=off
export function modsOff() { return OFF; }

// startMods: called once after the first route (app.js). Loads the mods, unless they are off.
export function startMods() {
  if (started) return;
  started = true;
  if (OFF) {
    settled = true;
    document.body.append(offBar());
    return;
  }
  window.addEventListener("keydown", onKey);
  reconcile();
}

// offBar: the fixed bar shown with ?mods=off (styled like the ?theme=default one)
function offBar() {
  const back = location.pathname + withoutModsParam(location.search) + location.hash;
  return el("div", { class: "theme-default-bar mods-off-bar", role: "status" },
    el("strong", {}, "Mods are off for this page"), " · ",
    el("a", { href: back, onclick: (e) => { e.preventDefault(); history.replaceState(null, "", back); location.reload(); } },
      "Turn them back on"));
}

// modsEvent: an event of a server stream (the project's or the app's) or of the page ("route"). The mods get it
// through hs.on; "mods" also makes the loader read the list again.
export function modsEvent(type, data) {
  if (type === "mods") reconcile();
  if (type === "route") pruneSlots();
  const set = listeners.get(type);
  if (!set) return;
  for (const { inst, fn } of [...set]) {
    try {
      const res = fn(data);
      if (res && typeof res.catch === "function") res.catch((err) => report(inst.slug, inst.rev, err));
    } catch (err) { report(inst.slug, inst.rev, err); }
  }
}

// modsResync: the app stream reconnected; a "mods" event may have been lost
export function modsResync() { reconcile(); }

// --- loading ---

function reconcile() {
  if (!started || OFF) return chain;
  chain = chain.then(syncMods).catch((err) => console.error("mods:", err)).finally(() => {
    if (!settled) { settled = true; notifyPlaces(); }
  });
  return chain;
}

// syncMods: loads what is enabled and changed, unloads what is gone or turned off
async function syncMods() {
  const list = await api("/api/mods");
  const want = new Map();
  for (const m of list.mods || []) {
    views.set(m.slug, m);
    if (list.load && m.enabled && !m.missing) want.set(m.slug, m);
  }
  for (const inst of [...instances.values()]) if (!want.has(inst.slug)) unload(inst);
  // a failed mod that was turned off or removed is tried again (and reported again) when it comes back
  for (const slug of [...failed.keys()]) if (!want.has(slug)) failed.delete(slug);
  for (const key of [...reported]) if (!want.has(key.slice(0, key.indexOf("|")))) reported.delete(key);
  const todo = [...want.values()].filter((m) => instances.get(m.slug)?.rev !== m.rev && failed.get(m.slug) !== m.rev);
  // imported and activated in parallel, then put in place in the list's (install) order, so the tabs keep their order
  const ready = await Promise.all(todo.map(prepare));
  for (const inst of ready) if (inst) commit(inst);
  notifyPlaces();
}

// prepare: imports a mod at its rev and activates it; null when that fails (the old version, if any, keeps
// running and the error is reported).
async function prepare(m) {
  const old = instances.get(m.slug) || null;
  const inst = {
    slug: m.slug, rev: m.rev, view: m, recs: [], committed: false, dead: false,
    links: [], cleanup: null, controller: new AbortController(),
  };
  inst.hs = makeHs(inst);
  try {
    const mod = await import(`/mods/${m.slug}/${m.rev}/main.js`);
    if (typeof mod.activate !== "function") throw new Error("main.js does not export activate(hs).");
    const slow = setTimeout(() => console.warn(`mod ${m.slug}: activate() is taking more than ${ACTIVATE_BUDGET_MS / 1000} s`), ACTIVATE_BUDGET_MS);
    let res;
    try { res = await mod.activate(inst.hs); } finally { clearTimeout(slow); }
    inst.cleanup = typeof res === "function" ? res : null;
  } catch (err) {
    discard(inst);
    failed.set(m.slug, m.rev);
    report(m.slug, m.rev, err, old ? "reload" : "load");
    return null;
  }
  return inst;
}

// commit: the new instance's registrations go in (an item with the same place and id replaces the old one in its
// position), then the old instance is unloaded (what it had and the new one has not goes).
function commit(inst) {
  const old = instances.get(inst.slug) || null;
  failed.delete(inst.slug);
  inst.committed = true;
  for (const rec of inst.recs) if (!rec.gone) rec.off = registry.add(inst.slug, rec.place, rec.item);
  if (old) unload(old);
  instances.set(inst.slug, inst);
  api(`/api/mods/${inst.slug}/ok`, { method: "POST", body: { rev: inst.rev } }).catch(() => {});
}

// discard: drops what a failed activate left (its CSS, listeners, background work); its registrations were never added
function discard(inst) {
  inst.dead = true;
  inst.controller.abort();
  for (const link of inst.links) link.remove();
  for (const set of listeners.values()) for (const l of [...set]) if (l.inst === inst) set.delete(l);
  for (let i = keyClashes.length - 1; i >= 0; i--) if (keyClashes[i].inst === inst) keyClashes.splice(i, 1);
}

// unload: the mod's cleanup, then everything it registered goes
function unload(inst) {
  try { inst.cleanup?.(); } catch (err) { console.error(`mod ${inst.slug}: cleanup failed`, err); }
  discard(inst);
  // each unregister only removes its own entry: one the new version replaced stays
  for (const rec of inst.recs) rec.off?.();
  if (instances.get(inst.slug) === inst) instances.delete(inst.slug);
}

// report: an error of a mod: in the console, once per (slug, rev, message) to the server (Settings > Mods shows it),
// and a toast when the mod (or its new version) could not load
function report(slug, rev, err, where = "") {
  const message = (err && err.message) || String(err);
  console.error(`mod ${slug}:`, err);
  const key = `${slug}|${rev}|${message}`;
  if (reported.has(key)) return;
  reported.add(key);
  api(`/api/mods/${slug}/error`, { method: "POST", body: { rev: rev || "", message, stack: (err && err.stack) || "" } }).catch(() => {});
  const name = modName(slug);
  if (where === "reload") toast(`${name}: the new version failed (${message}). The previous one keeps running.`);
  else if (where === "load") toast(`${name} failed to load: ${message}`);
}

function modName(slug) { return views.get(slug)?.name || slug; }

// --- the hs object ---

// the places a mod registers into, by the name of the hs function
const PLACE_CHECKS = {
  "project-tab": (o) => typeof o.render === "function" && typeof o.title === "string",
  "task-tab": (o) => typeof o.render === "function" && typeof o.title === "string",
  "sidebar": (o) => typeof o.render === "function",
  "command": (o) => typeof o.run === "function" && typeof o.title === "string",
  "key": (o) => !!o.parsed && typeof o.commandId === "string",
  "link": (o) => o.pattern instanceof RegExp && typeof o.open === "function",
  "needs": (o) => typeof o.render === "function",
  "page": (o) => typeof o.render === "function" && typeof o.title === "string",
};

let linkSeq = 0;

// register: adds an item of a mod to a place. During activate() the items only wait in inst.recs (the old version's
// stay in the registry until the new one has activated without errors). Returns the unregister function.
function register(inst, place, item) {
  if (inst.dead) return () => {};
  if (!item || typeof item.id !== "string" || !/^[^/.]+$/.test(item.id)) {
    throw new Error(`${place}: id must be a string without "/" or ".".`);
  }
  if (!PLACE_CHECKS[place](item)) throw new Error(`${place} "${item.id}": a required field is missing (see docs/mods.md).`);
  if (!(inst.view.places || []).includes(place)) console.warn(`mod ${inst.slug}: registers "${place}", not listed in mod.json places`);
  const rec = { place, item: { ...item, slug: inst.slug }, off: null, gone: false };
  inst.recs.push(rec);
  if (inst.committed) {
    rec.off = registry.add(inst.slug, place, rec.item);
    notifyPlaces();
  }
  return () => {
    if (rec.gone) return;
    rec.gone = true;
    if (rec.off) { rec.off(); notifyPlaces(); }
  };
}

// current: where the page is: {projectId, taskId, route}
function current() {
  const route = location.hash || "#/";
  const p = /^#\/p\/(\d+)(?:\/tasks\/(\d+))?/.exec(route);
  return { projectId: p ? Number(p[1]) : null, taskId: p && p[2] ? Number(p[2]) : null, route };
}

// the Needs you items of a project (the same lists the column draws)
function needsOf(p) {
  return {
    questions: p.questions || [], stuck: p.stuck || [], access: p.access || [], agentRequests: p.agentRequests || [],
    workRequests: p.workRequests || [], fillIns: p.fillIns || [], libraryProposals: p.libraryProposals || [],
    mcpRequests: p.mcpRequests || [], modRequests: p.modRequests || [], accountError: p.accountError || "",
  };
}

function makeHs(inst) {
  const slug = inst.slug;
  const reg = (place) => (item) => register(inst, place, item);
  const host = (path, body) => api(`/api/mods/${slug}/${path}`, { method: "POST", body });
  const dataURL = (key) => `/api/mods/${slug}/data/${encodeURIComponent(key)}`;
  const project = (pid) => api(`/api/projects/${pid}`);
  return Object.freeze({
    slug,
    // places
    projectTab: reg("project-tab"),
    taskTab: reg("task-tab"),
    sidebarBlock: reg("sidebar"),
    command: reg("command"),
    needsCard: reg("needs"),
    page: reg("page"),
    linkHandler: (h) => register(inst, "link", { id: `link-${++linkSeq}`, kind: "path", ...h }),
    key(spec, commandId) {
      const parsed = parseKey(spec, isMac);
      if (!parsed) throw new Error(`key: "${spec}" is not a key like "mod+shift+g".`);
      const norm = String(spec).toLowerCase();
      if (CORE_KEYS.includes(norm)) {
        console.warn(`mod ${slug}: the key ${spec} is a HobStack shortcut; the core one wins`);
        keyClashes.push({ slug, spec: norm, inst });
      }
      return register(inst, "key", { id: norm.replace(/[./]/g, "_"), spec: norm, parsed, commandId: String(commandId || "") });
    },
    css(file) {
      if (inst.dead) return () => {};
      const link = el("link", { rel: "stylesheet", href: `/mods/${slug}/${inst.rev}/${file}`, "data-mod": slug });
      document.head.append(link);
      inst.links.push(link);
      return () => link.remove();
    },
    // events
    on(event, fn) {
      if (inst.dead || typeof fn !== "function") return () => {};
      if (!listeners.has(event)) listeners.set(event, new Set());
      const entry = { inst, fn };
      listeners.get(event).add(entry);
      return () => listeners.get(event)?.delete(entry);
    },
    // background: fn(signal) runs in one page only (navigator.locks); the signal aborts when the mod unloads / reloads
    background(fn) {
      const signal = inst.controller.signal;
      return runOnce(navigator.locks, "hobstack-mod-" + slug, () => (signal.aborted ? undefined : fn(signal)), signal)
        .catch((err) => { if (!signal.aborted && err?.name !== "AbortError") report(slug, inst.rev, err); });
    },
    // data
    projects: () => api("/api/projects"),
    project,
    tasks: async (pid, { status, q } = {}) => {
      const match = taskMatcher(q);
      return ((await project(pid)).tasks || []).filter((t) => (!status || t.status === status) && match(t));
    },
    task: (id) => api(`/api/tasks/${id}`),
    agents: async (pid) => (await project(pid)).agents || [],
    memory: (pid) => api(`/api/projects/${pid}/memory`),
    needs: async (pid) => needsOf(await project(pid)),
    current,
    // actions
    createTask: (pid, { title, description = "", assignee = 0, stage = 0 } = {}) =>
      api(`/api/projects/${pid}/tasks`, { method: "POST", body: { title, description, assigneeId: assignee || 0, stageId: stage || 0 } }),
    comment: (taskId, text) => api(`/api/tasks/${taskId}/comments`, { method: "POST", body: { text } }),
    sendMessage: (agentId, text) => api(`/api/agents/${agentId}/messages`, { method: "POST", body: { text } }),
    answer: (questionId, text) => api(`/api/questions/${questionId}/answer`, { method: "POST", body: { text } }),
    remember: (pid, { key, summary, body = "" } = {}) => api(`/api/projects/${pid}/memory`, { method: "POST", body: { key, summary, body } }),
    open(route) { location.hash = String(route).startsWith("#") ? route : "#" + route; },
    async openTask(id) {
      const d = await api(`/api/tasks/${id}`);
      // on a mod's tab of the same project the modal opens over the tab (which stays under it), otherwise over the board
      const here = location.hash.startsWith(`#/p/${d.task.projectId}/mod/`);
      location.hash = here ? withTaskParam(location.hash, id) : `#/p/${d.task.projectId}/tasks/${id}`;
    },
    toast: (text, { kind = "ok" } = {}) => toast(String(text), kind),
    // host (checked by the server against mod.json)
    exec: (cmd, args = [], { cwd, timeout, env } = {}) => host("exec", { cmd, args, cwd, timeout, env }),
    fetch: (url, { method = "GET", headers, body } = {}) =>
      host("fetch", { url, method, headers, body: body == null || typeof body === "string" ? body : JSON.stringify(body) }),
    data: Object.freeze({
      get: async (key) => { const r = await api(dataURL(key)); return r.found ? r.value : undefined; },
      set: (key, value) => api(dataURL(key), { method: "PUT", body: { value } }),
      delete: (key) => api(dataURL(key), { method: "DELETE" }),
      list: async () => (await api(`/api/mods/${slug}/data`)).data || {},
    }),
    settings: async () => (await api(`/api/mods/${slug}/settings`)).values || {},
    notify: ({ title, body = "", projectId = 0 } = {}) => host("notify", { title, body, projectId }),
    clipboard: Object.freeze({
      write(text) {
        if (!(inst.view.permissions || []).includes("clipboard")) return Promise.reject(new Error('This mod did not declare "clipboard".'));
        return navigator.clipboard.writeText(String(text));
      },
    }),
    // the core helpers, so mods look native; and an escape hatch to any /api route (unstable)
    ui: Object.freeze({
      el,
      button: (label, onclick, { kind = "", title } = {}) =>
        el("button", { type: "button", class: "btn small" + (kind ? " " + kind : ""), title, onclick }, label),
      toast: (text, kind = "ok") => toast(String(text), kind),
      confirm: (message) => Promise.resolve(window.confirm(message)),
      avatar,
      md: (text) => renderMarkdown(text),
      highlight: (node, text, language) => highlightInto(node, text, language),
    }),
    api,
  });
}

// --- places ---

// placeItems: the items of a place, in install order. ctx.task hides the task tabs whose when(task) says no.
export function placeItems(place, ctx = {}) {
  const items = registry.list(place);
  if (place !== "task-tab" || !ctx.task) return items;
  return items.filter((it) => {
    if (typeof it.when !== "function") return true;
    try { return !!it.when(ctx.task); } catch (err) { report(it.slug, instances.get(it.slug)?.rev, err); return false; }
  });
}

// onPlacesChange: fn() runs when the registrations change (a mod loaded, reloaded, unloaded). Returns the unsubscribe.
export function onPlacesChange(fn) {
  watchers.add(fn);
  return () => watchers.delete(fn);
}

let notifyQueued = false;
function notifyPlaces() {
  if (notifyQueued) return;
  notifyQueued = true;
  queueMicrotask(() => {
    notifyQueued = false;
    refreshMainNav();
    for (const fn of [...watchers]) {
      try { fn(); } catch (err) { console.error("mods: a place failed to redraw", err); }
    }
  });
}

// modsSettled: the first load finished (a missing tab is really missing, not still loading)
export function modsSettled() { return settled; }

// modKeyClashes: the mod keys a core shortcut takes (Settings > Mods lists them)
export function modKeyClashes() { return keyClashes.map(({ slug, spec }) => ({ slug, spec })); }

// modTitle: the title of a mod's tab or page, for the browser tab's title
export function modTitle(place, slug, id) {
  return registry.list(place).find((it) => it.slug === slug && it.id === id)?.title || "";
}

// renderInto: draws a mod's item (render(box, ctx)) into box. A throw or a rejected promise becomes a .mod-error box
// with Reload (which draws it again). Returns the teardown (calls the cleanup render returned).
export function renderInto(item, box, ctx) {
  let cleanup = null;
  let dead = false;
  const fail = (err) => {
    if (dead) return;
    report(item.slug, instances.get(item.slug)?.rev, err);
    box.replaceChildren(errorBox(item, err, draw));
  };
  function draw() {
    try { cleanup?.(); } catch (err) { console.error(err); }
    cleanup = null;
    box.replaceChildren();
    try {
      const res = item.render(box, ctx);
      if (typeof res === "function") cleanup = res;
      else if (res && typeof res.then === "function") {
        res.then((c) => { if (typeof c !== "function") return; if (dead) c(); else cleanup = c; }, fail);
      }
    } catch (err) { fail(err); }
  }
  draw();
  return () => {
    dead = true;
    try { cleanup?.(); } catch (err) { console.error(err); }
    cleanup = null;
  };
}

function errorBox(item, err, retry) {
  return el("div", { class: "mod-error", role: "alert" },
    el("strong", {}, modName(item.slug)), el("span", {}, (err && err.message) || String(err)),
    el("button", { type: "button", class: "btn small", onclick: retry }, "Reload"));
}

// unavailable: what a mod tab / page shows while the mods load, or when its mod is not there
function unavailable(what) {
  if (!settled && !OFF) return el("p", { class: "empty" }, "Loading mods…");
  return el("p", { class: "empty" }, `This ${what} is not available: its mod is off, removed or failed to load. `,
    el("a", { href: "#/settings/mods" }, "Settings > Mods"));
}

// projectTabLinks: the mods' tabs of the project page, after Stats (workspace.js renderTabs). badge(ctx) is drawn
// like the Brainstorm badge.
export function projectTabLinks(projectId, project, activeKey) {
  return placeItems("project-tab").map((t) => {
    const key = `${t.slug}.${t.id}`;
    let badge = null;
    if (typeof t.badge === "function") {
      try { badge = t.badge({ project }); } catch (err) { report(t.slug, instances.get(t.slug)?.rev, err); }
    }
    return el("a", { class: "tab", href: `#/p/${projectId}/mod/${key}`, "aria-current": key === activeKey ? "page" : null },
      t.title, badge ? el("span", { class: "tab-badge" }, String(badge)) : null);
  });
}

// projectTabView: the body of a mod's project tab (#/p/<pid>/mod/<slug>.<id>[/rest]). show(route) draws the tab
// (again when the tab, its rest or the mod changes), hide() tears it down. getProject: the page's current project.
export function projectTabView(projectId, getProject) {
  const box = el("div", { class: "tab-body mod-tab-body" });
  let route = null;   // {slug, id, rest} while the tab is shown
  let drawn = null;   // {item, rest, teardown}
  function draw() {
    if (!route) return;
    const item = placeItems("project-tab").find((t) => t.slug === route.slug && t.id === route.id) || null;
    if (drawn && drawn.item === item && drawn.rest === route.rest) return;
    drawn?.teardown?.();
    drawn = null;
    if (!item) { box.replaceChildren(unavailable("tab")); return; }
    const rest = route.rest;
    const inner = el("div", { class: "mod-place" });
    box.replaceChildren(inner);
    const ctx = {
      get project() { return getProject(); },
      rest,
      setRoute: (r) => { location.hash = `#/p/${projectId}/mod/${item.slug}.${item.id}` + (r ? "/" + r : ""); },
    };
    drawn = { item, rest, teardown: renderInto(item, inner, ctx) };
  }
  const off = onPlacesChange(draw);
  return {
    el: box,
    show(r) { route = r; draw(); },
    hide() { route = null; drawn?.teardown?.(); drawn = null; box.replaceChildren(); },
    destroy() { off(); this.hide(); },
  };
}

// modTaskTabs: the mods' tabs of the task modal, after Flow. buttons go into the tab list, panes under it;
// sync(task) after each load of the task, show(tab) with the modal's tab ("mod:<slug>.<id>" for a mod's tab;
// false = that tab does not exist). onSelect(tab) is called by a click.
export function modTaskTabs(onSelect) {
  const buttons = el("span", { class: "mod-task-tabs" });
  const panes = el("div", { class: "mod-task-panes" });
  let task = null;
  let items = [];
  let key = null;
  let active = null;
  const drawn = new Map(); // "slug.id" -> {item, pane, teardown}
  const ctx = { get task() { return task; } };
  function rebuild() {
    if (!task) return;
    items = placeItems("task-tab", { task });
    const k = items.map((i) => `${i.slug}.${i.id}:${i.title}`).join("|");
    if (k !== key) {
      key = k;
      buttons.replaceChildren(...items.map((i) => el("button", {
        type: "button", class: "tab", role: "tab", "data-tab": `mod:${i.slug}.${i.id}`, onclick: () => onSelect(`mod:${i.slug}.${i.id}`),
      }, i.title)));
    }
    for (const [k2, d] of drawn) {
      if (items.find((i) => `${i.slug}.${i.id}` === k2) === d.item) continue;
      d.teardown();
      d.pane.remove();
      drawn.delete(k2);
    }
  }
  function show(tab) {
    active = tab;
    for (const b of buttons.children) {
      const on = b.dataset.tab === tab;
      b.setAttribute("aria-selected", String(on));
      b.tabIndex = on ? 0 : -1;
    }
    for (const d of drawn.values()) d.pane.hidden = true;
    if (!tab || !tab.startsWith("mod:")) return true;
    const k = tab.slice(4);
    const item = items.find((i) => `${i.slug}.${i.id}` === k);
    if (!item) return false;
    let d = drawn.get(k);
    if (!d) {
      const pane = el("div", { role: "tabpanel", class: "mod-place" });
      panes.append(pane);
      d = { item, pane, teardown: renderInto(item, pane, ctx) };
      drawn.set(k, d);
    }
    d.pane.hidden = false;
    return true;
  }
  const off = onPlacesChange(() => { rebuild(); if (active?.startsWith("mod:") && !show(active)) onSelect("history"); });
  return {
    buttons, panes, show,
    sync(t) { task = t; rebuild(); },
    destroy() { off(); for (const d of drawn.values()) d.teardown(); drawn.clear(); },
  };
}

// needsSlot: the mods' blocks at the end of the Needs you column. render(el, ctx) returns whether it has something
// (true, or a promise of it); has() says whether any block has, so the column shows even when the core list is empty.
// onChange() runs when that changes. Drawn once per project page, and again when the mods change.
export function needsSlot(getProject, onChange) {
  const box = el("div", { class: "mod-needs" });
  const drawn = new Map(); // "slug.id" -> {item, node, has, teardown}
  const ctx = { get project() { return getProject(); } };
  let ready = false; // the first draw happens while the caller is still being built: it is not told
  const changed = () => { if (ready) onChange?.(); };
  function draw() {
    const items = placeItems("needs");
    for (const [k, d] of drawn) {
      if (items.find((i) => `${i.slug}.${i.id}` === k) === d.item) continue;
      d.teardown();
      d.node.remove();
      drawn.delete(k);
    }
    for (const item of items) {
      const k = `${item.slug}.${item.id}`;
      if (drawn.has(k)) continue;
      const node = el("div", { class: "mod-block mod-needs-card" });
      const d = { item, node, has: false, teardown: () => {} };
      drawn.set(k, d);
      d.teardown = renderInto({ ...item, render: (n, c) => {
        const res = item.render(n, c);
        const set = (v) => { const has = v === true || (typeof v === "function" && n.hasChildNodes()); if (has !== d.has) { d.has = has; node.hidden = !has; changed(); } };
        if (res && typeof res.then === "function") return res.then((v) => { set(v); return typeof v === "function" ? v : undefined; });
        set(res);
        return typeof res === "function" ? res : undefined;
      } }, node, ctx);
      node.hidden = !d.has;
    }
    box.replaceChildren(...[...drawn.values()].map((d) => d.node));
    changed();
  }
  const off = onPlacesChange(draw);
  draw();
  ready = true;
  return {
    el: box,
    has: () => [...drawn.values()].some((d) => d.has),
    destroy() { off(); for (const d of drawn.values()) d.teardown(); drawn.clear(); },
  };
}

// --- the sidebar block ---

const slots = new Set(); // the sidebar slots of the top bars built so far: {wrap, draw, destroy}

// pruneSlots: the slots whose top bar left the page are torn down (called on route changes and redraws). A slot
// counts as shown once it was seen on the page (a top bar is built before it is put in the page; modSidebar also
// checks right after mount, so a top bar rebuilt inside a route is counted too).
function pruneSlots() {
  for (const s of slots) {
    if (s.wrap.isConnected) s.shown = true;
    else if (s.shown) s.destroy();
  }
}

// modSidebar: the mods' sidebar blocks for a top bar's first row (ui.js). With nav side / rail they sit above the
// team; with nav top a "Mods" button opens them in a small panel (layouts.css). Hidden when no mod has a block.
export function modSidebar() {
  const panel = el("div", { class: "mod-side-panel" });
  const toggle = el("button", { type: "button", class: "btn ghost small mod-side-toggle", "aria-expanded": "false",
    title: "The mods' blocks", onclick: () => setOpen(!wrap.classList.contains("open")) }, "Mods");
  const wrap = el("div", { class: "mod-side", hidden: true }, toggle, panel);
  const setOpen = (on) => { wrap.classList.toggle("open", on); toggle.setAttribute("aria-expanded", String(on)); };
  const drawn = new Map(); // "slug.id" -> {item, node, teardown}
  const ctx = {
    get project() {
      const pid = current().projectId;
      if (pid == null) return null;
      return (cachedProjects() || []).find((p) => p.id === pid) || { id: pid };
    },
  };
  const slot = {
    wrap, shown: false,
    draw() {
      const items = placeItems("sidebar");
      for (const [k, d] of drawn) {
        if (items.find((i) => `${i.slug}.${i.id}` === k) === d.item) continue;
        d.teardown();
        drawn.delete(k);
      }
      for (const item of items) {
        const k = `${item.slug}.${item.id}`;
        if (drawn.has(k)) continue;
        const node = el("div", { class: "mod-block" });
        drawn.set(k, { item, node, teardown: renderInto(item, node, ctx) });
      }
      panel.replaceChildren(...[...drawn.values()].map((d) => d.node));
      wrap.hidden = !drawn.size;
      if (!drawn.size) setOpen(false);
    },
    destroy() {
      off();
      slots.delete(slot);
      for (const d of drawn.values()) d.teardown();
      drawn.clear();
    },
  };
  const off = onPlacesChange(() => { pruneSlots(); if (slots.has(slot)) slot.draw(); });
  slots.add(slot);
  slot.draw();
  // the next frame: the top bar is on the page by then (or never will be, if its route was abandoned)
  requestAnimationFrame(() => { if (wrap.isConnected) slot.shown = true; });
  return wrap;
}

// a click outside an open "Mods" panel closes it
document.addEventListener("pointerdown", (e) => {
  for (const s of slots) {
    if (s.wrap.classList.contains("open") && !s.wrap.contains(e.target)) {
      s.wrap.classList.remove("open");
      s.wrap.querySelector(".mod-side-toggle")?.setAttribute("aria-expanded", "false");
    }
  }
});

// --- pages ---

// modPageLinks: the mods' pages ({slug, id, title}), for the main nav's "Mods" item (ui.js)
export function modPages() { return placeItems("page"); }

// modPageView: #/mod/<slug>.<id>[/rest], an app-level page of a mod. With several pages, a small nav of all of them.
export function modPageView(root, route) {
  const sub = el("nav", { class: "mod-subnav", "aria-label": "Mod pages" });
  const box = el("div", { class: "mod-place" });
  root.append(topbar("mods"), el("div", { class: "page mod-page" }, sub, box));
  let drawn = null; // {item, teardown}
  function draw() {
    const pages = placeItems("page");
    sub.hidden = pages.length < 2;
    sub.replaceChildren(...pages.map((p) => {
      const on = p.slug === route.slug && p.id === route.id;
      return el("a", { class: "tab", href: `#/mod/${p.slug}.${p.id}`, "aria-current": on ? "page" : null }, p.title);
    }));
    const item = pages.find((p) => p.slug === route.slug && p.id === route.id) || null;
    if (drawn && drawn.item === item) return;
    drawn?.teardown?.();
    drawn = null;
    if (!item) { box.replaceChildren(unavailable("page")); return; }
    const ctx = {
      rest: route.rest,
      setRoute: (r) => { location.hash = `#/mod/${item.slug}.${item.id}` + (r ? "/" + r : ""); },
    };
    drawn = { item, teardown: renderInto(item, box, ctx) };
  }
  draw();
  const off = onPlacesChange(draw);
  return () => { off(); drawn?.teardown?.(); };
}

// --- commands and keys ---

// commandItems: the commands that fit the page (scope "project" only on a project, "task" only with a task open)
export function commandItems() {
  const cur = current();
  return placeItems("command").filter((c) =>
    c.scope === "project" ? cur.projectId != null : c.scope === "task" ? cur.taskId != null : true);
}

// commandSource: the mod's name, shown beside a command in ⌘K
export function commandSource(cmd) { return modName(cmd.slug); }

// runCommand: runs a mod's command with {projectId, taskId, route, project}
export async function runCommand(cmd) {
  const cur = current();
  const ctx = { ...cur, project: cur.projectId == null ? null : (cachedProjects() || []).find((p) => p.id === cur.projectId) || { id: cur.projectId } };
  try {
    await cmd.run(ctx);
  } catch (err) {
    report(cmd.slug, instances.get(cmd.slug)?.rev, err);
    toast(`${modName(cmd.slug)}: ${err.message || err}`);
  }
}

// findCommand: a key's command: "id" (the same mod) or "slug.id"
function findCommand(slug, ref) {
  const dot = ref.indexOf(".");
  const [s, id] = dot > 0 ? [ref.slice(0, dot), ref.slice(dot + 1)] : [slug, ref];
  return registry.list("command").find((c) => c.slug === s && c.id === id) || null;
}

// onKey: the mods' keys. Registered on window in the bubble phase, so a core shortcut (which calls preventDefault)
// wins. A key without Cmd / Ctrl / Alt is ignored while typing in a field.
function onKey(e) {
  if (e.defaultPrevented || e.isComposing) return;
  const typing = e.target instanceof Element && e.target.closest("input, textarea, select, [contenteditable]");
  for (const k of registry.list("key")) {
    if (!keyMatches(k.parsed, e)) continue;
    if (typing && !(e.metaKey || e.ctrlKey || e.altKey)) continue;
    const cmd = findCommand(k.slug, k.commandId);
    if (!cmd) { console.warn(`mod ${k.slug}: the key ${k.spec} points to no command "${k.commandId}"`); continue; }
    e.preventDefault();
    runCommand(cmd);
    return;
  }
}

// --- chat link handlers ---

// markModLinks: in a chat message, the text the mods' link handlers match becomes a link (before the path marking,
// which skips links). A click calls open(match, ctx); "pass" gives the text back to the default: onPass(textNode) for
// a path, the browser for a URL.
export function markModLinks(root, ctx, onPass) {
  const handlers = placeItems("link");
  if (!handlers.length) return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (n.parentElement?.closest("pre, a, button, .md-pre, .path-cand, .msg-meta")
      ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  });
  const texts = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) texts.push(n);
  for (const node of texts) {
    const text = node.textContent;
    const found = matchLinks(text, handlers);
    if (!found.length) continue;
    const parts = [];
    let last = 0;
    for (const m of found) {
      parts.push(document.createTextNode(text.slice(last, m.start)));
      parts.push(modLink(m, ctx, onPass));
      last = m.end;
    }
    parts.push(document.createTextNode(text.slice(last)));
    node.replaceWith(...parts);
  }
}

function modLink({ handler, match }, ctx, onPass) {
  const a = el("a", { class: "mod-link", href: "#", title: modName(handler.slug) }, match[0]);
  a.addEventListener("click", async (e) => {
    e.preventDefault();
    e.stopPropagation();
    let res;
    try { res = await handler.open(match, ctx); } catch (err) {
      report(handler.slug, instances.get(handler.slug)?.rev, err);
      toast(`${modName(handler.slug)}: ${err.message || err}`);
      return;
    }
    if (res !== "pass") return;
    if (handler.kind === "url" && /^https?:\/\//i.test(match[0])) { window.open(match[0], "_blank", "noopener"); return; }
    const t = document.createTextNode(a.textContent);
    a.replaceWith(t);
    onPass?.(t);
  });
  return a;
}
