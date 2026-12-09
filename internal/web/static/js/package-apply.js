import { api } from "./api.js";
import { el, avatar, toast, topbar, TOOLS } from "./ui.js";
import { describeSchedule, applySummary } from "./gallery-logic.js";

// Applying a community package to a project (#/p/<pid>/apply/<packageId>) and the preview renderer it uses,
// shared with the wizard's step 3 for a new project. The server plans everything (POST /api/packages/{id}/preview):
// this page only edits the Choices, posts them back on every change and draws the Preview it gets. Apply posts
// the previewHash of the preview on screen as is; a 409 brings a fresh preview to check again.
// All the package's text comes from a stranger: only through el() / textContent.

const RISKY_TOOL = { packages: "installs packages", web: "searches the web" };
const ALWAYS_TOOLS = ["write", "shell"]; // every agent has them (store.AlwaysTools): not shown as tags
const TOOL_LABEL = Object.fromEntries(TOOLS.map((t) => [t.id, t.label]));
const RULE_FLAG = {
  allow: "Allows a command no rule covers yet",
  loosens: "Looser than the rule in force",
};
// skip reasons the user cannot change from here (the checkbox is off and disabled)
const FIXED_SKIPS = ["a stage with this name exists", "this key already exists in the memory", "the project already has a brief", "needs a stage"];
const isFixedSkip = (skip) => FIXED_SKIPS.includes(skip) || /^a project can have at most/.test(skip || "");

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
const lines = (text) => String(text || "").replace(/\s+$/, "").split("\n").length;

// clone: a deep copy of the choices, so an edit never touches the ones the preview on screen was made from
function clone(c) {
  return {
    team: !!c.team, under: c.under ?? null, renames: { ...(c.renames || {}) }, roles: { ...(c.roles || {}) },
    roleAgents: { ...(c.roleAgents || {}) },
    skipStages: [...(c.skipStages || [])], skipRecurring: [...(c.skipRecurring || [])], skipMemory: [...(c.skipMemory || [])],
    acceptRules: [...(c.acceptRules || [])], skipRules: [...(c.skipRules || [])], brief: !!c.brief,
    folder: c.folder || 0,
  };
}

// toggle: list with value added (on) or removed (off)
function toggle(list, value, on) {
  const rest = list.filter((x) => x !== value);
  return on ? [...rest, value] : rest;
}

