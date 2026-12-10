// mods-logic.js: the pure part of mods (keys, registry, link matching, labels, routes, single-runner).
// No DOM and no imports, so it runs under `node --test scripts/jstest/*.test.mjs`.

const MODIFIERS = new Set(["mod", "ctrl", "meta", "shift", "alt"]);

// parseKey: "mod+shift+g" -> {key, meta, ctrl, shift, alt}. "mod" is meta on a Mac and ctrl elsewhere.
// The last part is the key (compared with event.key lowercased: "g", "enter", "arrowup"; "space" = " ").
// Returns null for an invalid spec.
export function parseKey(spec, isMac) {
  if (typeof spec !== "string" || spec === "") return null;
  const parts = spec.toLowerCase().split("+");
  const key = parts.pop();
  if (!key || MODIFIERS.has(key)) return null;
  const out = { key: key === "space" ? " " : key, meta: false, ctrl: false, shift: false, alt: false };
  for (const m of parts) {
    if (!MODIFIERS.has(m)) return null;
    if (m === "mod") out[isMac ? "meta" : "ctrl"] = true;
    else out[m] = true;
  }
  return out;
}

// keyMatches: does a KeyboardEvent match the parsed key? Modifiers must match exactly.
export function keyMatches(parsed, event) {
  if (!parsed || !event) return false;
  return String(event.key || "").toLowerCase() === parsed.key
    && !!event.metaKey === parsed.meta && !!event.ctrlKey === parsed.ctrl
    && !!event.shiftKey === parsed.shift && !!event.altKey === parsed.alt;
}

// createRegistry: what mods contribute (panels, commands, ...) by place. An item has an id, unique per
// place and slug.id (a mod may use the same id for a command and a tab); adding the same one again replaces it
// and keeps its position. list() is in install order.
export function createRegistry() {
  const entries = new Map(); // "place:slug.id" -> {slug, place, item}; a Map keeps insertion order
  return {
    add(slug, place, item) {
      const k = `${place}:${slug}.${item.id}`;
      const entry = { slug, place, item };
      entries.set(k, entry);
      // The unregister function only removes this exact entry, not a later replacement.
      return () => { if (entries.get(k) === entry) entries.delete(k); };
    },
    list(place) {
      return [...entries.values()].filter((e) => e.place === place).map((e) => e.item);
    },
    removeMod(slug) {
      for (const [k, e] of entries) if (e.slug === slug) entries.delete(k);
    },
  };
}

// matchLinks: find the pieces of text that handlers ({pattern: RegExp, ...}) turn into links.
// Earlier handlers win; a match that overlaps an accepted one is dropped. Sorted by position.
export function matchLinks(text, handlers) {
  const out = [];
  const s = String(text || "");
  for (const handler of handlers || []) {
    if (!handler || !(handler.pattern instanceof RegExp)) continue;
    const re = new RegExp(handler.pattern.source, handler.pattern.flags.includes("g") ? handler.pattern.flags : handler.pattern.flags + "g");
    for (const match of s.matchAll(re)) {
      if (match[0] === "") continue;
      const start = match.index;
      const end = start + match[0].length;
      if (out.some((o) => start < o.end && end > o.start)) continue;
      out.push({ start, end, handler, match });
    }
  }
  return out.sort((a, b) => a.start - b.start);
}

// permissionLabel: the plain words shown to the user for a permission a mod asks for.
export function permissionLabel(p, manifest) {
  switch (p) {
    case "exec": return "Runs programs on your computer";
    case "network": return "Talks to: " + ((manifest && manifest.network) || []).join(", ");
    case "data": return "Keeps its own data";
    case "notify": return "Sends system notifications";
    case "clipboard": return "Writes to your clipboard";
    default: return String(p);
  }
}

// permissionShort: a short name for a permission, for chips (the full sentence goes in the tooltip)
export function permissionShort(p) {
  switch (p) {
    case "exec": return "Runs programs";
    case "network": return "Network";
    case "data": return "Own data";
    case "notify": return "Notifications";
    case "clipboard": return "Clipboard";
    default: return String(p);
  }
}

