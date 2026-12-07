package pkgs

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"hobstack/internal/store"
)

// planManifest: a team of two (Ana leads, Bob reports to her and is reviewed by her) and a workflow
// with two roles, three stages (the third repeats a name), three recurring tasks, three rules and two memory keys.
const planManifest = `{
  "schema": 1, "name": "Laravel API team", "version": "1.2.0",
  "roles": [
    { "id": "lead", "title": "Lead", "agent": "Ana", "match": ["lead"] },
    { "id": "qa", "title": "QA", "match": ["qa", "test"] }
  ],
  "team": { "agents": [
    { "name": "Ana", "role": "Tech lead", "tools": ["write", "shell", "git"], "instructions": "Split the work." },
    { "name": "Bob", "role": "Backend dev", "reportsTo": "Ana", "reviewedBy": "Ana", "tools": ["write"] }
  ] },
  "workflow": {
    "brief": { "goal": "Ship the API", "context": "Laravel 11" },
    "stages": [
      { "name": "Build", "kind": "work", "roles": ["lead"] },
      { "name": "QA", "kind": "check", "roles": ["qa"] },
      { "name": "qa", "kind": "check", "roles": [] }
    ],
    "recurring": [
      { "title": "Weekly audit", "role": "lead", "schedule": { "kind": "weekly", "at": "09:00", "weekdays": ["mon"] } },
      { "title": "QA sweep", "role": "qa", "schedule": { "kind": "daily", "at": "10:00" } },
      { "title": "Triage", "schedule": { "kind": "every_hours", "everyHours": 4 } }
    ],
    "commandRules": [
      { "prefix": "git push", "mode": "allow" },
      { "prefix": "curl", "mode": "allow" },
      { "prefix": "rm -rf", "mode": "block" }
    ],
    "memory": [
      { "key": "conventions.api", "summary": "REST, JSON:API" },
      { "key": "team.style", "summary": "Small PRs" }
    ]
  }
}`

func planFixture(t *testing.T) (*Manifest, Target) {
	t.Helper()
	m, err := Parse([]byte(planManifest))
	if err != nil {
		t.Fatal(err)
	}
	tg := Target{
		Project: store.Project{ID: 1, Name: "Shop"},
		Agents: []store.Agent{
			{ID: 10, Name: "ana", Role: "Lead"},
			{ID: 11, Name: "Quinn", Role: "QA engineer"},
			{ID: 12, Name: "Dev", Role: "Backend"},
		},
		GlobalRules: []store.CommandRule{{Prefix: "git push", Mode: store.CmdAsk}},
		MemoryKeys:  map[string]bool{},
	}
	return m, tg
}

func TestSuggestRoles(t *testing.T) {
	_, tg := planFixture(t)
	roles := []Role{
		{ID: "qa", Match: []string{"qa", "test"}},
		{ID: "lead", Match: []string{"lead"}},
		{ID: "design", Match: []string{"designer", "ux"}},
	}
	got := SuggestRoles(roles, tg.Agents)
	if got["qa"] != 11 || got["lead"] != 10 || got["design"] != 0 {
		t.Fatalf("SuggestRoles = %v", got)
	}
}

func TestDefaultChoices(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	if !c.Team || c.Under != nil || c.Brief {
		t.Fatalf("defaults: %+v", c)
	}
	if c.Renames["Ana"] != "Ana 2" || len(c.Renames) != 1 {
		t.Fatalf("renames = %v", c.Renames)
	}
	if c.Roles["qa"] != 11 || c.Roles["lead"] != 10 {
		t.Fatalf("roles = %v", c.Roles)
	}
	// no match in the project: the role falls back to the package agent bound to it (team applied)
	tg.Agents = nil
	c = DefaultChoices(m, tg)
	if c.Roles["lead"] != 0 || c.Roles["qa"] != -1 {
		t.Fatalf("roles without agents = %v", c.Roles)
	}
	tg.NewProject = true
	if !DefaultChoices(m, tg).Brief {
		t.Fatal("a new project takes the brief by default")
	}
}

