package pkgs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/schedule"
	"hobstack/internal/store"
)

func i64(v int64) *int64 { return &v }

// shareSource: Ana (lead) -> Bob (reviewed by Cara), Cara; one stage with Cara, one weekly task for Ana.
func shareSource() ShareSource {
	return ShareSource{
		Project: store.Project{ID: 1, Name: "Shop", Goal: "Sell things", Workdir: "/home/u/shop", BudgetUSD: 5, Autonomy: true,
			Folders: []store.Folder{{ID: 1, Name: "web", Path: "/home/u/shop"}}, AccountID: i64(3)},
		Agents: []store.Agent{
			{ID: 1, Name: "Ana", Role: "Tech lead", Tools: []string{"write", "shell"}, Instructions: "Split the work.", SessionID: "sess"},
			{ID: 2, Name: "Bob", Role: "Backend dev", ParentID: i64(1), ReviewerID: i64(3), Tools: []string{"write"},
				Instructions: "Look in /home/u/code/x for the API.\nUse token ghp_" + strings.Repeat("a", 36) + " to push.", FolderID: i64(1)},
			{ID: 3, Name: "Cara", Role: "Reviewer", ParentID: i64(1), Tools: []string{"write"}},
		},
		Stages: []store.Stage{{ID: 1, Name: "Review", Kind: "check", AgentIDs: []int64{3}}},
		Recurring: []store.RecurringTask{{ID: 1, Title: "Audit", Description: "Check deps", AssigneeID: i64(1),
			Schedule: schedule.Spec{Kind: schedule.KindWeekly, At: "09:00", Weekdays: 1<<1 | 1<<5}}},
		Rules:  []store.CommandRule{{Prefix: "rm -rf", Mode: "block"}},
		Memory: []store.Memory{{Key: "conventions.api", Summary: "REST", Body: "Use REST"}, {Key: "notes.x", Summary: "x"}},
		Home:   "/home/u",
	}
}

func TestExportTeamAndWorkflow(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	p.Name = "Shop crew"
	m, warns, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Team.Agents) != 3 || m.Team.Agents[1].ReportsTo != "Ana" || m.Team.Agents[1].ReviewedBy != "Cara" {
		t.Fatalf("team: %+v", m.Team.Agents)
	}
	// Ana (recurring) and Cara (stage) become roles bound to their agents, in agent order
	if len(m.Roles) != 2 || m.Roles[0].ID != "ana" || m.Roles[0].Agent != "Ana" || m.Roles[1].ID != "cara" {
		t.Fatalf("roles: %+v", m.Roles)
	}
	w := m.Workflow
	if w.Stages[0].Roles[0] != "cara" || w.Recurring[0].Role != "ana" ||
		strings.Join(w.Recurring[0].Schedule.Weekdays, ",") != "mon,fri" {
		t.Fatalf("workflow: %+v", w)
	}
	if w.Brief != nil || len(w.Memory) != 0 || len(w.CommandRules) != 1 {
		t.Fatalf("workflow parts: %+v", w)
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	for _, bad := range []string{"/home/u/shop", `"folder": "web"`, "accountId", "budget", "autonomy", "sess", "Sell things"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("json leaks %q", bad)
		}
	}
	if len(warns) != 2 {
		t.Fatalf("warnings: %+v", warns)
	}
}

func TestExportWarnings(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	p.Name = "Shop crew"
	m, warns, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Team.Agents[1].Instructions != src.Agents[1].Instructions {
		t.Fatal("warnings must not change the text")
	}
	w0, w1 := warns[0], warns[1]
	if w0.Field != "agents[1].instructions" || w0.Line != 1 || w0.Kind != "path" {
		t.Errorf("path warning: %+v", w0)
	}
	if w1.Field != "agents[1].instructions" || w1.Line != 2 || w1.Kind != "secret" {
		t.Errorf("secret warning: %+v", w1)
	}
	if strings.Contains(w1.Text, strings.Repeat("a", 36)) {
		t.Errorf("the warning repeats the secret: %q", w1.Text)
	}
}

