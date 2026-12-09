import { tabStrip } from "./project-tabs.js";
import { omnibox, focusOmnibox } from "./omnibox.js";
import { menuSection } from "./menu-logic.js";
import { modPages, modSidebar } from "./mods.js";
// Small utilities for building the DOM without a framework.

// el("div", { class: "x", onclick: fn }, children...) creates an element.
// Text is always set as text, not as HTML, so content coming from
// agents cannot inject code into the page.
export function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  let value;
  for (const [key, val] of Object.entries(attrs || {})) {
    if (val == null || val === false) continue;
    if (key === "class") node.className = val;
    else if (key === "value") value = val; // set after the children (matters for <select>)
    else if (key.startsWith("on")) node.addEventListener(key.slice(2), val);
    else node.setAttribute(key, val === true ? "" : val);
  }
  for (const child of children.flat(Infinity)) {
    if (child == null || child === false) continue;
    node.append(child instanceof Node ? child : String(child));
  }
  if (value !== undefined) node.value = value;
  return node;
}

const NS = "http://www.w3.org/2000/svg";

// svg("g", { class: "node" }, children...) creates an SVG element, like el().
// Text is set as text, never as HTML.
export function svg(tag, attrs = {}, ...children) {
  const node = document.createElementNS(NS, tag);
  for (const [key, val] of Object.entries(attrs || {})) {
    if (val == null || val === false) continue;
    if (key.startsWith("on")) node.addEventListener(key.slice(2), val);
    else node.setAttribute(key, val === true ? "" : val);
  }
  for (const child of children.flat(Infinity)) {
    if (child == null || child === false) continue;
    node.append(child instanceof Node ? child : String(child));
  }
  return node;
}

// kindOf: the avatar's color; amber for roots (they talk to the user),
// otherwise a stable color by name (see toneOf).
export const kindOf = (a) => (a && a.isRoot ? "lead" : "worker");

// TONES: the avatar colors (background, text). Amber is reserved for roots.
const TONES = [
  ["#8c9eff", "#111a3d"], ["#c79bf2", "#2a1640"], ["#5fd0a8", "#0b2a20"], ["#f0a3c4", "#3a1426"],
  ["#7cc4f2", "#0b2436"], ["#b5d86a", "#1f2a0b"], ["#f2967c", "#3a160b"], ["#9ad7d0", "#0e2a27"],
];
export const AMBER = ["#f2b544", "#2a1d05"];

// toneOf: the same color for the same name, on any page
export function toneOf(name, kind) {
  if (kind === "lead") return AMBER;
  if (kind === "user") return ["#3a414d", "#dfe3e8"];
  let h = 0;
  for (const ch of String(name || "?")) h = (h * 31 + ch.codePointAt(0)) >>> 0;
  return TONES[h % TONES.length];
}

// folderOf: the folder the agent works in (no folder chosen: the first).
export function folderOf(project, a) {
  const folders = project.folders || [];
  return folders.find((f) => f.id === a?.folderId) || folders[0] || null;
}

// agentBody: the full body for PUT /api/agents/{id}; patch overrides fields.
export function agentBody(a, patch = {}) {
  return {
    name: a.name, role: a.role, model: a.model, effort: a.effort ?? "", background: a.background,
    instructions: a.instructions, doneDef: a.doneDef, tools: a.tools,
    responsibilities: a.responsibilities, parentId: a.parentId, reviewerId: a.reviewerId,
    detached: !!a.detached,
    folderId: a.folderId ?? null,
    ...patch,
  };
}

// effortSelect: the --effort choice for an agent ("" = Claude Code's default for the model).
// efforts comes from /api/info; a saved value no longer in the list stays selectable.
export const EFFORT_HINT = "How hard the agent thinks before answering. Higher = better on hard work, but slower and more tokens. Default lets Claude Code choose for the model.";
// effortLabel: how an effort value reads in the UI ("xhigh" -> "Extra high").
export const effortLabel = (e) => (e === "xhigh" ? "Extra high" : e ? e[0].toUpperCase() + e.slice(1) : "Default");
export function effortSelect(efforts, current = "") {
  const list = [...(efforts || [])];
  if (current && !list.includes(current)) list.push(current);
  const sel = el("select", { "aria-label": "Effort" },
    el("option", { value: "" }, "Default"), list.map((e) => el("option", { value: e }, effortLabel(e))));
  sel.value = current || "";
  return sel;
}

