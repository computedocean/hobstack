import { el, toast } from "./ui.js";
import { api } from "./api.js";
import { introDone } from "./onboarding.js";
import { feedbackURL } from "./feedback-logic.js";

// feedback.js: the weekly "What's missing in HobStack?" popup. Send opens GitHub's new issue page prefilled with the text
// (the user submits it there); Send, Later, Esc and a click outside ask again in a week (app.json, per machine).
// Never over the Claude setup page, the update window or the intro; at most once per page load.

let asked = false; // this page load already checked
let open = false;

// maybeAskFeedback: called after each route; checks once, 5 s after the first one (the update window comes first)
export function maybeAskFeedback() {
  if (asked) return;
  asked = true;
  setTimeout(async () => {
    if (!introDone() || busyScreen()) return;
    let st;
    try { st = await api("/api/feedback"); } catch { return; }
    if (st.due && !busyScreen()) openFeedback(st, { auto: true });
  }, 5000);
}

// busyScreen: another window is up (Claude setup, update, intro, any modal)
function busyScreen() {
  return !!document.querySelector(".cs-overlay, .upd-overlay, .modal-overlay");
}

// openFeedback: the popup. st = GET /api/feedback (fetched here when missing: Settings > Send feedback).
export async function openFeedback(st, { auto = false } = {}) {
  if (open) return;
  if (!st) {
    try { st = await api("/api/feedback"); } catch (err) { toast(err.message); return; }
  }
  open = true;
  const text = el("textarea", { class: "fb-text", rows: 7, maxlength: 4000, "aria-label": "Your feedback",
    placeholder: "A feature you miss, something that gets in the way, an idea…",
    oninput: () => { send.disabled = !text.value.trim(); } });
  const send = el("button", { type: "button", class: "btn small primary", disabled: true, onclick: onSend }, "Send on GitHub");
  const box = el("div", { class: "upd-box fb-box", role: "dialog", "aria-modal": "true", "aria-label": "Feedback" },
    el("div", { class: "upd-head" },
      el("h2", {}, "What's missing in HobStack?"),
      el("button", { type: "button", class: "btn small ghost", "aria-label": "Close", onclick: () => close(true) }, "✕")),
    el("p", { class: "hint" }, "Tell us what you would add or improve. Send opens a new issue on GitHub with your text, the HobStack " +
      "version and your OS; you check it and submit it there (a GitHub account is needed)."),
    text,
    el("div", { class: "upd-actions fb-actions" },
      auto && el("button", { type: "button", class: "btn small ghost", onclick: stopAsking }, "Don't ask again"),
      el("span", { class: "fb-gap" }),
      el("button", { type: "button", class: "btn small", onclick: () => close(true) }, auto ? "Later" : "Cancel"),
      send));
  const overlay = el("div", { class: "upd-overlay fb-overlay", onclick: (e) => { if (e.target === overlay) close(true); } }, box);
  const onKey = (e) => {
    if (e.key === "Escape" && !e.target?.closest?.(".omni")) { e.stopPropagation(); close(true); }
    else if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !send.disabled) { e.preventDefault(); onSend(); }
  };

  // close: snooze = ask again in a week (only the automatic popup moves the date on Cancel; Send always does)
  function close(snooze) {
    document.removeEventListener("keydown", onKey, true);
    overlay.remove();
    open = false;
    if (snooze && auto) api("/api/feedback", { method: "PUT", body: { snooze: true } }).catch(() => {});
  }
  function onSend() {
    const value = text.value.trim();
    if (!value) return;
    window.open(feedbackURL(st.repo, value, st.version, st.os), "_blank", "noopener");
    api("/api/feedback", { method: "PUT", body: { snooze: true } }).catch(() => {});
    close(false);
    toast("Opened GitHub: check the issue and submit it there. Thank you!", "ok");
  }
  async function stopAsking() {
    try {
      await api("/api/feedback", { method: "PUT", body: { ask: false, snooze: true } });
      close(false);
      toast("HobStack won't ask again. Settings > General > Feedback turns it back on.", "ok");
    } catch (err) { toast(err.message); }
  }

  document.addEventListener("keydown", onKey, true);
  document.body.append(overlay);
  text.focus();
}

// feedbackRows: the rows of Settings > General > Feedback ("Ask every week" and "Send feedback")
export function feedbackRows(settingRow, toggle) {
  const box = el("div", { class: "set-group" });
  async function draw() {
    let st;
    try { st = await api("/api/feedback"); } catch { box.replaceChildren(); return; }
    box.replaceChildren(
      settingRow("Ask for feedback every week", "Once a week HobStack asks what is missing or could be better.",
        toggle(st.ask, "Ask for feedback every week", async (on) => {
          try { await api("/api/feedback", { method: "PUT", body: { ask: on } }); } catch (err) { toast(err.message); }
          draw();
        })),
      settingRow("Send feedback", "Opens a new GitHub issue with your text, whenever you like.",
        el("button", { type: "button", class: "btn small", onclick: () => openFeedback(st) }, "Send feedback…")));
  }
  draw();
  return box;
}
