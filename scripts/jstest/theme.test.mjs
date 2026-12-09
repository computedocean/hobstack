import { test } from "node:test";
import assert from "node:assert/strict";
import { ZONES, mergeAppearance, fontFaceCSS, backgroundCSS, themeURL, forcedDefault, withoutThemeParam, THEME_VARS, themeSlug, themeJSONPath, importKind } from "../../internal/web/static/js/theme-logic.js";

const DEFAULT_ATTRS = {
  "data-nav": "top", "data-board": "columns", "data-chat": "drawer", "data-card": "normal", "data-density": "normal", "data-projects": "table", "data-brand": "icon", "data-menu": "top",
  "data-theme": "default",
};

// active: what GET /api/appearance returns in "active" (the theme's view)
const neon = {
  slug: "neon-night",
  manifest: {
    schema: 2, name: "Neon night", colorScheme: "dark",
    vars: { "--bg": "#0e0b1f", "--radius": "14px" },
    layout: { nav: "side", board: "grid", chat: "docked", card: "large" },
    fx: ["stars", "glow"], // removed from the format: an old cache may still have it, it must change nothing
  },
};

test("ZONES match the Go lists, default first", () => {
  assert.deepEqual(ZONES, {
    nav: ["top", "side", "rail"], board: ["columns", "list", "grid"], chat: ["drawer", "docked", "floating"],
    card: ["normal", "compact", "large"], density: ["normal", "compact", "airy"], projects: ["table", "cards", "list"],
    brand: ["icon", "name"], menu: ["top", "side"],
  });
});

test("mergeAppearance: no theme, no overrides = today's look", () => {
  const m = mergeAppearance(null, {}, false);
  assert.deepEqual(m.attrs, DEFAULT_ATTRS);
  assert.deepEqual(m.vars, {});
  assert.equal(m.colorScheme, "");
  assert.deepEqual(mergeAppearance(undefined, undefined), m);
});

test("mergeAppearance: the theme's layout and vars (an old fx is ignored)", () => {
  const m = mergeAppearance(neon, {}, false);
  assert.deepEqual(m.attrs, {
    "data-nav": "side", "data-board": "grid", "data-chat": "docked", "data-card": "large", "data-density": "normal", "data-projects": "table", "data-brand": "icon", "data-menu": "top",
    "data-theme": "neon-night",
  });
  assert.deepEqual(m.vars, { "--bg": "#0e0b1f", "--radius": "14px" });
  assert.equal(m.colorScheme, "dark");
});

test("mergeAppearance: overrides win over the theme", () => {
  const m = mergeAppearance(neon, { nav: "rail", density: "airy", board: "columns" }, false);
  assert.equal(m.attrs["data-nav"], "rail");
  assert.equal(m.attrs["data-density"], "airy");
  assert.equal(m.attrs["data-board"], "columns");
  assert.equal(m.attrs["data-chat"], "docked"); // not overridden: from the theme
});

test("mergeAppearance: unknown values fall back", () => {
  const bad = { slug: "x", manifest: { layout: { nav: "diagonal", board: "grid" } } };
  const m = mergeAppearance(bad, { chat: "popup", card: 3 }, false);
  assert.equal(m.attrs["data-nav"], "top");      // unknown in the theme -> default
  assert.equal(m.attrs["data-board"], "grid");
  assert.equal(m.attrs["data-chat"], "drawer");  // unknown override -> the theme's (none) -> default
  assert.equal(m.attrs["data-card"], "normal");
  // an unknown override does not hide a valid theme choice
  assert.equal(mergeAppearance(neon, { nav: "bogus" }).attrs["data-nav"], "side");
  // unknown variables are dropped
  const v = mergeAppearance({ slug: "y", manifest: { vars: { "--bg": "#000", "--evil": "#111", color: "red" } } }, {});
  assert.deepEqual(v.vars, { "--bg": "#000" });
});

