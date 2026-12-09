import { api, upload } from "./api.js";
import { el, toast } from "./ui.js";
import { sectionHead, settingRow, toggle } from "./app-settings.js";
import { droppedEntries } from "./appearance-settings.js";
import { importKind } from "./theme-logic.js";
import { ago } from "./library.js";
import { onPlacesChange, modKeyClashes } from "./mods.js";
import { permissionLabel, modSourceLabel } from "./mods-logic.js";
import { openInstallScreen, placesText } from "./mods-install.js";

// mods-settings.js: Settings > Mods. The "Load mods" switch, Install mod… (a zip, a folder's files, a GitHub
// address, or a folder / zip dropped on the section), Link a folder (dev), and one row per mod: what it is, where it
// comes from, what it asks for, on/off, its settings, an update, Export, Remove and the last error.
// After an install or an on/off change the server publishes "mods" and the loader (mods.js) reloads the mods by
// itself; this section only redraws its list (onPlacesChange, window focus, after its own actions).

export function modsSettings() {
  const root = el("section", { class: "section set-section mods-section" });
  const s = { list: null, load: true, failed: "", busy: false, canPick: false, open: new Map() }; // open: slug -> settings form

  async function load() {
    try {
      const r = await api("/api/mods");
      s.list = r.mods || [];
      s.load = r.load;
      s.failed = "";
    } catch (err) {
      s.failed = err.status === 503 ? "Mods are not available in this HobStack." : err.message;
    }
    for (const slug of [...s.open.keys()]) if (!(s.list || []).some((m) => m.slug === slug)) s.open.delete(slug);
    draw();
  }

  // ---------- install ----------

  // review: the install screen of a staged mod; Install posts its token
  function review(staged, installLabel) {
    openInstallScreen(staged, {
      installLabel,
      onInstall: async (token) => {
        const v = await api("/api/mods/install", { method: "POST", body: { token } });
        toast(staged.replaces ? `${v.name} updated` : `${v.name} installed`, "ok");
        await load();
      },
    });
  }

  // stageFiles: entries are { file, path }; a zip or a mod's folder (importKind with mod.json as the marker)
  async function stageFiles(entries) {
    if (!entries.length || s.busy) return;
    const { kind, error } = importKind(entries.map((e) => e.path), "mod.json");
    if (!kind) { toast(error); return; }
    const form = new FormData();
    if (kind === "files") for (const e of entries) form.append("files", e.file, e.path); // the server reads the relative path
    else form.append("zip", entries[0].file, entries[0].file.name);
    await busyWhile(async () => review(await upload("/api/mods", form)));
  }

  async function stageURL() {
    const url = urlInput.value.trim();
    if (!url) { urlInput.focus(); return; }
    await busyWhile(async () => {
      review(await api("/api/mods", { method: "POST", body: { url } }));
      urlInput.value = "";
    });
  }

  async function linkFolder(path) {
    path = (path || "").trim();
    if (!path) { linkInput.focus(); return; }
    await busyWhile(async () => {
      const v = await api("/api/mods/link", { method: "POST", body: { path } });
      linkInput.value = "";
      toast(`${v.name} linked: it reloads when its files change`, "ok");
      await load();
    });
  }

  async function pickAndLink() {
    let r;
    try { r = await api("/api/pick-folder", { method: "POST" }); } catch (err) { toast(err.message); return; }
    if (r?.path) await linkFolder(r.path); // null = the user gave up
  }

  // busyWhile: one action at a time; its error becomes a toast
  async function busyWhile(fn) {
    if (s.busy) return;
    s.busy = true;
    draw();
    try { await fn(); } catch (err) { toast(err.message); }
    s.busy = false;
    draw();
  }

  // the hidden input behind "Install mod…": a .zip or the files of a mod's folder (a whole folder comes in by drop)
  const picker = el("input", { type: "file", multiple: true, hidden: true, "data-import": "mod",
    onchange: (e) => {
      const files = [...e.target.files];
      e.target.value = "";
      stageFiles(files.map((file) => ({ file, path: file.name })));
    } });
  const urlInput = el("input", { type: "text", class: "mods-url", placeholder: "owner/repo/folder or a github.com link",
    autocomplete: "off", spellcheck: "false", "aria-label": "GitHub address of a mod",
    onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); stageURL(); } } });
  const linkInput = el("input", { type: "text", class: "mods-url", placeholder: "/path/to/my-mod",
    autocomplete: "off", spellcheck: "false", "aria-label": "Folder of a mod",
    onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); linkFolder(linkInput.value); } } });

  // drag and drop anywhere on the section: a mod's folder or its zip (like themes in Appearance)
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
      await stageFiles(await droppedEntries(e.dataTransfer, "mod"));
    } catch (err) {
      toast(err.message);
    }
  });

  // ---------- one mod ----------

  async function setEnabled(m, on) {
    try {
      await api(`/api/mods/${encodeURIComponent(m.slug)}`, { method: "PUT", body: { enabled: on } });
    } catch (err) {
      toast(err.message);
    }
    await load();
  }

  async function update(m, btn) {
    btn.disabled = true;
    try {
      const staged = await api(`/api/mods/${encodeURIComponent(m.slug)}/update/prepare`, { method: "POST" });
      review(staged, "Update");
    } catch (err) {
      toast(err.message);
    }
    btn.disabled = false;
  }

  async function checkUpdate(m, btn) {
    btn.disabled = true;
    try {
      const v = await api(`/api/mods/${encodeURIComponent(m.slug)}/update/check`, { method: "POST" });
      if (!v.latestVersion) toast(`${m.name} is up to date`, "ok");
    } catch (err) {
      toast(err.message);
    }
    await load();
  }

  function remove(m) {
    removeDialog(m, async (keepData) => {
      try {
        await api(`/api/mods/${encodeURIComponent(m.slug)}${keepData ? "?keepData=1" : ""}`, { method: "DELETE" });
        toast(`${m.name} removed`, "ok");
      } catch (err) {
        toast(err.message);
      }
      await load();
    });
  }

  function toggleSettings(m) {
    if (s.open.has(m.slug)) s.open.delete(m.slug);
    else s.open.set(m.slug, settingsForm(m, () => { s.open.delete(m.slug); load(); }));
    draw();
  }

  function modRow(m) {
    const clashes = modKeyClashes().filter((c) => c.slug === m.slug);
    const off = !s.load || !m.enabled;
    const github = m.source === "github" && m.repo;
    const btn = (label, onclick, attrs = {}) => el("button", { type: "button", class: "btn small", onclick, ...attrs }, label);
    const actions = [
      m.settings?.length ? btn("Settings", () => toggleSettings(m), { "aria-expanded": String(s.open.has(m.slug)) }) : null,
      m.latestVersion ? el("button", { type: "button", class: "btn small primary", onclick: (e) => update(m, e.currentTarget) },
        `Update available · v${m.latestVersion}`) : null,
      github && !m.latestVersion ? btn("Check for update", (e) => checkUpdate(m, e.currentTarget)) : null,
      m.missing ? null : el("a", { class: "btn small", href: `/api/mods/${encodeURIComponent(m.slug)}/export`, download: `${m.slug}.zip` }, "Export"),
      btn("Remove", () => remove(m)),
    ];
    const err = m.lastError;
    return el("div", { class: "mod-row" + (off ? " off" : ""), "data-slug": m.slug },
      preview(m),
      el("div", { class: "mod-row-main" },
        el("div", { class: "mod-row-title" },
          el("strong", {}, m.name || m.slug),
          m.version ? el("span", { class: "muted" }, "v" + m.version) : null,
          m.author ? el("span", { class: "muted" }, "by " + m.author) : null,
          m.linked ? el("span", { class: "mcp-badge" }, "linked") : null),
        el("span", { class: "hint" }, modSourceLabel(m, m.madeBy?.agentName || ""),
          m.places?.length ? ` · adds ${placesText(m.places)}` : null),
        m.description ? el("p", { class: "mod-row-desc" }, m.description) : null,
        m.permissions?.length ? el("div", { class: "mod-chips" },
          m.permissions.map((p) => el("span", { class: "mcp-badge", title: permissionLabel(p, m) }, permissionLabel(p, m)))) : null,
        m.missing ? el("p", { class: "mod-row-error" }, m.missing) : null,
        err ? el("div", { class: "mod-row-error" },
          el("strong", {}, "Last error"), err.at ? el("span", { class: "muted" }, ` · Seen ${ago(err.at)}`) : null,
          el("pre", {}, err.message)) : null,
        clashes.map((c) => el("p", { class: "hint mod-row-warn" }, `Its shortcut ${c.spec} is taken by HobStack, so it does not run.`)),
        el("div", { class: "mod-row-actions" }, actions),
        s.open.get(m.slug) || null),
      el("div", { class: "mod-row-switch" },
        toggle(m.enabled, `${m.name} enabled`, (on) => setEnabled(m, on), !!m.missing)));
  }

  // ---------- drawing ----------

  function draw() {
    if (s.failed) {
      root.replaceChildren(...sectionHead("Mods"), el("p", { class: "hint" }, s.failed));
      return;
    }
    const list = s.list;
    root.replaceChildren(
      ...sectionHead("Mods", "Mods add features to HobStack: tabs, commands, cards, pages. A mod is a folder of JavaScript that runs in this page."),
      el("div", { class: "set-group" },
        settingRow("Load mods", "Off = no mod runs, in every window. To skip them for one page load, open it with ?mods=off.",
          toggle(s.load, "Load mods", async (on) => {
            try { s.load = (await api("/api/mods", { method: "PUT", body: { load: on } })).load; } catch (err) { toast(err.message); }
            draw();
          }))),
      el("h3", { class: "set-sub" }, "Add a mod"),
      el("div", { class: "set-group" },
        settingRow("Install mod…", "A .zip or the files of a mod's folder (with mod.json), or drop a mod folder or .zip here.",
          el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: () => picker.click() }, "Choose files…")),
        settingRow("From GitHub", "The mod's folder in a public repo, pinned to the folder's last commit.",
          el("div", { class: "set-inline" }, urlInput,
            el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: stageURL }, "Fetch"))),
        settingRow("Link a folder (dev)", "For writing a mod: it runs from its folder and reloads when a file changes.",
          s.canPick
            ? el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: pickAndLink }, "Choose folder…")
            : el("div", { class: "set-inline" }, linkInput,
              el("button", { type: "button", class: "btn small", disabled: s.busy, onclick: () => linkFolder(linkInput.value) }, "Link")))),
      picker,
      el("h3", { class: "set-sub" }, list?.length ? `Installed · ${list.length}` : "Installed"),
      list == null ? el("p", { class: "hint" }, "Loading…")
        : list.length ? el("div", { class: "set-group mod-list" }, list.map(modRow))
          : el("p", { class: "hint" }, "No mods yet. Install one above, or ask an agent to make one."));
  }

  // the list follows the loader (a mod loaded, failed or was turned off elsewhere) and the window's focus;
  // both stop once the section is gone
  let timer = 0;
  const refresh = () => {
    if (!root.isConnected) { stop(); return; }
    clearTimeout(timer);
    timer = setTimeout(load, 300);
  };
  const offPlaces = onPlacesChange(refresh);
  const onFocus = () => refresh();
  window.addEventListener("focus", onFocus);
  function stop() { offPlaces(); window.removeEventListener("focus", onFocus); clearTimeout(timer); }

  api("/api/info").then((i) => { s.canPick = !!i.canPickFolder; draw(); }).catch(() => {});
  draw();
  load();
  return root;
}

