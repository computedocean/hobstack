import { el, toast } from "./ui.js";
import { api, upload } from "./api.js";
import { projectMark } from "./project-mark.js";
import { projectsChanged } from "./project-cache.js";
import { refreshTabs } from "./project-tabs.js";

// avatar-field.js: the Avatar field of Instructions > General (existing projects only). Each choice is saved at once
// (it does not wait for Save): Upload image (cropped to a square in the browser), Emoji, Remove.

const SIZE = 256; // the saved picture's side, in px
const EMOJI = [
  "\u{1F680}", "\u{1F4A1}", "\u{1F3AF}", "\u{1F525}", "⚡", "\u{1F31F}", "\u{1F6E0}️", "\u{1F9EA}",
  "\u{1F4E6}", "\u{1F4C8}", "\u{1F4CA}", "\u{1F4DD}", "\u{1F4DA}", "\u{1F3A8}", "\u{1F3AC}", "\u{1F3B5}",
  "\u{1F3AE}", "\u{1F310}", "\u{1F512}", "\u{1F511}", "\u{1F9E0}", "\u{1F916}", "\u{1F47E}", "\u{1F984}",
  "\u{1F98A}", "\u{1F43C}", "\u{1F431}", "\u{1F436}", "\u{1F989}", "\u{1F422}", "\u{1F41D}", "\u{1F98B}",
  "\u{1F333}", "\u{1F340}", "\u{1F338}", "\u{1F30A}", "\u{1F3D4}️", "☀️", "\u{1F319}", "⭐",
  "\u{1F34E}", "☕", "\u{1F355}", "\u{1F3E0}", "\u{1F3ED}", "✈️", "\u{1F697}", "\u{1F4B0}",
];

// firstGrapheme: the first visible character of what was typed / pasted (a flag or a family is one)
function firstGrapheme(text) {
  const t = String(text || "").trim();
  if (!t) return "";
  if (typeof Intl !== "undefined" && Intl.Segmenter) {
    for (const s of new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(t)) return s.segment;
  }
  return Array.from(t)[0];
}

// squareBlob: the picture file cut to a centered square ("cover") and shrunk to SIZE x SIZE, as PNG
async function squareBlob(file) {
  const url = URL.createObjectURL(file);
  try {
    const img = new Image();
    img.src = url;
    await img.decode();
    let src = img, w = img.naturalWidth, h = img.naturalHeight;
    if (file.type === "image/svg+xml" || !w || !h) {
      // an SVG has no pixels of its own (and with only a viewBox, no size): it is drawn whole onto a canvas first
      // (a square one when it has no size), and that canvas is what gets cut
      w = w || SIZE; h = h || SIZE;
      src = document.createElement("canvas");
      src.width = w; src.height = h;
      src.getContext("2d").drawImage(img, 0, 0, w, h);
    }
    const side = Math.min(w, h);
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = SIZE;
    canvas.getContext("2d").drawImage(src, (w - side) / 2, (h - side) / 2, side, side, 0, 0, SIZE, SIZE);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
    if (!blob) throw new Error("no png");
    return blob;
  } finally {
    URL.revokeObjectURL(url);
  }
}

// avatarField: onChange(avatar) after each saved change (the value as the server keeps it, "" = removed)
export function avatarField(project, onChange) {
  const mark = el("span", { class: "avatar-mark" });
  const file = el("input", { type: "file", accept: "image/*", hidden: true });
  const removeBtn = el("button", { type: "button", class: "btn small ghost", onclick: remove }, "Remove");
  const picker = el("div", { class: "avatar-emoji", hidden: true });
  const typed = el("input", { type: "text", placeholder: "or type / paste one", "aria-label": "Emoji",
    onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); pick(typed.value); } } });
  picker.append(
    el("div", { class: "avatar-emoji-grid" }, EMOJI.map((e) => el("button", { type: "button", class: "avatar-emoji-btn", title: `Use ${e}`, "aria-label": `Use ${e}`, onclick: () => pick(e) }, e))),
    el("div", { class: "avatar-emoji-type" }, typed, el("button", { type: "button", class: "btn small", onclick: () => pick(typed.value) }, "Use")));
  const emojiBtn = el("button", { type: "button", class: "btn small", onclick: () => { picker.hidden = !picker.hidden; if (!picker.hidden) typed.focus(); } }, "Emoji…");
  const root = el("div", { class: "field avatar-field" },
    el("span", { class: "label" }, "Avatar"),
    el("div", { class: "avatar-row" }, mark,
      el("button", { type: "button", class: "btn small", onclick: () => file.click() }, "Upload image…"),
      emojiBtn, removeBtn, file),
    picker,
    el("span", { class: "hint" }, "Shown on the project's tab and in the Projects list. Saved right away."));
  file.addEventListener("change", onFile);

  function paint() {
    mark.replaceChildren(projectMark(project, "avatar-mark-ini"));
    removeBtn.hidden = !project.avatar;
  }
  paint();

  // saved: the server's answer is the project's new avatar; everything that shows it repaints
  function saved(value) {
    project.avatar = value;
    paint();
    projectsChanged();
    refreshTabs(true);
    onChange?.(value);
  }

  // busy: the field's buttons are off while a request is in flight (no double clicks)
  function busy(on) {
    for (const b of root.querySelectorAll("button")) b.disabled = on;
  }

  async function onFile() {
    const f = file.files[0];
    file.value = "";
    if (!f) return;
    busy(true);
    try {
      let blob;
      try { blob = await squareBlob(f); } catch { toast("That image could not be read."); return; }
      const form = new FormData();
      form.append("image", blob, "avatar.png");
      try {
        saved((await upload(`/api/projects/${project.id}/avatar`, form, "PUT")).avatar);
        picker.hidden = true;
      } catch (err) { toast(err.message); }
    } finally { busy(false); }
  }

  async function pick(text) {
    const emoji = firstGrapheme(text);
    if (!emoji) return;
    busy(true);
    try {
      saved((await api(`/api/projects/${project.id}/avatar`, { method: "PUT", body: { emoji } })).avatar);
      picker.hidden = true;
      typed.value = "";
    } catch (err) { toast(err.message); } finally { busy(false); }
  }

  async function remove() {
    busy(true);
    try {
      await api(`/api/projects/${project.id}/avatar`, { method: "DELETE" });
      saved("");
    } catch (err) { toast(err.message); } finally { busy(false); }
  }

  return root;
}
