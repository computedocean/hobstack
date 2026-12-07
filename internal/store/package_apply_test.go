package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"hobstack/internal/schedule"
)

func strPtr(s string) *string { return &s }

// testBundle: two new agents (the second under the first, the first under `under`), a stage with a new and an
// existing agent, a recurring task for the second new agent, a rule, a memory entry and the brief.
func testBundle(under, existing int64) PackageBundle {
	return PackageBundle{
		Agents: []NewMember{
			{Agent: Agent{Name: "Planner", Role: "Plans", Model: "sonnet", Tools: []string{"write"}}, Parent: -1, Reviewer: -1, ParentID: &under},
			{Agent: Agent{Name: "Writer", Role: "Writes", Model: "sonnet"}, Parent: 0, Reviewer: -1},
		},
		Stages: []BundleStage{{Name: "Draft", Kind: KindWork, Agents: []AgentRef{{New: 1}, {New: -1, ID: existing}}}},
		Recurring: []BundleRecurring{{
			Task: RecurringTask{Title: "Weekly digest", Description: "Sum up the week",
				Schedule: schedule.Spec{Kind: schedule.KindDaily, At: "09:00"}, Enabled: true, NextRunAt: time.Now().Add(time.Hour)},
			Assignee: &AgentRef{New: 1},
		}},
		Rules:   []CommandRule{{Prefix: "npm publish", Mode: CmdBlock}},
		Memory:  []MemoryWrite{{Key: "style.tone", Summary: "Write plainly", AuthorName: "Package Acme"}},
		Goal:    strPtr("Ship the newsletter"),
		Context: strPtr("Package context"),
		Record:  ProjectPackage{PackageID: 7, Name: "Acme", Version: "1.0.0", Parts: json.RawMessage(`{"team":true}`)},
	}
}

