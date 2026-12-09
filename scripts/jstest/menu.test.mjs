// Tests for the main menu's active section (menu-logic.js). Run: node --test scripts/jstest/*.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { menuSection } from "../../internal/web/static/js/menu-logic.js";

test("Projects: the home page, the wizard and New project", () => {
  for (const h of ["#/", "", "#", "#/setup", "#/setup/package/3", "#/setup/12", "#/new"]) assert.equal(menuSection(h), "projects", h);
  assert.equal(menuSection(undefined), "projects");
});

test("Library, Gallery and Settings with their sub-pages", () => {
  assert.equal(menuSection("#/library/tools"), "library");
  assert.equal(menuSection("#/library/skill/add?project=2"), "library");
  assert.equal(menuSection("#/library"), "library");
  assert.equal(menuSection("#/gallery"), "gallery");
  assert.equal(menuSection("#/gallery/x"), "gallery");
  assert.equal(menuSection("#/settings/appearance"), "settings");
  assert.equal(menuSection("#/settings"), "settings");
});

test("project pages and unknown routes light nothing", () => {
  assert.equal(menuSection("#/p/4/tasks"), "");
  assert.equal(menuSection("#/p/4"), "");
  assert.equal(menuSection("#/libraryx"), "");
  assert.equal(menuSection("#/newer"), "");
});

test("mod pages are the Mods section", () => {
  assert.equal(menuSection("#/mod/hello.page"), "mods");
  assert.equal(menuSection("#/mod/hello.page/x/y"), "mods");
  assert.equal(menuSection("#/p/3/mod/hello.log"), "");
});