// kind: "lead", "worker" or "user" (see kindOf and toneOf)
export function avatar(name, kind, size = 32) {
  const [bg, ink] = toneOf(name, kind);
  return el("span", {
    class: `avatar ${kind === "lead" ? "lead" : "worker"}`,
    style: `--size:${size}px;--tone:${bg};--ink:${ink}`,
    "aria-hidden": "true",
  }, (name || "?").charAt(0).toUpperCase());
}

// topbarExtra: an element put in every top bar, before the buttons on the right (the update badge, update.js)
let topbarExtra = null;
export function setTopbarExtra(fn) { topbarExtra = fn; }

// topbar: each page's top bar: logo, breadcrumbs (crumbs: [text, href?]),
// then what it gets on the right (buttons, tabs).
// crumbs can also be "projects" / "library" / "gallery" / "settings": then the main navigation appears instead of breadcrumbs.
// The top bar has two rows on every page. Row 1: the logo (Projects), the project tabs, + (the shared field), and on the
// right the team (only on a project) and the update badge. Row 2: the navigation (the main nav, the breadcrumbs or the
// project's sections), the shared search / ask field (omnibox.js) and the page's own buttons. Row 1 also holds the
// app's name and the side menu, hidden unless the theme asks for them (sideMenu below).
function barRow1(team) {
  return el("div", { class: "tb-row1" },
    el("a", { class: "logo", href: "#/", title: "Projects", "aria-label": "Projects" }, "H"),
    // the app's name beside the logo: hidden by default, shown by html[data-brand="name"] (layouts.css)
    el("span", { class: "logo-name", "aria-hidden": "true" }, "HobStack"),
    tabStrip(),
    el("button", { type: "button", class: "tb-plus", title: "Open a project or search (" + (/Mac|iPhone|iPad/.test(navigator.platform) ? "\u2318K" : "Ctrl+K") + ")",
      "aria-label": "Open a project or search", onclick: () => focusOmnibox() }, "+"),
    el("span", { class: "grow" }),
    team || el("div", { class: "tb-team" }, modSidebar()),
    topbarExtra && topbarExtra(),
    sideMenu());
}

// MAIN_NAV: the main menu's links, shared by row 2's nav (topbar) and the side menu (row 1): [id, label, href]
const MAIN_NAV = [["projects", "Projects", "#/"], ["library", "Library", "#/library/tools"], ["gallery", "Gallery", "#/gallery"], ["settings", "Settings", "#/settings"]];

// mainNav: MAIN_NAV plus "Mods" before Settings while a mod has a page (it opens the first one)
function mainNav() {
  const page = modPages()[0];
  if (!page) return MAIN_NAV;
  return [...MAIN_NAV.slice(0, -1), ["mods", "Mods", `#/mod/${page.slug}.${page.id}`], MAIN_NAV[MAIN_NAV.length - 1]];
}

// mainNavLinks: row 2's links, with the active one
function mainNavLinks(active) {
  return mainNav().map(([id, label, href]) =>
    el("a", { class: "navlink" + (id === active ? " active" : ""), href, "data-id": id, "aria-current": id === active ? "page" : null }, label));
}

// refreshMainNav: the mods' pages changed (mods.js): the menus already on the page get or lose "Mods"
export function refreshMainNav() {
  for (const nav of document.querySelectorAll("nav.mainnav")) {
    nav.replaceChildren(...mainNavLinks(nav.querySelector(".navlink.active")?.dataset.id ?? menuSection(location.hash)));
  }
  for (const nav of document.querySelectorAll("nav.side-menu")) nav.replaceWith(sideMenu());
}