test("mergeAppearance: an old fx override changes nothing", () => {
  assert.deepEqual(mergeAppearance(neon, { fx: { stars: false, petals: true } }), mergeAppearance(neon, {}));
  assert.equal("data-fx" in mergeAppearance(neon, {}).attrs, false);
});

test("mergeAppearance: forceDefault ignores the theme and the overrides", () => {
  const m = mergeAppearance(neon, { nav: "rail", fx: { petals: true } }, true);
  assert.deepEqual(m.attrs, DEFAULT_ATTRS);
  assert.deepEqual(m.vars, {});
  assert.equal(m.colorScheme, "");
});

test("mergeAppearance: font variables become font stacks, --shadow a box-shadow", () => {
  const t = { slug: "f", manifest: {
    fonts: [{ family: "Orbitron", file: "orbitron.woff2", use: "display" }],
    vars: { "--display": "Orbitron", "--sans": "system-ui", "--mono": "monospace", "--shadow": "none" },
  } };
  const v = mergeAppearance(t, {}).vars;
  assert.equal(v["--display"], '"Orbitron", system-ui, sans-serif');
  assert.match(v["--sans"], /^system-ui, /);
  assert.match(v["--mono"], /monospace$/);
  assert.equal(v["--shadow"], "none");
  assert.match(mergeAppearance({ slug: "f", manifest: { vars: { "--shadow": "deep" } } }, {}).vars["--shadow"], /rgba/);
});

test("mergeAppearance survives badly shaped fields (old or corrupt cache)", () => {
  const odd = { slug: "odd", manifest: { fonts: { family: "X" }, vars: ["--bg"], layout: "side", fx: "glow", colorScheme: 5 } };
  const m = mergeAppearance(odd, { fx: ["glow"], nav: {} });
  assert.equal(m.attrs["data-nav"], "top");
  assert.deepEqual(m.vars, {});
  assert.doesNotThrow(() => mergeAppearance({ slug: "x", manifest: { fonts: "Orbitron", vars: { "--display": "Orbitron" } } }, null));
  assert.doesNotThrow(() => mergeAppearance({ slug: "x", manifest: 7 }, 7));
});

test("mergeAppearance drops variable values that could load or inject anything", () => {
  const vars = { "--bg": "url(x)", "--col": "image-set(a)", "--card": "#000;color:red", "--line": "#000}", "--text": "\\23 000", "--soft": "#abc" };
  assert.deepEqual(mergeAppearance({ slug: "v", manifest: { vars } }, {}).vars, { "--soft": "#abc" });
});

test("the inline bootstrap in index.html lists exactly THEME_VARS", async () => {
  const fs = await import("node:fs");
  const html = fs.readFileSync(new URL("../../internal/web/static/index.html", import.meta.url), "utf8");
  const m = html.match(/var VARS = (\[[^\]]*\]);/);
  assert.ok(m, "index.html has `var VARS = [...]`");
  assert.deepEqual(JSON.parse(m[1]), THEME_VARS);
});

test("fontFaceCSS", () => {
  const css = fontFaceCSS("neon-night", [
    { family: "Orbitron", file: "fonts/orbitron.woff2", weight: "400 900", use: "display" },
    { family: "Plain", file: "plain.woff2" },
  ]);
  assert.match(css, /@font-face \{[^}]*font-family: "Orbitron";[^}]*src: url\("\/themes\/neon-night\/fonts\/orbitron\.woff2"\) format\("woff2"\);[^}]*font-weight: 400 900;/);
  assert.match(css, /font-family: "Plain";[^}]*url\("\/themes\/neon-night\/plain\.woff2"\)/);
  assert.doesNotMatch(css.split("Plain")[1], /font-weight/);
  // anything outside the allowed characters is left out, never interpolated
  assert.equal(fontFaceCSS("x", [{ family: 'Evil"}', file: "a.woff2" }]), "");
  assert.equal(fontFaceCSS("x", [{ family: "Ok", file: 'a.woff2");x' }]), "");
  assert.equal(fontFaceCSS("x", [{ family: "Ok", file: "../a.woff2" }]), "");
  assert.equal(fontFaceCSS("X Y", [{ family: "Ok", file: "a.woff2" }]), "");
  assert.doesNotMatch(fontFaceCSS("x", [{ family: "Ok", file: "a.woff2", weight: "400;}" }]), /400;/);
  assert.equal(fontFaceCSS("x", null), "");
});

