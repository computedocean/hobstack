import { api } from "./api.js";
import { el, toast, avatar, kindOf } from "./ui.js";
import { highlightInto, languageFor } from "./highlight.js";
import { renderDoc } from "./md-doc.js";
import { diffList, sizeText, plural } from "./skill-source.js";
import { permissionLabel, modSourceLabel, modDiffForView } from "./mods-logic.js";

// mods-install.js: the install screen of a mod (a modal), used by every install path: Settings > Mods (zip, folder,
// GitHub URL, an update) and an agent's propose_mod request in Needs you. It shows what the mod is, where it comes
// from, what it asks for, its files (main.js open and colored) and its README; an update adds the diff of the files.
// Everything in it comes from outside (the mod's files): only through el() / textContent, highlight.js escapes the
// code itself and md-doc.js never turns the README's HTML into HTML.

// TRUST_LINE: said on every install screen (the permissions cannot be enforced against a mod that wants to cheat)
export const TRUST_LINE = "Mods run with your access to HobStack. Install only mods you trust.";

// the places, in words ("Adds a project tab, commands")
const PLACES = {
  "project-tab": "a project tab", "task-tab": "a task tab", sidebar: "a sidebar block", command: "commands",
  key: "keyboard shortcuts", link: "link handlers", needs: "Needs you cards", page: "pages",
};
export const placesText = (places) => (places || []).map((p) => PLACES[p] || p).join(", ");

// openInstallScreen: staged is the server's stagedView ({token, manifest, source, repo, path, ref, files, mainJs,
// readme, replaces, diff}). onInstall(token) installs it (a promise; its error is shown in the window, which stays
// open); onCancel runs when the window closes without an install. agentName: the agent that made it (a request).
export function openInstallScreen(staged, { onInstall, onCancel, installLabel = "Install", agentName = "" } = {}) {
  const m = staged.manifest || {};
  const old = staged.replaces || null;
  const name = m.name || m.slug || "mod";
  const title = (old ? "Update " : "Install ") + name;
  let busy = false;
  let done = false;
  const err = el("p", { class: "mcp-dlg-error", role: "alert", hidden: true });
  const body = el("div", { class: "lib-form-body" });
  const foot = el("div", { class: "lib-form-foot" });

  const onKey = (e) => { if (e.key === "Escape") close(); };
  function close() {
    if (busy) return;
    overlay.remove();
    document.removeEventListener("keydown", onKey);
    if (!done) onCancel?.();
  }

  const perms = m.permissions || [];
  const meta = [m.version ? "v" + m.version : null, m.author ? "by " + m.author : null].filter(Boolean).join(" · ");
  body.append(...[
    el("h2", {}, title),
    meta ? el("p", { class: "hint mi-meta" }, meta) : null,
    m.description ? el("p", { class: "mi-desc" }, m.description) : null,
    el("p", { class: "skill-src-line" }, el("span", { class: "muted" }, "Source "), modSourceLabel(staged, agentName)),
    old ? el("p", { class: "skill-src-line" }, el("span", { class: "muted" }, "Replaces "),
      `${old.name}${old.version ? " v" + old.version : ""} · ${modSourceLabel(old, old.madeBy?.agentName || "")}`) : null,
    err,
    el("p", { class: "skill-warn", role: "note" }, TRUST_LINE),
    el("div", { class: "field" },
      el("span", { class: "label" }, "Permissions"),
      perms.length
        ? el("ul", { class: "mi-perms" }, perms.map((p) => el("li", {}, permissionLabel(p, m))))
        : el("span", { class: "hint" }, "Asks for no permissions.")),
    (m.places || []).length ? el("div", { class: "field" },
      el("span", { class: "label" }, "Adds"), el("span", {}, placesText(m.places))) : null,
    el("div", { class: "field" },
      el("span", { class: "label" }, `Files · ${plural((staged.files || []).length, "file", "files")}`),
      fileList(staged),
      el("span", { class: "hint" }, "Click a file to read it.")),
    staged.readme ? el("details", { class: "mi-readme", open: true },
      el("summary", {}, "README"),
      renderDoc(staged.readme, { filePath: "README.md", imageUrl: () => null, hasFile: () => false, openFile: () => {}, externalImages: false })) : null,
    old ? el("div", { class: "field" },
      el("span", { class: "label" }, `Changes${old.version ? " from v" + old.version : ""}`),
      diffList(modDiffForView(staged.diff))) : null,
  ].filter(Boolean));

  const btn = (label, cls, onclick) => el("button", { type: "button", class: "btn " + cls, onclick }, label);
  const go = btn(installLabel, "primary", install);
  foot.append(btn("Cancel", "ghost", close), el("span", { class: "grow" }), go);

  async function install() {
    busy = true;
    err.hidden = true;
    foot.querySelectorAll("button").forEach((b) => { b.disabled = true; });
    go.classList.add("busy");
    go.textContent = "Installing…";
    try {
      await onInstall?.(staged.token);
      done = true;
      busy = false;
      close();
    } catch (e) {
      busy = false;
      err.textContent = e.message;
      err.hidden = false;
      foot.querySelectorAll("button").forEach((b) => { b.disabled = false; });
      go.classList.remove("busy");
      go.textContent = installLabel;
      err.scrollIntoView({ block: "nearest" });
    }
  }

  const box = el("div", { class: "modal lib-form mcp-dialog skill-dialog mods-install", role: "dialog", "aria-modal": "true", "aria-label": title }, body, foot);
  const overlay = el("div", { class: "modal-overlay", onclick: (e) => { if (e.target === overlay) close(); } }, box);
  document.addEventListener("keydown", onKey); // Esc closes the window wherever the focus is
  document.body.append(overlay);
  go.focus();
  return { close };
}

