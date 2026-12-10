import { api } from "./api.js";
import { el, avatar, toast, topbar } from "./ui.js";
import { run } from "./library.js";
import { renderDoc } from "./md-doc.js";
import { cachedProjects, loadProjects, projectsStale } from "./project-cache.js";
import { fold } from "./omnibox-logic.js";
import { galleryEntries, modCards, filterPackages, sortPackages, describeSchedule, packageKey } from "./gallery-logic.js";
import { permissionLabel, permissionShort, riskyPermission } from "./mods-logic.js";
import { openInstallScreen, placesText } from "./mods-install.js";
import { modInstallBar } from "./mods-add.js";
import { modsSettings } from "./mods-settings.js";

// The Gallery: community packages (teams and workflows) from the gallery index, plus the packages installed here.
// #/gallery lists them; #/gallery/<owner>/<repo>[/<path>] is a package of the index (browsing installs nothing);
// #/gallery/installed/<id> is an installed package. All text comes from strangers: only through el() / textContent.

const FILTERS = [["all", "All"], ["team", "Teams"], ["workflow", "Workflows"], ["mine", "Your packages"]];
const SORTS = [["popular", "Popular"], ["new", "New"], ["updated", "Updated"]];
const KIND_LABEL = { team: "Team", workflow: "Workflow" };
const RISKY = ["packages", "web"]; // tools the apply page flags (pkgs.flaggedTools)
const ALWAYS_TOOLS = ["write", "shell"]; // every agent has them (store.AlwaysTools): not shown as tags

// view state kept while the app runs (back from a package keeps the filter and the search)
const state = { tab: "packages", filter: "all", sort: "popular", q: "" };

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

// galleryHref: the page of an entry; an entry of the index opens from GitHub (at the index's commit), the rest
// (a local folder, a repo installed from a link) open as installed packages.
export function galleryHref(e) {
  if (e.commit && e.repo) return "#/gallery/" + e.repo + (e.path ? "/" + e.path : "");
  return e.installed?.length ? `#/gallery/installed/${e.installed[0].id}` : "#/gallery";
}

// ago: "3 days ago", "Sep 28"
function ago(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  const days = Math.floor((Date.now() - d.getTime()) / 86400000);
  if (days < 1) return "today";
  if (days < 2) return "yesterday";
  if (days < 30) return `${days} days ago`;
  return d.toLocaleDateString("en-GB", { year: "numeric", month: "short", day: "numeric" });
}

// ---------- the list ----------

