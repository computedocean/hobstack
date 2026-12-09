// theme-logic.js: the pure part of themes and appearance (no DOM, tested in scripts/jstest/theme.test.mjs).
// Themes are checked by the server (internal/themes is the only validator); here the active theme and the
// user's overrides are merged into the attributes and variables put on <html>, and the CSS text for the
// theme's fonts and background is built. The input may come from an old or hand-edited cache, so every field's
// shape is checked (a wrong shape counts as missing). Checked again here: zone values against the
// lists, variable names against THEME_VARS, variable values for url( / image-set( / ; / { / } / backslash
// (dropped), and the slug, file names, font families and weights that go into CSS text against narrow
// character sets (anything else is left out, never interpolated).

// ZONES: the variants of each layout zone, the first one = today's look (the same lists as themes.Zones in Go)
export const ZONES = {
  nav: ["top", "side", "rail"],
  board: ["columns", "list", "grid"],
  chat: ["drawer", "docked", "floating"],
  card: ["normal", "compact", "large"],
  density: ["normal", "compact", "airy"],
  projects: ["table", "cards", "list"],
  brand: ["icon", "name"],
  menu: ["top", "side"],
};

// THEME_VARS: the variables a theme may set (themes.Vars in Go)
export const THEME_VARS = [
  "--deep", "--bg", "--col", "--card", "--card-hi", "--line", "--line-2",
  "--text", "--soft", "--muted", "--dim",
  "--amber", "--amber-ink", "--amber-bg", "--amber-line",
  "--teal", "--teal-bg", "--teal-line",
  "--red", "--red-bg", "--green", "--blue", "--purple",
  "--me", "--them", "--radius",
  "--sans", "--display", "--mono", "--radius-sm", "--border-w", "--shadow", "--glow",
];

// the font stacks behind a theme's family, and the system families a font variable may name
const FALLBACK = { "--mono": "ui-monospace, monospace" };
const SYSTEM_FONTS = {
  "system-ui": 'system-ui, -apple-system, "Segoe UI", sans-serif',
  serif: "ui-serif, Georgia, serif",
  monospace: "ui-monospace, monospace",
  rounded: 'ui-rounded, system-ui, -apple-system, "Segoe UI", sans-serif',
};
// --shadow is a preset name in theme.json; on the page it is a box-shadow value
const SHADOWS = { none: "none", soft: "0 4px 14px rgba(0, 0, 0, .18)", deep: "0 12px 34px rgba(0, 0, 0, .45)" };

const FAMILY = /^[A-Za-z0-9][A-Za-z0-9 _-]{0,39}$/;
const SLUG = /^[a-z0-9-]{1,40}$/;
const FILE = /^[A-Za-z0-9._-]+(?:\/[A-Za-z0-9._-]+)?$/;
const WEIGHT = /^\d{3}(?: \d{3})?$/;

// isObject: a plain object (not null, not an array)
function isObject(x) { return x !== null && typeof x === "object" && !Array.isArray(x); }