test("backgroundCSS", () => {
  const css = backgroundCSS("sakura", { image: "bg.svg", opacity: 0.25, blur: 0, fit: "cover" });
  assert.match(css, /url\("\/themes\/sakura\/bg\.svg"\)/);
  assert.match(css, /opacity: 0\.25;/);
  assert.match(css, /background-size: cover;/);
  assert.doesNotMatch(css, /blur/);
  const blurred = backgroundCSS("s", { image: "a/b.png", opacity: 1, blur: 8, fit: "tile" });
  assert.match(blurred, /filter: blur\(8px\);/);
  assert.match(blurred, /background-repeat: repeat;/);
  assert.match(backgroundCSS("s", { image: "b.png", opacity: 0.5, fit: "contain" }), /background-size: contain;/);
  // out of range numbers are clamped
  assert.match(backgroundCSS("s", { image: "b.png", opacity: 7, blur: 99 }), /opacity: 1;[\s\S]*blur\(40px\)/);
  assert.equal(backgroundCSS("s", { image: "https://x/a.png", opacity: 1 }), "");
  assert.equal(backgroundCSS("s", { image: 'a.png")', opacity: 1 }), "");
  assert.equal(backgroundCSS("s", null), "");
});

test("the theme's rev is a cache-buster on its file URLs", () => {
  assert.equal(themeURL("neon", "theme.css", "ab12cd"), "/themes/neon/theme.css?v=ab12cd");
  assert.equal(themeURL("neon", "theme.css"), "/themes/neon/theme.css");
  assert.equal(themeURL("neon", "theme.css", '1")x'), "/themes/neon/theme.css"); // a strange rev is left out
  assert.match(fontFaceCSS("n", [{ family: "Ok", file: "a.woff2" }], "ff00"), /url\("\/themes\/n\/a\.woff2\?v=ff00"\)/);
  assert.match(backgroundCSS("n", { image: "bg.svg", opacity: 1 }, "ff00"), /url\("\/themes\/n\/bg\.svg\?v=ff00"\)/);
});

test("forcedDefault reads ?theme=default from the search or the hash", () => {
  assert.equal(forcedDefault("?theme=default", "#/"), true);
  assert.equal(forcedDefault("?a=1&theme=default", ""), true);
  assert.equal(forcedDefault("", "#/settings?theme=default"), true);
  assert.equal(forcedDefault("", "#/library/skill/add?project=1&theme=default"), true);
  assert.equal(forcedDefault("?theme=neon", "#/"), false);
  assert.equal(forcedDefault("", "#/p/1"), false);
});

test("withoutThemeParam drops theme=default from a query, keeps the rest", () => {
  assert.equal(withoutThemeParam("?theme=default"), "");
  assert.equal(withoutThemeParam("?a=1&theme=default"), "?a=1");
  assert.equal(withoutThemeParam("#/settings?theme=default"), "#/settings");
  assert.equal(withoutThemeParam("#/library/skill/add?project=1&theme=default"), "#/library/skill/add?project=1");
  assert.equal(withoutThemeParam("#/p/1"), "#/p/1");
  assert.equal(withoutThemeParam(""), "");
});

test("themeSlug matches themes.Slug in Go", () => {
  assert.equal(themeSlug("Neon night"), "neon-night");
  assert.equal(themeSlug("  My -- Theme!! 2 "), "my-theme-2");
  assert.equal(themeSlug("Ünïcode"), "n-code");
  assert.equal(themeSlug("!!!"), "");
  assert.equal(themeSlug("a".repeat(39) + " b"), "a".repeat(39));
});