// preview: the mod's picture (only an enabled mod's files are served), else its initial
function preview(m) {
  const initial = el("span", { class: "mod-preview mod-initial", "aria-hidden": "true" }, (m.name || m.slug || "?").slice(0, 1).toUpperCase());
  if (!m.preview || !m.enabled || m.missing) return initial;
  const img = el("img", { class: "mod-preview", alt: "", src: `/mods/${encodeURIComponent(m.slug)}/${encodeURIComponent(m.rev)}/${m.preview.split("/").map(encodeURIComponent).join("/")}` });
  img.addEventListener("error", () => img.replaceWith(initial), { once: true });
  return img;
}

// settingsForm: one row per declared setting. A secret is a password field: empty keeps the saved one ("Saved"),
// Clear forgets it at once. Save sends only the values the user can see.
function settingsForm(m, onSaved) {
  const box = el("div", { class: "mod-settings" }, el("p", { class: "hint" }, "Loading…"));
  const inputs = [];
  (async () => {
    let values = {};
    try { values = (await api(`/api/mods/${encodeURIComponent(m.slug)}/settings`)).values || {}; }
    catch (err) { box.replaceChildren(el("p", { class: "hint" }, err.message)); return; }
    const rows = m.settings.map((st) => {
      const v = values[st.key];
      const id = `mod-set-${m.slug}-${st.key}`;
      let input;
      let extra = null;
      switch (st.type) {
        case "bool":
          input = el("input", { type: "checkbox", id, checked: v ?? st.default ?? false });
          break;
        case "select":
          input = el("select", { id, value: v ?? st.default ?? "" },
            (v == null && st.default == null) ? el("option", { value: "" }, "—") : null,
            st.options.map((o) => el("option", { value: o }, o)));
          break;
        case "number":
          input = el("input", { type: "number", id, value: v ?? st.default ?? "" });
          break;
        case "secret":
          input = el("input", { type: "password", id, autocomplete: "off", spellcheck: "false", placeholder: v?.set ? "Saved" : "" });
          if (v?.set) {
            extra = el("button", { type: "button", class: "btn small ghost", onclick: async (e) => {
              e.currentTarget.disabled = true;
              try {
                await api(`/api/mods/${encodeURIComponent(m.slug)}/settings`, { method: "PUT", body: { values: { [st.key]: null } } });
                toast(`${st.label} cleared`, "ok");
                onSaved();
              } catch (err) { toast(err.message); e.currentTarget.disabled = false; }
            } }, "Clear");
          }
          break;
        default:
          input = el("input", { type: "text", id, value: v ?? st.default ?? "", spellcheck: "false" });
      }
      inputs.push({ st, input });
      return el("div", { class: "mod-set-row" },
        el("label", { for: id }, st.label || st.key, st.type === "secret" && v?.set ? el("span", { class: "mcp-badge" }, "set") : null),
        el("div", { class: "set-inline" }, input, extra));
    });
    const save = el("button", { type: "button", class: "btn small primary", onclick: async () => {
      const out = {};
      for (const { st, input } of inputs) {
        if (st.type === "bool") out[st.key] = input.checked;
        else if (st.type === "number") out[st.key] = input.value === "" ? null : Number(input.value);
        else if (st.type === "secret") { if (input.value) out[st.key] = input.value; } // empty keeps the saved secret
        else if (st.type === "select") out[st.key] = input.value === "" ? null : input.value;
        else out[st.key] = input.value;
      }
      save.disabled = true;
      try {
        await api(`/api/mods/${encodeURIComponent(m.slug)}/settings`, { method: "PUT", body: { values: out } });
        toast(`${m.name}: settings saved`, "ok");
        onSaved();
      } catch (err) { toast(err.message); save.disabled = false; }
    } }, "Save");
    box.replaceChildren(...rows, el("div", { class: "mod-row-actions" }, save));
  })();
  return box;
}

