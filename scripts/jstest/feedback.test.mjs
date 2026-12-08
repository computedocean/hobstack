// Tests for the feedback popup's issue URL. Run: node --test scripts/jstest/*.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { feedbackTitle, feedbackURL, MAX_TITLE, MAX_TEXT } from "../../internal/web/static/js/feedback-logic.js";

test("title is the first non-empty line", () => {
  assert.equal(feedbackTitle("\n\n  Dark mode for the map  \nmore text"), "Dark mode for the map");
  assert.equal(feedbackTitle("   \n "), "Feedback");
  assert.equal(feedbackTitle(""), "Feedback");
});

test("a long title is cut with an ellipsis", () => {
  const t = feedbackTitle("x".repeat(200));
  assert.equal(Array.from(t).length, MAX_TITLE);
  assert.ok(t.endsWith("…"));
  assert.equal(feedbackTitle("y".repeat(MAX_TITLE)), "y".repeat(MAX_TITLE));
});

test("the URL is GitHub's new issue page, prefilled", () => {
  const u = new URL(feedbackURL("vladutt/hobstack", "Needs a calendar & reminders\nfor tasks", "1.4.0", "darwin"));
  assert.equal(u.origin + u.pathname, "https://github.com/vladutt/hobstack/issues/new");
  assert.equal(u.searchParams.get("title"), "Needs a calendar & reminders");
  assert.equal(u.searchParams.get("template"), "feedback.md");
  assert.equal(u.searchParams.get("labels"), null);
  assert.equal(u.searchParams.get("body"), "Needs a calendar & reminders\nfor tasks\n\n---\nHobStack v1.4.0 · macOS");
});

test("dev builds and unknown systems", () => {
  const u = new URL(feedbackURL("o/r", "hi", "dev", "plan9"));
  assert.ok(u.searchParams.get("body").endsWith("HobStack dev build · plan9"));
});

test("a very long text is cut", () => {
  const body = new URL(feedbackURL("o/r", "z".repeat(MAX_TEXT + 500), "1.0.0", "linux")).searchParams.get("body");
  assert.ok(body.startsWith("z".repeat(MAX_TEXT) + "…\n\n---\n"));
});
