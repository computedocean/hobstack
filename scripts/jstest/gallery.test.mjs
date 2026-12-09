// Tests for the pure logic of the Gallery (gallery-logic.js). Run: node --test scripts/jstest/*.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { filterPackages, sortPackages, describeSchedule, packageKey, galleryEntries, modCards, applySummary, nextVersion, warningLabel } from "../../internal/web/static/js/gallery-logic.js";

const entries = [
  { repo: "ana/laravel-team", path: "", name: "Laravel API team", description: "A lead and two devs", author: "ana",
    tags: ["php", "laravel"], kinds: ["team", "workflow"], stars: 12, updatedAt: "2026-11-01T10:00:00Z" },
  { repo: "bob/qa", path: "packages/qa", name: "Șablon QA", description: "Weekly audits", author: "bob",
    tags: ["testing"], kinds: ["workflow"], stars: 40, updatedAt: "2026-12-01T10:00:00Z" },
  { repo: "", path: "/Users/me/pkgs/notes", name: "Notes team", description: "", author: "Ștefan",
    tags: [], kinds: ["team"], stars: 0, updatedAt: "" },
];
const names = (list) => list.map((e) => e.name);

test("packageKey tells GitHub packages from local folders", () => {
  assert.equal(packageKey(entries[0]), "gh:ana/laravel-team");
  assert.equal(packageKey(entries[1]), "gh:bob/qa/packages/qa");
  assert.equal(packageKey(entries[2]), "local:/Users/me/pkgs/notes");
});

test("filterPackages: an empty query and kind all keep everything", () => {
  assert.deepEqual(names(filterPackages(entries, {})), names(entries));
  assert.deepEqual(names(filterPackages(entries, { q: "  ", kind: "all" })), names(entries));
});

test("filterPackages searches name, description, tags and author without case or diacritics", () => {
  assert.deepEqual(names(filterPackages(entries, { q: "sablon" })), ["Șablon QA"]);
  assert.deepEqual(names(filterPackages(entries, { q: "ȘABLON" })), ["Șablon QA"]);
  assert.deepEqual(names(filterPackages(entries, { q: "audits" })), ["Șablon QA"]);
  assert.deepEqual(names(filterPackages(entries, { q: "PHP" })), ["Laravel API team"]);
  assert.deepEqual(names(filterPackages(entries, { q: "stefan" })), ["Notes team"]);
  assert.deepEqual(names(filterPackages(entries, { q: "nothing like this" })), []);
});

test("filterPackages by kind: Teams and Workflows", () => {
  assert.deepEqual(names(filterPackages(entries, { kind: "team" })), ["Laravel API team", "Notes team"]);
  assert.deepEqual(names(filterPackages(entries, { kind: "workflow" })), ["Laravel API team", "Șablon QA"]);
});

test("filterPackages: Your packages keeps only the installed ones (a Set or an array of keys)", () => {
  const installed = new Set(["gh:bob/qa/packages/qa", "local:/Users/me/pkgs/notes"]);
  assert.deepEqual(names(filterPackages(entries, { installedIds: installed, onlyInstalled: true })), ["Șablon QA", "Notes team"]);
  assert.deepEqual(names(filterPackages(entries, { installedIds: ["gh:ana/laravel-team"], onlyInstalled: true, q: "lead" })), ["Laravel API team"]);
  assert.deepEqual(names(filterPackages(entries, { onlyInstalled: true })), []);
  // without onlyInstalled the installed set does not filter
  assert.equal(filterPackages(entries, { installedIds: installed }).length, 3);
});

test("filterPackages tolerates missing fields", () => {
  assert.deepEqual(names(filterPackages([{ name: "x" }], { q: "x", kind: "all" })), ["x"]);
  assert.deepEqual(names(filterPackages([{ name: "x" }], { kind: "team" })), []);
});

test("sortPackages: popular by stars, then by name", () => {
  const list = [...entries, { name: "a team", stars: 12, kinds: [] }];
  assert.deepEqual(names(sortPackages(list, "popular")), ["Șablon QA", "a team", "Laravel API team", "Notes team"]);
});

test("sortPackages: updated by updatedAt, the ones without a date last", () => {
  assert.deepEqual(names(sortPackages(entries, "updated")), ["Șablon QA", "Laravel API team", "Notes team"]);
});

test("sortPackages: new by createdAt, falling back to updatedAt", () => {
  const list = [
    { name: "old", createdAt: "2025-01-01T00:00:00Z", updatedAt: "2026-12-05T00:00:00Z" },
    { name: "young", createdAt: "2026-11-30T00:00:00Z", updatedAt: "2026-11-30T00:00:00Z" },
    { name: "no created", updatedAt: "2026-06-01T00:00:00Z" },
  ];
  assert.deepEqual(names(sortPackages(list, "new")), ["young", "no created", "old"]);
});