export async function galleryView(root, tab) {
  state.tab = tab === "mods" ? "mods" : "packages"; // the address decides: #/gallery?tab=mods
  const [gallery, installed, info, installedMods] = await Promise.all([
    api("/api/gallery").catch((err) => ({ failed: err.message })),
    api("/api/packages").catch(() => []),
    api("/api/info").catch(() => ({})),
    api("/api/mods").then((r) => r.mods || []).catch(() => []),
  ]);
  let entries = galleryEntries(gallery.index?.packages || [], installed);
  const body = el("div", { class: "page lib-page gal-page" });

  const search = el("input", {
    type: "search", class: "search", "aria-label": "Search the gallery", value: state.q,
    oninput: () => { state.q = search.value; draw(); },
  });
  root.append(topbar("gallery", el("span", { class: "grow" }), search), body);

  // the tab is kept in the address (replaceState, like the tabs of Instructions)
  function setTab(id) {
    state.tab = id;
    history.replaceState(null, "", id === "mods" ? "#/gallery?tab=mods" : "#/gallery");
    draw();
  }

  async function reloadMods() {
    modsMine?.refresh();
    const fresh = await api("/api/mods").then((r) => r.mods || []).catch(() => null);
    if (!fresh) return;
    installedMods.splice(0, installedMods.length, ...fresh);
    draw();
  }

  async function reload() {
    const fresh = await api("/api/packages").catch(() => null);
    if (!fresh) return;
    installed.splice(0, installed.length, ...fresh);
    entries = galleryEntries(gallery.index?.packages || [], installed);
    draw();
  }

  function statusLine() {
    if (gallery.failed) return el("p", { class: "gal-status warn" }, `The gallery could not be loaded: ${gallery.failed}. Your packages are still here.`);
    const st = gallery.status || {};
    if (st.offline) {
      return el("p", { class: "gal-status warn" },
        `Offline: showing the copy from ${ago(st.fetchedAt) || "earlier"}` + (st.error ? ` (${st.error})` : "") + ".");
    }
    return null;
  }

  function tabs() {
    return el("div", { class: "lib-titles", role: "tablist", "aria-label": "Gallery" },
      [["packages", "Packages"], ["mods", "Mods"]].map(([id, label]) => el("button", {
        type: "button", role: "tab", class: "lib-title" + (id === state.tab ? " active" : ""),
        "aria-selected": id === state.tab ? "true" : "false", onclick: () => setTab(id),
      }, label)));
  }

  // the Mods tab's own box: the install bar lives in it (and keeps a typed address across redraws), and a mod
  // folder or .zip dropped anywhere on it is installed
  let modsPane = null, modsBar = null, modsMine = null;
  function drawMods() {
    search.placeholder = "Search mods…";
    if (!modsPane) {
      modsPane = el("div", { class: "gal-mods" });
      modsBar = modInstallBar({ canPick: !!info.canPickFolder, dropZone: modsPane, onDone: reloadMods });
      // the mods installed here (any source), with the same rows as Settings > Mods
      modsMine = modsSettings({ listOnly: true, alive: () => body.isConnected });
    }
    const cards = modCards(gallery.index?.mods || [], installedMods);
    const shown = sortPackages(filterPackages(cards, { q: state.q, type: "mod" }), state.sort);
    const sortSel = el("select", { class: "gal-sort", "aria-label": "Sort", value: state.sort,
      onchange: () => { state.sort = sortSel.value; draw(); } },
    SORTS.map(([id, label]) => el("option", { value: id }, label)));
    const head = el("div", { class: "lib-head" },
      el("div", { class: "lib-head-main" }, tabs(),
        el("p", { class: "lib-sub" }, "Mods add features to HobStack's own pages. " +
          "You review what a mod does and asks for before it is installed. Drop a mod folder or .zip anywhere here.")),
      el("div", { class: "gal-controls" }, sortSel));
    modsPane.replaceChildren(...[head, statusLine(), modsBar, modsMine,
      el("h3", { class: "set-sub" }, cards.length ? `From the community · ${cards.length}` : "From the community"),
      shown.length ? el("div", { class: "gal-grid" }, shown.map((e) => modCard(e, reloadMods)))
        : el("div", { class: "empty-state" },
          el("h2", {}, cards.length ? "No mod matches" : "No mods in the gallery yet"),
          el("p", {}, cards.length ? "Try another search." : "Install one from GitHub, a .zip or a folder above, or drop a mod folder here."))]
      .filter(Boolean));
    body.replaceChildren(modsPane);
  }

  function draw() {
    if (state.tab === "mods") return drawMods();
    search.placeholder = "Search packages…";
    const ids = new Set(entries.filter((e) => e.installed.length).map(packageKey));
    const shown = sortPackages(filterPackages(entries, {
      q: state.q, kind: state.filter === "mine" ? "all" : state.filter, installedIds: ids, onlyInstalled: state.filter === "mine",
    }), state.sort);
    const total = (gallery.index?.packages || []).length;
    const sortSel = el("select", { class: "gal-sort", "aria-label": "Sort", value: state.sort,
      onchange: () => { state.sort = sortSel.value; draw(); } },
    SORTS.map(([id, label]) => el("option", { value: id }, label)));

    const head = el("div", { class: "lib-head" },
      el("div", { class: "lib-head-main" },
        tabs(),
        el("p", { class: "lib-sub" }, `Teams and workflows shared by the community. ${plural(total, "package", "packages")}` +
          (ids.size ? ` · ${ids.size} installed` : ""))),
      el("div", { class: "gal-controls" },
        el("div", { class: "lib-filters", role: "group", "aria-label": "Filter" },
          FILTERS.map(([id, label]) => el("button", {
            type: "button", class: "lib-filter", "aria-pressed": id === state.filter ? "true" : "false",
            onclick: () => { state.filter = id; draw(); },
          }, label))),
        sortSel));

    body.replaceChildren(...[head, statusLine(), installBar(info.canPickFolder, reload),
      shown.length ? el("div", { class: "gal-grid" }, shown.map((e) => card(e, state.filter === "mine", reload)))
        : emptyNote()].filter(Boolean));
  }

  function emptyNote() {
    const any = state.filter === "mine" ? entries.some((e) => e.installed.length) : entries.length > 0;
    return el("div", { class: "empty-state" },
      el("h2", {}, any ? "No package matches" : state.filter === "mine" ? "No packages installed yet" : "The gallery is empty"),
      el("p", {}, state.filter === "mine"
        ? "Packages you install from a link or a folder, or use on a project, show up here."
        : "Install one from a GitHub link or import a folder, above."));
  }

  draw();
}

