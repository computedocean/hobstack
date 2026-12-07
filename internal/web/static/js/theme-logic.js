// theme-logic.js: the pure part of themes (no DOM, tested in scripts/jstest/theme.test.mjs).
// A theme file is JSON: {"schema": 1, "name": "...", "colorScheme": "dark"|"light", "vars": {"--bg": "#0e0b1f", ...}}.
// Only the palette variables of app.css can be set, and only to plain colors or a radius, so an imported
// file cannot inject CSS (no url(), no expressions, no other properties).

// THEME_VARS: the variables a theme may set (the palette in app.css :root)
export const THEME_VARS = [
  "--deep", "--bg", "--col", "--card", "--card-hi", "--line", "--line-2",
  "--text", "--soft", "--muted", "--dim",
  "--amber", "--amber-ink", "--amber-bg", "--amber-line",
  "--teal", "--teal-bg", "--teal-line",
  "--red", "--red-bg", "--green", "--blue", "--purple",
  "--me", "--them", "--radius",
];

const MAX_NAME = 40;
const HEX = /^#(?:[0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})$/i;
// rgb()/rgba() with numbers only: "rgba(255, 62, 165, .14)"
const RGB = /^rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}\s*(?:,\s*(?:0|1|0?\.\d+)\s*)?\)$/i;
const RADIUS = /^\d{1,2}px$/;

// validValue: a color for every variable, a length in px (0-99) for --radius
export function validValue(name, value) {
  if (typeof value !== "string") return false;
  const v = value.trim();
  if (name === "--radius") return RADIUS.test(v);
  return HEX.test(v) || RGB.test(v);
}

// parseTheme: checks a theme file (text or an already parsed object); returns {name, colorScheme, vars}
// with the values trimmed, or throws an Error whose message can be shown as is.
export function parseTheme(input) {
  let t = input;
  if (typeof input === "string") {
    if (input.length > 64 * 1024) throw new Error("The theme file is too large (max 64 KB).");
    try { t = JSON.parse(input); } catch { throw new Error("The theme file is not valid JSON."); }
  }
  if (!t || typeof t !== "object" || Array.isArray(t)) throw new Error("The theme file must be a JSON object.");
  if (t.schema !== 1) throw new Error("This theme needs a newer HobStack (schema must be 1).");
  const name = typeof t.name === "string" ? t.name.trim() : "";
  if (!name) throw new Error("The theme has no name.");
  if (name.length > MAX_NAME) throw new Error(`The theme name is longer than ${MAX_NAME} characters.`);
  if (name.toLowerCase() === "default") throw new Error('"Default" is the built-in theme; pick another name.');
  const colorScheme = t.colorScheme === undefined ? "dark" : t.colorScheme;
  if (colorScheme !== "dark" && colorScheme !== "light") throw new Error('colorScheme must be "dark" or "light".');
  if (!t.vars || typeof t.vars !== "object" || Array.isArray(t.vars)) throw new Error("The theme has no vars.");
  const vars = {};
  for (const [k, v] of Object.entries(t.vars)) {
    if (!THEME_VARS.includes(k)) throw new Error(`Unknown variable ${k}.`);
    if (!validValue(k, v)) throw new Error(`${k}: "${String(v).slice(0, 40)}" is not a plain color` + (k === "--radius" ? " (use e.g. 12px)." : " (use #rrggbb or rgba(...))."));
    vars[k] = v.trim();
  }
  if (!Object.keys(vars).length) throw new Error("The theme sets no variables.");
  return { name, colorScheme, vars };
}

// upsertTheme: the stored list with the theme added, or replacing the one with the same name (case-insensitive)
export function upsertTheme(list, theme) {
  const out = (list || []).filter((t) => t.name.toLowerCase() !== theme.name.toLowerCase());
  out.push(theme);
  return out.sort((a, b) => a.name.localeCompare(b.name));
}