test("sortPackages: Go's zero time (an index without the date) counts as no date", () => {
  const zero = "0001-01-01T00:00:00Z";
  const list = [
    { name: "zero created", createdAt: zero, updatedAt: "2026-12-06T00:00:00Z" },
    { name: "created", createdAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-02T00:00:00Z" },
    { name: "nothing", createdAt: zero, updatedAt: zero },
  ];
  assert.deepEqual(names(sortPackages(list, "new")), ["zero created", "created", "nothing"]);
  assert.deepEqual(names(sortPackages(list, "updated")), ["zero created", "created", "nothing"]);
});

test("sortPackages does not change its input", () => {
  const list = entries.slice();
  sortPackages(list, "popular");
  assert.deepEqual(names(list), names(entries));
});

test("describeSchedule says the schedule in words", () => {
  assert.equal(describeSchedule({ kind: "weekly", at: "09:00", weekdays: ["mon"] }), "Every Monday at 09:00");
  assert.equal(describeSchedule({ kind: "every_hours", everyHours: 4 }), "Every 4 hours");
  assert.equal(describeSchedule({ kind: "every_hours", everyHours: 1 }), "Every hour");
  assert.equal(describeSchedule({ kind: "weekly", at: "08:30", weekdays: ["fri", "mon", "tue", "wed", "thu"] }), "Weekdays at 08:30");
  assert.equal(describeSchedule({ kind: "weekly", at: "10:00", weekdays: ["sat", "sun"] }), "Weekends at 10:00");
  assert.equal(describeSchedule({ kind: "weekly", at: "07:00", weekdays: ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] }), "Every day at 07:00");
  assert.equal(describeSchedule({ kind: "weekly", at: "09:00", weekdays: ["fri", "mon"] }), "Every Monday and Friday at 09:00");
  assert.equal(describeSchedule({ kind: "weekly", at: "09:00", weekdays: ["wed", "mon", "fri"] }), "Every Monday, Wednesday and Friday at 09:00");
  assert.equal(describeSchedule({ kind: "daily", at: "18:15" }), "Every day at 18:15");
});

test("describeSchedule tolerates odd input", () => {
  assert.equal(describeSchedule(null), "");
  assert.equal(describeSchedule({}), "");
  assert.equal(describeSchedule({ kind: "monthly" }), "monthly");
  assert.equal(describeSchedule({ kind: "weekly", at: "09:00", weekdays: ["mon", "xyz"] }), "Every Monday at 09:00");
});

test("galleryEntries merges the index with the installed packages", () => {
  const index = [
    { repo: "ana/laravel-team", path: "", name: "Laravel API team", version: "1.2.0", kinds: ["team"], agents: 3, roles: 1, stars: 5 },
    { repo: "bob/qa", path: "", name: "QA", version: "1.0.0", kinds: ["workflow"], agents: 0, roles: 2, stars: 1 },
  ];
  const installed = [
    { id: 7, source: "github", repo: "ana/laravel-team", path: "", name: "Laravel API team", version: "1.1.0", uses: 2,
      manifest: { team: { agents: [{ name: "Ana" }] } } },
    { id: 9, source: "github", repo: "ana/laravel-team", path: "", name: "Laravel API team", version: "1.2.0", uses: 1,
      manifest: { team: { agents: [{ name: "Ana" }] } } },
    { id: 11, source: "local", repo: "", path: "/Users/me/pkgs/notes", name: "Notes", version: "0.1.0", uses: 0,
      description: "Mine", author: "me", fetchedAt: "2026-12-01T10:00:00Z",
      manifest: { tags: ["notes"], roles: [{ id: "lead" }], team: { agents: [{ name: "A" }, { name: "B" }] }, workflow: { stages: [] } } },
  ];
  const out = galleryEntries(index, installed);
  assert.equal(out.length, 3);
  // the index entry knows its installed versions (the newest first) and the projects using any of them
  assert.deepEqual(out[0].installed.map((p) => p.id), [9, 7]);
  assert.equal(out[0].uses, 3);
  assert.equal(out[1].installed.length, 0);
  assert.equal(out[1].uses, 0);
  // an installed package that is not in the index becomes its own entry
  const local = out[2];
  assert.equal(local.name, "Notes");
  assert.equal(local.path, "/Users/me/pkgs/notes");
  assert.deepEqual(local.kinds, ["team", "workflow"]);
  assert.equal(local.agents, 2);
  assert.equal(local.roles, 1);
  assert.deepEqual(local.tags, ["notes"]);
  assert.equal(local.local, true);
  assert.equal(local.updatedAt, "2026-12-01T10:00:00Z");
  assert.deepEqual(local.installed.map((p) => p.id), [11]);
});