// the side menu's 16 px icons (stroked with currentColor in a 16 x 16 box): the path data of each link
const MENU_ICONS = {
  projects: ["M2.5 2.5h4.5v4.5h-4.5z", "M9 2.5h4.5v4.5h-4.5z", "M2.5 9h4.5v4.5h-4.5z", "M9 9h4.5v4.5h-4.5z"],
  library: ["M2.5 2.5h3v11h-3z", "M5.5 2.5h3v11h-3z", "M9.2 3.2l2.9-.8 2.4 10.6-2.9.8z"],
  gallery: ["M8 1.8l5.7 3.1v6.2L8 14.2l-5.7-3.1V4.9z", "M2.3 4.9L8 8l5.7-3.1", "M8 8v6.2"],
  mods: ["M2.5 2.5h4.5v4.5h-4.5z", "M9 2.5h4.5v4.5h-4.5z", "M2.5 9h4.5v4.5h-4.5z", "M11.25 9.2v4.1M9.2 11.25h4.1"],
  settings: ["M8 5.6a2.4 2.4 0 1 0 0 4.8a2.4 2.4 0 1 0 0-4.8z",
    "M8 1.5v1.8M8 12.7v1.8M1.5 8h1.8M12.7 8h1.8M3.4 3.4l1.3 1.3M11.3 11.3l1.3 1.3M3.4 12.6l1.3-1.3M11.3 4.7l1.3-1.3"],
};

// sideMenu: the main menu as a block of row 1 (nav.side-menu). Hidden by default; layouts.css shows it at the
// bottom of the sidebar when the theme asks for it (html[data-menu="side"] with nav side / rail), and then row 2's
// mainnav hides. The active link comes from the route (menuSection), so sub-pages light their section too.
function sideMenu() {
  const current = menuSection(location.hash);
  return el("nav", { class: "side-menu", "aria-label": "Main" },
    mainNav().map(([id, label, href]) => el("a", { class: "side-link" + (id === current ? " active" : ""), href, title: label,
      "aria-current": id === current ? "page" : null },
      svg("svg", { class: "side-icon", width: 16, height: 16, viewBox: "0 0 16 16", fill: "none", stroke: "currentColor",
        "stroke-width": 1.4, "stroke-linejoin": "round", "stroke-linecap": "round", "aria-hidden": "true" },
        MENU_ICONS[id].map((d) => svg("path", { d }))),
      el("span", { class: "side-label" }, label))));
}

function barRow2(nav, right, withField = true, omniCtx = () => null) {
  return el("div", { class: "tb-row2" },
    el("div", { class: "tb-nav" }, nav),
    withField ? omnibox(omniCtx) : el("span", { class: "grow" }),
    el("div", { class: "topbar-right" }, right));
}

// topbar: the bar of the pages outside a project (and the project's sub-pages). crumbs = "projects" | "library" |
// "gallery" | "gallery-item" | "settings" (the main nav, with that link active; "gallery-item" = a package page, Gallery
// active) or [[text, href|null], ...] (breadcrumbs); right = the page's buttons.
export function topbar(crumbs, ...right) {
  let nav;
  const page = crumbs;
  if (crumbs === "gallery-item") crumbs = "gallery";
  if (typeof crumbs === "string") {
    nav = el("nav", { class: "mainnav", "aria-label": "Main" }, mainNavLinks(crumbs));
  } else {
    const parts = [];
    crumbs.forEach(([text, href], i) => {
      if (i) parts.push(el("span", { class: "crumb-sep", "aria-hidden": "true" }, "/"));
      parts.push(href ? el("a", { class: "crumb", href }, text) : el("span", { class: "crumb current" }, text));
    });
    nav = el("nav", { class: "crumbs", "aria-label": "Breadcrumb" }, parts);
  }
  // the Projects and Gallery lists have their own search (the field would only repeat it); Cmd/Ctrl+K focuses that one
  return el("header", { class: "topbar" }, barRow1(null), barRow2(nav, right, page !== "projects" && page !== "gallery"));
}

