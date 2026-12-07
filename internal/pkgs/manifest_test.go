package pkgs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"hobstack/internal/config"
	"hobstack/internal/setup"
	"hobstack/internal/store"
)

// The full example from the design spec.
const specExample = `{
  "schema": 1,
  "name": "Laravel API team",
  "version": "1.2.0",
  "minHobstack": "1.6.0",
  "description": "A lead, two backend devs and a reviewer for Laravel APIs.",
  "author": "someone",
  "license": "MIT",
  "tags": ["laravel", "php", "api"],
  "roles": [
    { "id": "lead", "title": "Lead", "description": "Splits the work", "agent": "Ana", "match": ["lead"] },
    { "id": "qa", "title": "QA", "description": "Tests every change", "match": ["qa", "test", "review"] }
  ],
  "team": {
    "agents": [
      { "name": "Ana", "role": "Tech lead", "model": "opus", "responsibilities": "...",
        "reportsTo": "", "reviewedBy": "", "background": "...", "instructions": "...",
        "doneDef": "...", "tools": ["write", "shell", "git"] }
    ]
  },
  "workflow": {
    "brief": { "goal": "...", "context": "..." },
    "stages": [ { "name": "QA", "kind": "check", "roles": ["qa"] } ],
    "recurring": [
      { "title": "Weekly dependency audit", "description": "...", "role": "lead",
        "schedule": { "kind": "weekly", "at": "09:00", "weekdays": ["mon"] }, "autoAccept": false }
    ],
    "commandRules": [ { "prefix": "php artisan migrate:fresh", "mode": "block" } ],
    "memory": [ { "key": "conventions.api", "summary": "...", "body": "..." } ]
  }
}`

func example(t *testing.T) *Manifest {
	t.Helper()
	var m Manifest
	if err := json.Unmarshal([]byte(specExample), &m); err != nil {
		t.Fatal(err)
	}
	return &m
}