test("themeJSONPath finds theme.json at the top or in the one folder", () => {
  assert.equal(themeJSONPath(["theme.json", "bg.svg"]), "theme.json");
  assert.equal(themeJSONPath(["Neon/theme.json", "Neon/fonts/a.woff2"]), "Neon/theme.json");
  assert.equal(themeJSONPath(["A/theme.json", "B/theme.json"]), "");
  assert.equal(themeJSONPath(["A/x/theme.json"]), "");
  assert.equal(themeJSONPath([]), "");
});

test("mergeAppearance: the projects zone follows the theme, an override wins", () => {
  const t = { slug: "p", manifest: { layout: { projects: "cards" } } };
  assert.equal(mergeAppearance(t, {}, false).attrs["data-projects"], "cards");
  assert.equal(mergeAppearance(t, { projects: "list" }, false).attrs["data-projects"], "list");
  assert.equal(mergeAppearance(t, { projects: "grid" }, false).attrs["data-projects"], "cards");
});

test("importKind tells a zip, a theme.json and a theme's files apart", () => {
  assert.deepEqual(importKind(["pixel-quest.zip"]), { kind: "zip" });
  assert.deepEqual(importKind(["THEME.ZIP"]), { kind: "zip" });
  assert.deepEqual(importKind(["colors.json"]), { kind: "json" });
  assert.deepEqual(importKind(["theme.json"]), { kind: "json" });
  // files picked inside the folder, or a dropped folder (paths under its name)
  assert.deepEqual(importKind(["theme.json", "theme.css", "bg.svg"]), { kind: "files" });
  assert.deepEqual(importKind(["my-theme/theme.json", "my-theme/fonts/a.woff2"]), { kind: "files" });
  assert.deepEqual(importKind(["my-theme/theme.json"]), { kind: "files" });
});

test("importKind refuses what is not a theme, with a reason", () => {
  assert.equal(importKind([]).kind, "");
  assert.match(importKind(["bg.svg"]).error, /zip|theme\.json/);
  assert.match(importKind(["bg.svg", "theme.css"]).error, /theme\.json/);
  assert.match(importKind(["a.zip", "b.zip"]).error, /one/);
  assert.match(importKind(["a/theme.json", "b/theme.json"]).error, /one/);
});

test("mergeAppearance: the brand and menu zones follow the theme, an override wins", () => {
  const t = { slug: "p", manifest: { layout: { brand: "name", menu: "side" } } };
  const a = mergeAppearance(t, {}, false).attrs;
  assert.equal(a["data-brand"], "name");
  assert.equal(a["data-menu"], "side");
  assert.equal(mergeAppearance(t, { menu: "top", brand: "icon" }, false).attrs["data-menu"], "top");
  assert.equal(mergeAppearance(t, { menu: "left" }, false).attrs["data-menu"], "side");
});

test("importKind for mods: mod.json is the marker, a bare .json is not a mod", () => {
  assert.deepEqual(importKind(["hello.zip"], "mod.json"), { kind: "zip" });
  assert.deepEqual(importKind(["mod.json", "main.js"], "mod.json"), { kind: "files" });
  assert.deepEqual(importKind(["hello/mod.json", "hello/main.js"], "mod.json"), { kind: "files" });
  // a single mod.json is a folder with only its manifest (the server reports what is missing), never "json"
  assert.deepEqual(importKind(["mod.json"], "mod.json"), { kind: "files" });
  assert.match(importKind(["colors.json"], "mod.json").error, /not a mod/);
  assert.match(importKind(["main.js", "style.css"], "mod.json").error, /mod\.json/);
  assert.match(importKind(["a.zip", "b.zip"], "mod.json").error, /one mod/);
  assert.match(importKind(["a/mod.json", "b/mod.json"], "mod.json").error, /one mod/);
  // a theme folder is not a mod
  assert.equal(importKind(["t/theme.json", "t/theme.css"], "mod.json").kind, "");
  assert.equal(themeJSONPath(["hello/mod.json", "hello/main.js"], "mod.json"), "hello/mod.json");
});
