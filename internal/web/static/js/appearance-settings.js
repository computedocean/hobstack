import { api, upload } from "./api.js";
import { el, svg, toast } from "./ui.js";
import { sectionHead } from "./app-settings.js";
import { loadAppearance, setAppearance, defaultForced } from "./theme.js";
import { ZONES, themeSlug, themeJSONPath, importKind } from "./theme-logic.js";

// appearance-settings.js: Settings > Appearance. The theme (cards: pick, import, export, remove), the layout of
// each zone. A layout choice is an override over the active theme ("From
// theme" = no override). Everything is saved on the server at once (setAppearance) and applied live; there is
// no Save button. The server checks every theme (internal/themes); here we only read the incoming theme's name
// to ask before an import replaces a theme with the same name.

// the zones as the user sees them: title, explanation, the label of each variant
const ZONE_TEXT = {
  nav: ["Navigation", "Where the main menu and the project sections sit. In a window narrower than 1100 px it goes back to the top bar.",
    { top: "Top bar", side: "Sidebar", rail: "Rail" }],
  board: ["Board", "How a project's tasks are laid out.", { columns: "Columns", list: "List", grid: "Grid" }],
  chat: ["Chat", "Where an agent's chat opens. In a window narrower than 1100 px it is a drawer.",
    { drawer: "Drawer", docked: "Docked", floating: "Floating" }],
  card: ["Task cards", "How much a card on the board shows.", { normal: "Normal", compact: "Compact", large: "Large" }],
  density: ["Density", "The spacing of the board, chat, tables and these settings.", { normal: "Normal", compact: "Compact", airy: "Airy" }],
  projects: ["Projects page", "How the list of projects is shown.", { table: "Table", cards: "Cards", list: "List" }],
  brand: ["Logo", "With the sidebar or the top bar, the name next to the logo (on the top bar only in a window at least 1280 px wide). The narrow rail always shows the logo alone.", { icon: "Logo", name: "Logo and name" }],
  menu: ["Main menu", "Where Projects, Library, Gallery and Settings sit when the navigation is a sidebar or a rail.", { top: "Top bar", side: "Bottom of the sidebar" }],
};

// the default palette (app.css :root), for the swatches of a theme that leaves a color out
const DEFAULT_COLORS = { "--bg": "#1b1f26", "--deep": "#14171c", "--card": "#2a3039", "--text": "#e6e9ee",
  "--amber": "#f2b544", "--teal": "#4fc3a1", "--purple": "#c79bf2" };
