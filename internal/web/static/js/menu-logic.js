// menu-logic.js: the pure logic of the main menu (Projects, Library, Gallery, Settings), shared by row 2's nav and
// the side menu (ui.js). Tested in scripts/jstest/menu.test.mjs.

// menuSection: the main menu's section that a route belongs to, so the sub-pages light their section too:
// "#/" (and an empty hash), the wizard (#/setup...) and New project (#/new) are Projects; #/library..., #/gallery...
// and #/settings... are their sections; project pages (#/p/...) and anything else give "".
export function menuSection(hash) {
  // the route's first segment, without the query: "#/library/skill/add?project=2" -> "library"
  const path = String(hash || "").replace(/^#/, "").replace(/[?].*$/, "");
  const first = path.replace(/^\/+/, "").split("/")[0];
  switch (first) {
    case "": case "setup": case "new": return "projects";
    case "library": return "library";
    case "gallery": return "gallery";
    case "settings": return "settings";
    case "mod": return "mods"; // the mods' own pages (#/mod/<slug>.<id>)
    default: return "";
  }
}