// renderPreview draws a package's Preview into container (replacing what is there). Every edit calls
// onChange(nextChoices); the caller posts them to /preview and calls renderPreview again with the answer.
// opts.manifest: the package's manifest (schedules, the team's links); opts.agents: the project's live agents
// (for "Add under" and the role selects); opts.folders: the project's folders (a "Folder" select when there are
// several; 0 = the first folder); opts.newProject: the wizard's new project (no "Add under", roles map only
// to the package's own agents or stay unmapped; the team and the brief are edited in the wizard's own fields, so
// their sections are left out); opts.disabled: draw everything read-only (a request in flight).
export function renderPreview(container, preview, choices, onChange, opts = {}) {
  const m = opts.manifest || {};
  const agents = opts.newProject ? [] : (opts.agents || []);
  const pv = preview;
  // c follows the edits made on this drawing, so two quick edits before the next drawing both count
  let c = choices;
  const change = (fn) => { const next = clone(c); fn(next); c = next; onChange(next); };
  const dis = !!opts.disabled;

  const parts = [attention(pv), opts.newProject ? null : team(), roles(), workflow()].filter(Boolean);
  container.replaceChildren(...parts);
  container.classList.add("pa-preview");

  // ----- what needs a careful look: risky tools, loosening rules, the agents' instructions (always visible) -----
  function attention(pv) {
    const risky = pv.agents.filter((a) => a.flaggedTools.length);
    const rules = pv.rules.filter((r) => r.flag);
    // the wizard shows each agent's instructions in its own form
    const withText = opts.newProject ? [] : pv.agents.filter((a) => (a.instructions || "").trim());
    if (!risky.length && !rules.length && !withText.length) return null;
    const goTo = (id) => (e) => { e.preventDefault(); container.querySelector(`#${id}`)?.scrollIntoView({ block: "start", behavior: "smooth" }); };
    const head = opts.newProject ? "Check before creating" : "Check before applying";
    return el("section", { class: "pa-attention", "aria-label": head },
      el("h2", {}, el("span", { class: "dot-amber" }), head),
      el("ul", {},
        risky.length ? el("li", {}, el("strong", {}, plural(risky.length, "agent", "agents")), " can reach outside their folder: ",
          risky.map((a, i) => [i ? ", " : "", el("span", { class: "pa-name" }, a.finalName), ` (${a.flaggedTools.join(", ")})`])) : null,
        rules.length ? el("li", {}, el("strong", {}, plural(rules.length, "command rule", "command rules")), " would let agents run more: ",
          rules.map((r, i) => [i ? ", " : "", el("code", {}, r.prefix), ` ${r.mode}`]),
          rules.some((r) => !r.checked) ? el("span", { class: "muted" }, ". Left out unless you tick them.") : null) : null,
        withText.length ? el("li", {}, el("a", { href: "#", onclick: goTo("pa-team") },
          `${plural(withText.length, "agent", "agents")} with instructions — read them`),
        el("span", { class: "muted" }, ": they say how each agent works in your project.")) : null));
  }

  // ----- the team -----
  function team() {
    if (!m.team?.agents?.length) return null;
    const on = el("input", { type: "checkbox", checked: c.team, disabled: dis,
      onchange: () => change((n) => { n.team = on.checked; }) });
    let under = null;
    if (!opts.newProject && c.team) {
      const sel = el("select", { "aria-label": "Add under", disabled: dis, value: c.under == null ? "" : String(c.under),
        onchange: () => change((n) => { n.under = sel.value === "" ? null : Number(sel.value); }) },
      el("option", { value: "" }, "As roots (they talk to you)"),
      agents.map((a) => el("option", { value: String(a.id) }, a.name + (a.role ? ` — ${a.role}` : ""))));
      under = el("label", { class: "pa-under" }, el("span", { class: "label" }, "Add under"), sel,
        el("span", { class: "hint" }, "The package's top agents report to this agent."));
    }
    let folder = null;
    const folders = opts.folders || [];
    if (!opts.newProject && c.team && folders.length > 1) {
      // the first folder is 0 in the choices (the default); the others go by id
      const sel = el("select", { "aria-label": "Folder", disabled: dis,
        onchange: () => change((n) => { n.folder = sel.value === String(folders[0].id) ? 0 : Number(sel.value); }) },
      folders.map((f) => el("option", { value: String(f.id) }, f.name ? `${f.name} — ${f.path}` : f.path)));
      sel.value = String(c.folder || folders[0].id);
      folder = el("label", { class: "pa-under" }, el("span", { class: "label" }, "Folder"), sel,
        el("span", { class: "hint" }, "The new agents work and write in this folder."));
    }
    const rows = pv.agents.map((a) => agentRow(a));
    return el("section", { class: "section pa-section", id: "pa-team" },
      el("div", { class: "section-head" },
        el("label", { class: "check" }, on, el("h2", {}, `Team · ${plural(m.team.agents.length, "agent", "agents")}`)),
        el("span", { class: "hint" }, c.team ? "New agents; a name already taken gets a number." : "The team is not added.")),
      under, folder,
      rows.length ? el("div", { class: "pa-agents" }, rows) : null);
  }

  function agentRow(a) {
    const name = el("input", { type: "text", class: "pa-rename", value: a.finalName, maxlength: "40", disabled: dis,
      "aria-label": `Name for ${a.name}`,
      // on change (not on every key): each edit asks the server for a new preview
      onchange: () => change((n) => {
        const v = name.value.trim();
        if (!v || v === a.name) delete n.renames[a.name]; else n.renames[a.name] = v;
      }) });
    const flagged = a.flaggedTools.length > 0;
    const text = (a.instructions || "").trim();
    return el("div", { class: "pa-agent" + (flagged ? " flagged" : "") },
      el("div", { class: "pa-agent-head" },
        avatar(a.finalName, "worker", 28), name,
        a.role ? el("span", { class: "muted pa-role" }, a.role) : null,
        el("span", { class: "grow" }),
        el("span", { class: "pa-tools" }, a.tools.filter((t) => !ALWAYS_TOOLS.includes(t)).map((t) => el("span", {
          class: "tool-tag" + (RISKY_TOOL[t] ? " risky" : ""), title: RISKY_TOOL[t] ? `This agent ${RISKY_TOOL[t]}` : TOOL_LABEL[t] || t,
        }, t)))),
      text ? el("details", { class: "pa-instr" },
        el("summary", {}, `Instructions · ${plural(lines(text), "line", "lines")}`),
        el("pre", { class: "md-pre pa-instr-text" }, text)) : null);
  }

  // ----- roles: which agent of the project does each role's work -----
  function roles() {
    if (!pv.roles.length) return null;
    const unmappedUse = (id) => {
      const reason = "role " + id + " not mapped";
      const n = [...pv.stages, ...pv.recurring].filter((it) => it.skip === reason).length;
      return n ? `Not mapped: ${plural(n, "item", "items")} below ${n === 1 ? "is" : "are"} skipped` : "";
    };
    // the package's agents (pv.agents is filled only when the team is applied): any of them can take a role, by
    // its original name (choices.roleAgents); the option shows the final name. Value "pkg:<original name>".
    const pkgValue = (a) => "pkg:" + a.name;
    const byName = (name) => (name ? pv.agents.find((a) => a.name.toLowerCase() === name.toLowerCase()) : null);
    const rows = pv.roles.map((r) => {
      const boundAgent = byName(r.bound);
      // the select's value: a package agent picked for the role, else the bound one (roles 0), else an agent id
      const picked = byName(c.roleAgents?.[r.id]);
      const id = c.roles?.[r.id] ?? -1;
      const value = c.roleAgents?.[r.id] ? (picked ? pkgValue(picked) : "-1")
        : id === 0 ? (boundAgent ? pkgValue(boundAgent) : "-1") : String(id);
      const options = [el("option", { value: "-1" }, "Not mapped")];
      if (pv.agents.length) {
        const team = pv.agents.map((a) => el("option", { value: pkgValue(a) },
          a.finalName + (opts.newProject ? "" : " (new, from the package)")));
        options.push(agents.length ? el("optgroup", { label: "From the package" }, team) : team);
      }
      if (agents.length) {
        const own = agents.map((a) => el("option", { value: String(a.id) }, a.name + (a.id === r.suggested ? " (suggested)" : "")));
        options.push(pv.agents.length ? el("optgroup", { label: "Your agents" }, own) : own);
      }
      const sel = el("select", { "aria-label": `Agent for ${r.title || r.id}`, disabled: dis,
        onchange: () => change((n) => {
          if (sel.value.startsWith("pkg:")) {
            n.roles[r.id] = 0;
            n.roleAgents[r.id] = sel.value.slice(4);
          } else {
            n.roles[r.id] = Number(sel.value);
            delete n.roleAgents[r.id];
          }
        }) }, options);
      // a value with no option (an agent gone) shows as Not mapped
      sel.value = value;
      if (sel.value !== value) sel.value = "-1";
      const note = unmappedUse(r.id);
      // on a new project the team is the wizard's: the agent the package gives the role to may be renamed or left out
      const gone = opts.newProject && r.bound && !boundAgent && sel.value === "-1";
      return el("tr", {},
        el("td", {}, el("strong", {}, r.title || r.id), " ", el("code", { class: "muted" }, r.id),
          r.description ? el("div", { class: "hint" }, r.description) : null),
        el("td", { class: "pa-role-pick" }, sel,
          gone ? el("div", { class: "hint" }, `The package gives this role to ${r.bound}, who is no longer in the team. Pick another agent for it.`) : null,
          note ? el("div", { class: "pa-skip warn" }, note) : null));
    });
    return el("section", { class: "section pa-section" },
      el("div", { class: "section-head" }, el("h2", {}, "Roles"),
        el("span", { class: "hint" }, "The package's stages and recurring tasks go to the agent you pick for their role.")),
      el("table", { class: "pa-roles" }, el("tbody", {}, rows)));
  }

  // ----- the workflow items -----
  function workflow() {
    const groups = [];
    const item = ({ checked, disabled, onToggle, label, detail, skip, flag, extra }) => {
      const box = el("input", { type: "checkbox", checked, disabled: dis || disabled, onchange: () => onToggle(box.checked) });
      return el("label", { class: "pa-item check" + (flag ? " flagged" : "") + (skip && skip !== "not selected" ? " skipped" : "") },
        box,
        el("span", { class: "pa-item-main" },
          el("span", { class: "pa-item-label" }, label, extra),
          detail ? el("span", { class: "hint" }, detail) : null,
          flag ? el("span", { class: "pa-flag" }, flag) : null,
          skip && skip !== "not selected" ? el("span", { class: "pa-skip" }, "Skipped: " + skip) : null));
    };
    const group = (title, hint, items) => {
      if (items.length) groups.push(el("div", { class: "pa-group" }, el("h3", { class: "lib-h" }, title, hint ? el("span", { class: "hint" }, " · " + hint) : null), items));
    };
    const w = m.workflow || {};

    group("Stages", "added after the project's own", pv.stages.map((it) => item({
      checked: !it.skip, disabled: isFixedSkip(it.skip),
      onToggle: (on) => change((n) => { n.skipStages = toggle(n.skipStages, it.index, !on); }),
      label: el("strong", {}, it.label), detail: it.detail, skip: it.skip,
    })));
    group("Recurring tasks", null, pv.recurring.map((it) => {
      const r = (w.recurring || [])[it.index];
      // the schedule in words from the manifest, then who gets it (the part of the server's detail after " · ")
      const who = (it.detail || "").split(" · ").slice(1).join(" · ");
      const detail = r ? [describeSchedule(r.schedule), who].filter(Boolean).join(" · ") : it.detail;
      return item({
        checked: !it.skip, disabled: isFixedSkip(it.skip),
        onToggle: (on) => change((n) => { n.skipRecurring = toggle(n.skipRecurring, it.index, !on); }),
        label: el("strong", {}, it.label), detail, skip: it.skip,
      });
    }));
    group("Command rules", "compared with the rules in force here, global ones included", pv.rules.map((r) => item({
      checked: r.checked,
      onToggle: (on) => change((n) => {
        if (r.flag) n.acceptRules = toggle(n.acceptRules, r.prefix, on);
        else n.skipRules = toggle(n.skipRules, r.prefix, !on);
      }),
      label: [el("code", {}, r.prefix), " ", el("span", { class: "pill pill-rule-" + r.mode }, r.mode)],
      detail: r.effective ? `Now: ${r.effective}` : "Now: no rule",
      flag: r.flag ? RULE_FLAG[r.flag] + (r.checked ? "" : ". Tick it to add it.") : "",
    })));
    group("Memory", "only new keys", pv.memory.map((it) => item({
      checked: !it.skip, disabled: isFixedSkip(it.skip),
      onToggle: (on) => change((n) => { n.skipMemory = toggle(n.skipMemory, it.label, !on); }),
      label: el("code", {}, it.label), detail: it.detail, skip: it.skip,
    })));
    if (pv.brief && !opts.newProject) {
      group("Brief", "only fills empty fields", [item({
        checked: !pv.brief.skip, disabled: isFixedSkip(pv.brief.skip),
        onToggle: (on) => change((n) => { n.brief = on; }),
        label: el("strong", {}, "Brief"), detail: pv.brief.detail, skip: pv.brief.skip,
      })]);
    }
    if (!groups.length) return null;
    return el("section", { class: "section pa-section" },
      el("div", { class: "section-head" }, el("h2", {}, "Workflow"), el("span", { class: "hint" }, "Untick what you do not want.")),
      groups);
  }
}