// removeDialog: "Keep this mod's data?" with Keep data / Delete everything / Cancel; onPick(keepData)
function removeDialog(m, onPick) {
  const onKey = (e) => { if (e.key === "Escape") close(); };
  const close = () => { overlay.remove(); document.removeEventListener("keydown", onKey); };
  const pick = (keep) => { close(); onPick(keep); };
  const keep = el("button", { type: "button", class: "btn primary", onclick: () => pick(true) }, "Keep data");
  const box = el("div", { class: "modal lib-form mcp-dialog mods-remove", role: "dialog", "aria-modal": "true", "aria-label": `Remove ${m.name}` },
    el("div", { class: "lib-form-body" },
      el("h2", {}, `Remove ${m.name}`),
      el("p", {}, "Keep this mod's data?"),
      el("p", { class: "hint" }, "Kept, its settings and saved data come back if you install it again.")),
    el("div", { class: "lib-form-foot" },
      el("button", { type: "button", class: "btn ghost", onclick: close }, "Cancel"),
      el("span", { class: "grow" }),
      el("button", { type: "button", class: "btn danger", onclick: () => pick(false) }, "Delete everything"),
      keep));
  const overlay = el("div", { class: "modal-overlay", onclick: (e) => { if (e.target === overlay) close(); } }, box);
  document.addEventListener("keydown", onKey);
  document.body.append(overlay);
  keep.focus();
}
