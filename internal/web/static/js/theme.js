// theme.js: imported color themes (Settings > Interface > Theme). The themes live in this browser's
// localStorage ("hobstack-themes": the list, "hobstack-theme": the active name, "" = Default) and are applied
// as inline CSS variables on <html>, over the palette in app.css. File checks are in theme-logic.js.
import { parseTheme, upsertTheme, THEME_VARS } from "./theme-logic.js";

const LIST_KEY = "hobstack-themes";
const ACTIVE_KEY = "hobstack-theme";

export function listThemes() {
  try {
    const list = JSON.parse(localStorage.getItem(LIST_KEY) || "[]");
    // re-check what was stored, so a hand-edited localStorage cannot inject anything either
    return Array.isArray(list) ? list.flatMap((t) => { try { return [parseTheme({ schema: 1, ...t })]; } catch { return []; } }) : [];
  } catch { return []; }
}

export function activeThemeName() { return localStorage.getItem(ACTIVE_KEY) || ""; }

// applyTheme: puts the active theme's variables on <html> (or clears them for Default)
export function applyTheme() {
  const root = document.documentElement;
  for (const v of THEME_VARS) root.style.removeProperty(v);
  root.style.removeProperty("color-scheme");
  const name = activeThemeName();
  const t = name && listThemes().find((x) => x.name === name);
  if (!t) return;
  for (const [k, v] of Object.entries(t.vars)) root.style.setProperty(k, v);
  root.style.setProperty("color-scheme", t.colorScheme);
}

export function setActiveTheme(name) {
  if (name) localStorage.setItem(ACTIVE_KEY, name); else localStorage.removeItem(ACTIVE_KEY);
  applyTheme();
}

// importTheme: checks the file's text, stores it (replacing a theme with the same name) and makes it active.
// Throws the parse error for the caller to show.
export function importTheme(text) {
  const t = parseTheme(text);
  localStorage.setItem(LIST_KEY, JSON.stringify(upsertTheme(listThemes(), t)));
  setActiveTheme(t.name);
  return t;
}

export function removeTheme(name) {
  localStorage.setItem(LIST_KEY, JSON.stringify(listThemes().filter((t) => t.name !== name)));
  if (activeThemeName() === name) setActiveTheme("");
}
