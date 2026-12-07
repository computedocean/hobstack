import { test } from "node:test";
import assert from "node:assert/strict";
import { parseTheme, validValue, upsertTheme } from "../../internal/web/static/js/theme-logic.js";

const good = { schema: 1, name: "Neon", colorScheme: "dark", vars: { "--bg": "#0e0b1f", "--amber-bg": "rgba(255, 62, 165, .14)", "--radius": "14px" } };

test("parseTheme accepts a valid theme, from text or object", () => {
  const t = parseTheme(JSON.stringify(good));
  assert.equal(t.name, "Neon");
  assert.equal(t.colorScheme, "dark");
  assert.deepEqual(t.vars, good.vars);
  assert.equal(parseTheme({ ...good, colorScheme: undefined }).colorScheme, "dark");
});

test("parseTheme refuses bad files with a readable message", () => {
  const cases = [
    ["{nope", /not valid JSON/],
    [[], /JSON object/],
    [{ ...good, schema: 2 }, /newer HobStack/],
    [{ ...good, name: "" }, /no name/],
    [{ ...good, name: "x".repeat(41) }, /longer than 40/],
    [{ ...good, name: "default" }, /built-in/],
    [{ ...good, colorScheme: "blue" }, /colorScheme/],
    [{ ...good, vars: {} }, /no variables/],
    [{ ...good, vars: { "--bg": "red" } }, /not a plain color/],
    [{ ...good, vars: { "--bg": "url(http://x/a.png)" } }, /not a plain color/],
    [{ ...good, vars: { "--bg": "#000; background: url(x)" } }, /not a plain color/],
    [{ ...good, vars: { "--sans": "Comic Sans" } }, /Unknown variable --sans/],
    [{ ...good, vars: { "--radius": "1em" } }, /12px/],
  ];
  for (const [input, re] of cases) assert.throws(() => parseTheme(input), re, JSON.stringify(input));
});

test("validValue", () => {
  assert.ok(validValue("--bg", "#abc"));
  assert.ok(validValue("--bg", "#AABBCCDD"));
  assert.ok(validValue("--bg", "rgb(1, 2, 3)"));
  assert.ok(!validValue("--bg", "rgba(1, 2, 3, 2)"));
  assert.ok(!validValue("--bg", 5));
  assert.ok(validValue("--radius", "0px"));
  assert.ok(!validValue("--radius", "100px"));
});

test("upsertTheme replaces by name, case-insensitive, sorted", () => {
  const list = upsertTheme([{ name: "Zen", vars: {} }, { name: "neon", vars: { a: 1 } }], { name: "Neon", vars: { b: 2 } });
  assert.deepEqual(list.map((t) => t.name), ["Neon", "Zen"]);
  assert.deepEqual(list[0].vars, { b: 2 });
});