// ---------- the page ----------

export async function packageApplyView(root, projectId, packageId) {
  let [project, pkg] = await Promise.all([api(`/api/projects/${projectId}`), api(`/api/packages/${packageId}`)]);
  let state = await api(`/api/packages/${packageId}/preview`, { method: "POST", body: { projectId } }); // {preview, choices, previewHash}
  let good = state; // the last answer of the server (state may hold choices still being planned)
  const m = pkg.manifest;
  let pending = 0; // preview requests in flight: Apply waits, so it never posts a hash for other choices
  let seq = 0;
  let done = false;
  let applying = false; // the apply request is in flight: everything is read-only

  const previewBox = el("div");
  const summary = el("span", { class: "pa-summary" });
  const apply = el("button", { type: "button", class: "btn primary" }, "Apply");
  const foot = el("div", { class: "pa-foot" }, summary, el("span", { class: "grow" }),
    el("a", { class: "btn ghost", href: `#/gallery/installed/${packageId}` }, "Cancel"), apply);
  const liveAgents = () => project.agents || []; // GET /api/projects/{id} lists only live agents

  root.append(
    topbar([["Projects", "#/"], [project.name, `#/p/${projectId}`], ["Use a package", null]]),
    el("div", { class: "page pa-page" },
      el("div", { class: "pa-head" },
        el("p", { class: "lib-crumbs" }, el("a", { href: `#/gallery/installed/${packageId}` }, `${m.name} v${m.version}`)),
        el("h1", {}, `Use ${m.name} on ${project.name}`),
        m.description ? el("p", { class: "lib-item-desc" }, m.description) : null),
      previewBox, foot));

  function draw() {
    renderPreview(previewBox, state.preview, state.choices, onChange,
      { manifest: m, agents: liveAgents(), folders: project.folders || [], disabled: done || applying });
    const s = applySummary(state.preview);
    summary.textContent = done ? "Applied." : s ? `Adds ${s}.` : "Nothing selected to add.";
    updateApply();
  }

  // updateApply: Apply is usable only on a preview the server made for the choices on screen
  function updateApply() {
    apply.disabled = done || applying || pending > 0 || !applySummary(state.preview);
  }

  async function onChange(next) {
    const my = ++seq;
    pending++;
    state = { ...state, choices: next }; // the boxes keep what the user just ticked while the server plans
    apply.disabled = true;
    try {
      const res = await api(`/api/packages/${packageId}/preview`, { method: "POST", body: { projectId, choices: next } });
      if (my === seq) state = good = res;
    } catch (err) {
      if (my === seq) state = good; // back to the last preview the server made
      toast(err.message);
    } finally {
      pending--;
      if (my === seq) draw();
      else if (pending === 0) updateApply(); // an older answer came last: the newest one is already drawn
    }
  }

  apply.addEventListener("click", async () => {
    if (pending > 0 || applying || done) return; // a preview for newer choices is still on its way
    applying = true;
    draw();
    apply.textContent = "Applying…";
    try {
      await api(`/api/packages/${packageId}/apply`, { method: "POST",
        body: { projectId, choices: state.choices, previewHash: state.previewHash } });
      done = true;
      toast(`${m.name} applied to ${project.name}`, "ok", { label: "Open project", onClick: () => { location.hash = `#/p/${projectId}`; } });
      foot.replaceChildren(el("span", { class: "pa-summary ok" }, `Applied to ${project.name}.`), el("span", { class: "grow" }),
        el("a", { class: "btn ghost", href: "#/gallery" }, "Back to the Gallery"),
        el("a", { class: "btn primary", href: `#/p/${projectId}` }, "Open project"));
    } catch (err) {
      if (err.status === 409 && err.data?.preview) {
        // the project changed since this preview: the server planned again on what is there now
        state = good = { preview: err.data.preview, choices: err.data.choices, previewHash: err.data.previewHash };
        // and the agents offered in "Add under" and the role selects are read again (one may be gone)
        try { project = await api(`/api/projects/${projectId}`); } catch { /* keep the list we have */ }
        toast("The project changed; check again");
      } else {
        toast(err.message);
      }
    } finally {
      applying = false;
      apply.textContent = "Apply";
      draw(); // after a success done keeps everything read-only
    }
  });

  draw();
}