// The path scan finds Unix and Windows home paths (Windows: either slash, any case) and "~/".
func TestScanTextHomePaths(t *testing.T) {
	paths := func(text, home string) []string {
		var out []string
		for _, w := range scanText("f", text, home) {
			if w.Kind == "path" {
				out = append(out, w.Text)
			}
		}
		return out
	}
	cases := []struct {
		text, home string
		want       int
	}{
		{"read /home/u/notes.md", "/home/u", 1},
		{"read /home/user/notes.md", "/home/u", 0}, // another user's folder, not under the home
		{`open C:\Users\Yzy\code\app`, `C:\Users\yzy`, 1},
		{`open c:/users/yzy/code and C:\USERS\YZY\x`, `C:\Users\yzy`, 2},
		{`open C:\Users\yzyx\code`, `C:\Users\yzy`, 0},
		{"cache in ~/.npm", "/home/u", 1},
		{"cache in ~/.npm", "", 1},
		{"read /home/u/notes.md", "", 0}, // no home known: only "~/" is found
		{"/Home/U/x", "/home/u", 0},      // a Unix home is case-sensitive
	}
	for _, c := range cases {
		if got := paths(c.text, c.home); len(got) != c.want {
			t.Errorf("scan %q (home %q) = %v, want %d", c.text, c.home, got, c.want)
		}
	}
}

func TestExportWarningFieldNames(t *testing.T) {
	src := shareSource()
	src.Agents = src.Agents[:1]
	src.Stages = nil
	src.Recurring[0].Description = "fine\nsee /home/u/x"
	src.Memory[0].Body = "key AKIA" + strings.Repeat("A", 16)
	src.Project.Context = "at /home/u/ctx"
	p := DefaultPicks(src, nil)
	p.Name, p.Brief, p.MemoryKeys = "X", true, []string{"conventions.api"}
	_, warns, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, w := range warns {
		got[w.Field] = w.Line
	}
	if got["workflow.recurring[0].description"] != 2 || got["workflow.memory[0].body"] != 1 || got["workflow.brief.context"] != 1 {
		t.Fatalf("warnings: %+v", warns)
	}
}

func TestExportDropsUnpickedLinks(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	p.Name = "Shop crew"
	p.Agents = []int64{2} // only Bob: boss and reviewer are gone
	m, _, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	a := m.Team.Agents[0]
	if a.ReportsTo != "" || a.ReviewedBy != "" {
		t.Fatalf("links kept: %+v", a)
	}
	// Cara's stage role stays, but unbound (she is not in the package)
	found := false
	for _, r := range m.Roles {
		if r.ID == "cara" {
			found = true
			if r.Agent != "" {
				t.Fatalf("role bound to an agent outside the package: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("no role for Cara")
	}
}

func TestExportBriefOffAndRoleTitles(t *testing.T) {
	src := shareSource()
	src.Project.Context = "context"
	p := DefaultPicks(src, nil)
	p.Name = "Shop crew"
	p.RoleTitles = map[string]string{"cara": "QA reviewer"}
	m, _, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Workflow.Brief != nil {
		t.Fatal("brief must be off by default")
	}
	if m.Roles[1].Title != "QA reviewer" {
		t.Fatalf("title: %+v", m.Roles[1])
	}
	p.Brief = true
	m, _, _ = Export(src, p)
	if m.Workflow.Brief == nil || m.Workflow.Brief.Context != "context" {
		t.Fatalf("brief: %+v", m.Workflow.Brief)
	}
}

func TestExportErrorsAndRoleIDs(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	p.Name = ""
	if _, _, err := Export(src, p); err == nil {
		t.Fatal("an empty name must fail Validate")
	}
	src.Agents[0].Name = "3D Artist!"
	src.Agents[2].Name = "3d artist"
	src.Stages[0].AgentIDs = []int64{1, 3}
	p = DefaultPicks(src, nil)
	p.Name = "N"
	m, _, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Roles[0].ID != "agent-3d-artist" || m.Roles[1].ID != "agent-3d-artist-2" {
		t.Fatalf("role ids: %+v", m.Roles)
	}
}

func TestDefaultPicksVersion(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	if p.Version != "1.0.0" || p.License != "MIT" || !p.Rules || p.Brief || len(p.Agents) != 3 || len(p.MemoryKeys) != 0 {
		t.Fatalf("defaults: %+v", p)
	}
	p = DefaultPicks(src, &store.PublishedPackage{Version: "1.2.0"})
	if p.Version != "1.2.1" {
		t.Fatalf("version: %s", p.Version)
	}
}

func TestWritePackage(t *testing.T) {
	src := shareSource()
	p := DefaultPicks(src, nil)
	p.Name = "Shop crew"
	m, _, err := Export(src, p)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "out", "pkg")
	if err := WritePackage(dir, m, Readme(m)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "hobstack.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(raw); err != nil {
		t.Fatalf("written manifest does not parse: %v", err)
	}
	if !strings.Contains(string(raw), "\n  \"schema\"") {
		t.Error("not indented with 2 spaces")
	}
	rd, _ := os.ReadFile(filepath.Join(dir, "README.md"))
	if !strings.Contains(string(rd), "# Shop crew") {
		t.Errorf("readme: %s", rd)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if err := WritePackage(link, m, "x"); err == nil {
		t.Fatal("a symlinked dir must be refused")
	}
}