// riskyPermission: the permissions that reach outside HobStack (programs, the web); their chips are marked
export function riskyPermission(p) { return p === "exec" || p === "network"; }

// runOnce: run fn while holding an exclusive lock called name (navigator.locks), so only one tab runs it at
// a time. An old browser with no locks runs fn directly. signal (optional) gives up a request still waiting for the lock.
export function runOnce(locks, name, fn, signal) {
  if (!locks) return Promise.resolve().then(fn);
  return locks.request(name, signal ? { mode: "exclusive", signal } : { mode: "exclusive" }, () => fn());
}

// modRoute: "#/p/<pid>/mod/<slug>.<id>[/rest]" or "#/mod/<slug>.<id>[/rest]" -> {slug, id, rest}, else null.
export function modRoute(hash) {
  const m = /^#\/(?:p\/[^/]+\/)?mod\/([a-z0-9-]+)\.([^/.]+)(?:\/(.*))?$/.exec(String(hash || ""));
  return m ? { slug: m[1], id: m[2], rest: m[3] || "" } : null;
}

// taskOverlay: a task's modal over another tab of the project, so a mod's tab stays under it.
// splitTaskParam("/mod/x.chat?task=12") -> { rest: "/mod/x.chat", taskId: 12 }; no "?task=N" -> taskId null.
export function splitTaskParam(rest) {
  const m = /^(.*?)\?task=(\d+)$/.exec(String(rest || ""));
  return m ? { rest: m[1], taskId: Number(m[2]) } : { rest: String(rest || ""), taskId: null };
}

// withTaskParam: the address with the task's modal over it (a "?task=N" already there is replaced).
export function withTaskParam(hash, taskId) {
  return splitTaskParam(hash).rest + "?task=" + Number(taskId);
}

// withoutModsParam: a query ("?a=1&mods=off") or a hash ("#/p/3?mods=off") without the mods=off parameter.
export function withoutModsParam(s) {
  return String(s || "").replace(/([?&])mods=off(?=&|$)&?/, "$1").replace(/[?&]$/, "");
}

// modSourceLabel: where a mod (installed or staged) comes from, in words, for Settings > Mods and the install screen.
// src has source (github | zip | folder | link | agent) and repo / path / ref; agentName = the agent that made it.
export function modSourceLabel(src, agentName = "") {
  const s = src || {};
  const by = agentName ? "Made by " + agentName : "Made by an agent";
  switch (s.source) {
    case "github": {
      const where = (s.repo || "") + (s.path ? "/" + s.path : "") + (s.ref ? " @ " + String(s.ref).slice(0, 7) : "");
      return agentName ? where + " · made by " + agentName : where;
    }
    case "zip": return "A .zip file";
    case "folder": return "A folder";
    case "link": return "Linked folder " + (s.path || "");
    case "agent": return s.path ? `${by} (${s.path})` : by;
    default: return agentName ? by : String(s.source || "");
  }
}

// the extensions the install screen never shows as text (the server sends no text for them)
const BINARY_EXT = /\.(png|jpe?g|gif|webp|woff2?|ico|bmp|avif|zip)$/i;

// modDiffForView: the server's diff of an update ({path, status: added | changed | removed, before?, after?}) in the
// shape of the skill update view (skill-source.js diffList: {path, change, before, after, binary?, tooLarge?}).
// A side without text is binary (by its extension) or too large to show.
export function modDiffForView(diff) {
  return (diff || []).map((d) => {
    const change = d.status === "changed" ? "modified" : d.status;
    const text = change === "added" ? d.after : change === "removed" ? d.before : d.before != null && d.after != null ? d.after : null;
    if (text == null) return BINARY_EXT.test(d.path) ? { path: d.path, change, binary: true } : { path: d.path, change, tooLarge: true };
    return { path: d.path, change, before: d.before ?? "", after: d.after ?? "" };
  });
}