func TestPlanFlags(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	p := Plan(m, tg, c)

	if len(p.Agents) != 2 || !slices.Equal(p.Agents[0].FlaggedTools, []string{"shell"}) || len(p.Agents[1].FlaggedTools) != 0 {
		t.Fatalf("agents = %+v", p.Agents)
	}
	if p.Agents[0].FinalName != "Ana 2" || p.Agents[0].Instructions != "Split the work." {
		t.Fatalf("agent 0 = %+v", p.Agents[0])
	}
	want := []PreviewRule{
		{Prefix: "git push", Mode: "allow", Effective: "ask", Flag: "loosens", Checked: false},
		{Prefix: "curl", Mode: "allow", Effective: "", Flag: "allow", Checked: false},
		{Prefix: "rm -rf", Mode: "block", Effective: "", Flag: "", Checked: true},
	}
	if !slices.Equal(p.Rules, want) {
		t.Fatalf("rules = %+v", p.Rules)
	}
	if p.Flags != 3 { // Ana's shell + two rules
		t.Fatalf("flags = %d", p.Flags)
	}

	// a ticked flagged rule is checked; an unticked plain rule is not
	c.AcceptRules = []string{"curl"}
	c.SkipRules = []string{"rm -rf"}
	p = Plan(m, tg, c)
	if !p.Rules[1].Checked || p.Rules[2].Checked || p.Rules[0].Checked {
		t.Fatalf("rules after choices = %+v", p.Rules)
	}
}

// A broader effective rule covers the package's longer prefix (the longest whole-word prefix decides).
func TestPlanRulesUnderBroaderRule(t *testing.T) {
	m, tg := planFixture(t)
	m.Workflow.CommandRules = []store.CommandRule{
		{Prefix: "sudo apt", Mode: store.CmdAsk},
		{Prefix: "rm -rf", Mode: store.CmdBlock},
	}
	tg.GlobalRules = []store.CommandRule{{Prefix: "sudo", Mode: store.CmdBlock}, {Prefix: "rm", Mode: store.CmdBlock}}
	p := Plan(m, tg, DefaultChoices(m, tg))
	want := []PreviewRule{
		{Prefix: "sudo apt", Mode: "ask", Effective: "block", Flag: "loosens", Checked: false},
		{Prefix: "rm -rf", Mode: "block", Effective: "block", Flag: "", Checked: true},
	}
	if !slices.Equal(p.Rules, want) {
		t.Fatalf("rules = %+v", p.Rules)
	}
}

func TestPlanSkips(t *testing.T) {
	m, tg := planFixture(t)
	tg.Stages = []store.Stage{{ID: 1, Name: "build", Kind: "work"}}
	tg.MemoryKeys = map[string]bool{"conventions.api": true}
	tg.Project.Goal, tg.Project.Context = "Our goal", "Our context"
	c := DefaultChoices(m, tg)
	c.Brief = true
	p := Plan(m, tg, c)

	skips := func(items []PreviewItem) []string {
		out := []string{}
		for _, it := range items {
			out = append(out, it.Skip)
		}
		return out
	}
	if got := skips(p.Stages); !slices.Equal(got, []string{"a stage with this name exists", "", "a stage with this name exists"}) {
		t.Fatalf("stage skips = %q", got)
	}
	if got := skips(p.Memory); !slices.Equal(got, []string{"this key already exists in the memory", ""}) {
		t.Fatalf("memory skips = %q", got)
	}
	if p.Brief == nil || p.Brief.Skip != "the project already has a brief" {
		t.Fatalf("brief = %+v", p.Brief)
	}

	// only the goal is set: the context is still filled
	tg.Project.Context = ""
	p = Plan(m, tg, c)
	if p.Brief.Skip != "" {
		t.Fatalf("brief = %+v", p.Brief)
	}
	b, err := Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if b.Goal != nil || b.Context == nil || *b.Context != "Laravel 11" {
		t.Fatalf("brief in bundle: goal %v context %v", b.Goal, b.Context)
	}

	// brief not chosen
	c.Brief = false
	if Plan(m, tg, c).Brief.Skip != "not selected" {
		t.Fatal("an unchosen brief is skipped")
	}

	// no stages in the project and none added: a recurring task without a role has nowhere to go
	tg.Stages = nil
	c.SkipStages = []int{0, 1, 2}
	p = Plan(m, tg, c)
	if p.Recurring[2].Skip != "needs a stage" || p.Recurring[0].Skip != "" {
		t.Fatalf("recurring = %+v", p.Recurring)
	}
}