// the six swatches, drawn on the theme's --bg
const SWATCHES = ["--deep", "--card", "--text", "--amber", "--teal", "--purple"];
// a color we draw as a swatch: only plain color syntax (the value comes from an imported theme.json)
const COLOR = /^(#[0-9a-fA-F]{3,8}|(rgb|rgba|hsl|hsla|oklch|oklab)\([0-9a-zA-Z.,%/ +-]*\)|[a-zA-Z]+)$/;

// ---------- the schematics: one small drawing per variant (48 x 32, currentColor) ----------

function frame(...shapes) {
  return svg("svg", { viewBox: "0 0 48 32", width: "48", height: "32", class: "ap-schematic", "aria-hidden": "true" },
    svg("rect", { x: "0.75", y: "0.75", width: "46.5", height: "30.5", rx: "3", fill: "none", stroke: "currentColor", "stroke-opacity": ".45", "stroke-width": "1.5" }),
    ...shapes);
}
// box: a filled rectangle; o = its opacity
const box = (x, y, w, h, o = 0.35, rx = 1.5) => svg("rect", { x, y, width: w, height: h, rx, fill: "currentColor", "fill-opacity": o });

const SCHEMATICS = {
  nav: {
    top: () => frame(box(2, 2, 44, 5, 0.6), box(5, 11, 38, 3), box(5, 17, 30, 3), box(5, 23, 34, 3)),
    side: () => frame(box(2, 2, 11, 28, 0.6), box(16, 6, 27, 3), box(16, 12, 22, 3), box(16, 18, 25, 3)),
    rail: () => frame(box(2, 2, 5, 28, 0.6), box(10, 6, 33, 3), box(10, 12, 28, 3), box(10, 18, 31, 3)),
  },
  board: {
    columns: () => frame(box(4, 4, 8, 24), box(14.5, 4, 8, 18), box(25, 4, 8, 22), box(35.5, 4, 8, 14)),
    list: () => frame(box(4, 4, 40, 4), box(4, 10.5, 40, 4), box(4, 17, 40, 4), box(4, 23.5, 40, 4)),
    grid: () => frame(box(4, 4, 12, 11), box(18, 4, 12, 11), box(32, 4, 12, 11), box(4, 17, 12, 11), box(18, 17, 12, 11)),
  },
  chat: {
    drawer: () => frame(box(5, 6, 20, 3, 0.25), box(5, 12, 16, 3, 0.25), box(30, 2, 16, 28, 0.6, 1)),
    docked: () => frame(box(4, 6, 22, 3), box(4, 12, 18, 3), svg("line", { x1: "30", y1: "2", x2: "30", y2: "30", stroke: "currentColor", "stroke-opacity": ".45" }),
      box(33, 5, 11, 3), box(33, 11, 9, 3)),
    floating: () => frame(box(5, 6, 34, 3, 0.25), box(5, 12, 28, 3, 0.25), box(29, 16, 15, 12, 0.6, 2.5)),
  },
  card: {
    normal: () => frame(box(8, 5, 32, 22, 0.25, 2.5), box(12, 9, 20, 3, 0.6), box(12, 15, 24, 2), box(12, 20, 14, 2)),
    compact: () => frame(box(6, 6, 36, 7, 0.25, 2), box(9, 8.5, 22, 2, 0.6), box(6, 17, 36, 7, 0.25, 2), box(9, 19.5, 18, 2, 0.6)),
    large: () => frame(box(6, 3, 36, 26, 0.25, 2.5), box(9, 6, 30, 9, 0.45), box(9, 18, 22, 3, 0.6), box(9, 23, 26, 2)),
  },
  density: {
    normal: () => frame(box(6, 6, 36, 4), box(6, 14, 36, 4), box(6, 22, 36, 4)),
    compact: () => frame(box(6, 4, 36, 3), box(6, 9.5, 36, 3), box(6, 15, 36, 3), box(6, 20.5, 36, 3), box(6, 26, 36, 3)),
    airy: () => frame(box(9, 7, 30, 5), box(9, 20, 30, 5)),
  },
  projects: {
    table: () => frame(box(4, 4, 40, 3, 0.6), box(4, 10, 40, 2), box(4, 15, 40, 2), box(4, 20, 40, 2), box(4, 25, 40, 2),
      box(20, 9, 1, 18, 0.5, 0), box(33, 9, 1, 18, 0.5, 0)),
    cards: () => frame(box(4, 4, 12, 11), box(18, 4, 12, 11), box(32, 4, 12, 11), box(4, 17, 12, 11), box(18, 17, 12, 11), box(32, 17, 12, 11)),
    list: () => frame(box(4, 4, 40, 5, 0.35, 2.5), box(4, 11, 40, 5, 0.35, 2.5), box(4, 18, 40, 5, 0.35, 2.5), box(4, 25, 40, 4, 0.35, 2)),
  },
  brand: {
    icon: () => frame(box(2, 2, 11, 28, 0.6), box(4.5, 5, 6, 6, 0.9, 3), box(16, 6, 27, 3), box(16, 12, 22, 3)),
    name: () => frame(box(2, 2, 11, 28, 0.6), box(4, 5, 3.5, 3.5, 0.9, 1.75), box(8.5, 5.5, 3.5, 2, 0.9, 1), box(16, 6, 27, 3), box(16, 12, 22, 3)),
  },
  menu: {
    top: () => frame(box(2, 2, 44, 5, 0.6), box(26, 3.5, 4, 2, 0.9, 1), box(32, 3.5, 4, 2, 0.9, 1), box(38, 3.5, 6, 2, 0.9, 1), box(5, 11, 38, 3), box(5, 17, 30, 3)),
    side: () => frame(box(2, 2, 11, 28, 0.6), box(3.5, 20, 8, 2, 0.9, 1), box(3.5, 24, 8, 2, 0.9, 1), box(16, 6, 27, 3), box(16, 12, 22, 3)),
  },
};

// ---------- the section ----------

// appearanceSettings: Settings > Appearance
export function appearanceSettings() {
  const root = el("section", { class: "section set-section ap-section" });
  const s = { themes: null, state: null, busy: false, failed: "", tab: "theme" };

  async function load() {
    try {
      // loadAppearance also applies the state, so the page always shows what the section says (another window
      // may have changed it); with ?theme=default nothing is applied, so the state is only read
      const reading = defaultForced() ? api("/api/appearance") : loadAppearance().then((st) => st || api("/api/appearance"));
      const [themes, state] = await Promise.all([api("/api/themes"), reading]);
      s.themes = themes;
      s.state = state;
      s.failed = "";
    } catch (err) {
      s.failed = err.status === 503 ? "Appearance is not available in this HobStack." : err.message;
    }
    draw();
  }

  // save: one change, saved on the server and applied to the page
  async function save(patch) {
    if (s.busy) return;
    s.busy = true;
    draw();
    try {
      s.state = await setAppearance(patch);
    } catch (err) {
      toast(err.message);
    }
    s.busy = false;
    draw();
  }

  const overrides = () => ({ ...(s.state?.overrides || {}) });
  const activeSlug = () => s.state?.theme || "default";
  const activeManifest = () => s.state?.active?.manifest || {};

  function setZone(zone, value) {
    const o = overrides();
    if (value) o[zone] = value; else delete o[zone];
    save({ overrides: o });
  }

  // ---------- import ----------

  // incomingName: the name in the theme being imported, or "" when it cannot be read here (the server decides)
  async function incomingName(kind, entries) {
    try {
      let text = "";
      if (kind === "json") text = await entries[0].file.text();
      else if (kind === "files") {
        const p = themeJSONPath(entries.map((e) => e.path));
        const e = entries.find((x) => x.path === p);
        if (e) text = await e.file.text();
      } else text = await zipThemeJSON(entries[0].file);
      const name = JSON.parse(text || "null")?.name;
      return typeof name === "string" ? name : "";
    } catch {
      return "";
    }
  }

  // importTheme: entries are { file, path } (path relative to what was picked or dropped); importKind tells a zip,
  // a theme.json and a theme's folder apart, so the user never has to say which one it is
  async function importTheme(entries) {
    if (!entries.length || s.busy) return;
    const { kind, error } = importKind(entries.map((e) => e.path));
    if (!kind) { toast(error); return; }
    const name = await incomingName(kind, entries);
    const same = name && (s.themes || []).find((t) => !t.builtin && t.slug === themeSlug(name));
    if (same && !confirm(`Replace the theme "${same.manifest?.name || same.slug}" with the one you are importing?`)) return;
    const form = new FormData();
    if (kind === "files") for (const e of entries) form.append("files", e.file, e.path); // the server reads the relative path
    else form.append(kind, entries[0].file, entries[0].file.name);
    s.busy = true;
    draw();
    try {
      const t = await upload("/api/themes", form);
      s.tab = "theme"; // a drop on another tab still shows the imported theme
      toast(same ? `Theme "${t.manifest?.name || t.slug}" replaced` : `Theme "${t.manifest?.name || t.slug}" imported`, "ok");
      // load() below applies the appearance again: a replaced active theme comes with a new rev, so the open
      // page takes its new files at once
    } catch (err) {
      toast(err.message);
    }
    s.busy = false;
    await load();
  }

  // the one hidden file input behind "Import theme…": a .zip, a theme.json or the files of a theme's folder
  // (a picker chooses either files or folders, never both: a whole folder comes in by drag and drop)
  const picker = el("input", { type: "file", multiple: true, hidden: true, "data-import": "theme",
    onchange: (e) => {
      const files = [...e.target.files];
      e.target.value = "";
      importTheme(files.map((file) => ({ file, path: file.name })));
    } });

  // importURL: a theme folder on GitHub (owner/repo/folder or a github.com link), fetched and imported by the server.
  // The folder's last segment is usually the theme's slug, so a theme of that name is asked about before it is replaced.
  async function importURL() {
    const url = ghInput.value.trim();
    if (!url) { ghInput.focus(); return; }
    if (s.busy) return;
    const last = url.replace(/[?#].*$/, "").replace(/\/+$/, "").split("/").pop() || "";
    const same = (s.themes || []).find((t) => !t.builtin && t.slug === themeSlug(last));
    if (same && !confirm(`Replace the theme "${same.manifest?.name || same.slug}" with the one from GitHub?`)) return;
    s.busy = true;
    draw();
    try {
      const t = await api("/api/themes", { method: "POST", body: { url } });
      ghInput.value = "";
      s.tab = "theme";
      toast(same ? `Theme "${t.manifest?.name || t.slug}" replaced` : `Theme "${t.manifest?.name || t.slug}" imported`, "ok");
    } catch (err) {
      toast(err.message);
    }
    s.busy = false;
    await load();
  }
  const ghInput = el("input", { type: "text", class: "ap-gh-url", placeholder: "owner/repo/folder or github.com link",
    autocomplete: "off", spellcheck: "false", "aria-label": "GitHub address of a theme",
    onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); importURL(); } } });

  function importButton() {
    return el("div", { class: "ap-import" },
      el("span", { class: "hint" }, "A .zip, a theme.json, or drop a theme folder here"),
      el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: () => picker.click() }, "Import theme…"),
      el("span", { class: "ap-gh" }, ghInput,
        el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: importURL }, "From GitHub")));
  }

  // drag and drop anywhere on the section: a theme's folder, its zip or a theme.json
  let dragDepth = 0;
  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
  root.addEventListener("dragenter", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dragDepth++;
    root.classList.add("ap-dropping");
  });
  root.addEventListener("dragover", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = s.busy ? "none" : "copy";
  });
  root.addEventListener("dragleave", (e) => {
    if (!hasFiles(e)) return;
    dragDepth = Math.max(0, dragDepth - 1);
    if (!dragDepth) root.classList.remove("ap-dropping");
  });
  root.addEventListener("drop", async (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dragDepth = 0;
    root.classList.remove("ap-dropping");
    if (s.busy) return;
    try {
      await importTheme(await droppedEntries(e.dataTransfer));
    } catch (err) {
      toast(err.message);
    }
  });

  async function remove(t) {
    const name = t.manifest?.name || t.slug;
    const active = t.slug === activeSlug();
    if (!confirm(`Remove the theme "${name}"?${active ? " HobStack goes back to the Default theme." : ""}`)) return;
    try {
      await api(`/api/themes/${encodeURIComponent(t.slug)}`, { method: "DELETE" });
      toast(`Theme "${name}" removed`, "ok"); // load() applies the Default look when it was the active one
    } catch (err) {
      toast(err.message);
    }
    await load();
  }

  // ---------- drawing ----------

  function swatches(t) {
    const vars = t.manifest?.vars || {};
    const color = (k) => (typeof vars[k] === "string" && COLOR.test(vars[k].trim()) ? vars[k].trim() : DEFAULT_COLORS[k]);
    // through the style property (CSSOM): a value that is not a color is simply ignored
    const paint = (node, k) => { node.style.backgroundColor = color(k); return node; };
    return paint(el("div", { class: "ap-swatches", "aria-hidden": "true" },
      SWATCHES.map((k) => paint(el("span", { class: "ap-swatch" }), k))), "--bg");
  }

  function themeCard(t) {
    const m = t.manifest || {};
    const on = t.slug === activeSlug();
    const preview = t.previewUrl
      ? el("img", { class: "ap-preview", src: `${t.previewUrl}?v=${encodeURIComponent(t.rev || "")}`, alt: "", loading: "lazy" })
      : swatches(t);
    return el("div", { class: "ap-theme" + (on ? " on" : ""), "data-slug": t.slug },
      el("button", { type: "button", class: "ap-theme-pick", "aria-pressed": String(on), disabled: s.busy,
        onclick: () => { if (!on) save({ theme: t.slug === "default" ? "" : t.slug }); } },
      preview,
      el("span", { class: "ap-theme-name" }, m.name || t.slug, on ? el("span", { class: "ap-current" }, "Current") : null),
      m.author ? el("span", { class: "hint ap-theme-author" }, `by ${m.author}`) : null,
      (t.builtin || t.customCss) ? el("span", { class: "ap-labels" },
        t.builtin ? el("span", { class: "ap-label" }, "Built-in") : null,
        t.customCss ? el("span", { class: "ap-label css" }, "Uses custom CSS") : null) : null),
      el("div", { class: "ap-theme-actions" },
        el("a", { class: "link-btn", href: `/api/themes/${encodeURIComponent(t.slug)}/export`, download: `${t.slug}.zip` }, "Export"),
        t.builtin ? null : el("button", { type: "button", class: "link-btn ap-remove", disabled: s.busy, onclick: () => remove(t) }, "Remove")));
  }

  // seg: a segmented control; options = [[value, label, schematic?]], value null = "From theme"
  function seg(label, current, options, onpick, cls = "") {
    return el("div", { class: "cmd-seg ap-seg " + cls, role: "group", "aria-label": label },
      options.map(([value, text, pic]) => {
        const on = current === value;
        return el("button", { type: "button", class: "seg-btn" + (on ? " active" : "") + (pic ? " ap-opt" : ""), "aria-pressed": String(on),
          disabled: s.busy, onclick: () => { if (!on) onpick(value); } }, pic || null, el("span", {}, text));
      }));
  }

  function zoneRow(zone) {
    const [title, hint, names] = ZONE_TEXT[zone];
    const fromTheme = ZONES[zone].includes(activeManifest().layout?.[zone]) ? activeManifest().layout[zone] : ZONES[zone][0];
    const current = ZONES[zone].includes(s.state?.overrides?.[zone]) ? s.state.overrides[zone] : null;
    const options = [[null, `From theme (${names[fromTheme].toLowerCase()})`, SCHEMATICS[zone][fromTheme]()],
      ...ZONES[zone].map((v) => [v, names[v], SCHEMATICS[zone][v]()])];
    return el("div", { class: "set-row ap-zone", "data-zone": zone },
      el("div", { class: "set-text" }, el("strong", {}, title), el("span", { class: "hint" }, hint)),
      seg(title, current, options, (v) => setZone(zone, v), "ap-tiles"));
  }

  function hasOverrides() {
    const o = s.state?.overrides || {};
    return Object.keys(ZONES).some((z) => o[z]);
  }

  // the page's tabs: Theme | Layout (the choice stays while the section is open)
  const TABS = [["theme", "Theme"], ["layout", "Layout"]];
  function tabBar() {
    return el("div", { class: "modal-tabs ap-tabs", role: "tablist" }, TABS.map(([k, label]) => el("button", {
      type: "button", class: "tab", role: "tab", "aria-selected": k === s.tab ? "true" : "false",
      onclick: () => { s.tab = k; draw(); },
    }, label)));
  }

  function resetButton() {
    return el("button", { type: "button", class: "btn small ghost", disabled: s.busy || !hasOverrides(),
      title: "Clears your layout choices; the theme's own apply",
      onclick: () => save({ overrides: {} }) }, "Reset to theme");
  }

  function draw() {
    const head = sectionHead("Appearance", "The theme and the layout of HobStack, the same in the app window and in the browser. Changes apply at once.");
    if (!s.themes || !s.state) {
      root.replaceChildren(...head.filter(Boolean), el("p", { class: "hint" }, s.failed || "Loading…"));
      return;
    }
    root.replaceChildren(...head.filter(Boolean),
      ...(defaultForced() ? [el("p", { class: "ap-forced" },
        "Default is forced by ?theme=default in the address. Your choice is saved and shows after you remove it.")] : []),
      tabBar(),
      ...(s.tab === "layout" ? [
        el("div", { class: "ap-head" }, el("p", { class: "hint" }, "Where the parts of HobStack sit. \"From theme\" follows the theme."), resetButton()),
        el("div", { class: "set-group" }, Object.keys(ZONES).map(zoneRow)),
      ] : [
        el("div", { class: "ap-head" }, el("span"), importButton()),
        el("div", { class: "ap-themes" }, s.themes.map(themeCard)),
      ]),
      picker);
  }

  // another window may have changed the appearance: read it again when this one comes back
  function onFocus() {
    if (!root.isConnected) { window.removeEventListener("focus", onFocus); return; }
    if (!s.busy) load();
  }
  window.addEventListener("focus", onFocus);

  draw();
  load();
  return root;
}