// UNSAFE_VALUE: never in a variable's value (Go accepts only colors, px lengths and names, none has these)
const UNSAFE_VALUE = /url\(|image-set\(|[;{}\\]/i;

function pick(zone, ...candidates) {
  return candidates.find((v) => ZONES[zone].includes(v)) || ZONES[zone][0];
}

// themeVars: the manifest's variables as they go on <html> (font names -> stacks, shadow presets -> values)
function themeVars(manifest) {
  const fonts = Array.isArray(manifest.fonts) ? manifest.fonts : [];
  const families = new Set(fonts.map((f) => f && f.family).filter((f) => typeof f === "string" && FAMILY.test(f)));
  const out = {};
  for (const [k, raw] of Object.entries(isObject(manifest.vars) ? manifest.vars : {})) {
    if (!THEME_VARS.includes(k) || typeof raw !== "string") continue;
    const v = raw.trim();
    if (UNSAFE_VALUE.test(v)) continue;
    if (k === "--sans" || k === "--display" || k === "--mono") {
      if (SYSTEM_FONTS[v]) out[k] = SYSTEM_FONTS[v];
      else if (families.has(v)) out[k] = `"${v}", ${FALLBACK[k] || "system-ui, sans-serif"}`;
    } else if (k === "--shadow") {
      if (SHADOWS[v]) out[k] = SHADOWS[v];
    } else {
      out[k] = v;
    }
  }
  return out;
}

// mergeAppearance: active = the theme as GET /api/appearance returns it ({slug, manifest}) or null for Default;
// overrides = the user's choices ({nav?, board?, chat?, card?, density?, projects?, brand?, menu?}; an old fx is ignored).
// An override wins over the theme; an unknown value counts as missing, so the zone falls back to the theme's
// choice and then to the default. forceDefault (?theme=default) ignores both.
// Returns {attrs: {"data-nav": ...}, vars: {"--bg": ...}, colorScheme: "dark" | "light" | "" (= app.css's)}.
export function mergeAppearance(active, overrides, forceDefault = false) {
  const manifest = !forceDefault && isObject(active) && isObject(active.manifest) ? active.manifest : {};
  const over = !forceDefault && isObject(overrides) ? overrides : {};
  const layout = isObject(manifest.layout) ? manifest.layout : {};
  const attrs = {};
  for (const zone of Object.keys(ZONES)) attrs["data-" + zone] = pick(zone, over[zone], layout[zone]);

  const slug = !forceDefault && isObject(active) && typeof active.slug === "string" && SLUG.test(active.slug) ? active.slug : "default";
  attrs["data-theme"] = slug;
  const scheme = manifest.colorScheme === "light" || manifest.colorScheme === "dark" ? manifest.colorScheme : "";
  return { attrs, vars: themeVars(manifest), colorScheme: isObject(active) && !forceDefault ? scheme : "" };
}

const REV = /^[0-9a-f]{1,64}$/;

// themeURL: /themes/<slug>/<file>, or "" when either has a character outside the allowed set. rev (the theme's
// rev from the API, changes on re-import) is added as ?v=<rev> so the browser does not keep the old file.
export function themeURL(slug, file, rev = "") {
  if (typeof slug !== "string" || typeof file !== "string" || !SLUG.test(slug) || !FILE.test(file) || file.includes("..")) return "";
  const v = typeof rev === "string" && REV.test(rev) ? `?v=${rev}` : "";
  return `/themes/${slug}/${file}${v}`;
}

// fontFaceCSS: one @font-face per font of the theme (fonts are woff2 files in the theme folder)
export function fontFaceCSS(slug, fonts, rev = "") {
  if (!Array.isArray(fonts)) return "";
  const out = [];
  for (const f of fonts) {
    if (!f || typeof f.family !== "string" || !FAMILY.test(f.family)) continue;
    const url = themeURL(slug, f.file, rev);
    if (!url) continue;
    const weight = typeof f.weight === "string" && WEIGHT.test(f.weight) ? ` font-weight: ${f.weight};` : "";
    out.push(`@font-face { font-family: "${f.family}"; src: url("${url}") format("woff2");${weight} font-display: swap; }`);
  }
  return out.join("\n");
}

function clamp(n, lo, hi) {
  const x = Number(n);
  return Number.isFinite(x) ? Math.min(hi, Math.max(lo, x)) : lo;
}

// backgroundCSS: the theme's image as a fixed layer behind the page (html::before, under the content;
// body::before / ::after are left for a theme's own css). blur grows the layer so its edges stay outside the window.
export function backgroundCSS(slug, bg, rev = "") {
  if (!bg) return "";
  const url = themeURL(slug, bg.image, rev);
  if (!url) return "";
  const opacity = clamp(bg.opacity, 0, 1);
  const blur = Math.round(clamp(bg.blur, 0, 40));
  const fit = bg.fit === "contain" || bg.fit === "tile" ? bg.fit : "cover";
  const size = fit === "tile" ? "background-size: auto; background-repeat: repeat;"
    : `background-size: ${fit}; background-repeat: no-repeat;`;
  return `html::before { content: ""; position: fixed; inset: ${blur ? -2 * blur : 0}px; z-index: -1; pointer-events: none;` +
    ` background-image: url("${url}"); background-position: center; ${size} opacity: ${opacity};` +
    (blur ? ` filter: blur(${blur}px);` : "") + " }";
}

// forcedDefault: the page was opened with ?theme=default (in the address's search or in the hash's query)
export function forcedDefault(search, hash) {
  const has = (q) => new URLSearchParams(q).get("theme") === "default";
  const h = String(hash || "");
  const qi = h.indexOf("?");
  return has(String(search || "").replace(/^\?/, "")) || (qi >= 0 && has(h.slice(qi + 1)));
}

// withoutThemeParam: a search ("?a=1&theme=default") or a hash ("#/settings?theme=default") without
// theme=default; the other parameters stay as they were written
export function withoutThemeParam(s) {
  const str = String(s || "");
  const qi = str.indexOf("?");
  if (qi < 0) return str;
  const rest = str.slice(qi + 1).split("&").filter((p) => p && p !== "theme=default");
  return str.slice(0, qi) + (rest.length ? "?" + rest.join("&") : "");
}

// themeSlug: the folder name the server gives a theme, from its name (themes.Slug in Go): lower-case letters
// and digits, any run of other characters = one "-", at most 40. Settings uses it to ask before replacing.
export function themeSlug(name) {
  let out = "";
  let dash = false;
  for (const ch of String(name || "").toLowerCase()) {
    if ((ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9")) {
      if (dash && out) out += "-";
      dash = false;
      out += ch;
    } else dash = true;
  }
  return out.length > 40 ? out.slice(0, 40).replace(/-+$/, "") : out;
}

// themeJSONPath: which of an upload's relative paths is its theme.json: at the top, or under the one folder
// that holds everything (the server strips that folder the same way); "" when there is none.
// marker: the manifest's file name (mods use "mod.json").
export function themeJSONPath(paths, marker = "theme.json") {
  const list = (paths || []).map((p) => String(p).replace(/\\/g, "/"));
  if (list.includes(marker)) return marker;
  const tops = new Set(list.map((p) => (p.indexOf("/") > 0 ? p.slice(0, p.indexOf("/")) : "")));
  if (tops.size !== 1 || tops.has("")) return "";
  const p = [...tops][0] + "/" + marker;
  return list.includes(p) ? p : "";
}

// importKind: what a picked or dropped set of files is, by its relative paths: one .zip = "zip", one bare .json =
// "json" (a theme with colors only), several files holding a theme.json (picked inside the theme's folder, or a
// dropped folder) = "files". Anything else is { kind: "", error } with the reason for the user.
// marker "mod.json" reads the same for a mod (Settings > Mods): no "json" kind there, a mod is always a folder or a zip.
export function importKind(paths, marker = "theme.json") {
  const theme = marker === "theme.json";
  const what = theme ? "theme" : marker.replace(/\.json$/, "");
  const list = (paths || []).map((p) => String(p).replace(/\\/g, "/"));
  if (!list.length) return { kind: "", error: "Nothing to import." };
  const zips = list.filter((p) => /\.zip$/i.test(p));
  if (zips.length) {
    return list.length === 1 ? { kind: "zip" } : { kind: "", error: `Import one ${what} at a time: pick only its .zip.` };
  }
  if (theme && list.length === 1 && !list[0].includes("/") && /\.json$/i.test(list[0])) return { kind: "json" };
  if (themeJSONPath(list, marker)) return { kind: "files" };
  const re = new RegExp("(^|/)" + marker.replace(/\./g, "\\.") + "$");
  if (list.filter((p) => re.test(p)).length > 1) {
    return { kind: "", error: `Import one ${what} at a time: these files hold more than one ${marker}.` };
  }
  if (theme) return { kind: "", error: "That is not a theme: pick its .zip, its theme.json or the files of its folder (with theme.json)." };
  return { kind: "", error: `That is not a ${what}: pick its .zip or the files of its folder (with ${marker}), or drop the folder.` };
}