func TestBuildSkipsUnmappedRole(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	c.Roles["qa"] = -1
	p := Plan(m, tg, c)
	if p.Stages[1].Skip != "role qa not mapped" || p.Recurring[1].Skip != "role qa not mapped" {
		t.Fatalf("stages %+v recurring %+v", p.Stages, p.Recurring)
	}

	b, err := Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Stages) != 1 || b.Stages[0].Name != "Build" {
		t.Fatalf("stages = %+v", b.Stages)
	}
	if !slices.Equal(b.Stages[0].Agents, []store.AgentRef{{New: -1, ID: 10}}) {
		t.Fatalf("Build agents = %+v", b.Stages[0].Agents)
	}
	titles := []string{}
	for _, r := range b.Recurring {
		titles = append(titles, r.Task.Title)
	}
	if !slices.Equal(titles, []string{"Weekly audit", "Triage"}) {
		t.Fatalf("recurring = %q", titles)
	}
	// rules: only the unflagged one; memory: both; brief: not chosen
	if !slices.Equal(b.Rules, []store.CommandRule{{Prefix: "rm -rf", Mode: "block"}}) {
		t.Fatalf("rules = %+v", b.Rules)
	}
	if len(b.Memory) != 2 || b.Memory[0].AuthorName != "Package Laravel API team" || b.Goal != nil || b.Context != nil {
		t.Fatalf("memory %+v goal %v context %v", b.Memory, b.Goal, b.Context)
	}

	// the role bound to the package's own agent: the stage goes to the new agent
	c.Roles["lead"] = 0
	b, err = Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Stages[0].Agents, []store.AgentRef{{New: 0}}) || *b.Recurring[0].Assignee != (store.AgentRef{New: 0}) {
		t.Fatalf("bound role: stages %+v recurring %+v", b.Stages, b.Recurring[0].Assignee)
	}
}

// TestRoleAgents: a role mapped to any agent of the package's team (by its original name): the unbound "qa" on
// Bob, the bound "lead" moved to Bob too. The preview names the final (renamed) agent.
func TestRoleAgents(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	c.Renames["Bob"] = "Bobby"
	c.RoleAgents["qa"] = "bob" // any case
	p := Plan(m, tg, c)
	if p.Stages[1].Skip != "" || p.Recurring[1].Skip != "" || p.Recurring[1].Detail != "Daily at 10:00 · Bobby" {
		t.Fatalf("qa on Bob: stages %+v recurring %+v", p.Stages, p.Recurring)
	}
	b, err := Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var qa []store.AgentRef
	for _, s := range b.Stages {
		if s.Name == "QA" {
			qa = s.Agents
		}
	}
	if !slices.Equal(qa, []store.AgentRef{{New: 1}}) {
		t.Fatalf("QA stage agents = %+v", qa)
	}
	for _, r := range b.Recurring {
		if r.Task.Title == "QA sweep" && *r.Assignee != (store.AgentRef{New: 1}) {
			t.Fatalf("QA sweep assignee = %+v", *r.Assignee)
		}
	}

	// an entry overrides Roles (here the existing agent 10 for "lead")
	c.Roles["lead"] = 10
	c.RoleAgents["lead"] = "Bob"
	b, err = Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Stages[0].Agents, []store.AgentRef{{New: 1}}) {
		t.Fatalf("lead override: %+v", b.Stages[0].Agents)
	}

	// a name not in the team: unmapped in the preview, an error in Build
	c.RoleAgents["qa"] = "Zed"
	if p := Plan(m, tg, c); p.Stages[1].Skip != "role qa not mapped" {
		t.Fatalf("unknown name: %+v", p.Stages[1])
	}
	if _, err := Build(m, tg, c, time.Now()); err == nil {
		t.Fatal("an unknown package agent should be refused")
	}

	// without the team, RoleAgents does not count: Roles decides
	c.Team = false
	c.RoleAgents = map[string]string{"qa": "Bob"}
	c.Roles["qa"] = 11
	if p := Plan(m, tg, c); p.Stages[1].Skip != "" || p.Stages[1].Detail != "check · Quinn" {
		t.Fatalf("no team: %+v", p.Stages[1])
	}
}

