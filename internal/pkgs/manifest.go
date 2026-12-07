// Package pkgs handles community packages: the hobstack.json manifest (a team
// and/or a workflow that can be shared), its validation, and later fetching and applying.
// The validation lives here so the app and the gallery builder share it.
package pkgs

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"hobstack/internal/config"
	"hobstack/internal/prompt"
	"hobstack/internal/schedule"
	"hobstack/internal/selfupdate"
	"hobstack/internal/setup"
	"hobstack/internal/store"
)

// SchemaVersion is the manifest format this build understands.
const SchemaVersion = 1

// Limits (see the design spec).
const (
	MaxManifestBytes = 256 << 10
	maxNameLen       = 80
	maxRoles         = 12
	maxStages        = 12
	maxRecurring     = 20
	maxRules         = 50
	maxMemory        = 50
	maxMatch         = 8
	maxAgents        = MaxAgents
)

// MaxAgents: the most agents a package (and the wizard's team for one) can have, as the wizard's limit.
const MaxAgents = 12

// Manifest is the content of hobstack.json.
type Manifest struct {
	Schema      int           `json:"schema"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	MinHobstack string        `json:"minHobstack"`
	Description string        `json:"description"`
	Author      string        `json:"author"`
	License     string        `json:"license"`
	Tags        []string      `json:"tags"`
	Roles       []Role        `json:"roles"`
	Team        *TeamPart     `json:"team"`
	Workflow    *WorkflowPart `json:"workflow"`
}

// Role is a named seat the workflow refers to; the user maps it to an agent when applying.
type Role struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Agent       string   `json:"agent"` // an agent of the package's own team, optional
	Match       []string `json:"match"` // words used to suggest an agent of the target project
}

// TeamPart: the agents, in the wizard's format (Folder must stay empty).
type TeamPart struct {
	Agents []setup.ProposedAgent `json:"agents"`
}

// WorkflowPart: everything that is not agents. It refers to agents only through roles.
type WorkflowPart struct {
	Brief        *Brief              `json:"brief"`
	Stages       []StagePart         `json:"stages"`
	Recurring    []RecurringPart     `json:"recurring"`
	CommandRules []store.CommandRule `json:"commandRules"`
	Memory       []MemoryPart        `json:"memory"`
}

type Brief struct {
	Goal    string `json:"goal"`
	Context string `json:"context"`
}

type StagePart struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"` // work | check
	Roles []string `json:"roles"`
}

type RecurringPart struct {
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Role        string       `json:"role"` // "" = the first stage
	Schedule    SchedulePart `json:"schedule"`
	AutoAccept  bool         `json:"autoAccept"`
}

// SchedulePart is schedule.Spec with weekdays spelled "mon".."sun".
type SchedulePart struct {
	Kind       string   `json:"kind"`
	EveryHours int      `json:"everyHours"`
	At         string   `json:"at"`
	Weekdays   []string `json:"weekdays"`
}

