// Tests for the project avatar value parser. Run: node --test scripts/jstest/*.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { parseAvatar } from "../../internal/web/static/js/project-mark-logic.js";

test("empty is none", () => assert.deepEqual(parseAvatar("", 1), { kind: "none" }));
test("emoji", () => assert.deepEqual(parseAvatar("emoji:\u{1F98A}", 1), { kind: "emoji", emoji: "\u{1F98A}" }));
test("image", () => assert.deepEqual(parseAvatar("image:0123456789abcdef.png", 5),
  { kind: "image", url: "/api/projects/5/avatar/0123456789abcdef.png" }));
test("anything else is none", () => {
  for (const v of ["image:../x.png", "image:ABC.png", "image:0123456789ABCDEF.png", "emoji:", "foo", null, undefined, 7])
    assert.deepEqual(parseAvatar(v, 1), { kind: "none" }, String(v));
});