func TestBuildRenames(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	b, err := Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Agents) != 2 || b.Agents[0].Agent.Name != "Ana 2" || b.Agents[1].Agent.Name != "Bob" {
		t.Fatalf("agents = %+v", b.Agents)
	}
	if b.Agents[1].Parent != 0 || b.Agents[1].Reviewer != 0 || b.Agents[0].Parent != -1 || b.Agents[0].ParentID != nil {
		t.Fatalf("links = %+v", b.Agents)
	}

	// under an existing agent: only the package's roots get the existing boss
	under := int64(12)
	c.Under = &under
	c.Renames["Bob"] = "Robert"
	b, err = Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if b.Agents[0].ParentID == nil || *b.Agents[0].ParentID != 12 || b.Agents[1].ParentID != nil || b.Agents[1].Agent.Name != "Robert" {
		t.Fatalf("under: %+v", b.Agents)
	}

	var parts map[string]any
	if err := json.Unmarshal(b.Record.Parts, &parts); err != nil {
		t.Fatal(err)
	}
	if b.Record.Name != "Laravel API team" || b.Record.Version != "1.2.0" || parts["team"] != true || parts["agents"] != float64(2) {
		t.Fatalf("record = %+v parts %s", b.Record, b.Record.Parts)
	}

	bad := []func(c *Choices){
		func(c *Choices) { c.Renames["Bob"] = "DEV" },     // an existing name
		func(c *Choices) { c.Renames["Bob"] = "ana 2" },   // another new agent
		func(c *Choices) { c.Renames["Bob"] = "You" },     // reserved
		func(c *Choices) { c.Renames["Ana"] = "ana" },     // the clash kept
		func(c *Choices) { u := int64(99); c.Under = &u }, // not in the project
		func(c *Choices) { c.Roles["qa"] = 99 },           // not in the project
	}
	for i, f := range bad {
		c := DefaultChoices(m, tg)
		f(&c)
		if _, err := Build(m, tg, c, time.Now()); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
}

func TestBuildNextRunAt(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC) // a Wednesday
	b, err := Build(m, tg, c, now)
	if err != nil {
		t.Fatal(err)
	}
	r := b.Recurring[0]
	spec, _ := m.Workflow.Recurring[0].Schedule.Spec()
	want := spec.Next(now)
	if !r.Task.NextRunAt.Equal(want) || !want.Equal(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("next run = %v, want %v", r.Task.NextRunAt, want)
	}
	if !r.Task.Enabled || r.Task.Schedule != spec || r.Assignee == nil || *r.Assignee != (store.AgentRef{New: -1, ID: 10}) {
		t.Fatalf("recurring = %+v assignee %v", r.Task, r.Assignee)
	}
	if b.Recurring[2].Assignee != nil { // no role: the first stage
		t.Fatalf("triage assignee = %v", b.Recurring[2].Assignee)
	}
}

// The team goes into the chosen folder: its id becomes the index in the project's folders; the preview names it.
func TestBuildFolder(t *testing.T) {
	m, tg := planFixture(t)
	tg.Project.Folders = []store.Folder{{ID: 5, Name: "api", Path: "/w/api"}, {ID: 7, Name: "web", Path: "/w/web"}}
	c := DefaultChoices(m, tg)
	if c.Folder != 0 || Plan(m, tg, c).Folder != "api" {
		t.Fatalf("default: folder %d, preview %q", c.Folder, Plan(m, tg, c).Folder)
	}
	first, _ := json.Marshal(Plan(m, tg, c))
	c.Folder = 7
	pv := Plan(m, tg, c)
	if pv.Folder != "web" {
		t.Fatalf("preview folder = %q", pv.Folder)
	}
	if again, _ := json.Marshal(pv); string(again) == string(first) {
		t.Fatal("the folder does not change the preview (its hash)")
	}
	b, err := Build(m, tg, c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range b.Agents {
		if a.Folder != 1 {
			t.Fatalf("agent %s folder index = %d, want 1", a.Agent.Name, a.Folder)
		}
	}
	c.Folder = 5 // the first folder by id: index 0
	if b, err = Build(m, tg, c, time.Now()); err != nil || b.Agents[0].Folder != 0 {
		t.Fatalf("first folder: %v %+v", err, b.Agents)
	}
	c.Folder = 99
	if _, err := Build(m, tg, c, time.Now()); err == nil {
		t.Fatal("an unknown folder must be an error")
	}
	// without the team no folder is shown
	c.Folder, c.Team = 7, false
	if pv := Plan(m, tg, c); pv.Folder != "" {
		t.Fatalf("no team: preview folder %q", pv.Folder)
	}
}

func TestPlanDeterministic(t *testing.T) {
	m, tg := planFixture(t)
	c := DefaultChoices(m, tg)
	a, _ := json.Marshal(Plan(m, tg, c))
	for i := 0; i < 20; i++ {
		b, _ := json.Marshal(Plan(m, tg, DefaultChoices(m, tg)))
		if string(a) != string(b) {
			t.Fatalf("preview changed:\n%s\n%s", a, b)
		}
	}
}