type MemoryPart struct {
	Key     string `json:"key"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
}

// ManifestError is a user-facing message about an invalid package.
type ManifestError string

func (e ManifestError) Error() string { return string(e) }

func bad(format string, args ...any) error { return ManifestError(fmt.Sprintf(format, args...)) }

var (
	semverRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	roleIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
)

var weekdayBits = map[string]int{
	"sun": 1 << int(time.Sunday), "mon": 1 << int(time.Monday), "tue": 1 << int(time.Tuesday),
	"wed": 1 << int(time.Wednesday), "thu": 1 << int(time.Thursday), "fri": 1 << int(time.Friday),
	"sat": 1 << int(time.Saturday),
}

// Parse reads and validates a manifest. Unknown fields are ignored.
func Parse(data []byte) (*Manifest, error) {
	if len(data) > MaxManifestBytes {
		return nil, bad("hobstack.json is too large (at most %d KB)", MaxManifestBytes>>10)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, bad("hobstack.json is not valid: %v", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Kinds lists what the package contains: "team" and/or "workflow", in that order.
func (m *Manifest) Kinds() []string {
	k := []string{}
	if m.Team != nil {
		k = append(k, "team")
	}
	if m.Workflow != nil {
		k = append(k, "workflow")
	}
	return k
}

// Spec converts the schedule to the one the scheduler uses, and validates it.
func (s SchedulePart) Spec() (schedule.Spec, error) {
	mask := 0
	for _, d := range s.Weekdays {
		bit, ok := weekdayBits[d]
		if !ok {
			return schedule.Spec{}, bad("unknown weekday %q (use mon, tue, wed, thu, fri, sat, sun)", d)
		}
		mask |= bit
	}
	spec := schedule.Spec{Kind: s.Kind, EveryHours: s.EveryHours, At: s.At, Weekdays: mask}
	if err := spec.Validate(); err != nil {
		return schedule.Spec{}, bad("schedule: %v", err)
	}
	return spec, nil
}

func tooLong(label, v string, max int) error {
	if utf8.RuneCountInString(v) > max {
		return bad("%s: at most %d characters", label, max)
	}
	return nil
}

// Validate checks the whole manifest and normalizes it in place (trimmed texts,
// normalized memory keys and command prefixes).
func (m *Manifest) Validate() error {
	if m.Schema != SchemaVersion {
		if m.Schema > SchemaVersion {
			return bad("This package needs a newer HobStack (package format %d)", m.Schema)
		}
		return bad("schema must be %d", SchemaVersion)
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		return bad("the package name is required")
	}
	if err := tooLong("name", m.Name, maxNameLen); err != nil {
		return err
	}
	if !semverRe.MatchString(m.Version) {
		return bad("version must look like 1.2.0")
	}
	if m.MinHobstack != "" {
		if !semverRe.MatchString(m.MinHobstack) {
			return bad("minHobstack must look like 1.6.0")
		}
		// a "dev" build does not parse, so Newer is false and it accepts everything
		if selfupdate.Newer(m.MinHobstack, config.Version) {
			return bad("This package needs a newer HobStack (%s or later)", m.MinHobstack)
		}
	}
	for _, c := range []error{
		tooLong("description", m.Description, 2000),
		tooLong("author", m.Author, 100),
		tooLong("license", m.License, 100),
	} {
		if c != nil {
			return c
		}
	}
	if len(m.Tags) > 10 {
		return bad("at most 10 tags")
	}
	for _, t := range m.Tags {
		if err := tooLong("tag", t, 40); err != nil {
			return err
		}
	}
	if m.Team == nil && m.Workflow == nil {
		return bad("the package needs a team or a workflow")
	}

	agents, err := m.validateTeam()
	if err != nil {
		return err
	}
	roles, err := m.validateRoles(agents)
	if err != nil {
		return err
	}
	if m.Workflow != nil {
		return m.Workflow.validate(roles)
	}
	return nil
}

// validateTeam checks the agents like the wizard does; returns the agent names (lowercase).
func (m *Manifest) validateTeam() (map[string]bool, error) {
	names := map[string]bool{}
	if m.Team == nil {
		return names, nil
	}
	if len(m.Team.Agents) > maxAgents {
		return nil, bad("at most %d agents", maxAgents)
	}
	for _, a := range m.Team.Agents {
		if strings.TrimSpace(a.Folder) != "" {
			return nil, bad("agent %s: packages do not use folders", a.Name)
		}
	}
	p := setup.Proposal{Name: m.Name, Agents: m.Team.Agents}
	if err := setup.ValidateProposal(&p, false, nil); err != nil {
		return nil, ManifestError(err.Error())
	}
	m.Team.Agents = p.Agents
	for _, a := range p.Agents {
		names[strings.ToLower(a.Name)] = true
	}
	return names, nil
}

// validateRoles checks the roles; returns the declared ids.
func (m *Manifest) validateRoles(agents map[string]bool) (map[string]bool, error) {
	ids := map[string]bool{}
	if len(m.Roles) > maxRoles {
		return nil, bad("at most %d roles", maxRoles)
	}
	for i := range m.Roles {
		r := &m.Roles[i]
		r.Title = strings.TrimSpace(r.Title)
		r.Description = strings.TrimSpace(r.Description)
		r.Agent = strings.TrimSpace(r.Agent)
		if !roleIDRe.MatchString(r.ID) {
			return nil, bad("role id %q: use a-z, 0-9 and '-', starting with a letter (max 31 characters)", r.ID)
		}
		if ids[r.ID] {
			return nil, bad("role %q appears twice", r.ID)
		}
		ids[r.ID] = true
		if err := tooLong("title of role "+r.ID, r.Title, 40); err != nil {
			return nil, err
		}
		if err := tooLong("description of role "+r.ID, r.Description, 300); err != nil {
			return nil, err
		}
		if r.Agent != "" && !agents[strings.ToLower(r.Agent)] {
			return nil, bad("role %s: the agent %q is not in the package's team", r.ID, r.Agent)
		}
		if len(r.Match) > maxMatch {
			return nil, bad("role %s: at most %d match words", r.ID, maxMatch)
		}
		for _, w := range r.Match {
			if err := tooLong("match word of role "+r.ID, w, 40); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}

func (w *WorkflowPart) validate(roles map[string]bool) error {
	if w.Brief != nil {
		w.Brief.Goal, w.Brief.Context = strings.TrimSpace(w.Brief.Goal), strings.TrimSpace(w.Brief.Context)
		if err := tooLong("brief goal", w.Brief.Goal, 2000); err != nil {
			return err
		}
		if err := tooLong("brief context", w.Brief.Context, 20000); err != nil {
			return err
		}
	}

	if len(w.Stages) > maxStages {
		return bad("at most %d stages", maxStages)
	}
	for i := range w.Stages {
		s := &w.Stages[i]
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" {
			return bad("every stage needs a name")
		}
		if err := tooLong("stage name", s.Name, 40); err != nil {
			return err
		}
		if s.Kind != "work" && s.Kind != store.KindCheck {
			return bad("stage %s: kind must be work or check", s.Name)
		}
		for _, r := range s.Roles {
			if !roles[r] {
				return bad("stage %s uses the role %q, which is not declared", s.Name, r)
			}
		}
	}

	if len(w.Recurring) > maxRecurring {
		return bad("at most %d recurring tasks", maxRecurring)
	}
	for i := range w.Recurring {
		r := &w.Recurring[i]
		// same limits as team.RecurringInput.clean (not imported: team is heavy)
		r.Title, r.Description = strings.TrimSpace(r.Title), strings.TrimSpace(r.Description)
		if r.Title == "" {
			return bad("every recurring task needs a title")
		}
		if err := tooLong("recurring title", r.Title, 200); err != nil {
			return err
		}
		if err := tooLong("recurring description", r.Description, 10000); err != nil {
			return err
		}
		if r.Role != "" && !roles[r.Role] {
			return bad("recurring task %q uses the role %q, which is not declared", r.Title, r.Role)
		}
		if _, err := r.Schedule.Spec(); err != nil {
			return bad("recurring task %q: %v", r.Title, err)
		}
	}

	if len(w.CommandRules) > maxRules {
		return bad("at most %d command rules", maxRules)
	}
	if len(w.CommandRules) > 0 {
		rules, err := prompt.ValidateRules(w.CommandRules)
		if err != nil {
			return ManifestError(err.Error())
		}
		w.CommandRules = rules
	}

	if len(w.Memory) > maxMemory {
		return bad("at most %d memory entries", maxMemory)
	}
	seen := map[string]bool{}
	for i := range w.Memory {
		e := &w.Memory[i]
		key, err := store.NormalizeMemoryKey(e.Key)
		if err != nil {
			return ManifestError(err.Error())
		}
		if seen[key] {
			return bad("memory key %q appears twice", key)
		}
		seen[key] = true
		e.Key = key
		e.Summary = strings.Join(strings.Fields(e.Summary), " ")
		e.Body = strings.TrimSpace(e.Body)
		if e.Summary == "" || utf8.RuneCountInString(e.Summary) > store.MaxMemorySummary {
			return bad("memory %s: summary must be 1-%d characters on one line", key, store.MaxMemorySummary)
		}
		if err := tooLong("memory "+key+" text", e.Body, store.MaxMemoryBody); err != nil {
			return err
		}
	}
	return nil
}
