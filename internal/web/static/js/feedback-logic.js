// feedback-logic.js: the pure part of the feedback popup (tested in scripts/jstest/feedback.test.mjs).

export const MAX_TITLE = 80;
export const MAX_TEXT = 4000;

const OS_NAMES = { darwin: "macOS", windows: "Windows", linux: "Linux" };

// feedbackTitle: the first non-empty line, cut to MAX_TITLE characters ("…"); "Feedback" when there is none
export function feedbackTitle(text) {
  const line = String(text || "").split("\n").map((l) => l.trim()).find((l) => l) || "";
  if (!line) return "Feedback";
  const chars = Array.from(line);
  return chars.length > MAX_TITLE ? chars.slice(0, MAX_TITLE - 1).join("").trimEnd() + "…" : line;
}

// feedbackURL: GitHub's "new issue" page for repo ("owner/name"), prefilled with the text and the context line.
// Only the text, the version and the OS are sent; the user submits the issue on GitHub. The label comes from the repo's
// .github/ISSUE_TEMPLATE/feedback.md (labels: feedback), which applies for anyone; a labels= parameter needs triage rights.
export function feedbackURL(repo, text, version, os) {
  let body = String(text || "").trim();
  const chars = Array.from(body);
  if (chars.length > MAX_TEXT) body = chars.slice(0, MAX_TEXT).join("") + "…";
  const v = !version || version === "dev" ? "dev build" : `v${version}`;
  body += `\n\n---\nHobStack ${v} · ${OS_NAMES[os] || os || "unknown OS"}`;
  const q = new URLSearchParams({ template: "feedback.md", title: feedbackTitle(text), body });
  return `https://github.com/${repo}/issues/new?${q}`;
}
