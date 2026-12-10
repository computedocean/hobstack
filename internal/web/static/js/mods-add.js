import { api, upload } from "./api.js";
import { el, toast } from "./ui.js";
import { droppedEntries } from "./appearance-settings.js";
import { importKind } from "./theme-logic.js";
import { openInstallScreen } from "./mods-install.js";

// mods-add.js: adding a mod, on the Gallery's Mods tab: from GitHub (a folder of a public repo, pinned to its
// last commit), a .zip or the files of a mod's folder, a folder or zip dropped on the tab, or a linked folder (dev).
// Every path except the linked folder goes through the install screen (mods-install.js) before anything runs.

// reviewMod: the install screen of a staged mod; Install posts its token. Shared with Settings > Mods (updates).
export function reviewMod(staged, installLabel, onDone) {
  openInstallScreen(staged, {
    installLabel,
    onInstall: async (token) => {
      const v = await api("/api/mods/install", { method: "POST", body: { token } });
      toast(staged.replaces ? `${v.name} updated` : `${v.name} installed`, "ok");
      await onDone?.();
    },
  });
}

// modInstallBar: the "Add a mod" bar. canPick: the server can open a folder picker (POST /api/pick-folder).
// dropZone: the element that takes a dropped mod folder or .zip. onDone: after an install or a link.
export function modInstallBar({ canPick, dropZone, onDone }) {
  let busy = false;
  const buttons = [];
  const setBusy = (on) => { busy = on; for (const b of buttons) b.disabled = on; };
  const button = (label, onclick) => { const b = el("button", { type: "button", class: "btn", onclick }, label); buttons.push(b); return b; };

  // busyWhile: one action at a time; its error becomes a toast
  async function busyWhile(fn) {
    if (busy) return;
    setBusy(true);
    try { await fn(); } catch (err) { toast(err.message); }
    setBusy(false);
  }

  // stageFiles: entries are { file, path }; a zip or a mod's folder (importKind with mod.json as the marker)
  async function stageFiles(entries) {
    if (!entries.length || busy) return;
    const { kind, error } = importKind(entries.map((e) => e.path), "mod.json");
    if (!kind) { toast(error); return; }
    const form = new FormData();
    if (kind === "files") for (const e of entries) form.append("files", e.file, e.path); // the server reads the relative path
    else form.append("zip", entries[0].file, entries[0].file.name);
    await busyWhile(async () => reviewMod(await upload("/api/mods", form), undefined, onDone));
  }

  const url = el("input", { type: "text", class: "gal-url", placeholder: "owner/repo/folder or a github.com link",
    autocomplete: "off", spellcheck: "false", "aria-label": "GitHub address of a mod",
    onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); stageURL(); } } });
  async function stageURL() {
    const link = url.value.trim();
    if (!link) { url.focus(); return; }
    await busyWhile(async () => {
      reviewMod(await api("/api/mods", { method: "POST", body: { url: link } }), undefined, onDone);
      url.value = "";
    });
  }

  // the hidden input behind "Choose files…": a .zip or the files of a mod's folder (a whole folder comes in by drop)
  const picker = el("input", { type: "file", multiple: true, hidden: true, "data-import": "mod",
    onchange: (e) => {
      const files = [...e.target.files];
      e.target.value = "";
      stageFiles(files.map((file) => ({ file, path: file.name })));
    } });

  async function linkFolder(path) {
    path = (path || "").trim();
    if (!path) return;
    await busyWhile(async () => {
      const v = await api("/api/mods/link", { method: "POST", body: { path } });
      toast(`${v.name} linked: it reloads when its files change`, "ok");
      await onDone?.();
    });
  }
  let linkPart;
  if (canPick) {
    linkPart = button("Link a folder (dev)…", async () => {
      let r;
      try { r = await api("/api/pick-folder", { method: "POST" }); } catch (err) { toast(err.message); return; }
      if (r?.path) await linkFolder(r.path); // null = the user gave up
    });
    linkPart.title = "For writing a mod: it runs from its folder and reloads when a file changes";
  } else {
    const path = el("input", { type: "text", class: "gal-url", placeholder: "/path/to/my-mod (dev link)", autocomplete: "off",
      spellcheck: "false", "aria-label": "Folder of a mod to link",
      onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); linkFolder(path.value).then(() => { path.value = ""; }); } } });
    linkPart = el("span", { class: "gal-install-part" }, path,
      button("Link", () => { if (path.value.trim()) linkFolder(path.value).then(() => { path.value = ""; }); else path.focus(); }));
  }

  // drag and drop on the zone: a mod's folder or its zip (like themes in Appearance)
  if (dropZone) {
    let depth = 0;
    const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
    dropZone.addEventListener("dragenter", (e) => { if (!hasFiles(e)) return; e.preventDefault(); depth++; dropZone.classList.add("ap-dropping"); });
    dropZone.addEventListener("dragover", (e) => { if (!hasFiles(e)) return; e.preventDefault(); e.dataTransfer.dropEffect = busy ? "none" : "copy"; });
    dropZone.addEventListener("dragleave", (e) => {
      if (!hasFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (!depth) dropZone.classList.remove("ap-dropping");
    });
    dropZone.addEventListener("drop", async (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth = 0;
      dropZone.classList.remove("ap-dropping");
      if (busy) return;
      try { await stageFiles(await droppedEntries(e.dataTransfer, "mod")); } catch (err) { toast(err.message); }
    });
  }

  return el("div", { class: "gal-install" },
    el("span", { class: "gal-install-part grow" }, url, button("Install from GitHub", stageURL)),
    el("span", { class: "gal-or", "aria-hidden": "true" }, "or"),
    button("Choose a .zip or files…", () => picker.click()),
    el("span", { class: "gal-or", "aria-hidden": "true" }, "or"),
    linkPart,
    picker);
}