// installBar: Install from URL (a GitHub link or owner/repo[/folder]) and Import from folder (the app window's
// folder picker when there is one, otherwise a path field). Both open the installed package's page.
function installBar(canPick, onDone) {
  const url = el("input", { type: "text", class: "gal-url", placeholder: "github.com/owner/repo or owner/repo/folder",
    "aria-label": "Package link", autocomplete: "off", spellcheck: "false" });
  const install = el("button", { type: "button", class: "btn" }, "Install from URL");
  const go = (res) => {
    const p = res.package;
    toast(`${p.name} v${p.version} is installed`, "ok");
    onDone();
    location.hash = `#/gallery/installed/${p.id}`;
  };
  const doInstall = async () => {
    const link = url.value.trim();
    if (!link) { url.focus(); return; }
    let res;
    if (await run(install, "Installing…", async () => { res = await api("/api/packages", { method: "POST", body: { url: link } }); })) go(res);
  };
  install.addEventListener("click", doInstall);
  url.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); doInstall(); } });

  const importFolder = async (btn, folder) => {
    let res;
    if (await run(btn, "Importing…", async () => { res = await api("/api/packages", { method: "POST", body: { folder } }); })) go(res);
  };
  let folderPart;
  if (canPick) {
    const btn = el("button", { type: "button", class: "btn" }, "Import from folder…");
    btn.addEventListener("click", async () => {
      let picked = null;
      btn.disabled = true;
      try { picked = await api("/api/pick-folder", { method: "POST" }); } catch (err) { toast(err.message); } finally { btn.disabled = false; }
      if (picked?.path) importFolder(btn, picked.path); // 204 = the user gave up
    });
    folderPart = btn;
  } else {
    const path = el("input", { type: "text", class: "gal-url", placeholder: "/path/to/package-folder", "aria-label": "Package folder", spellcheck: "false" });
    const btn = el("button", { type: "button", class: "btn" }, "Import from folder");
    const doImport = () => { if (path.value.trim()) importFolder(btn, path.value.trim()); else path.focus(); };
    btn.addEventListener("click", doImport);
    path.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); doImport(); } });
    folderPart = el("span", { class: "gal-install-part" }, path, btn);
  }
  return el("div", { class: "gal-install" },
    el("span", { class: "gal-install-part grow" }, url, install),
    el("span", { class: "gal-or", "aria-hidden": "true" }, "or"),
    folderPart);
}

