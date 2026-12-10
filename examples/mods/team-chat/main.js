// Team chat: a "Chat" tab on every project that replaces the task board.
// - You talk with the root lead by default (the "To" menu reaches any agent of the team).
// - In the same thread you see what the agents tell each other on their tasks:
//   briefs, reports, feedback, questions (the Conversation tab of each task), marked with the task.
// - "Work notes" also shows what each agent writes while it works (off by default: it is a lot).
// The board stays reachable through the "Show the board" command (Cmd/Ctrl+K).

const TAB = "chat";
const MAX_TASKS = 40;
const PAGE = 200;          // messages drawn at first; "Show earlier" adds this many more      // conversations read at most (the most recently changed tasks)
const LONG = 700;          // above this many characters a team message starts folded
const POLL_MS = 15000;     // read the chats and the changed / busy tasks again (lost events, work notes)

export function activate(hs) {
  const { el, button, md, avatar } = hs.ui;
  hs.css("style.css");

  // ---- settings (read again now and then, so a change in Settings > Mods applies without a reload)
  let prefs = { replaceBoard: true, days: 3 };
  let prefsAt = 0;
  async function readPrefs() {
    if (Date.now() - prefsAt < 5000) return prefs;
    try {
      const s = await hs.settings();
      prefs = {
        replaceBoard: s.replaceBoard !== false,
        days: Number.isFinite(Number(s.days)) && Number(s.days) >= 0 ? Number(s.days) : 3,
      };
      prefsAt = Date.now();
    } catch { /* keep the last values */ }
    // style.css hides the Tasks tab and puts Chat first while this class is on
    document.documentElement.classList.toggle("tc-replace", prefs.replaceBoard);
    return prefs;
  }

  // ---- the chat replaces the board: #/p/<pid> and #/p/<pid>/tasks go to the chat tab,
  // unless the user asked for the board in this page ("Show the board" command)
  const boardWanted = new Set(); // project ids, as strings
  const chatHash = (pid) => `#/p/${pid}/mod/${hs.slug}.${TAB}`;
  async function onRoute({ route }) {
    readPrefs(); // keeps the tc-replace class in step with the setting
    const m = /^#\/p\/(\d+)(?:\/tasks)?\/?$/.exec(route || "");
    if (!m || boardWanted.has(m[1])) return;
    const { replaceBoard } = await readPrefs();
    if (replaceBoard && location.hash === route) location.replace(chatHash(m[1]));
  }
  hs.on("route", onRoute);
  onRoute({ route: location.hash });

  function showBoard(pid) {
    boardWanted.add(String(pid));
    hs.open(`/p/${pid}/tasks`);
  }

  hs.command({
    id: "board",
    title: "Show the board",
    words: ["tasks", "kanban", "columns"],
    scope: "project",
    run: (ctx) => showBoard(ctx.projectId),
  });
  hs.command({
    id: "open",
    title: "Open the team chat",
    words: ["chat", "lead", "conversation"],
    scope: "project",
    run: (ctx) => hs.open(chatHash(ctx.projectId)),
  });

  // ---- no one-to-one chat: the agents on the top bar, and any path that opens an agent's chat panel
  // ("Watch live", Enter in the search field...), lead to this chat with "To" set to that agent
  let toWanted = 0;      // the agent the chat should address next (taken by fillTo)
  let liveSetTo = null;  // set while the chat is drawn: (agentId) => void
  const pidNow = () => (/^#\/p\/(\d+)/.exec(location.hash) || [])[1] || "";
  async function chatWith(pid, name) {
    let id = 0;
    try { id = ((await hs.project(Number(pid))).agents || []).find((a) => a.name === name)?.id || 0; } catch { /* the lead */ }
    toWanted = id;
    if (liveSetTo && location.hash.split("?")[0] === chatHash(pid)) liveSetTo(id);
    else hs.open(chatHash(pid));
  }
  function onAgentClick(e) {
    if (!prefs.replaceBoard) return;
    const b = e.target.closest?.(".tb-team .team-face, .tb-team .team-root, .team-more .filter-item");
    const pid = pidNow();
    if (!b || !pid) return;
    e.preventDefault();
    e.stopPropagation();
    b.closest("details")?.removeAttribute("open");
    const name = b.matches(".filter-item") ? b.querySelector(".grow")?.textContent : (b.getAttribute("aria-label") || "").replace(/^Chat with /, "");
    chatWith(pid, name || "");
  }
  document.addEventListener("click", onAgentClick, true);
  // the agent panel on its Chat side: back to Details and closed; after a click / key of the user it also opens
  // this chat (a panel that was open when the page loaded only closes)
  let lastInput = 0;
  const touched = () => { lastInput = Date.now(); };
  document.addEventListener("pointerdown", touched, true);
  document.addEventListener("keydown", touched, true);
  function checkPanel() {
    if (!prefs.replaceBoard) return;
    const c = document.querySelector(".console");
    const pid = pidNow();
    if (!c || c.hidden || c.classList.contains("on-details") || !pid) return;
    const name = c.querySelector(".strip-agent.selected span")?.textContent || "";
    c.querySelector(".panel-tabs .panel-tab")?.click(); // Details: the panel remembers it
    c.querySelector(".drawer-close")?.click();
    if (Date.now() - lastInput < 2000) chatWith(pid, name);
  }
  const panelWatch = new MutationObserver(checkPanel);
  panelWatch.observe(document.body, { subtree: true, attributes: true, attributeFilter: ["class", "hidden"] });
  readPrefs().then(checkPanel);

  hs.projectTab({
    id: TAB,
    title: "Chat",
    render: (box, ctx) => chatView(box, ctx.project),
  });

  // ---- the view ----------------------------------------------------------------------------
  function chatView(box, initialProject) {
    const pid = initialProject.id;
    boardWanted.delete(String(pid)); // back on the chat: the board link leads here again
    let project = initialProject;
    let dead = false;

    const chats = new Map();  // agentId -> chat messages (since the last "New chat")
    const convs = new Map();  // taskId -> { task, items, key }
    const expanded = new Set();
    const pref = (k, d) => { const v = localStorage.getItem(`team-chat:${k}`); return v == null ? d : v === "1"; };
    const setPref = (k, v) => localStorage.setItem(`team-chat:${k}`, v ? "1" : "0");
    let replying = null; // the open question the composer answers (null = a normal message)
    let showTeam = pref("team", true);
    let showNotes = pref("notes", false);

    // head
    const teamBox = el("input", { type: "checkbox" });
    teamBox.checked = showTeam;
    teamBox.addEventListener("change", () => { showTeam = teamBox.checked; setPref("team", showTeam); draw(); });
    const notesBox = el("input", { type: "checkbox" });
    notesBox.checked = showNotes;
    notesBox.addEventListener("change", () => { showNotes = notesBox.checked; setPref("notes", showNotes); draw(); });
    const head = el("div", { class: "tc-head" },
      el("h2", { class: "tc-title" }, "Team chat"),
      el("span", { class: "tc-sub hint" }),
      el("span", { class: "tc-grow" }),
      el("label", { class: "tc-toggle", title: "What the agents tell each other on their tasks" }, teamBox, "Team talk"),
      el("label", { class: "tc-toggle", title: "What each agent writes while it works (a lot)" }, notesBox, "Work notes"));

    // thread
    const list = el("div", { class: "tc-list", role: "log", "aria-live": "polite" });
    const working = el("div", { class: "tc-working", hidden: true });

    // composer
    const to = el("select", { class: "tc-to", "aria-label": "To" });
    const input = el("textarea", { class: "tc-input", rows: 1, placeholder: "Message the lead… (Enter sends, Shift+Enter for a new line)" });
    const send = el("button", { type: "button", class: "btn primary tc-send" }, "Send");
    const picker = el("input", { type: "file", multiple: true, hidden: true });
    const attach = el("button", { type: "button", class: "btn ghost tc-attach", title: "Attach files (or paste / drop them here)", "aria-label": "Attach files" }, "📎");
    const chips = el("div", { class: "tc-chips", hidden: true });
    const askBar = el("div", { class: "tc-askbar", hidden: true });
    const replyBar = el("div", { class: "tc-replying", hidden: true });
    const composer = el("div", { class: "tc-composer-wrap" }, askBar, replyBar, chips,
      el("div", { class: "tc-composer" }, el("span", { class: "tc-to-label hint" }, "To"), to, attach, picker, input, send));

    box.append(el("div", { class: "tc-wrap" }, head, list, working, composer));

    // ---- agents
    const agents = () => (project.agents || []).filter((a) => !a.deleted);
    const byName = () => new Map(agents().map((a) => [a.name, a]));
    const openQs = () => (project.questions || []).filter((q) => q.status === "open");
    const isWorking = (a) => String(a.status || "").toLowerCase() === "working"; // the API says "Working"
    const kindOf = (a) => (a && (a.isLead || a.isRoot) ? "lead" : "worker");
    function lead() {
      const roots = agents().filter((a) => a.isRoot);
      return roots.find((a) => a.isLead) || roots[0] || agents()[0] || null;
    }
    function fillTo() {
      const l = lead();
      const ordered = [...agents()].sort((a, b) => (b.isRoot - a.isRoot) || (b.isLead - a.isLead) || a.name.localeCompare(b.name));
      const want = toWanted && ordered.some((a) => a.id === toWanted) ? toWanted : 0;
      if (want) toWanted = 0;
      const keep = want || Number(to.value) || 0;
      to.replaceChildren(...ordered.map((a) => el("option", { value: String(a.id) },
        a.name + (a.isRoot ? " (lead)" : a.isLead ? " (sub-lead)" : ""))));
      const pick = ordered.some((a) => a.id === keep) ? keep : (l ? l.id : 0);
      if (pick) to.value = String(pick);
      const target = agents().find((a) => a.id === Number(to.value));
      input.placeholder = target ? `Message ${target.name}… (Enter sends, Shift+Enter for a new line)` : "This project has no agents yet.";
      send.disabled = input.disabled = !target;
      head.querySelector(".tc-sub").textContent = l ? `with ${l.name} and the team` : "";
      if (replying) { // answer mode keeps its own target
        to.disabled = true;
        const name = agents().find((a) => a.id === replying.agentId)?.name || "the agent";
        input.placeholder = `Answer ${name}… (Enter sends, Shift+Enter for a new line)`;
        send.disabled = input.disabled = false;
      }
    }
    to.addEventListener("change", fillTo);

    // ---- loading
    async function loadProject() {
      project = await hs.project(pid);
      fillTo();
    }
    async function loadChat(agentId) {
      try {
        const r = await hs.api(`/api/agents/${agentId}/messages?chat=1`);
        chats.set(agentId, r.messages || []);
      } catch { /* a deleted agent: nothing */ }
    }
    async function loadConv(taskId) {
      try {
        const d = await hs.task(taskId);
        convs.set(taskId, { task: d.task, items: d.conversation || [] });
      } catch { convs.delete(taskId); }
    }
    // pool: run the jobs, at most n at a time
    async function pool(jobs, n = 4) {
      const queue = [...jobs];
      await Promise.all(Array.from({ length: Math.min(n, queue.length) }, async () => {
        while (queue.length && !dead) await queue.shift()();
      }));
    }
    // the tasks whose conversation is shown: the open ones and the ones finished in the last N days
    function chosenTasks() {
      const since = Date.now() - prefs.days * 86400000;
      return (project.tasks || [])
        .filter((t) => t.status !== "archived" && (t.status !== "done" || Date.parse(t.updatedAt) >= since))
        .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))
        .slice(0, MAX_TASKS);
    }
    const seenKey = new Map(); // taskId -> updatedAt last read
    async function loadAll() {
      await readPrefs();
      await loadProject();
      const tasks = chosenTasks();
      const keep = new Set(tasks.map((t) => t.id));
      for (const id of [...convs.keys()]) if (!keep.has(id)) convs.delete(id);
      const jobs = agents().map((a) => () => loadChat(a.id));
      // a task being worked on gets new work notes without changing updatedAt: always read again
      const busy = new Set(agents().filter((a) => isWorking(a) && a.workingTaskId).map((a) => a.workingTaskId));
      for (const t of tasks) {
        if (seenKey.get(t.id) === t.updatedAt && convs.has(t.id) && !busy.has(t.id)) continue;
        seenKey.set(t.id, t.updatedAt);
        jobs.push(() => loadConv(t.id));
      }
      await pool(jobs);
      draw(); // skips the redraw when nothing changed
    }

    // ---- building the thread
    function items() {
      const out = [];
      const said = new Set(); // what agents said in chat, so a work note with the same text is not shown twice
      const names = new Map(agents().map((a) => [a.id, a.name]));
      const qs = openQs();
      const askers = new Set(qs.map((q) => q.agentId));
      const qTasks = new Set(qs.filter((q) => q.taskId).map((q) => q.taskId));
      const taskById = new Map((project.tasks || []).map((t) => [t.id, t]));
      for (const q of qs) {
        out.push({ type: "question", at: q.createdAt, from: names.get(q.agentId) || "Agent", q, task: q.taskId ? taskById.get(q.taskId) : null });
      }
      for (const [agentId, msgs] of chats) {
        const name = names.get(agentId) || "Agent";
        for (const m of msgs) {
          if (m.kind === "event") {
            if (askers.has(agentId) && /^Asked you\b/.test(m.text)) continue; // the question card shows it
            // the short "T-4 reported" rows: the full message is in the team talk
            if (showTeam && /\bT-\d+\b/.test(m.text)) continue;
            out.push({ type: "sys", at: m.createdAt, text: m.text, agent: name });
            continue;
          }
          if (m.reply && m.taskId) continue; // an answer's note to the agent: the answer shows on its task (as HobStack's chat)
          const me = m.author === "user" || m.author === "You"; // the user's messages are stored with author "user"
          if (!me) said.add(m.author + "|" + m.text.slice(0, 300));
          out.push({ type: "chat", at: m.createdAt, from: me ? "You" : m.author, to: me ? name : "You", text: m.text, attachments: m.attachments || [] });
        }
      }
      if (showTeam || showNotes) {
        for (const { task, items: conv } of convs.values()) {
          for (const it of conv) {
            if (it.type === "event") {
              if (!showTeam || it.kind === "requested" || (it.from === "You" && it.kind !== "answered")) continue;
              if (it.kind === "asked" && qTasks.has(task.id)) continue; // the question card shows it
              out.push({ type: "team", at: it.at, from: it.from, to: it.to, kind: it.kind, text: it.text, task });
            } else if (it.type === "run" && showNotes) {
              if (said.has(it.from + "|" + it.text.slice(0, 300))) continue;
              out.push({ type: "note", at: it.at, from: it.from, text: it.text, task });
            }
          }
        }
      }
      out.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
      return out;
    }

    const KIND_LABEL = {
      created: "task", reported: "report", sent_back: "sent back", rejected: "rejected", approved: "approved",
      accepted: "accepted", user_accepted: "accepted", asked: "question", answered: "answer", comment: "comment",
      decided: "decision", closed: "closed", reopened: "reopened", unblocked: "unblocked", nudged: "nudge",
      left_for_user: "left for you", files_attached: "files", user_files: "files", memory: "memory",
    };
    const time = (at) => new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    const day = (at) => new Date(at).toLocaleDateString([], { weekday: "long", day: "numeric", month: "long" });

    function who(name) {
      const a = byName().get(name);
      return avatar(name || "?", a ? kindOf(a) : name === "You" ? "user" : "worker", 26);
    }

    function textNode(key, text) {
      const long = text.length > LONG;
      const body = el("div", { class: "tc-text" });
      const more = long ? el("button", { type: "button", class: "tc-more" }) : null;
      const paint = () => {
        const open = expanded.has(key);
        body.replaceChildren(md(long && !open ? text.slice(0, LONG).trimEnd() + "…" : text));
        if (more) more.textContent = open ? "Show less" : "Show more";
      };
      if (more) more.addEventListener("click", () => { expanded.has(key) ? expanded.delete(key) : expanded.add(key); paint(); });
      paint();
      return [body, more];
    }

    function taskChip(task) {
      return el("a", {
        class: "tc-task", href: `#/p/${pid}/tasks/${task.id}`, title: task.title,
        onclick: (e) => { e.preventDefault(); hs.openTask(task.id); },
      }, el("span", { class: "tc-task-num" }, `T-${task.number}`), el("span", { class: "tc-task-title" }, task.title));
    }

    // showImage: the modal with the thread's pictures, from the one pressed (HobStack's image viewer; a new tab if it
    // cannot load)
    function showImage(id) {
      const imgs = [...list.querySelectorAll("img[data-file]")].map((img) => ({
        src: `/api/files/${img.dataset.file}`, name: img.dataset.name, base: `/api/files/${img.dataset.file}`, id: img.dataset.file }));
      const at = Math.max(0, imgs.findIndex((x) => x.id === String(id)));
      import("/js/image-viewer.js").then((v) => v.openImage(imgs, at))
        .catch(() => window.open(`/api/files/${id}`, "_blank", "noopener"));
    }

    // an attached file: images as a thumbnail, the rest as a link (both open the file)
    function fileNode(a) {
      const href = `/api/files/${a.id}`;
      if ((a.mime || "").startsWith("image/") && !/svg/.test(a.mime)) {
        return el("a", { class: "tc-file-img", href, target: "_blank", rel: "noopener", title: a.name,
          // a click opens the picture in HobStack's image modal (the arrows move between the chat's pictures);
          // Cmd/Ctrl+click still opens it in a new tab
          onclick: (e) => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); showImage(a.id); } },
          el("img", { src: href, alt: a.name, loading: "lazy", "data-file": String(a.id), "data-name": a.name,
            // the image gets its height late: stay at the bottom if we were there
            onload: () => { if (Date.now() < stickUntil || list.scrollHeight - list.scrollTop - list.clientHeight < 260) list.scrollTop = list.scrollHeight; } }));
      }
      return el("a", { class: "tc-file", href, target: "_blank", rel: "noopener" }, "📎 " + a.name);
    }

    function node(it, i) {
      if (it.type === "question") {
        const q = it.q;
        return el("div", { class: "tc-msg them tc-question", id: `tc-q-${q.id}` },
          who(it.from),
          el("div", { class: "tc-bubble" },
            el("div", { class: "tc-meta" },
              el("strong", {}, it.from),
              el("span", { class: "tc-kind tc-ask" }, "asks you"),
              it.task ? taskChip(it.task) : null,
              el("time", { title: new Date(it.at).toLocaleString() }, time(it.at))),
            ...textNode(`q|${q.id}`, q.text),
            el("div", { class: "tc-q-actions" },
              ...(q.options || []).map((o) => button(o, () => answerQ(q, o), { title: "Send this answer" })),
              button(replying && replying.id === q.id ? "Answering…" : "Reply", () => startReply(q), { kind: "primary" }))));
      }
      if (it.type === "sys") return el("div", { class: "tc-sys" }, el("span", {}, it.text), el("time", {}, time(it.at)));
      const key = `${it.type}|${it.at}|${it.from}|${i}`;
      if (it.type === "chat") {
        const me = it.from === "You";
        return el("div", { class: `tc-msg ${me ? "me" : "them"}` },
          me ? null : who(it.from),
          el("div", { class: "tc-bubble" },
            el("div", { class: "tc-meta" },
              el("strong", {}, me ? "You" : it.from),
              me && it.to !== (lead() || {}).name ? el("span", { class: "tc-arrow" }, "→ " + it.to) : null,
              el("time", { title: new Date(it.at).toLocaleString() }, time(it.at))),
            ...textNode(key, it.text),
            it.attachments.length ? el("div", { class: "tc-files" }, it.attachments.map(fileNode)) : null));
      }
      // team talk and work notes: smaller, indented, marked with the task
      const label = it.type === "note" ? "working" : (KIND_LABEL[it.kind] || it.kind || "");
      return el("div", { class: `tc-team${it.type === "note" ? " note" : ""}` },
        who(it.from),
        el("div", { class: "tc-bubble" },
          el("div", { class: "tc-meta" },
            el("strong", {}, it.from),
            it.to && it.to !== it.from ? el("span", { class: "tc-arrow" }, "→ " + it.to) : null,
            label ? el("span", { class: "tc-kind" }, label) : null,
            taskChip(it.task),
            el("time", { title: new Date(it.at).toLocaleString() }, time(it.at))),
          ...textNode(key, it.text)));
    }

    let lastSig = "";
    let shown = PAGE;
    // after you send: go to the bottom now, and stay there while the message and the first answers arrive
    let stickUntil = 0;
    function toBottom() {
      stickUntil = Date.now() + 4000;
      const go = () => { list.scrollTop = list.scrollHeight; };
      go();
      requestAnimationFrame(go);
    }
    function draw() {
      if (dead) return;
      const every = items();
      const all = every.slice(-shown);
      const sig = every.length + "|" + shown + "|" + (all.length ? all[all.length - 1].at : "") + "|" + showTeam + showNotes + "|" + expanded.size + "|" + openQs().map((q) => q.id).join(",") + "|" + (replying ? replying.id : "");
      drawWorking();
      if (sig === lastSig) return;
      lastSig = sig;
      const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 80;
      const nodes = [];
      if (every.length > all.length) {
        nodes.push(el("div", { class: "tc-earlier" }, button(`Show earlier (${every.length - all.length})`, () => {
          const h = list.scrollHeight;
          shown += PAGE;
          draw();
          list.scrollTop += list.scrollHeight - h; // keep the view where it was
        })));
      }
      let lastDay = "";
      all.forEach((it, i) => {
        const d = day(it.at);
        if (d !== lastDay) { nodes.push(el("div", { class: "tc-day" }, el("span", {}, d))); lastDay = d; }
        nodes.push(node(it, i));
      });
      if (!all.length) {
        const l = lead();
        nodes.push(el("div", { class: "tc-empty" },
          el("p", {}, l ? `Nothing here yet. Write to ${l.name} below: ask for something, and the team's talk on the work shows up here too.` : "This project has no agents yet.")));
      }
      list.replaceChildren(...nodes);
      if (atBottom || !list.dataset.drawn || Date.now() < stickUntil) list.scrollTop = list.scrollHeight;
      list.dataset.drawn = "1";
    }

    // ---- questions: answered here (hs.answer), like in Needs you
    function drawAskBar() {
      const qs = openQs();
      if (replying && !qs.some((q) => q.id === replying.id)) { replying = null; paintReply(); } // answered elsewhere
      askBar.hidden = !qs.length || !!replying;
      const nameOf = (q) => agents().find((a) => a.id === q.agentId)?.name || "the agent";
      askBar.replaceChildren(el("span", { class: "tc-ask-dot", "aria-hidden": "true" }),
        el("span", { class: "tc-ask-text" }, qs.length === 1 ? `${nameOf(qs[0])} is waiting for your answer` : `${qs.length} questions are waiting for you`),
        ...qs.map((q) => button(qs.length === 1 ? "Answer" : `Answer ${nameOf(q)}`, () => {
          document.getElementById(`tc-q-${q.id}`)?.scrollIntoView({ block: "center", behavior: "smooth" });
          startReply(q);
        }, { kind: "primary" })));
    }
    function startReply(q) { replying = q; paintReply(); draw(); input.focus(); }
    function paintReply() {
      replyBar.hidden = !replying;
      to.disabled = !!replying;
      if (!replying) { replyBar.replaceChildren(); to.disabled = false; fillTo(); askBar.hidden = !openQs().length; return; }
      askBar.hidden = true;
      const name = agents().find((a) => a.id === replying.agentId)?.name || "the agent";
      replyBar.replaceChildren(
        el("span", { class: "tc-replying-text" }, "Answering ", el("strong", {}, name), ": ",
          el("span", { class: "tc-replying-q" }, replying.text)),
        el("button", { type: "button", class: "tc-chip-x", title: "Cancel the answer", "aria-label": "Cancel the answer",
          onclick: () => { replying = null; paintReply(); draw(); } }, "×"));
      input.placeholder = `Answer ${name}… (Enter sends, Shift+Enter for a new line)`;
      send.disabled = input.disabled = false;
    }
    async function answerQ(q, text) {
      try {
        const r = await hs.answer(q.id, text);
        if (replying && replying.id === q.id) { replying = null; input.value = ""; grow(); paintReply(); }
        hs.toast(r && r.taskRef ? `Answered · ${r.taskRef} continues the work` : "Answered");
        await loadProject();
        await loadChat(q.agentId);
        if (q.taskId) await loadConv(q.taskId);
        draw();
        toBottom();
      } catch (err) {
        hs.toast(err.message || String(err), { kind: "error" });
      }
    }

    function drawWorking() {
      drawAskBar();
      const busy = agents().filter((a) => isWorking(a));
      working.hidden = !busy.length;
      working.replaceChildren(...busy.map((a) => {
        const t = (project.tasks || []).find((x) => x.id === a.workingTaskId);
        return el("span", { class: "tc-busy" }, el("span", { class: "tc-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
          el("strong", {}, a.name), t ? " is working on " : " is working",
          t ? el("a", { class: "tc-busy-task", href: "#", title: t.title, onclick: (e) => { e.preventDefault(); hs.openTask(t.id); } }, `T-${t.number}`) : null);
      }));
    }

    // ---- sending
    // ---- files: paste (HobStack's own paste helper when it loads: all files copied in Finder), drop, the 📎 button
    let pending = [];
    let thumbOf = () => null, dropThumb = () => {};
    const MAX_FILE = 50 << 20;
    function addFiles(list) {
      const files = [...list].filter((f) => {
        if (f.size > MAX_FILE) { hs.toast(`${f.name} is over 50 MB`, { kind: "error" }); return false; }
        return true;
      });
      pending.push(...files);
      drawChips();
      input.focus();
    }
    function drawChips() {
      chips.hidden = !pending.length;
      chips.replaceChildren(...pending.map((f, i) => el("span", { class: "tc-chip", title: f.name },
        thumbOf(f), el("span", { class: "tc-chip-name" }, f.name),
        el("button", { type: "button", class: "tc-chip-x", "aria-label": `Remove ${f.name}`,
          onclick: () => { dropThumb(f); pending.splice(i, 1); drawChips(); } }, "×"))));
    }
    function clearFiles() { pending.forEach((f) => dropThumb(f)); pending = []; drawChips(); }
    import("/js/paste.js").then((p) => {
      thumbOf = p.fileThumb; dropThumb = p.releaseThumb;
      p.onPasteFiles(input, addFiles);
      drawChips();
    }).catch(() => {
      input.addEventListener("paste", (e) => {
        const files = [...(e.clipboardData?.files || [])];
        if (!files.length) return;
        if (!e.clipboardData.getData("text/plain")) e.preventDefault();
        addFiles(files);
      });
    });
    attach.addEventListener("click", () => picker.click());
    picker.addEventListener("change", () => { addFiles(picker.files); picker.value = ""; });
    const wrap = box.querySelector(".tc-wrap");
    wrap.addEventListener("dragover", (e) => { if ([...(e.dataTransfer?.types || [])].includes("Files")) { e.preventDefault(); wrap.classList.add("tc-drop"); } });
    wrap.addEventListener("dragleave", (e) => { if (!wrap.contains(e.relatedTarget)) wrap.classList.remove("tc-drop"); });
    wrap.addEventListener("drop", (e) => {
      wrap.classList.remove("tc-drop");
      if (!e.dataTransfer?.files?.length) return;
      e.preventDefault();
      addFiles(e.dataTransfer.files);
    });
    async function postWithFiles(agentId, text) {
      const fd = new FormData();
      fd.append("text", text);
      for (const f of pending) fd.append("files", f, f.name);
      const res = await fetch(`/api/agents/${agentId}/messages`, { method: "POST", headers: { "X-HobStack": "1" }, body: fd });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || res.statusText);
    }

    async function sendNow() {
      const text = input.value.trim();
      if (replying) {
        if (pending.length) { hs.toast("Files can't go with an answer: send them in a message after it.", { kind: "error" }); return; }
        if (!text) return;
        send.disabled = true;
        try { await answerQ(replying, text); } finally { send.disabled = false; input.focus(); }
        return;
      }
      const id = Number(to.value);
      if ((!text && !pending.length) || !id) return;
      send.disabled = true;
      try {
        if (pending.length) await postWithFiles(id, text);
        else await hs.sendMessage(id, text);
        input.value = "";
        clearFiles();
        grow();
        await loadChat(id);
        draw();
        toBottom();
      } catch (err) {
        hs.toast(err.message || String(err), { kind: "error" });
      } finally {
        send.disabled = false;
        input.focus();
      }
    }
    // grow: the field follows its text up to 240 px; the scrollbar appears only past that
    function grow() {
      input.style.height = "auto";
      const want = input.scrollHeight + (input.offsetHeight - input.clientHeight); // + the borders (border-box)
      input.style.height = Math.min(want, 240) + "px";
      input.style.overflowY = want > 240 ? "auto" : "hidden";
    }
    input.addEventListener("input", grow);
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); sendNow(); }
    });
    send.addEventListener("click", sendNow);

    // ---- live updates (only while this tab is drawn)
    const timers = new Map();
    function later(key, fn, ms = 250) {
      clearTimeout(timers.get(key));
      timers.set(key, setTimeout(async () => { timers.delete(key); if (!dead) { await fn(); draw(); } }, ms));
    }
    const offs = [
      hs.on("message", (m) => {
        if (m && m.projectId === pid && m.agentId) later("chat" + m.agentId, () => loadChat(m.agentId));
        else later("project", loadAll, 600);
      }),
      hs.on("task", (t) => {
        if (t && t.id && t.projectId === pid) {
          later("task" + t.id, async () => { await loadProject(); seenKey.set(t.id, t.updatedAt); await loadConv(t.id); });
        } else later("project", loadAll, 600);
      }),
      hs.on("agent", () => later("project", loadProject, 400)),
      hs.on("question", (q) => later("question", async () => {
        await loadProject();
        if (q && q.agentId) await loadChat(q.agentId);
        if (q && q.taskId) await loadConv(q.taskId);
      }, 300)),
    ];
    // events can be lost (the stream reconnects after sleep or a hidden tab, and mods are not told): read everything
    // again every 15 s and when the page comes back (only the changed tasks are fetched again)
    const refresh = () => later("poll", loadAll, 0);
    const poll = setInterval(() => { if (!dead && !document.hidden) refresh(); }, POLL_MS);
    const onVisible = () => { if (!document.hidden) refresh(); };
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("focus", onVisible);

    requestAnimationFrame(grow);
    liveSetTo = (id) => { toWanted = id; fillTo(); input.focus(); };
    fillTo();
    list.append(el("div", { class: "tc-empty hint" }, "Loading the conversation…"));
    loadAll().catch((err) => {
      list.replaceChildren(el("div", { class: "tc-empty" }, "Could not load the chat: " + (err.message || err)));
    });
    setTimeout(() => input.focus(), 50);

    return () => {
      dead = true;
      liveSetTo = null;
      clearFiles();
      clearInterval(poll);
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("focus", onVisible);
      for (const t of timers.values()) clearTimeout(t);
      offs.forEach((off) => off());
    };
  }

  return () => {
    document.removeEventListener("click", onAgentClick, true);
    document.removeEventListener("pointerdown", touched, true);
    document.removeEventListener("keydown", touched, true);
    panelWatch.disconnect();
    document.documentElement.classList.remove("tc-replace");
  };
}
