// project-mark-logic.js: the pure part of the project avatar (tested in scripts/jstest/project-mark.test.mjs).

// parseAvatar: the project's "avatar" value ("" | "image:<16 hex>.png") -> what to draw.
// Anything unrecognized is "none" (the colored initial), so a bad value can never put a strange URL in an <img>.
export function parseAvatar(value, projectId) {
  if (typeof value !== "string") return { kind: "none" };
  const m = /^image:([0-9a-f]{16}\.png)$/.exec(value);
  if (m) return { kind: "image", url: `/api/projects/${projectId}/avatar/${m[1]}` };
  return { kind: "none" };
}