// card: one package. withRemove: the Your packages view, where installed packages have Remove.
// The card is a <div>: the package name is the link, stretched over the whole card by CSS (.gal-link::after),
// so Remove is a real button beside the link, not nested inside it.
function card(e, withRemove, onRemoved) {
  const href = galleryHref(e);
  const counts = [e.agents ? plural(e.agents, "agent", "agents") : null, e.roles ? plural(e.roles, "role", "roles") : null].filter(Boolean).join(" · ");
  let remove = null;
  if (withRemove && e.installed.length) {
    remove = el("button", { type: "button", class: "btn small ghost danger" }, "Remove");
    remove.addEventListener("click", async () => {
      if (await removePackages(e.name, e.installed, remove)) onRemoved();
    });
  }
  return el("div", { class: "gal-card" },
    el("span", { class: "gal-card-top" },
      el("a", { class: "gal-name gal-link", href }, e.name),
      el("span", { class: "lib-ver" }, e.version ? "v" + e.version : "")),
    el("span", { class: "gal-tags" },
      (e.kinds || []).map((k) => el("span", { class: "label-tag kind-" + k }, KIND_LABEL[k] || k)),
      e.local ? el("span", { class: "label-tag" }, "Local folder") : null,
      e.installed.length ? el("span", { class: "label-tag default" }, "Installed") : null,
      e.uses ? el("span", { class: "badge-needs-you gal-uses" }, `Used in ${plural(e.uses, "project", "projects")}`) : null),
    e.description ? el("span", { class: "gal-desc" }, e.description) : null,
    el("span", { class: "gal-foot" },
      e.author ? el("span", { class: "lib-by" }, avatar(e.author, "worker", 22), el("span", {}, e.author)) : null,
      el("span", { class: "grow" }),
      counts ? el("span", { class: "muted" }, counts) : null,
      e.commit ? el("span", { class: "gal-stars", title: "GitHub stars" }, "★ " + (e.stars || 0)) : null,
      remove));
}

// modCard: one mod of the index. The card is not a link (no mod page in v1: the install screen is the detail view).
// Everything comes from a stranger: only through el() / textContent.
function modCard(e, onInstalled) {
  let action;
  if (e.installed) {
    action = el("span", { class: "label-tag default" }, "Installed");
  } else {
    action = el("button", { type: "button", class: "btn small primary" }, "Install");
    action.addEventListener("click", async () => {
      let staged;
      // the address of the repo (and folder): the server pins it to the newest commit of that folder
      const url = e.repo + (e.path ? "/" + e.path : "");
      if (!(await run(action, "Loading…", async () => { staged = await api("/api/mods", { method: "POST", body: { url } }); }))) return;
      openInstallScreen(staged, {
        onInstall: async (token) => {
          const v = await api("/api/mods/install", { method: "POST", body: { token } });
          toast(`${v.name} installed`, "ok");
          onInstalled();
        },
      });
    });
  }
  const perms = e.permissions || [];
  return el("div", { class: "gal-card gal-mod" },
    e.preview ? el("img", { class: "gal-mod-shot", src: e.preview, alt: `${e.name} preview`, loading: "lazy", referrerpolicy: "no-referrer" }) : null,
    el("span", { class: "gal-card-top" },
      el("span", { class: "gal-name" }, e.name),
      el("span", { class: "lib-ver" }, e.version ? "v" + e.version : "")),
    el("span", { class: "gal-tags", "aria-label": "Where it appears" },
      (e.places || []).map((p) => el("span", { class: "label-tag" }, placesText([p])))),
    perms.length ? el("span", { class: "gal-tags", "aria-label": "Permissions" },
      perms.map((p) => el("span", { class: "label-tag" + (riskyPermission(p) ? " risky" : ""), title: permissionLabel(p, e) }, permissionShort(p)))) : null,
    e.description ? el("span", { class: "gal-desc" }, e.description) : null,
    el("span", { class: "gal-foot" },
      e.author ? el("span", { class: "lib-by" }, avatar(e.author, "worker", 22), el("span", {}, e.author)) : null,
      el("span", { class: "grow" }),
      el("span", { class: "gal-stars", title: "GitHub stars" }, "★ " + (e.stars || 0)),
      action));
}

// removePackages deletes installed packages (all the versions of one source); projects keep what was applied.
async function removePackages(name, list, btn) {
  const versions = list.map((p) => "v" + p.version).join(", ");
  if (!confirm(`Remove ${name} (${versions})? Projects keep what was applied from it.`)) return false;
  return run(btn, "Removing…", async () => {
    for (const p of list) await api(`/api/packages/${p.id}`, { method: "DELETE" });
    toast(`${name} removed`, "ok");
  });
}