// at most this many files are read from a drop (a theme has at most 50, a mod 200; this stops a big folder dropped
// by mistake)
const MAX_DROPPED = 200;

// droppedEntries: the files of a drop as { file, path }, folders walked (the paths start with the folder's name).
// Hidden entries (.git, .DS_Store) and __MACOSX are skipped, as the server skips them. Shared with Gallery > Mods (mods-add.js)
// (what = "mod" names it in the error).
export async function droppedEntries(dt, what = "theme") {
  // the entries must be taken before the first await: the drop's data is gone once the event is over
  const roots = [...(dt.items || [])].filter((i) => i.kind === "file").map((i) => i.webkitGetAsEntry?.()).filter(Boolean);
  if (!roots.length) return [...(dt.files || [])].map((file) => ({ file, path: file.name }));
  const out = [];
  async function walk(entry, prefix) {
    if (entry.name.startsWith(".") || entry.name === "__MACOSX") return;
    if (entry.isFile) {
      if (out.length >= MAX_DROPPED) throw new Error(`That folder has too many files to be a ${what}.`);
      out.push({ file: await new Promise((res, rej) => entry.file(res, rej)), path: prefix + entry.name });
      return;
    }
    if (!entry.isDirectory) return;
    const reader = entry.createReader();
    for (;;) { // readEntries gives a folder in batches, then an empty one
      const batch = await new Promise((res, rej) => reader.readEntries(res, rej));
      if (!batch.length) break;
      for (const child of batch) await walk(child, prefix + entry.name + "/");
    }
  }
  for (const r of roots) await walk(r, "");
  return out;
}

