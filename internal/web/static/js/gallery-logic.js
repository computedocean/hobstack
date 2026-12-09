// gallery-logic.js: the pure part of the Gallery (gallery.js): merging the index with the installed packages,
// search, filters, sorting and schedules in words. No DOM, so it runs under `node --test scripts/jstest/*.test.mjs`.
import { fold } from "./omnibox-logic.js";

// packageKey: one key per package source (any version): "gh:<owner>/<repo>[/<path>]" or "local:<folder>".
export function packageKey(e) {
  if (e.repo) return "gh:" + e.repo + (e.path ? "/" + e.path : "");
  return "local:" + (e.path || "");
}

// entryType: "mod" or "package"; an index entry without a kind (an index from before mods) is a package.
export const entryType = (e) => (e && e.kind === "mod" ? "mod" : "package");

// kindsOf: the kinds of a manifest, like pkgs.Manifest.Kinds: "team" when it has agents, "workflow" when it has one.
function kindsOf(m) {
  const out = [];
  if (m?.team?.agents?.length) out.push("team");
  if (m?.workflow) out.push("workflow");
  return out;
}

// galleryEntries: the cards of the Gallery. Each index entry gets `installed` (the installed versions of the same
// source, the newest first) and `uses` (projects that applied any of them). An installed package that is not in
// the index (a local folder, a repo from Install from URL) becomes its own entry, built from its manifest.
export function galleryEntries(index, installed) {
  const byKey = new Map();
  for (const p of installed || []) {
    const key = packageKey(p);
    if (!byKey.has(key)) byKey.set(key, []);
    byKey.get(key).push(p);
  }
  for (const list of byKey.values()) list.sort((a, b) => b.id - a.id);
  const uses = (list) => list.reduce((n, p) => n + (p.uses || 0), 0);

  const out = [];
  const seen = new Set();
  for (const e of index || []) {
    if (entryType(e) !== "package") continue; // mods have their own tab (modCards)
    const key = packageKey(e);
    seen.add(key);
    const list = byKey.get(key) || [];
    out.push({ ...e, installed: list, uses: uses(list) });
  }
  for (const [key, list] of byKey) {
    if (seen.has(key)) continue;
    const p = list[0];
    const m = p.manifest || {};
    out.push({
      repo: p.repo || "", path: p.path || "", name: p.name, description: p.description || "", author: p.author || "",
      version: p.version, tags: m.tags || [], kinds: kindsOf(m), agents: m.team?.agents?.length || 0,
      roles: (m.roles || []).length, stars: 0, updatedAt: p.fetchedAt || "", local: p.source === "local",
      installed: list, uses: uses(list),
    });
  }
  return out;
}

// modCards: the mod cards of the Gallery: the index's mod entries, each with `installed` = the installed mod (from
// GET /api/mods) that came from the same GitHub repo and folder, or null.
export function modCards(index, installedMods) {
  const mine = (installedMods || []).filter((m) => m.source === "github" && m.repo);
  return (index || []).filter((e) => entryType(e) === "mod").map((e) => ({
    ...e,
    installed: mine.find((m) => m.repo === e.repo && (m.path || "") === (e.path || "")) || null,
  }));
}

// filterPackages: the entries matching the search (name, description, tags, author; no case or diacritics), the
// type ("package", the default, or "mod": entries of the other type are dropped), the kind ("all" | "team" |
// "workflow", packages only) and, with onlyInstalled, only those whose packageKey is in installedIds.
export function filterPackages(entries, { q = "", kind = "all", type = "package", installedIds = null, onlyInstalled = false } = {}) {
  const query = fold(String(q || "").trim());
  const ids = installedIds instanceof Set ? installedIds : new Set(installedIds || []);
  return (entries || []).filter((e) => {
    if (entryType(e) !== type) return false;
    if (kind && kind !== "all" && !(e.kinds || []).includes(kind)) return false;
    if (onlyInstalled && !ids.has(packageKey(e))) return false;
    if (!query) return true;
    const text = [e.name, e.description, e.author, ...(e.tags || []), ...(e.places || [])].map(fold).join("\n");
    return text.includes(query);
  });
}

const byName = (a, b) => String(a.name || "").localeCompare(String(b.name || ""), undefined, { sensitivity: "base" });
// newer: the later date first; an entry without a date goes after the ones that have one
const newer = (x, y) => (x && y ? y.localeCompare(x) : x ? -1 : y ? 1 : 0);

// dateOf: an RFC 3339 date, or "" when missing; Go writes a zero time.Time (an older index without the field)
// as "0001-01-01T00:00:00Z", which counts as missing too.
const dateOf = (s) => (s && !String(s).startsWith("0001-") ? String(s) : "");

