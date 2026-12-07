import { api } from "./api.js";
import { el, field, toast, topbar } from "./ui.js";
import { highlightInto } from "./highlight.js";
import { nextVersion, warningLabel } from "./gallery-logic.js";

// Share as template (#/p/<pid>/share): the project's team and workflow as a community package. The server
// builds everything (GET /api/projects/{id}/share is the draft: the default picks, the manifest, its README,
// the warnings and the state of `gh`); this page edits the picks, posts them to /share/preview on every
// change and shows the exact hobstack.json and the README (editable). Save to folder writes both files;
// Publish to GitHub saves them and pushes them through gh. Folders, account, budget, sessions, history and
// secrets never go in (the server leaves them out); texts that look personal only get a warning.

const WARN_KIND = { path: "a path in your home folder", secret: "looks like a secret" };

// parseTags: "php, laravel ,api" -> ["php", "laravel", "api"] (lowercase, no duplicates, no empty ones)
function parseTags(text) {
  const out = [];
  for (const t of String(text || "").split(",")) {
    const tag = t.trim().toLowerCase();
    if (tag && !out.includes(tag)) out.push(tag);
  }
  return out;
}

export async function packageShareView(root, projectId) {
  const [project, draft, commands, memory] = await Promise.all([
    api(`/api/projects/${projectId}`),
    api(`/api/projects/${projectId}/share`),
    api(`/api/projects/${projectId}/commands`).catch(() => ({ project: [] })),
    api(`/api/projects/${projectId}/memory`).catch(() => []),
  ]);
  const gh = draft.gh || { found: false, login: "", error: "" };
  // picks: what the user chose (SharePicks); the author comes from gh when the draft has none
  const picks = draft.picks;
  if (!picks.author && gh.login) picks.author = gh.login;
  // state: the server's last answer for the picks on screen
  let state = { manifest: draft.manifest, readme: draft.readme, warnings: draft.warnings || [], error: draft.error || "" };
  let readmeEdited = false; // once the user types in the README, a new preview no longer replaces it
  let seq = 0;
  let timer = null;
  let busy = false; // a save / publish in flight

  // ----- the package fields -----
  const input = (key, attrs = {}) => {
    const box = el("input", { type: "text", value: picks[key] || "", ...attrs,
      oninput: () => { picks[key] = box.value.trim(); later(); } });
    return box;
  };
  const name = input("name", { maxlength: 80 });
  const version = input("version", { maxlength: 40, placeholder: "1.0.0" });
  const license = input("license", { maxlength: 40, placeholder: "MIT" });
  const author = input("author", { maxlength: 80, placeholder: gh.login || "your GitHub name" });
  const description = el("textarea", { rows: 3, maxlength: 500, value: picks.description || "",
    placeholder: "What the team does and for which kind of project.",
    oninput: () => { picks.description = description.value.trim(); later(); } });
  const tags = el("input", { type: "text", value: (picks.tags || []).join(", "), placeholder: "e.g. laravel, php, api",
    oninput: () => { picks.tags = parseTags(tags.value); later(); } });

  // ----- what goes in -----
  // checkList: one checkbox per item; on/off adds/removes the item's id in picks[key]
  const checkList = (key, items, label, hint) => items.map((it) => {
    const box = el("input", { type: "checkbox", checked: (picks[key] || []).includes(it.id),
      onchange: () => {
        const rest = (picks[key] || []).filter((x) => x !== it.id);
        picks[key] = box.checked ? [...rest, it.id] : rest;
        now();
      } });
    return el("label", { class: "check sh-pick" }, box,
      el("span", { class: "sh-pick-main" }, el("span", { class: "sh-pick-label" }, label(it)), hint(it) ? el("span", { class: "hint" }, hint(it)) : null));
  });
  const group = (title, hint, rows, empty) => el("div", { class: "pa-group" },
    el("h3", { class: "lib-h" }, title, hint ? el("span", { class: "hint" }, " · " + hint) : null),
    rows.length ? rows : el("p", { class: "hint sh-empty" }, empty));

  const agents = project.agents || [];
  const ownRules = commands.project || [];
  const rulesBox = el("input", { type: "checkbox", checked: !!picks.rules && ownRules.length > 0, disabled: !ownRules.length,
    onchange: () => { picks.rules = rulesBox.checked; now(); } });
  const briefBox = el("input", { type: "checkbox", checked: !!picks.brief, disabled: !(project.goal || project.context),
    onchange: () => { picks.brief = briefBox.checked; now(); } });
  const memRows = memory.map((e) => {
    const box = el("input", { type: "checkbox", checked: (picks.memoryKeys || []).includes(e.key),
      onchange: () => {
        const rest = (picks.memoryKeys || []).filter((k) => k !== e.key);
        picks.memoryKeys = box.checked ? [...rest, e.key] : rest;
        now();
      } });
    return el("label", { class: "check sh-pick" }, box,
      el("span", { class: "sh-pick-main" }, el("code", { class: "sh-pick-label" }, e.key), e.summary ? el("span", { class: "hint" }, e.summary) : null));
  });

  const picksSection = el("section", { class: "section sh-section" },
    el("div", { class: "section-head" }, el("h2", {}, "What goes in"),
      el("span", { class: "hint" }, "Folders, the account, budgets, sessions, history and secrets never do.")),
    group("Agents", "links to agents left out are dropped",
      checkList("agents", agents, (a) => el("strong", {}, a.name), (a) => a.role), "This project has no agents."),
    group("Stages", "their agents become roles",
      checkList("stages", project.stages || [], (s) => el("strong", {}, s.name), (s) => s.kind === "check" ? "check" : "work"), "No stages."),
    group("Recurring tasks", "their agent becomes a role",
      checkList("recurring", project.recurring || [], (r) => el("strong", {}, r.title), (r) => [r.scheduleText, r.assignee].filter(Boolean).join(" · ")), "No recurring tasks."),
    group("Command rules", "only this project's own, not the global ones", [
      el("label", { class: "check sh-pick" }, rulesBox,
        el("span", { class: "sh-pick-main" },
          el("span", { class: "sh-pick-label" }, ownRules.length ? `This project's ${ownRules.length === 1 ? "rule" : `${ownRules.length} rules`}` : "This project has no own rules"),
          ownRules.length ? el("span", { class: "sh-rules" }, ownRules.map((r) => el("span", { class: "sh-rule" }, el("code", {}, r.prefix), " ",
            el("span", { class: "pill pill-rule-" + r.mode }, r.mode)))) : null)),
    ], ""),
    group("Brief", "off by default", [
      el("label", { class: "check sh-pick" }, briefBox,
        el("span", { class: "sh-pick-main" }, el("span", { class: "sh-pick-label" }, "The goal and the shared context"),
          el("span", { class: "hint" }, project.goal || project.context ? "They often describe your own project: read them before sharing." : "This project has no brief."))),
    ], ""),
    group("Memory", "off by default, per key", memRows, "No memory entries."));

  // ----- roles: one per agent a picked stage / recurring task uses; the title is editable -----
  // The table is rebuilt only when the set of role ids changes (a stage or an agent picked / left out). Otherwise the
  // inputs stay as they are (every preview after a keystroke calls drawRoles: rebuilding would take the focus and the
  // cursor away from the title being typed) and only the "Bound to" hints follow the preview.
  const rolesBox = el("div");
  let roleKey = null;               // the role ids drawn now, joined
  const roleHints = new Map();      // role id -> its hint element
  const roleHint = (r) => r.agent ? `Bound to ${r.agent}, who is in the package` : "Its agent is not in the package";
  function drawRoles() {
    const roles = state.manifest?.roles || [];
    const key = roles.map((r) => r.id).join("\n");
    if (key === roleKey) {
      for (const r of roles) { const h = roleHints.get(r.id); if (h) h.textContent = roleHint(r); }
      return;
    }
    roleKey = key;
    roleHints.clear();
    if (!roles.length) { rolesBox.replaceChildren(); return; }
    rolesBox.replaceChildren(el("section", { class: "section sh-section" },
      el("div", { class: "section-head" }, el("h2", {}, "Roles"),
        el("span", { class: "hint" }, "Whoever applies the package maps each role to one of their agents.")),
      el("table", { class: "pa-roles" }, el("tbody", {}, roles.map((r) => {
        // a title typed for this id before keeps its text (r.title is the one the server used)
        const title = el("input", { type: "text", value: picks.roleTitles?.[r.id] || r.title, maxlength: 40, "aria-label": `Title of the role ${r.id}`,
          oninput: () => { picks.roleTitles = { ...(picks.roleTitles || {}), [r.id]: title.value.trim() }; later(); } });
        const hint = el("div", { class: "hint" }, roleHint(r));
        roleHints.set(r.id, hint);
        return el("tr", {}, el("td", {}, el("code", {}, r.id), hint), el("td", { class: "pa-role-pick" }, title));
      })))));
  }

  // ----- the preview: warnings, hobstack.json, README -----
  const warnBox = el("div");
  const errBox = el("p", { class: "err", hidden: true });
  const jsonCode = el("code", { class: "language-json" });
  const jsonPre = el("pre", { class: "md-pre sh-json" }, jsonCode);
  const readme = el("textarea", { class: "sh-readme", rows: 18, spellcheck: "false",
    oninput: () => { readmeEdited = true; resetReadme.hidden = false; } });
  const resetReadme = el("button", { type: "button", class: "btn small ghost", hidden: true,
    onclick: () => { readmeEdited = false; resetReadme.hidden = true; readme.value = state.readme || ""; } }, "Use the generated README");
  const tabJSON = el("button", { type: "button", class: "btn small active", onclick: () => showTab("json") }, "hobstack.json");
  const tabReadme = el("button", { type: "button", class: "btn small", onclick: () => showTab("readme") }, "README.md");
  const readmePane = el("div", { class: "sh-readme-pane", hidden: true },
    el("div", { class: "sh-readme-head" }, el("span", { class: "hint" }, "Shown on the package page. Edit it as you like."), resetReadme), readme);
  function showTab(which) {
    tabJSON.classList.toggle("active", which === "json");
    tabReadme.classList.toggle("active", which === "readme");
    jsonPre.hidden = which !== "json";
    readmePane.hidden = which !== "readme";
  }

  function drawPreview() {
    const warns = state.warnings || [];
    warnBox.replaceChildren(warns.length ? el("section", { class: "pa-attention sh-warnings", "aria-label": "Check before sharing" },
      el("h2", {}, el("span", { class: "dot-amber" }), "Check before sharing"),
      el("p", { class: "hint" }, "These texts may hold something personal. Nothing is removed for you: change them in the agent or the memory, or leave them out."),
      el("ul", {}, warns.map((w) => el("li", {},
        el("strong", {}, warningLabel(w.field, state.manifest)), el("span", { class: "muted" }, ` · line ${w.line}`), ": ",
        WARN_KIND[w.kind] || w.kind, w.text ? [" ", el("code", {}, w.text)] : null)))) : "");
    errBox.textContent = state.error || "";
    errBox.hidden = !state.error;
    if (state.manifest) highlightInto(jsonCode, JSON.stringify(state.manifest, null, 2), "json");
    else jsonCode.textContent = "";
    if (!readmeEdited) readme.value = state.readme || "";
    drawRoles();
    updateActions();
  }

  // later: a typed field asks for a new preview once the typing pauses; now: a ticked box asks at once
  function later() { clearTimeout(timer); timer = setTimeout(refresh, 350); updateActions(true); }
  function now() { clearTimeout(timer); refresh(); }

  async function refresh() {
    const my = ++seq;
    updateActions(true);
    try {
      const res = await api(`/api/projects/${projectId}/share/preview`, { method: "POST", body: { picks } });
      if (my !== seq) return;
      state = { manifest: res.manifest, readme: res.readme, warnings: res.warnings || [], error: "" };
    } catch (err) {
      if (my !== seq) return;
      // a pick the package format refuses (an empty name, a bad version...): the old preview stays, marked
      state = { ...state, error: err.message };
    }
    drawPreview();
  }

  // ----- save and publish -----
  const folder = el("input", { type: "text", placeholder: "Default: ~/HobStack/packages/<name>", "aria-label": "Folder to save in" });
  const saveBtn = el("button", { type: "button", class: "btn", onclick: save }, "Save to folder");
  const publishBtn = el("button", { type: "button", class: "btn primary", onclick: publish }, "Publish to GitHub");
  const result = el("div", { class: "sh-result" });
  const ghReady = gh.found && !!gh.login;
  const ghLine = el("p", { class: "hint sh-gh" }, ghReady
    ? ["Signed in to GitHub as ", el("strong", {}, gh.login), ". The first publish creates a public repository and tags it ",
      el("code", {}, "hobstack-package"), "; later ones push a new version to it."]
    : !gh.found
      ? ["Publishing needs the GitHub CLI: install ", el("code", {}, "gh"), " (cli.github.com), run ", el("code", {}, "gh auth login"),
        " in a terminal, then reload this page. Save to folder works without it."]
      : ["The GitHub CLI is not signed in: run ", el("code", {}, "gh auth login"), " in a terminal, then reload this page.",
        gh.error ? el("span", { class: "sh-gh-err" }, " " + gh.error) : null]);

  // updateActions: Save / Publish only on a preview that matches the picks (pending = a preview is on its way)
  function updateActions(pending = false) {
    const ok = !busy && !pending && !state.error && !!state.manifest;
    saveBtn.disabled = !ok;
    publishBtn.disabled = !ok || !ghReady;
  }

  const body = () => ({ picks, readme: readmeEdited ? readme.value : "" });

  async function save() {
    busy = true;
    updateActions();
    try {
      const res = await api(`/api/projects/${projectId}/share/save`, { method: "POST", body: { ...body(), dir: folder.value.trim() } });
      result.replaceChildren(el("p", { class: "sh-ok" }, "Saved to ", el("code", {}, res.dir), "."));
      toast("Package saved", "ok");
    } catch (err) {
      result.replaceChildren(el("p", { class: "err" }, err.message));
    } finally {
      busy = false;
      updateActions();
    }
  }

  async function publish() {
    if (!confirm(`Publish ${picks.name} v${picks.version} to GitHub? The repository is public.`)) return;
    busy = true;
    publishBtn.textContent = "Publishing…";
    updateActions();
    result.replaceChildren(el("p", { class: "hint" }, "Running gh… this can take a minute."));
    try {
      const res = await api(`/api/projects/${projectId}/share/publish`, { method: "POST", body: body() });
      const published = picks.version;
      result.replaceChildren(
        el("p", { class: "sh-ok" }, `Published v${published} to `,
          el("a", { href: res.url, target: "_blank", rel: "noopener" }, res.repo), ". It will appear in the Gallery within 30 minutes."),
        res.output ? el("details", { class: "sh-output" }, el("summary", {}, "What gh did"), el("pre", { class: "md-pre" }, res.output)) : null);
      // the next publish must be a higher version
      picks.version = nextVersion(published);
      version.value = picks.version;
      now();
    } catch (err) {
      result.replaceChildren(el("p", { class: "err" }, err.message),
        err.data?.output ? el("pre", { class: "md-pre sh-output-fail" }, err.data.output) : null);
    } finally {
      busy = false;
      publishBtn.textContent = "Publish to GitHub";
      updateActions();
    }
  }

  // ----- the page -----
  root.append(
    topbar([["Projects", "#/"], [project.name, `#/p/${projectId}`], ["Share as template", null]]),
    el("div", { class: "page sh-page" },
      el("div", { class: "pa-head" },
        el("h1", {}, `Share ${project.name} as a template`),
        el("p", { class: "lib-item-desc" }, "Your team and workflow as a package anyone can use from the HobStack Gallery.")),
      el("div", { class: "sh-cols" },
        el("div", { class: "sh-main" },
          el("section", { class: "section sh-section" },
            el("h2", {}, "Package"),
            el("div", { class: "row" }, field("Name", name), field("Version", version, "Higher than the last one you published.")),
            field("Description", description),
            field("Tags", tags, "Comma separated; people search by them."),
            el("div", { class: "row" }, field("License", license), field("Author", author))),
          picksSection,
          rolesBox),
        el("aside", { class: "sh-side" },
          warnBox,
          errBox,
          el("section", { class: "section sh-preview" },
            el("div", { class: "section-head" }, el("h2", {}, "Preview"), el("span", { class: "grow" }), tabJSON, tabReadme),
            jsonPre, readmePane),
          el("section", { class: "section sh-actions" },
            field("Folder", folder, "Save to folder writes hobstack.json and README.md there and shows the folder."),
            el("div", { class: "actions" }, saveBtn, publishBtn),
            ghLine,
            result)))));
  drawPreview();
  return () => clearTimeout(timer);
}