// zipThemeJSON: the text of theme.json in a zip (at the top or in its one folder), read in the browser only to
// ask before replacing a theme; anything unusual returns "" (the server reads the zip for real)
async function zipThemeJSON(file) {
  if (file.size > 12 << 20 || typeof DecompressionStream === "undefined") return "";
  const buf = new Uint8Array(await file.arrayBuffer());
  const dv = new DataView(buf.buffer);
  // the end of central directory record: signature 0x06054b50, within the last 64 KB + 22 bytes
  let eocd = -1;
  for (let i = buf.length - 22; i >= Math.max(0, buf.length - 65557); i--) {
    if (dv.getUint32(i, true) === 0x06054b50) { eocd = i; break; }
  }
  if (eocd < 0) return "";
  const count = dv.getUint16(eocd + 10, true);
  let p = dv.getUint32(eocd + 16, true);
  const entries = [];
  const dec = new TextDecoder();
  for (let n = 0; n < count && p + 46 <= buf.length; n++) {
    if (dv.getUint32(p, true) !== 0x02014b50) return "";
    const nameLen = dv.getUint16(p + 28, true);
    const extraLen = dv.getUint16(p + 30, true);
    const commentLen = dv.getUint16(p + 32, true);
    entries.push({
      name: dec.decode(buf.subarray(p + 46, p + 46 + nameLen)),
      method: dv.getUint16(p + 10, true),
      size: dv.getUint32(p + 20, true),
      local: dv.getUint32(p + 42, true),
    });
    p += 46 + nameLen + extraLen + commentLen;
  }
  const files = entries.filter((e) => !e.name.endsWith("/") && !e.name.startsWith("__MACOSX/"));
  const want = themeJSONPath(files.map((e) => e.name));
  const e = files.find((x) => x.name === want);
  if (!e || e.local + 30 > buf.length || dv.getUint32(e.local, true) !== 0x04034b50) return "";
  const start = e.local + 30 + dv.getUint16(e.local + 26, true) + dv.getUint16(e.local + 28, true);
  const data = buf.subarray(start, start + e.size);
  if (e.method === 0) return dec.decode(data);
  if (e.method !== 8) return "";
  const stream = new Blob([data]).stream().pipeThrough(new DecompressionStream("deflate-raw"));
  return await new Response(stream).text();
}