// projectTopbar: the bar of a project page. sections = the project's sections (row 2, left); team + teamActions go on
// row 1, right; right = the buttons on row 2, right; omni = the shared field's context getter (omnibox.js).
export function projectTopbar({ sections, team, teamActions, right, omni }) {
  return el("header", { class: "topbar" },
    barRow1(el("div", { class: "tb-team" }, modSidebar(), team, teamActions)),
    barRow2(sections, right, true, omni));
}

export const STATUS_LABELS = {
  Running: "Running", Idle: "Idle", Paused: "Paused",
  Working: "Working", Queued: "Queued",
};

export function pill(status) {
  return el("span", { class: `pill pill-${status.toLowerCase()}` }, STATUS_LABELS[status] || status);
}

let fieldSeq = 0;
export function field(label, input, hint) {
  if (!input.id) input.id = `f-${++fieldSeq}`;
  return el("div", { class: "field" },
    el("label", { for: input.id }, label),
    input,
    hint && el("span", { class: "hint" }, hint));
}

let toastTimer;
// kind: "error" (default) or "ok" for short confirmations.
// action: { label, onClick } puts a button in the toast (e.g. Undo); the toast then stays longer.
export function toast(message, kind = "error", action = null) {
  const box = document.getElementById("toast");
  box.replaceChildren(document.createTextNode(message));
  if (action) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "toast-action";
    b.textContent = action.label;
    b.addEventListener("click", () => { box.hidden = true; action.onClick(); });
    box.append(" ", b);
  }
  box.classList.toggle("ok", kind === "ok");
  box.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { box.hidden = true; }, action ? 8000 : 5000);
}

// fmtTokens writes a short token number, like prompt.ShortTokens: "214K", "1M", "1.5M".
export function fmtTokens(n) {
  n = Number(n) || 0;
  if (n >= 999500) return `${(n / 1e6).toFixed(1).replace(/\.0$/, "")}M`; // 999.5K would round to 1000K
  if (n >= 1000) return `${Math.floor((n + 500) / 1000)}K`;
  return String(n);
}

// contextChip: a chip with the context a session carries into every turn ("CONTEXT 182K / 1M") and a fill bar
// against the project's auto-clear threshold, or the model's window when there is none; amber from 80% of that
// limit, red at it. window / threshold may be 0 (unknown / off). title: what the number is. compact: without the
// "Context" label (where a row label already says it). null while tokens is 0.
export function contextChip(tokens, window, threshold, title, compact = false) {
  tokens = Number(tokens) || 0;
  if (tokens <= 0) return null;
  const limit = threshold || window || 0;
  const ratio = limit > 0 ? Math.min(tokens / limit, 1) : 0;
  const level = limit > 0 && tokens >= limit ? " over" : limit > 0 && tokens >= 0.8 * limit ? " near" : "";
  const value = window > 0 ? `${fmtTokens(tokens)} / ${fmtTokens(window)}` : fmtTokens(tokens);
  const tip = [title];
  if (threshold) tip.push(`Auto-clear at ${fmtTokens(threshold)} (${Math.round((tokens / threshold) * 100)}% used).`);
  return el("span", { class: "context-chip" + level + (compact ? " compact" : ""), title: tip.join(" ") },
    compact ? null : el("span", { class: "context-chip-label" }, "Context"),
    el("span", { class: "context-chip-value" }, value),
    limit > 0 ? el("span", { class: "context-chip-bar" },
      el("span", { class: "context-chip-fill", style: `width: ${Math.max(ratio * 100, 4).toFixed(1)}%` })) : null);
}

export function clock(iso) {
  return new Date(iso).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" });
}


// TOOLS: the tools the user picks per agent. Writing files and shell commands are not here: every agent
// has them (store.AlwaysTools); shell still goes through the command rules.
export const TOOLS = [
  { id: "packages", label: "Install packages (npm, composer, pip, go get)" },
  { id: "git", label: "Git: status, diff, commit, branch" },
  { id: "web", label: "Web search" },
];
