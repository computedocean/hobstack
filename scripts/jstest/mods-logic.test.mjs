// Tests for the pure logic of mods. Run: node --test scripts/jstest/*.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import {
  parseKey, keyMatches, createRegistry, matchLinks, permissionLabel, permissionShort, riskyPermission, runOnce, modRoute, withoutModsParam,
  modSourceLabel, modDiffForView, splitTaskParam, withTaskParam,
} from "../../internal/web/static/js/mods-logic.js";

test("parseKey maps mod to meta on mac and ctrl elsewhere", () => {
  assert.deepEqual(parseKey("mod+shift+g", true), { key: "g", meta: true, ctrl: false, shift: true, alt: false });
  assert.deepEqual(parseKey("mod+shift+g", false), { key: "g", meta: false, ctrl: true, shift: true, alt: false });
  assert.deepEqual(parseKey("alt+ArrowUp", false), { key: "arrowup", meta: false, ctrl: false, shift: false, alt: true });
  assert.equal(parseKey("escape", true).key, "escape");
});

test("parseKey rejects invalid specs", () => {
  for (const bad of ["", "mod+", "foo+g", "mod+shift", "g+h", null, undefined, 5, "mod++g"]) {
    assert.equal(parseKey(bad, true), null, String(bad));
  }
});

test("keyMatches compares key case-insensitively and modifiers exactly", () => {
  const p = parseKey("mod+shift+g", true);
  assert.equal(keyMatches(p, { key: "G", metaKey: true, ctrlKey: false, shiftKey: true, altKey: false }), true);
  assert.equal(keyMatches(p, { key: "g", metaKey: true, ctrlKey: false, shiftKey: false, altKey: false }), false);
  assert.equal(keyMatches(p, { key: "g", metaKey: true, ctrlKey: true, shiftKey: true, altKey: false }), false);
  assert.equal(keyMatches(null, { key: "g" }), false);
  const sp = parseKey("space", false);
  assert.equal(keyMatches(sp, { key: " " }), true);
});

test("registry keeps install order, replaces duplicates in place, unregisters", () => {
  const r = createRegistry();
  r.add("a", "panel", { id: "x", n: 1 });
  r.add("b", "panel", { id: "x", n: 2 });
  r.add("a", "toast", { id: "t" });
  assert.deepEqual(r.list("panel").map((i) => i.n), [1, 2]);
  const offA2 = r.add("a", "panel", { id: "x", n: 3 });
  assert.deepEqual(r.list("panel").map((i) => i.n), [3, 2]);
  assert.equal(r.list("none").length, 0);
  offA2();
  assert.deepEqual(r.list("panel").map((i) => i.n), [2]);
  r.removeMod("b");
  assert.equal(r.list("panel").length, 0);
  assert.equal(r.list("toast").length, 1);
});

test("a stale unregister does not remove a replacement", () => {
  const r = createRegistry();
  const off = r.add("a", "panel", { id: "x", n: 1 });
  r.add("a", "panel", { id: "x", n: 2 });
  off();
  assert.deepEqual(r.list("panel").map((i) => i.n), [2]);
});

test("matchLinks: first handler wins, no overlaps, sorted", () => {
  const h1 = { pattern: /T-\d+/ };
  const h2 = { pattern: /[A-Z]-\d+/ };
  const out = matchLinks("see T-12 and X-3, T-12", [h1, h2]);
  assert.deepEqual(out.map((m) => [m.start, m.end, m.handler === h1 ? 1 : 2, m.match[0]]), [
    [4, 8, 1, "T-12"], [13, 16, 2, "X-3"], [18, 22, 1, "T-12"],
  ]);
});

test("matchLinks ignores empty matches and bad handlers", () => {
  assert.deepEqual(matchLinks("abc", [{ pattern: /x*/ }, {}, null]), []);
  assert.deepEqual(matchLinks("", [{ pattern: /a/ }]), []);
});

test("permissionLabel", () => {
  assert.equal(permissionLabel("exec"), "Runs programs on your computer");
  assert.equal(permissionLabel("network", { network: ["api.github.com", "*.example.com"] }), "Talks to: api.github.com, *.example.com");
  assert.equal(permissionLabel("network"), "Talks to: ");
  assert.equal(permissionLabel("data"), "Keeps its own data");
  assert.equal(permissionLabel("notify"), "Sends system notifications");
  assert.equal(permissionLabel("clipboard"), "Writes to your clipboard");
  assert.equal(permissionLabel("weird"), "weird");
});

test("permissionShort and riskyPermission", () => {
  assert.equal(permissionShort("exec"), "Runs programs");
  assert.equal(permissionShort("network"), "Network");
  assert.equal(permissionShort("data"), "Own data");
  assert.equal(permissionShort("notify"), "Notifications");
  assert.equal(permissionShort("clipboard"), "Clipboard");
  assert.equal(permissionShort("weird"), "weird");
  assert.deepEqual(["exec", "network", "data", "notify", "clipboard"].filter(riskyPermission), ["exec", "network"]);
});

test("runOnce serializes callers through locks", async () => {
  // A fake Web Locks: one holder per name, the next waits for it.
  const tails = new Map();
  const locks = {
    request(name, opts, cb) {
      assert.equal(opts.mode, "exclusive");
      const prev = tails.get(name) || Promise.resolve();
      const run = prev.then(() => cb({ name }));
      tails.set(name, run.catch(() => {}));
      return run;
    },
  };
  const log = [];
  let release;
  const gate = new Promise((res) => (release = res));
  const p1 = runOnce(locks, "m", async () => { log.push("1 start"); await gate; log.push("1 end"); return 1; });
  const p2 = runOnce(locks, "m", async () => { log.push("2 start"); return 2; });
  await new Promise((r) => setTimeout(r, 5));
  assert.deepEqual(log, ["1 start"]);
  release();
  assert.deepEqual(await Promise.all([p1, p2]), [1, 2]);
  assert.deepEqual(log, ["1 start", "1 end", "2 start"]);
});