// sortPackages: a sorted copy. "popular" = stars; "updated" = updatedAt; "new" = createdAt (an older index does not
// have it, then updatedAt). Ties go by name.
export function sortPackages(entries, how) {
  const list = (entries || []).slice();
  const cmp = {
    popular: (a, b) => (b.stars || 0) - (a.stars || 0),
    updated: (a, b) => newer(dateOf(a.updatedAt), dateOf(b.updatedAt)),
    new: (a, b) => newer(dateOf(a.createdAt) || dateOf(a.updatedAt), dateOf(b.createdAt) || dateOf(b.updatedAt)),
  }[how] || (() => 0);
  return list.sort((a, b) => cmp(a, b) || byName(a, b));
}

const DAYS = [["mon", "Monday"], ["tue", "Tuesday"], ["wed", "Wednesday"], ["thu", "Thursday"],
  ["fri", "Friday"], ["sat", "Saturday"], ["sun", "Sunday"]];

// listWords: "A", "A and B", "A, B and C"
function listWords(words) {
  return words.length < 2 ? words.join("") : words.slice(0, -1).join(", ") + " and " + words[words.length - 1];
}

// describeSchedule: a recurring task's schedule (the manifest's form: kind, everyHours, at, weekdays as mon..sun)
// in words: "Every 4 hours", "Every day at 18:15", "Weekdays at 08:30", "Every Monday at 09:00".
export function describeSchedule(s) {
  if (!s || !s.kind) return "";
  switch (s.kind) {
    case "every_hours":
      return Number(s.everyHours) === 1 ? "Every hour" : `Every ${s.everyHours} hours`;
    case "daily":
      return `Every day at ${s.at}`;
    case "weekly": {
      const set = new Set(s.weekdays || []);
      const days = DAYS.filter(([id]) => set.has(id)); // in week order, unknown days left out
      const ids = days.map(([id]) => id).join(",");
      if (ids === "mon,tue,wed,thu,fri") return `Weekdays at ${s.at}`;
      if (ids === "sat,sun") return `Weekends at ${s.at}`;
      if (days.length === 7) return `Every day at ${s.at}`;
      return `Every ${listWords(days.map(([, name]) => name))} at ${s.at}`;
    }
  }
  return String(s.kind);
}

// applySummary: what applying a preview adds, in words ("2 agents, 1 stage and the brief"); "" = nothing.
// Items with a Skip reason are left out; rules count when they are checked.
export function applySummary(pv) {
  const kept = (list) => (list || []).filter((it) => !it.skip).length;
  const parts = [
    [(pv.agents || []).length, "agent", "agents"],
    [kept(pv.stages), "stage", "stages"],
    [kept(pv.recurring), "recurring task", "recurring tasks"],
    [(pv.rules || []).filter((r) => r.checked).length, "command rule", "command rules"],
    [kept(pv.memory), "memory entry", "memory entries"],
  ].filter(([n]) => n > 0).map(([n, one, many]) => `${n} ${n === 1 ? one : many}`);
  if (pv.brief && !pv.brief.skip) parts.push("the brief");
  return listWords(parts);
}

// nextVersion: the version proposed for the next publish, the patch number of the last one raised
// ("" -> "1.0.0", "1.2.0" -> "1.2.1"). A pre-release ("1.3.0-beta") gives its release ("1.3.0"); text that is not a
// version starts again at "1.0.0".
export function nextVersion(last) {
  const m = String(last || "").trim().match(/^v?(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$/);
  if (!m) return "1.0.0";
  if (m[4]) return `${Number(m[1])}.${Number(m[2])}.${Number(m[3])}`;
  return `${Number(m[1])}.${Number(m[2])}.${Number(m[3]) + 1}`;
}

// the field names of a share warning, in words
const FIELD_WORDS = { responsibilities: "responsibilities", background: "background", instructions: "instructions",
  doneDef: "definition of done", goal: "goal", context: "shared context", description: "description", body: "text" };

// warningLabel: where a Share warning points, in words, from its field (pkgs.Warning.Field, e.g.
// "agents[0].instructions") and the previewed manifest: "Ana · instructions". Unknown fields stay as they are.
export function warningLabel(field, manifest) {
  const f = String(field || "");
  const word = (w) => FIELD_WORDS[w] || w;
  let m = f.match(/^agents\[(\d+)\]\.(\w+)$/);
  if (m) {
    const i = Number(m[1]);
    return `${manifest?.team?.agents?.[i]?.name || `Agent ${i + 1}`} · ${word(m[2])}`;
  }
  if ((m = f.match(/^workflow\.brief\.(\w+)$/))) return `Brief · ${word(m[1])}`;
  if ((m = f.match(/^workflow\.recurring\[(\d+)\]\.(\w+)$/))) {
    const i = Number(m[1]);
    return `Recurring task ${manifest?.workflow?.recurring?.[i]?.title || i + 1} · ${word(m[2])}`;
  }
  if ((m = f.match(/^workflow\.memory\[(\d+)\]\.(\w+)$/))) {
    const i = Number(m[1]);
    return `Memory ${manifest?.workflow?.memory?.[i]?.key || i + 1} · ${word(m[2])}`;
  }
  return f;
}
