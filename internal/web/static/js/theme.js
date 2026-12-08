// theme.js: applies the appearance (the active theme + the user's layout / effect overrides) to the page.
// The state lives on the server (GET / PUT /api/appearance, shared by the app window and the browser); a copy
// is cached in localStorage "hobstack-appearance" so the inline script in index.html can put the attributes and
// variables on <html> before the first paint. The merge and the CSS text are in theme-logic.js (tested).
import { api } from "./api.js";
import { mergeAppearance, fontFaceCSS, backgroundCSS, themeURL, forcedDefault, THEME_VARS } from "./theme-logic.js";

const CACHE_KEY = "hobstack-appearance";
const OLD_LIST_KEY = "hobstack-themes"; // the first version kept the themes in localStorage
const OLD_ACTIVE_KEY = "hobstack-theme";
const ATTRS = ["data-nav", "data-board", "data-chat", "data-card", "data-density", "data-projects", "data-brand", "data-menu", "data-fx", "data-theme"];

// read once: ?theme=default holds for the whole page load (app.js removes it from the hash for the router)
const FORCED = forcedDefault(location.search, location.hash);

// defaultForced: the page was opened with ?theme=default: Default look, no cache, nothing written
export function defaultForced() { return FORCED; }

// paint: puts the merged appearance on <html> and the theme's fonts / background / theme.css in <head>
function paint(merged, assets, cssHref) {
  const root = document.documentElement;
  // only when the value differs: a no-op setAttribute still fires MutationObservers (the Projects page watches data-projects)
  for (const name of ATTRS) {
    const want = merged.attrs[name] ?? "";
    if (root.getAttribute(name) !== want) root.setAttribute(name, want);
  }
  for (const v of THEME_VARS) root.style.removeProperty(v);
  for (const [k, v] of Object.entries(merged.vars)) root.style.setProperty(k, v);
  if (merged.colorScheme) root.style.setProperty("color-scheme", merged.colorScheme);
  else root.style.removeProperty("color-scheme");

  let style = document.getElementById("theme-assets");
  if (assets) {
    if (!style) {
      style = document.createElement("style");
      style.id = "theme-assets";
      document.head.append(style);
    }
    if (style.textContent !== assets) style.textContent = assets;
  } else style?.remove();

  // theme.css always through <link> (never inlined in a <style>), after layouts.css so it can override it
  let link = document.getElementById("theme-css");
  if (cssHref) {
    if (!link) {
      link = document.createElement("link");
      link.id = "theme-css";
      link.rel = "stylesheet";
      const after = document.querySelector('link[href="layouts.css"]');
      if (after) after.after(link); else document.head.append(link);
    }
    if (link.getAttribute("href") !== cssHref) link.setAttribute("href", cssHref);
  } else link?.remove();
}

// applyAppearance: state = GET /api/appearance ({theme, overrides, active}). Caches it unless ?theme=default.
export function applyAppearance(state, { cache = true } = {}) {
  const active = FORCED ? null : state?.active || null;
  const merged = mergeAppearance(active, state?.overrides, FORCED);
  const m = active?.manifest || {};
  const rev = active?.rev || ""; // changes on re-import: the new files replace the cached ones on an open page
  const assets = active ? [fontFaceCSS(active.slug, m.fonts, rev), backgroundCSS(active.slug, m.background, rev)].filter(Boolean).join("\n") : "";
  const cssHref = active?.customCss ? themeURL(active.slug, m.css || "theme.css", rev) : "";
  paint(merged, assets, cssHref);
  if (cache && !FORCED) {
    try {
      localStorage.setItem(CACHE_KEY, JSON.stringify({ state, attrs: merged.attrs, vars: merged.vars, colorScheme: merged.colorScheme }));
    } catch { /* no storage: the next load starts from Default until the fetch */ }
  }
}

// applyCached: the last known appearance, synchronously (fonts, background and theme.css too; the inline
// script in index.html already put the attributes and variables)
export function applyCached() {
  if (FORCED) {
    applyAppearance(null, { cache: false });
    return;
  }
  // runs at the top of app.js before the router: a broken cache must never stop the app, so it is dropped
  try {
    const c = JSON.parse(localStorage.getItem(CACHE_KEY) || "null");
    if (c && c.state) applyAppearance(c.state, { cache: false });
  } catch {
    clearCache();
    try { applyAppearance(null, { cache: false }); } catch { /* the default look stays */ }
  }
}

// clearCache: forgets the cached appearance (the next load starts from the default look until the fetch)
export function clearCache() {
  try { localStorage.removeItem(CACHE_KEY); } catch { /* no storage */ }
}

// loadAppearance: fetches the saved appearance and applies it; a failed fetch keeps what is shown
export async function loadAppearance() {
  if (FORCED) {
    applyAppearance(null, { cache: false });
    return null;
  }
  try {
    const state = await api("/api/appearance");
    applyAppearance(state);
    return state;
  } catch {
    return null;
  }
}

// setAppearance: patch = {theme?, overrides?}; saves on the server, then applies the answer. Throws the
// server's error for the caller to show.
export async function setAppearance(patch) {
  const state = await api("/api/appearance", { method: "PUT", body: patch });
  applyAppearance(state);
  return state;
}

// migrateLocalThemes: the themes of the first version (localStorage) go to the server once, as color-only
// (schema 1) themes; the active one stays active while the server has no theme and no overrides. The keys are
// removed only after the server took them.
export async function migrateLocalThemes() {
  if (FORCED) return;
  let raw = null;
  try { raw = localStorage.getItem(OLD_LIST_KEY); } catch { return; }
  if (raw === null) return;
  let list = [];
  try { list = JSON.parse(raw); } catch { /* broken: nothing to upload, the keys still go */ }
  const themes = (Array.isArray(list) ? list : []).filter((t) => t && typeof t === "object" && !Array.isArray(t))
    .map((t) => ({ ...t, schema: 1 }));
  const active = localStorage.getItem(OLD_ACTIVE_KEY) || "";
  try {
    await api("/api/appearance/migrate", { method: "POST", body: { themes, active } });
  } catch {
    return; // the server could not take them now: try again on the next load
  }
  try {
    localStorage.removeItem(OLD_LIST_KEY);
    localStorage.removeItem(OLD_ACTIVE_KEY);
  } catch { /* nothing */ }
  await loadAppearance();
}