test("runOnce without locks runs fn directly", async () => {
  assert.equal(await runOnce(undefined, "m", () => 7), 7);
});

test("modRoute", () => {
  assert.deepEqual(modRoute("#/p/3/mod/open-prs.prs/12"), { slug: "open-prs", id: "prs", rest: "12" });
  assert.deepEqual(modRoute("#/mod/open-prs.prs"), { slug: "open-prs", id: "prs", rest: "" });
  assert.deepEqual(modRoute("#/mod/a.b/c/d"), { slug: "a", id: "b", rest: "c/d" });
  assert.equal(modRoute("#/p/3/tasks"), null);
  assert.equal(modRoute("#/mod/noid"), null);
  assert.equal(modRoute(""), null);
});

test("registry: the same id in two places of one mod are two entries", () => {
  const r = createRegistry();
  const offTab = r.add("a", "project-tab", { id: "prs", n: 1 });
  r.add("a", "command", { id: "prs", n: 2 });
  assert.deepEqual(r.list("project-tab").map((i) => i.n), [1]);
  assert.deepEqual(r.list("command").map((i) => i.n), [2]);
  offTab();
  assert.equal(r.list("project-tab").length, 0);
  assert.equal(r.list("command").length, 1);
});

test("runOnce passes the signal to the lock request", async () => {
  let seen = null;
  const locks = { request(name, opts, cb) { seen = opts; return Promise.resolve(cb()); } };
  const ctrl = new AbortController();
  assert.equal(await runOnce(locks, "m", () => 3, ctrl.signal), 3);
  assert.equal(seen.signal, ctrl.signal);
  assert.equal(seen.mode, "exclusive");
});

test("withoutModsParam drops mods=off from a query or a hash", () => {
  assert.equal(withoutModsParam("?mods=off"), "");
  assert.equal(withoutModsParam("?a=1&mods=off"), "?a=1");
  assert.equal(withoutModsParam("?mods=off&a=1"), "?a=1");
  assert.equal(withoutModsParam("?a=1&mods=off&b=2"), "?a=1&b=2");
  assert.equal(withoutModsParam("#/p/3/tasks?mods=off"), "#/p/3/tasks");
  assert.equal(withoutModsParam("?mods=offline"), "?mods=offline");
  assert.equal(withoutModsParam(""), "");
});

test("modSourceLabel: where a mod comes from, in words", () => {
  assert.equal(modSourceLabel({ source: "github", repo: "o/mods", path: "mods/hello", ref: "1ed29a0ffeedbeef" }), "o/mods/mods/hello @ 1ed29a0");
  assert.equal(modSourceLabel({ source: "github", repo: "o/hello", path: "", ref: "" }), "o/hello");
  assert.equal(modSourceLabel({ source: "zip" }), "A .zip file");
  assert.equal(modSourceLabel({ source: "folder" }), "A folder");
  assert.equal(modSourceLabel({ source: "link", path: "/Users/me/hello" }), "Linked folder /Users/me/hello");
  assert.equal(modSourceLabel({ source: "agent", path: "mods/x" }, "Ada"), "Made by Ada (mods/x)");
  assert.equal(modSourceLabel({ source: "agent" }), "Made by an agent");
  assert.equal(modSourceLabel({ source: "github", repo: "o/m", path: "", ref: "abc" }, "Ada"), "o/m @ abc · made by Ada");
});

test("modDiffForView: the server's diff in the skill diff view's shape", () => {
  const out = modDiffForView([
    { path: "a.js", status: "added", after: "x" },
    { path: "b.js", status: "changed", before: "1", after: "2" },
    { path: "c.png", status: "changed" },
    { path: "big.js", status: "changed" },
    { path: "d.js", status: "removed", before: "y" },
    { path: "e.woff2", status: "added" },
  ]);
  assert.deepEqual(out, [
    { path: "a.js", change: "added", before: "", after: "x" },
    { path: "b.js", change: "modified", before: "1", after: "2" },
    { path: "c.png", change: "modified", binary: true },
    { path: "big.js", change: "modified", tooLarge: true },
    { path: "d.js", change: "removed", before: "y", after: "" },
    { path: "e.woff2", change: "added", binary: true },
  ]);
  assert.deepEqual(modDiffForView(null), []);
});

test("splitTaskParam and withTaskParam keep the tab under a task's modal", () => {
  assert.deepEqual(splitTaskParam("/mod/team-chat.chat?task=12"), { rest: "/mod/team-chat.chat", taskId: 12 });
  assert.deepEqual(splitTaskParam("/mod/team-chat.chat"), { rest: "/mod/team-chat.chat", taskId: null });
  assert.deepEqual(splitTaskParam("/tasks?task=x"), { rest: "/tasks?task=x", taskId: null });
  assert.deepEqual(splitTaskParam(undefined), { rest: "", taskId: null });
  assert.equal(withTaskParam("#/p/3/mod/team-chat.chat", 7), "#/p/3/mod/team-chat.chat?task=7");
  assert.equal(withTaskParam("#/p/3/mod/team-chat.chat?task=7", 9), "#/p/3/mod/team-chat.chat?task=9");
});