test("applySummary counts what applying adds", () => {
  const preview = {
    agents: [{ name: "Ana" }, { name: "Bob" }],
    stages: [{ skip: "" }, { skip: "a stage with this name exists" }],
    recurring: [{ skip: "" }, { skip: "" }],
    rules: [{ checked: true }, { checked: false }],
    memory: [{ skip: "not selected" }],
    brief: { skip: "" },
  };
  assert.equal(applySummary(preview), "2 agents, 1 stage, 2 recurring tasks, 1 command rule and the brief");
  assert.equal(applySummary({ agents: [], stages: [], recurring: [], rules: [], memory: [{ skip: "" }], brief: null }), "1 memory entry");
  assert.equal(applySummary({ agents: [], stages: [], recurring: [], rules: [], memory: [], brief: { skip: "not selected" } }), "");
});

test("nextVersion raises the patch number of the last version", () => {
  assert.equal(nextVersion(""), "1.0.0");
  assert.equal(nextVersion(null), "1.0.0");
  assert.equal(nextVersion("1.2.0"), "1.2.1");
  assert.equal(nextVersion("0.9.9"), "0.9.10");
  assert.equal(nextVersion(" 2.0.4 "), "2.0.5");
  assert.equal(nextVersion("v1.2.3"), "1.2.4");
  // a pre-release or build part is dropped: the next release of 1.3.0-beta is 1.3.0
  assert.equal(nextVersion("1.3.0-beta.1"), "1.3.0");
  // not a version: start again at 1.0.0
  assert.equal(nextVersion("latest"), "1.0.0");
});

test("warningLabel names the field a share warning points at", () => {
  const m = {
    team: { agents: [{ name: "Ana" }, { name: "Bob" }] },
    workflow: { recurring: [{ title: "Weekly audit" }], memory: [{ key: "conventions.api" }] },
  };
  assert.equal(warningLabel("agents[1].instructions", m), "Bob · instructions");
  assert.equal(warningLabel("agents[0].doneDef", m), "Ana · definition of done");
  assert.equal(warningLabel("workflow.brief.context", m), "Brief · shared context");
  assert.equal(warningLabel("workflow.recurring[0].description", m), "Recurring task Weekly audit · description");
  assert.equal(warningLabel("workflow.memory[0].body", m), "Memory conventions.api · text");
  // an index the manifest does not have, or an unknown field: the raw field
  assert.equal(warningLabel("agents[5].background", m), "Agent 6 · background");
  assert.equal(warningLabel("something.else", null), "something.else");
});

const mods = [
  { kind: "mod", repo: "zed/clock", path: "", name: "Clock", description: "A clock", author: "zed", slug: "clock",
    places: ["sidebar"], permissions: ["data"], stars: 5 },
  { kind: "mod", repo: "zed/tools", path: "mods/dice", name: "Dice", description: "Roll", author: "zed", slug: "dice",
    places: ["command"], permissions: [], stars: 9 },
];

test("filterPackages keeps one type: packages by default, mods on request; no kind = package", () => {
  const all = [...entries, ...mods];
  assert.deepEqual(names(filterPackages(all, {})), names(entries));
  assert.deepEqual(names(filterPackages(all, { type: "mod" })), ["Clock", "Dice"]);
  assert.deepEqual(names(filterPackages(all, { type: "mod", q: "roll" })), ["Dice"]);
  assert.deepEqual(names(filterPackages(all, { type: "mod", q: "sidebar" })), ["Clock"]);
});

test("galleryEntries leaves the mods out", () => {
  assert.deepEqual(names(galleryEntries([...entries, ...mods], [])), names(entries));
});

test("modCards marks the mods installed from the same repo and folder", () => {
  const installed = [
    { slug: "clock", source: "github", repo: "zed/clock", path: "" },
    { slug: "dice", source: "github", repo: "zed/tools", path: "other" }, // another folder of the repo
    { slug: "x", source: "folder", repo: "", path: "" },
  ];
  const cards = modCards([...entries, ...mods], installed);
  assert.deepEqual(names(cards), ["Clock", "Dice"]);
  assert.equal(cards[0].installed.slug, "clock");
  assert.equal(cards[1].installed, null);
});
