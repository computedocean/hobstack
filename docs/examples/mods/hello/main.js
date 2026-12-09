// The example mod: a "Hello" tab on every project that shows `git log -5 --oneline` of the project's first folder,
// and a Cmd/Ctrl+K command "Say hello" that shows a toast. See docs/mods.md for the hs API.
export function activate(hs) {
  const { el, button } = hs.ui;
  hs.css("style.css");

  hs.projectTab({
    id: "log",
    title: "Hello",
    render(box, ctx) {
      const folder = (ctx.project.folders || [])[0];
      const out = el("pre", { class: "hello-log" }, "Loading…");
      const load = async () => {
        if (!folder) { out.textContent = "This project has no folder."; return; }
        out.textContent = "Loading…";
        try {
          const res = await hs.exec("git", ["log", "-5", "--oneline"], { cwd: folder.path });
          out.textContent = res.code === 0 ? (res.stdout.trim() || "No commits yet.") : (res.stderr.trim() || `git exited with ${res.code}`);
        } catch (err) {
          out.textContent = err.message;
        }
      };
      box.append(el("div", { class: "hello-tab" },
        el("div", { class: "hello-head" },
          el("h2", {}, "Last commits"),
          folder ? el("span", { class: "hint" }, folder.path) : null,
          button("Refresh", load)),
        out));
      load();
      // the tab refreshes when a task of the project changes
      return hs.on("task", load);
    },
  });

  hs.command({
    id: "hi",
    title: "Say hello",
    words: ["greet", "example"],
    run: () => hs.toast("Hello from the example mod"),
  });
}