// ---------- the package page ----------

// galleryPackageView: a package of the index, read through the browsing cache (nothing is installed).
export async function galleryPackageView(root, repo, path) {
  // the index's commit, so the page shows exactly what the gallery lists; not in the index = the latest commit
  const gallery = await api("/api/gallery").catch(() => null);
  const entry = (gallery?.index?.packages || []).find((e) => e.repo === repo && (e.path || "") === path);
  const q = new URLSearchParams({ repo, path, commit: entry?.commit || "" });
  let d;
  try { d = await api(`/api/gallery/package?${q}`); } catch (err) { return missing(root, err.message); }
  let installedId = d.installedId || 0;
  // Use installs the package first (only then is there a packages row to apply)
  const ensureInstalled = async () => {
    if (installedId) return installedId;
    const res = await api("/api/packages", { method: "POST", body: { repo, path, commit: d.source.commit } });
    installedId = res.package.id;
    return installedId;
  };
  drawPackage(root, {
    manifest: d.manifest, readme: d.readme, screenshotUrl: d.screenshotUrl, kinds: d.kinds, entry,
    source: { repo, path, commit: d.source.commit }, ensureInstalled, installedId,
  });
}

// installedPackageView: a package installed here (#/gallery/installed/<id>).
export async function installedPackageView(root, id) {
  let d;
  try { d = await api(`/api/packages/${id}`); } catch (err) { return missing(root, err.message); }
  const p = d.package;
  drawPackage(root, {
    manifest: d.manifest, readme: d.readme, screenshotUrl: d.screenshotUrl, kinds: d.kinds, pkg: p,
    source: p.source === "github" ? { repo: p.repo, path: p.path, commit: p.ref } : { folder: p.path },
    ensureInstalled: async () => p.id, installedId: p.id,
  });
}

function missing(root, message) {
  root.append(topbar([["Gallery", "#/gallery"], ["Package", null]]),
    el("div", { class: "page" }, el("div", { class: "empty-state" }, el("h2", {}, "This package could not be loaded"), el("p", {}, message),
      el("a", { class: "btn", href: "#/gallery" }, "Back to the Gallery"))));
}