func TestValidate(t *testing.T) {
	// the tests set config.Version; restore it
	old := config.Version
	t.Cleanup(func() { config.Version = old })

	agent := func(n int) setup.ProposedAgent {
		return setup.ProposedAgent{Name: fmt.Sprintf("Agent %d", n), Role: "dev"}
	}
	tests := []struct {
		name    string
		version string // config.Version for the case
		mutate  func(m *Manifest)
		wantErr string // "" = valid
	}{
		{"valid full example", "1.6.0", func(m *Manifest) {}, ""},
		{"newer schema", "1.6.0", func(m *Manifest) { m.Schema = 2 }, "needs a newer HobStack"},
		{"minHobstack too new", "1.0.0", func(m *Manifest) { m.MinHobstack = "99.0.0" }, "needs a newer HobStack"},
		{"minHobstack on dev build", "dev", func(m *Manifest) { m.MinHobstack = "99.0.0" }, ""},
		{"no team and no workflow", "1.6.0", func(m *Manifest) { m.Team, m.Workflow = nil, nil; m.Roles = nil }, "team or a workflow"},
		{"13 agents", "1.6.0", func(m *Manifest) {
			m.Team.Agents = nil
			for i := 0; i < 13; i++ {
				m.Team.Agents = append(m.Team.Agents, agent(i))
			}
			m.Roles[0].Agent = ""
		}, "at most 12 agents"},
		{"agent folder", "1.6.0", func(m *Manifest) { m.Team.Agents[0].Folder = "x" }, "folders"},
		{"agent tool root", "1.6.0", func(m *Manifest) { m.Team.Agents[0].Tools = []string{"root"} }, "unknown tool"},
		{"bad role id", "1.6.0", func(m *Manifest) { m.Roles[1].ID = "Bad" }, "role id"},
		{"duplicate role id", "1.6.0", func(m *Manifest) { m.Roles[1].ID = "lead" }, "appears twice"},
		{"role agent missing", "1.6.0", func(m *Manifest) { m.Roles[0].Agent = "Nobody" }, "not in the package's team"},
		{"stage undeclared role", "1.6.0", func(m *Manifest) { m.Workflow.Stages[0].Roles = []string{"ghost"} }, "not declared"},
		{"13 stages", "1.6.0", func(m *Manifest) {
			m.Workflow.Stages = nil
			for i := 0; i < 13; i++ {
				m.Workflow.Stages = append(m.Workflow.Stages, StagePart{Name: fmt.Sprintf("S%d", i), Kind: "work"})
			}
		}, "at most 12 stages"},
		{"bad stage kind", "1.6.0", func(m *Manifest) { m.Workflow.Stages[0].Kind = "x" }, "work or check"},
		{"bad weekday", "1.6.0", func(m *Manifest) { m.Workflow.Recurring[0].Schedule.Weekdays = []string{"funday"} }, "funday"},
		{"recurring undeclared role", "1.6.0", func(m *Manifest) { m.Workflow.Recurring[0].Role = "ghost" }, "not declared"},
		{"21 recurring", "1.6.0", func(m *Manifest) {
			m.Workflow.Recurring = nil
			for i := 0; i < 21; i++ {
				m.Workflow.Recurring = append(m.Workflow.Recurring, RecurringPart{Title: "t", Schedule: SchedulePart{Kind: "daily", At: "09:00"}})
			}
		}, "at most 20 recurring"},
		{"rule mode maybe", "1.6.0", func(m *Manifest) { m.Workflow.CommandRules[0].Mode = "maybe" }, "allow, ask or block"},
		{"51 rules", "1.6.0", func(m *Manifest) {
			m.Workflow.CommandRules = nil
			for i := 0; i < 51; i++ {
				m.Workflow.CommandRules = append(m.Workflow.CommandRules, store.CommandRule{Prefix: fmt.Sprintf("cmd%d", i), Mode: "ask"})
			}
		}, "at most 50 command rules"},
		{"bad memory key", "1.6.0", func(m *Manifest) { m.Workflow.Memory[0].Key = "Bad Key!" }, "invalid key"},
		{"51 memory", "1.6.0", func(m *Manifest) {
			m.Workflow.Memory = nil
			for i := 0; i < 51; i++ {
				m.Workflow.Memory = append(m.Workflow.Memory, MemoryPart{Key: fmt.Sprintf("k.%d", i), Summary: "s"})
			}
		}, "at most 50 memory"},
		{"version 1.2", "1.6.0", func(m *Manifest) { m.Version = "1.2" }, "version"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			config.Version = tc.version
			m := example(t)
			tc.mutate(m)
			err := m.Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("expected an error containing %q", tc.wantErr)
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("error %q does not contain %q", err, tc.wantErr)
			}
			if err != nil {
				if _, ok := err.(ManifestError); !ok {
					t.Fatalf("error is %T, want ManifestError", err)
				}
			}
		})
	}
}

func TestParseValid(t *testing.T) {
	old := config.Version
	t.Cleanup(func() { config.Version = old })
	config.Version = "dev"
	m, err := Parse([]byte(specExample))
	if err != nil {
		t.Fatal(err)
	}
	if m.Workflow.Memory[0].Key != "conventions.api" {
		t.Fatalf("memory key: %q", m.Workflow.Memory[0].Key)
	}
}

func TestParseTooLarge(t *testing.T) {
	if _, err := Parse([]byte(strings.Repeat(" ", 257<<10))); err == nil {
		t.Fatal("expected an error for a 257 KB manifest")
	}
}

func TestParseWrongTypes(t *testing.T) {
	for _, in := range []string{`{"schema":"1"}`, `[]`, `null`, `{"schema":1,"team":5}`, ``} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Fatalf("%q: expected an error", in)
		}
	}
}

func TestSpecWeekdays(t *testing.T) {
	s, err := SchedulePart{Kind: "weekly", At: "09:00", Weekdays: []string{"mon", "sun"}}.Spec()
	if err != nil {
		t.Fatal(err)
	}
	if s.Weekdays != 0b0000011 { // Sunday = bit 0, Monday = bit 1
		t.Fatalf("mask = %b", s.Weekdays)
	}
}

func TestKinds(t *testing.T) {
	m := example(t)
	if got := strings.Join(m.Kinds(), ","); got != "team,workflow" {
		t.Fatalf("kinds = %s", got)
	}
	m.Team = nil
	if got := strings.Join(m.Kinds(), ","); got != "workflow" {
		t.Fatalf("kinds = %s", got)
	}
	m.Workflow = nil
	if got := m.Kinds(); len(got) != 0 {
		t.Fatalf("kinds = %v", got)
	}
}