// fileList: the staged files; main.js is marked and shown at once (its text came with the screen), the others
// are read on click from GET /api/mods/staged/{token}/file.
function fileList(staged) {
  const preview = el("pre", { class: "md-pre skill-preview", hidden: true });
  const previewHead = el("div", { class: "skill-preview-head", hidden: true });
  let current = null;
  let seq = 0;
  const show = (path, text) => {
    previewHead.hidden = preview.hidden = false;
    previewHead.replaceChildren(el("span", { class: "mono" }, path));
    preview.classList.remove("hljs");
    if (text == null) preview.textContent = "Loading…";
    else highlightInto(preview, text, languageFor(path));
  };
  async function open(f, btn) {
    if (current === btn) { // the second click closes the preview
      current = null;
      btn.setAttribute("aria-pressed", "false");
      preview.hidden = previewHead.hidden = true;
      return;
    }
    current?.setAttribute("aria-pressed", "false");
    current = btn;
    btn.setAttribute("aria-pressed", "true");
    const my = ++seq;
    if (f.path === "main.js" && staged.mainJs != null) { show(f.path, staged.mainJs); return; }
    show(f.path, null);
    try {
      const r = await api(`/api/mods/staged/${encodeURIComponent(staged.token)}/file?path=${encodeURIComponent(f.path)}`);
      if (my !== seq) return;
      if (r.binary) preview.textContent = "Binary file: no preview.";
      else show(f.path, r.text || "");
    } catch (e) {
      if (my === seq) preview.textContent = e.message;
    }
  }
  let main = null;
  const rows = (staged.files || []).map((f) => {
    const isMain = f.path === "main.js";
    const btn = el("button", { type: "button", class: "skill-file" + (isMain ? " mi-main" : ""), "aria-pressed": "false" },
      el("span", { class: "skill-file-path mono" }, f.path),
      isMain ? el("span", { class: "mcp-badge req" }, "runs in HobStack") : null,
      el("span", { class: "skill-file-size muted" }, sizeText(f.size)));
    btn.addEventListener("click", () => open(f, btn));
    if (isMain) main = [f, btn];
    return btn;
  });
  if (main) open(...main);
  return el("div", { class: "skill-files-box" }, el("div", { class: "skill-files" }, rows), previewHead, preview);
}

// modRequestBox: an agent's propose_mod request, in "Needs you": "<agent> made a mod: <name> v<version>", the
// update badge and the agent's note, Review… (the install screen of the folder as it is now) and Decline.
// A folder that is gone or no longer valid (409 on Review) leaves the reason in the card and only Decline.
export function modRequestBox(r, { agent, onDone }) {
  const status = el("p", { class: "question-text hint", hidden: true });
  const buttons = [];
  const lock = (on) => { for (const b of buttons) b.disabled = on; };
  const btn = (label, cls, fn) => { const b = el("button", { type: "button", class: cls, onclick: fn }, label); buttons.push(b); return b; };
  const who = r.agentName || "An agent";

  async function review() {
    lock(true);
    let staged;
    try {
      staged = await api(`/api/mod-requests/${r.id}`);
    } catch (err) {
      lock(false);
      status.hidden = false;
      status.textContent = err.message;
      if (err.status === 409) reviewBtn.remove(); // only Decline is left (.btn's display would beat [hidden])
      else toast(err.message);
      return;
    }
    lock(false);
    status.hidden = true;
    openInstallScreen(staged, {
      agentName: who,
      onInstall: async (token) => {
        const v = await api(`/api/mod-requests/${r.id}/install`, { method: "POST", body: { token } });
        toast(`${v.name || r.name} installed`, "ok");
        await onDone?.();
      },
    });
  }
  async function decline() {
    lock(true);
    try { await api(`/api/mod-requests/${r.id}/decline`, { method: "POST" }); await onDone?.(); }
    catch (err) { lock(false); toast(err.message); }
  }

  const reviewBtn = btn("Review…", "btn small primary", review);
  return el("div", { class: "question mod-request" },
    el("div", { class: "question-head" }, agent ? avatar(agent.name, kindOf(agent), 20) : null,
      el("strong", {}, `${who} made a mod: ${r.name || r.slug}${r.version ? " v" + r.version : ""}`),
      r.update ? el("span", { class: "mcp-badge req" }, "update") : null,
      r.ref ? ` · ${r.ref}` : null),
    r.note ? el("p", { class: "question-text" }, r.note) : null,
    status,
    el("div", { class: "actions" }, reviewBtn, btn("Decline", "btn small", decline)));
}