func TestApplyBundleAll(t *testing.T) {
	s := newStore(t)
	p := Project{Name: "P", Context: "Already set", Workdir: t.TempDir()}
	lead, err := s.CreateProject(&p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveStages(p.ID, []Stage{{Name: "Build", Kind: KindWork}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCommandRules(p.ID, []CommandRule{{Prefix: "npm publish", Mode: CmdAsk}, {Prefix: "git push", Mode: CmdAsk}}); err != nil {
		t.Fatal(err)
	}

	agents, err := s.ApplyBundle(p.ID, testBundle(lead.ID, lead.ID))
	if err != nil {
		t.Fatalf("ApplyBundle: %v", err)
	}
	if len(agents) != 2 || agents[0].ParentID == nil || *agents[0].ParentID != lead.ID ||
		agents[1].ParentID == nil || *agents[1].ParentID != agents[0].ID {
		t.Fatalf("agents: %+v", agents)
	}
	team, _ := s.ListAgents(p.ID)
	if len(team) != 3 {
		t.Fatalf("team: %d agents", len(team))
	}

	stages, _ := s.ListStages(p.ID)
	if len(stages) != 2 || stages[0].Name != "Build" || stages[1].Name != "Draft" || stages[1].Position != 1 ||
		len(stages[1].AgentIDs) != 2 || stages[1].AgentIDs[0] != agents[1].ID || stages[1].AgentIDs[1] != lead.ID {
		t.Fatalf("stages: %+v", stages)
	}

	rec, _ := s.ListRecurring(p.ID)
	if len(rec) != 1 || rec[0].Title != "Weekly digest" || rec[0].AssigneeID == nil || *rec[0].AssigneeID != agents[1].ID {
		t.Fatalf("recurring: %+v", rec)
	}

	rules, _ := s.CommandRules(p.ID)
	if len(rules) != 2 || rules[0] != (CommandRule{"git push", CmdAsk}) || rules[1] != (CommandRule{"npm publish", CmdBlock}) {
		t.Fatalf("rules: %+v", rules)
	}

	m, err := s.GetMemoryByKey(p.ID, "style.tone")
	if err != nil || m.Summary != "Write plainly" || m.AuthorName != "Package Acme" {
		t.Fatalf("memory: %+v %v", m, err)
	}

	got, _ := s.GetProject(p.ID)
	if got.Goal != "Ship the newsletter" || got.Context != "Already set" {
		t.Fatalf("brief: goal %q context %q", got.Goal, got.Context)
	}

	recs, _ := s.ProjectPackages(p.ID)
	if len(recs) != 1 || recs[0].PackageID != 7 || recs[0].ProjectID != p.ID || string(recs[0].Parts) != `{"team":true}` {
		t.Fatalf("record: %+v", recs)
	}
}

func TestApplyBundleRollback(t *testing.T) {
	s := newStore(t)
	p := Project{Name: "P", Workdir: t.TempDir()}
	lead, err := s.CreateProject(&p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMemory(p.ID, MemoryWrite{Key: "style.tone", Summary: "Mine"}, false); err != nil {
		t.Fatal(err)
	}

	_, err = s.ApplyBundle(p.ID, testBundle(lead.ID, lead.ID))
	var conflict BundleConflictError
	if !errors.As(err, &conflict) || conflict.What == "" {
		t.Fatalf("want BundleConflictError, got %v", err)
	}

	team, _ := s.ListAgents(p.ID)
	stages, _ := s.ListStages(p.ID)
	rec, _ := s.ListRecurring(p.ID)
	rules, _ := s.CommandRules(p.ID)
	recs, _ := s.ProjectPackages(p.ID)
	got, _ := s.GetProject(p.ID)
	if len(team) != 1 || len(stages) != 0 || len(rec) != 0 || len(rules) != 0 || len(recs) != 0 || got.Goal != "" {
		t.Fatalf("left behind: %d agents, %d stages, %d recurring, %d rules, %d records, goal %q",
			len(team), len(stages), len(rec), len(rules), len(recs), got.Goal)
	}
	if m, _ := s.GetMemoryByKey(p.ID, "style.tone"); m.Summary != "Mine" {
		t.Fatalf("memory changed: %+v", m)
	}
}

func TestApplyBundleStageConflicts(t *testing.T) {
	s := newStore(t)
	p := Project{Name: "P", Workdir: t.TempDir()}
	if _, err := s.CreateProject(&p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveStages(p.ID, []Stage{{Name: "Draft", Kind: KindWork}}); err != nil {
		t.Fatal(err)
	}
	var conflict BundleConflictError
	// a name already used (case does not matter)
	_, err := s.ApplyBundle(p.ID, PackageBundle{Stages: []BundleStage{{Name: "draft", Kind: KindWork}}})
	if !errors.As(err, &conflict) {
		t.Fatalf("taken name: %v", err)
	}
	// over 12 stages in all
	many := make([]BundleStage, 12)
	for i := range many {
		many[i] = BundleStage{Name: string(rune('A' + i)), Kind: KindWork}
	}
	_, err = s.ApplyBundle(p.ID, PackageBundle{Stages: many})
	if !errors.As(err, &conflict) {
		t.Fatalf("limit: %v", err)
	}
	if st, _ := s.ListStages(p.ID); len(st) != 1 {
		t.Fatalf("stages left: %+v", st)
	}
}

func TestCreateProjectWithBundle(t *testing.T) {
	s := newStore(t)
	p := Project{Name: "New", Goal: "Own goal", Workdir: t.TempDir()}
	b := PackageBundle{
		Agents: []NewMember{
			{Agent: Agent{Name: "Chief", Role: "Lead", Model: "sonnet"}, Parent: -1, Reviewer: -1},
			{Agent: Agent{Name: "Dev", Role: "Dev", Model: "sonnet"}, Parent: 0, Reviewer: -1},
		},
		Stages:    []BundleStage{{Name: "Check", Kind: KindCheck, Agents: []AgentRef{{New: 0}}}},
		Recurring: []BundleRecurring{{Task: RecurringTask{Title: "Daily", Schedule: schedule.Spec{Kind: schedule.KindDaily, At: "08:00"}, Enabled: true, NextRunAt: time.Now()}, Assignee: &AgentRef{New: 1}}},
		Rules:     []CommandRule{{Prefix: "make deploy", Mode: CmdAsk}},
		Memory:    []MemoryWrite{{Key: "arch.db", Summary: "SQLite"}},
		Goal:      strPtr("Package goal"),
		Context:   strPtr("Package context"),
		Record:    ProjectPackage{PackageID: 3, Name: "Pkg", Version: "2.0.0"},
	}
	agents, err := s.CreateProjectWithBundle(&p, b)
	if err != nil {
		t.Fatalf("CreateProjectWithBundle: %v", err)
	}
	if p.ID == 0 || len(agents) != 2 || agents[1].ParentID == nil || *agents[1].ParentID != agents[0].ID {
		t.Fatalf("project %d agents %+v", p.ID, agents)
	}
	got, _ := s.GetProject(p.ID)
	if got.Goal != "Own goal" || got.Context != "Package context" {
		t.Fatalf("brief: %q %q", got.Goal, got.Context)
	}
	stages, _ := s.ListStages(p.ID)
	rec, _ := s.ListRecurring(p.ID)
	rules, _ := s.CommandRules(p.ID)
	recs, _ := s.ProjectPackages(p.ID)
	if len(stages) != 1 || len(stages[0].AgentIDs) != 1 || stages[0].AgentIDs[0] != agents[0].ID ||
		len(rec) != 1 || *rec[0].AssigneeID != agents[1].ID || len(rules) != 1 || len(recs) != 1 || recs[0].ProjectID != p.ID {
		t.Fatalf("workflow: %+v %+v %+v %+v", stages, rec, rules, recs)
	}
	if _, err := s.GetMemoryByKey(p.ID, "arch.db"); err != nil {
		t.Fatalf("memory: %v", err)
	}

	// a forced failure (two stages with the same name): nothing remains, not even the project row
	before, _ := s.ListProjects()
	bad := b
	bad.Stages = []BundleStage{{Name: "Check", Kind: KindCheck}, {Name: "check", Kind: KindWork}}
	p2 := Project{Name: "Broken", Workdir: t.TempDir()}
	_, err = s.CreateProjectWithBundle(&p2, bad)
	var conflict BundleConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("want BundleConflictError, got %v", err)
	}
	after, _ := s.ListProjects()
	if len(after) != len(before) {
		t.Fatalf("project row left: %d -> %d", len(before), len(after))
	}
}

// A brief field with only whitespace (newlines, tabs) counts as empty, as the planner's strings.TrimSpace does.
func TestApplyBundleBriefWhitespace(t *testing.T) {
	s := newStore(t)
	p := Project{Name: "P", Goal: "\n\t ", Context: " \r\n", Workdir: t.TempDir()}
	if _, err := s.CreateProject(&p); err != nil {
		t.Fatal(err)
	}
	b := PackageBundle{Goal: strPtr("Package goal"), Context: strPtr("Package context"),
		Record: ProjectPackage{PackageID: 1, Name: "Acme", Version: "1.0.0"}}
	if _, err := s.ApplyBundle(p.ID, b); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProject(p.ID)
	if got.Goal != "Package goal" || got.Context != "Package context" {
		t.Fatalf("brief: goal %q context %q", got.Goal, got.Context)
	}
}
