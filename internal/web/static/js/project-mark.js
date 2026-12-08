import { el, toneOf } from "./ui.js";
import { parseAvatar } from "./project-mark-logic.js";

// project-mark.js: the project's mark (tabs, Projects, the recent rail, the form): its picture or emoji, otherwise the
// first letter on the project's color. cls is the place's own class (ptab-ini, proj-ini, rr-ini...), which sizes it.
export function projectMark(p, cls) {
  const a = parseAvatar(p.avatar, p.id);
  if (a.kind === "image") {
    return el("span", { class: `${cls} pm-image`, "aria-hidden": "true" },
      el("img", { src: a.url, alt: "", draggable: "false" }));
  }
  if (a.kind === "emoji") return el("span", { class: `${cls} pm-emoji`, "aria-hidden": "true" }, a.emoji);
  const [bg, ink] = toneOf(p.name);
  return el("span", { class: cls, style: `background:${bg};color:${ink}`, "aria-hidden": "true" },
    (p.name || "?").trim().charAt(0).toUpperCase());
}