function drawPackage(root, d) {
  const m = d.manifest;
  const team = m.team?.agents || [];
  const row = (label, ...value) => [el("span", { class: "side-label" }, label), el("span", { class: "side-value" }, ...value)];
  const src = d.source;
  const ghUrl = src.repo ? `https://github.com/${src.repo}` + (src.commit || src.path ? `/tree/${src.commit || "HEAD"}${src.path ? "/" + src.path : ""}` : "") : "";

  const useNew = team.length ? el("button", { type: "button", class: "btn primary" }, "Use on a new project") : null;
  useNew?.addEventListener("click", async () => {
    let id;
    if (await run(useNew, "Preparing…", async () => { id = await d.ensureInstalled(); })) location.hash = `#/setup/package/${id}`;
  });
  const useOn = el("button", { type: "button", class: team.length ? "btn" : "btn primary" }, "Use on a project…");
  useOn.addEventListener("click", () => pickProject(async (project) => {
    let id;
    if (await run(useOn, "Preparing…", async () => { id = await d.ensureInstalled(); })) location.hash = `#/p/${project.id}/apply/${id}`;
  }));
  let remove = null;
  if (d.pkg) {
    remove = el("button", { type: "button", class: "btn ghost danger" }, "Remove");
    remove.addEventListener("click", async () => {
      if (await removePackages(m.name, [d.pkg], remove)) location.hash = "#/gallery";
    });
  }

  const side = el("aside", { class: "modal-side lib-side" },
    el("div", { class: "side-rows" },
      row("Version", el("span", { class: "mono" }, "v" + m.version)),
      m.author ? row("Author", avatar(m.author, "worker", 24), m.author) : null,
      row("Contains", (d.kinds || []).map((k) => el("span", { class: "label-tag kind-" + k }, KIND_LABEL[k] || k))),
      d.entry ? row("Stars", "★ " + (d.entry.stars || 0)) : null,
      d.entry?.updatedAt ? row("Updated", ago(d.entry.updatedAt)) : null,
      m.license ? row("License", m.license) : null,
      m.minHobstack ? row("Needs", `HobStack ${m.minHobstack} or newer`) : null,
      ghUrl ? row("Source", el("a", { href: ghUrl, target: "_blank", rel: "noopener noreferrer" }, src.repo + (src.path ? "/" + src.path : "")))
        : src.folder ? row("Folder", el("span", { class: "mono gal-folder" }, src.folder)) : null,
      d.pkg ? row("Installed", d.pkg.uses ? `Used in ${plural(d.pkg.uses, "project", "projects")}` : "Not used yet") : null,
      (m.tags || []).length ? row("Tags", el("span", { class: "gal-tags" }, m.tags.map((t) => el("span", { class: "label-tag" }, t)))) : null),
    el("div", { class: "side-foot lib-side-foot gal-use" }, useNew, useOn,
      el("p", { class: "hint" }, "Nothing is changed until you review what the package adds and apply it."),
      remove));

  const readme = d.readme ? renderDoc(d.readme, {
    filePath: "README.md",
    // a stranger's README must not make the app load images from anywhere: they show their alt text
    externalImages: false,
    // only the package's own screenshot is served; other relative images show their alt text
    imageUrl: (p) => (d.screenshotUrl && /^screenshot\.(png|jpe?g|webp)$/i.test(p) ? d.screenshotUrl : null),
    hasFile: () => false,
    openFile: () => {},
  }) : el("p", { class: "hint" }, "This package has no README.");

  root.append(
    topbar("gallery-item"),
    el("div", { class: "lib-item gal-item" },
      el("div", { class: "lib-item-main" },
        el("nav", { class: "lib-crumbs", "aria-label": "Breadcrumb" },
          el("a", { href: "#/gallery" }, "Gallery"), el("span", { class: "crumb-sep", "aria-hidden": "true" }, "/"),
          el("span", { class: "current" }, m.name)),
        el("h1", { class: "gal-title" }, m.name),
        m.description ? el("p", { class: "lib-item-desc" }, m.description) : null,
        d.screenshotUrl ? el("img", { class: "gal-shot", src: d.screenshotUrl, alt: `${m.name} screenshot`, loading: "lazy" }) : null,
        contents(m),
        el("h2", { class: "lib-h spaced" }, "README"),
        el("div", { class: "gal-readme" }, readme)),
      side));
}

// contents: what the package holds (agents with their tools, roles, stages, recurring tasks, command rules,
// memory keys, brief). Risky tools and allow rules in amber.
function contents(m) {
  const w = m.workflow || {};
  const team = m.team?.agents || [];
  const sections = [];
  const add = (title, items) => { if (items.length) sections.push(el("section", { class: "gal-part" }, el("h3", { class: "lib-h" }, title), el("ul", { class: "gal-list" }, items))); };

  add(`Team · ${plural(team.length, "agent", "agents")}`, team.map((a) => el("li", {},
    el("span", { class: "gal-li-main" }, avatar(a.name, a.reportsTo ? "worker" : "lead", 24), el("strong", {}, a.name),
      a.role ? el("span", { class: "muted" }, a.role) : null,
      a.reportsTo ? el("span", { class: "hint" }, `reports to ${a.reportsTo}`) : el("span", { class: "hint" }, "talks to you")),
    (a.tools || []).some((t) => !ALWAYS_TOOLS.includes(t)) ? el("span", { class: "gal-tools" }, a.tools.filter((t) => !ALWAYS_TOOLS.includes(t)).map((t) => el("span", { class: "tool-tag" + (RISKY.includes(t) ? " risky" : "") }, t))) : null)));
  add(`Roles · ${(m.roles || []).length}`, (m.roles || []).map((r) => el("li", {},
    el("span", { class: "gal-li-main" }, el("strong", {}, r.title || r.id), el("code", { class: "muted" }, r.id),
      r.agent ? el("span", { class: "hint" }, `bound to ${r.agent}`) : null),
    r.description ? el("span", { class: "hint" }, r.description) : null)));
  add("Stages", (w.stages || []).map((s) => el("li", {},
    el("span", { class: "gal-li-main" }, el("strong", {}, s.name), el("span", { class: "label-tag" }, s.kind),
      (s.roles || []).length ? el("span", { class: "hint" }, "roles: " + s.roles.join(", ")) : null))));
  add("Recurring tasks", (w.recurring || []).map((r) => el("li", {},
    el("span", { class: "gal-li-main" }, el("strong", {}, r.title)),
    el("span", { class: "hint" }, describeSchedule(r.schedule) + (r.role ? ` · role ${r.role}` : " · the first stage") + (r.autoAccept ? " · accepted automatically" : "")))));
  add("Command rules", (w.commandRules || []).map((r) => el("li", { class: r.mode === "allow" ? "risky" : null },
    el("span", { class: "gal-li-main" }, el("code", {}, r.prefix), el("span", { class: "pill pill-rule-" + r.mode }, r.mode)))));
  add("Memory", (w.memory || []).map((e) => el("li", {},
    el("span", { class: "gal-li-main" }, el("code", {}, e.key)), e.summary ? el("span", { class: "hint" }, e.summary) : null)));
  if (w.brief && (w.brief.goal || w.brief.context)) {
    add("Brief", [el("li", {}, el("span", { class: "hint" }, [w.brief.goal ? "a goal" : null, w.brief.context ? "a context" : null].filter(Boolean).join(" and ") + " for an empty brief"))]);
  }
  return el("div", { class: "gal-contents" }, el("h2", { class: "lib-h" }, "What it contains"), sections);
}

// ---------- the project picker ----------

// pickProject: a small modal with the projects (the cached list, refreshed when stale); onPick(project).
export function pickProject(onPick) {
  const input = el("input", { type: "search", class: "picker-search", placeholder: "Search projects…", "aria-label": "Search projects", autocomplete: "off" });
  const list = el("div", { class: "gal-picker-list", role: "listbox" });
  let projects = cachedProjects() || [];
  let active = 0;
  let shown = [];
  const close = () => { overlay.remove(); };
  const choose = (p) => { close(); onPick(p); };
  function draw() {
    const q = fold(input.value.trim());
    shown = projects.filter((p) => !q || fold(p.name).includes(q) || fold(p.category).includes(q));
    if (active >= shown.length) active = 0;
    list.replaceChildren(...(shown.length ? shown.map((p, i) => el("button", {
      type: "button", class: "gal-picker-row" + (i === active ? " active" : ""), role: "option", "aria-selected": i === active ? "true" : "false",
      onclick: () => choose(p),
    }, el("span", { class: "gal-picker-name" }, p.name), p.category ? el("span", { class: "label-tag" }, p.category) : null))
      : [el("p", { class: "hint" }, projects.length ? "No project matches." : "No projects yet.")]));
  }
  input.addEventListener("input", () => { active = 0; draw(); });
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (shown.length) active = (active + (e.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length;
      draw();
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (shown[active]) choose(shown[active]);
    }
  });
  const overlay = el("div", { class: "modal-overlay", onclick: (e) => { if (e.target === overlay) close(); } },
    el("div", { class: "modal lib-form gal-picker", role: "dialog", "aria-modal": "true", "aria-label": "Use on a project" },
      el("div", { class: "lib-form-body" },
        el("h2", {}, "Use on a project"),
        el("p", { class: "hint" }, "Next you review what the package adds to the project; nothing changes until you apply it."),
        input, list),
      el("div", { class: "lib-form-foot" }, el("span", { class: "grow" }), el("button", { type: "button", class: "btn ghost", onclick: close }, "Cancel"))));
  overlay.addEventListener("keydown", (e) => { if (e.key === "Escape") close(); });
  document.body.append(overlay);
  draw();
  input.focus();
  if (projectsStale()) loadProjects().then((fresh) => { projects = fresh; draw(); }).catch((err) => toast(err.message));
}
