package pkgs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"hobstack/internal/schedule"
	"hobstack/internal/setup"
	"hobstack/internal/store"
)

// Share as template: turns a project into a Manifest. Only what the user picks goes in, and only the
// fields the format has (no folders, account, budget, sessions or history), so nothing personal can
// leak by accident. Texts are scanned for paths and secrets; the scan only warns, it never edits.

// ShareSource is what Export reads, already loaded from the store.
type ShareSource struct {
	Project   store.Project
	Agents    []store.Agent
	Stages    []store.Stage
	Recurring []store.RecurringTask
	Rules     []store.CommandRule // the project's own rules (not the global ones)
	Memory    []store.Memory      // the active entries
	Home      string              // the user's home folder, for the path scan
}

// SharePicks is what the user chose in the form.
type SharePicks struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version"`
	License     string   `json:"license"`
	Author      string   `json:"author"`
	Tags        []string `json:"tags"`

	Agents     []int64  `json:"agents"`
	Stages     []int64  `json:"stages"`
	Recurring  []int64  `json:"recurring"`
	Rules      bool     `json:"rules"`
	Brief      bool     `json:"brief"`
	MemoryKeys []string `json:"memoryKeys"`

	RoleTitles map[string]string `json:"roleTitles"` // role id -> title (editable)
}

// Warning points at a text that may hold something personal. Line is 1-based inside the field's text.
type Warning struct {
	Field string `json:"field"` // JSON path style: agents[0].instructions
	Line  int    `json:"line"`
	Kind  string `json:"kind"` // "path" | "secret"
	Text  string `json:"text"` // what was found (secrets are cut short)
}

// DefaultPicks: everything on except the brief and the memory; the version is the last published one
// with the patch number raised (1.0.0 for a first publish).
func DefaultPicks(src ShareSource, last *store.PublishedPackage) SharePicks {
	p := SharePicks{
		Name:       src.Project.Name,
		Version:    "1.0.0",
		License:    "MIT",
		Tags:       []string{},
		Agents:     []int64{},
		Stages:     []int64{},
		Recurring:  []int64{},
		Rules:      true,
		MemoryKeys: []string{},
		RoleTitles: map[string]string{},
	}
	for _, a := range src.Agents {
		p.Agents = append(p.Agents, a.ID)
	}
	for _, s := range src.Stages {
		p.Stages = append(p.Stages, s.ID)
	}
	for _, r := range src.Recurring {
		p.Recurring = append(p.Recurring, r.ID)
	}
	if last != nil {
		var major, minor, patch int
		if _, err := fmt.Sscanf(last.Version, "%d.%d.%d", &major, &minor, &patch); err == nil {
			p.Version = fmt.Sprintf("%d.%d.%d", major, minor, patch+1)
		}
	}
	return p
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a name into lowercase a-z0-9 words joined by "-" ("" when nothing is left).
func Slug(name string) string {
	return strings.Trim(nonSlugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// roleID makes the id of a role from an agent's name: a valid roleIDRe, unique among taken.
func roleID(name string, taken map[string]bool) string {
	base := Slug(name)
	if base == "" || (base[0] >= '0' && base[0] <= '9') {
		base = strings.TrimRight("agent-"+base, "-")
	}
	if len(base) > 27 { // room for "-NN" so the id stays within 31 characters
		base = strings.TrimRight(base[:27], "-")
	}
	id := base
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	taken[id] = true
	return id
}

func contains(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// Export builds the manifest from the picks. The result passes Validate (otherwise its error is returned).
func Export(src ShareSource, p SharePicks) (*Manifest, []Warning, error) {
	m := &Manifest{
		Schema: SchemaVersion, Name: p.Name, Version: p.Version, Description: p.Description,
		Author: p.Author, License: p.License, Tags: p.Tags, Roles: []Role{},
	}
	if m.Tags == nil {
		m.Tags = []string{}
	}

	// the agents in the package, by id; links to the others are dropped
	picked := map[int64]store.Agent{}
	var team []setup.ProposedAgent
	for _, a := range src.Agents {
		if contains(p.Agents, a.ID) {
			picked[a.ID] = a
		}
	}
	nameOf := func(id *int64) string {
		if id == nil {
			return ""
		}
		return picked[*id].Name // "" when the agent is not picked
	}
	for _, a := range src.Agents {
		if _, ok := picked[a.ID]; !ok {
			continue
		}
		tools := a.Tools
		if tools == nil {
			tools = []string{}
		}
		team = append(team, setup.ProposedAgent{
			Name: a.Name, Role: a.Role, Model: a.Model, Responsibilities: a.Responsibilities,
			ReportsTo: nameOf(a.ParentID), ReviewedBy: nameOf(a.ReviewerID),
			Background: a.Background, Instructions: a.Instructions, DoneDef: a.DoneDef, Tools: tools,
		})
	}
	if len(team) > 0 {
		m.Team = &TeamPart{Agents: team}
	}

	// the stages and recurring tasks that were picked, and the agents they refer to
	var stages []store.Stage
	for _, s := range src.Stages {
		if contains(p.Stages, s.ID) {
			stages = append(stages, s)
		}
	}
	var recurring []store.RecurringTask
	for _, r := range src.Recurring {
		if contains(p.Recurring, r.ID) {
			recurring = append(recurring, r)
		}
	}
	referenced := map[int64]bool{}
	for _, s := range stages {
		for _, id := range s.AgentIDs {
			referenced[id] = true
		}
	}
	for _, r := range recurring {
		if r.AssigneeID != nil {
			referenced[*r.AssigneeID] = true
		}
	}

	// one role per referenced agent, in the agents' order; bound to the agent when it is in the package
	roleOf := map[int64]string{}
	taken := map[string]bool{}
	for _, a := range src.Agents {
		if !referenced[a.ID] {
			continue
		}
		id := roleID(a.Name, taken)
		roleOf[a.ID] = id
		title := strings.TrimSpace(p.RoleTitles[id])
		if title == "" {
			title = truncate(strings.TrimSpace(a.Role), 40)
		}
		if title == "" {
			title = truncate(a.Name, 40)
		}
		r := Role{ID: id, Title: title}
		if _, ok := picked[a.ID]; ok {
			r.Agent = a.Name
		}
		m.Roles = append(m.Roles, r)
	}

	w := &WorkflowPart{Stages: []StagePart{}, Recurring: []RecurringPart{}, CommandRules: []store.CommandRule{}, Memory: []MemoryPart{}}
	if p.Brief {
		goal, ctx := strings.TrimSpace(src.Project.Goal), strings.TrimSpace(src.Project.Context)
		if goal != "" || ctx != "" {
			w.Brief = &Brief{Goal: goal, Context: ctx}
		}
	}
	for _, s := range stages {
		sp := StagePart{Name: s.Name, Kind: s.Kind, Roles: []string{}}
		for _, id := range s.AgentIDs {
			if r, ok := roleOf[id]; ok {
				sp.Roles = append(sp.Roles, r)
			}
		}
		w.Stages = append(w.Stages, sp)
	}
	for _, r := range recurring {
		rp := RecurringPart{Title: r.Title, Description: r.Description, Schedule: schedulePart(r.Schedule), AutoAccept: r.AutoAccept}
		if r.AssigneeID != nil {
			rp.Role = roleOf[*r.AssigneeID]
		}
		w.Recurring = append(w.Recurring, rp)
	}
	if p.Rules {
		w.CommandRules = append(w.CommandRules, src.Rules...)
	}
	for _, e := range src.Memory {
		for _, k := range p.MemoryKeys {
			if k == e.Key {
				w.Memory = append(w.Memory, MemoryPart{Key: e.Key, Summary: e.Summary, Body: e.Body})
				break
			}
		}
	}
	if w.Brief != nil || len(w.Stages)+len(w.Recurring)+len(w.CommandRules)+len(w.Memory) > 0 {
		m.Workflow = w
	}

	if err := m.Validate(); err != nil {
		return nil, nil, err
	}
	return m, scanManifest(m, src.Home), nil
}

// weekdayNames in the order they are written (mon first); the bits are schedule.Spec's 1<<time.Weekday.
var weekdayNames = []struct {
	name string
	day  time.Weekday
}{
	{"mon", time.Monday}, {"tue", time.Tuesday}, {"wed", time.Wednesday}, {"thu", time.Thursday},
	{"fri", time.Friday}, {"sat", time.Saturday}, {"sun", time.Sunday},
}

// schedulePart is the reverse of SchedulePart.Spec.
func schedulePart(s schedule.Spec) SchedulePart {
	sp := SchedulePart{Kind: s.Kind, EveryHours: s.EveryHours, At: s.At, Weekdays: []string{}}
	for _, d := range weekdayNames {
		if s.Weekdays&(1<<int(d.day)) != 0 {
			sp.Weekdays = append(sp.Weekdays, d.name)
		}
	}
	return sp
}

// --- the scan for personal content ---

var secretRes = []*regexp.Regexp{
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`xox[bp]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// windowsDriveRe: a path that starts with a drive letter ("C:").
var windowsDriveRe = regexp.MustCompile(`^[A-Za-z]:`)

// homeMatcher counts the paths under home in a line. A Windows home (a drive letter or a backslash) is
// matched with either slash and in any case, as Windows paths are; a Unix home exactly, followed by "/".
// "~/" always counts. An empty home finds only "~/".
func homeMatcher(home string) (count func(line string) int, label string) {
	home = strings.TrimRight(home, `/\`)
	windows := windowsDriveRe.MatchString(home) || strings.Contains(home, `\`)
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, `\`, "/")) }
	switch {
	case home == "":
		return func(string) int { return 0 }, ""
	case windows:
		prefix := norm(home) + "/"
		return func(line string) int { return strings.Count(norm(line), prefix) }, home + `\…`
	default:
		return func(line string) int { return strings.Count(line, home+"/") }, home + "/…"
	}
}

// scanText finds the paths under home (and "~/") and the secret-like strings in one text, line by line.
func scanText(field, text, home string) []Warning {
	var out []Warning
	inHome, label := homeMatcher(home)
	for i, line := range strings.Split(text, "\n") {
		for n := inHome(line); n > 0; n-- {
			out = append(out, Warning{Field: field, Line: i + 1, Kind: "path", Text: label})
		}
		for n := strings.Count(line, "~/"); n > 0; n-- {
			out = append(out, Warning{Field: field, Line: i + 1, Kind: "path", Text: "~/…"})
		}
		for _, re := range secretRes {
			for _, hit := range re.FindAllString(line, -1) {
				// never repeat a secret in full, not even in the warning
				out = append(out, Warning{Field: field, Line: i + 1, Kind: "secret", Text: truncate(hit, 6) + "…"})
			}
		}
	}
	return out
}

// scanManifest scans the free texts of the manifest, in the order they appear in the JSON.
func scanManifest(m *Manifest, home string) []Warning {
	var out []Warning
	add := func(field, text string) { out = append(out, scanText(field, text, home)...) }
	if m.Team != nil {
		for i, a := range m.Team.Agents {
			f := fmt.Sprintf("agents[%d].", i)
			add(f+"responsibilities", a.Responsibilities)
			add(f+"background", a.Background)
			add(f+"instructions", a.Instructions)
			add(f+"doneDef", a.DoneDef)
		}
	}
	if w := m.Workflow; w != nil {
		if w.Brief != nil {
			add("workflow.brief.goal", w.Brief.Goal)
			add("workflow.brief.context", w.Brief.Context)
		}
		for i, r := range w.Recurring {
			add(fmt.Sprintf("workflow.recurring[%d].description", i), r.Description)
		}
		for i, e := range w.Memory {
			add(fmt.Sprintf("workflow.memory[%d].body", i), e.Body)
		}
	}
	return out
}

// --- README and writing ---

// Readme generates the README.md: the description and what the package contains.
func Readme(m *Manifest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", m.Name)
	if m.Description != "" {
		b.WriteString(m.Description + "\n\n")
	}
	b.WriteString("A [HobStack](https://github.com/vladutt/hobstack) package. In HobStack open Gallery > Install from URL and paste this repository.\n\n")
	b.WriteString("## What it contains\n\n")
	if m.Team != nil {
		b.WriteString("**Team**\n\n")
		for _, a := range m.Team.Agents {
			line := "- " + a.Name
			if a.Role != "" {
				line += ", " + a.Role
			}
			if a.ReportsTo != "" {
				line += " (reports to " + a.ReportsTo + ")"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	if len(m.Roles) > 0 {
		b.WriteString("**Roles** (mapped to your own agents when you apply the package)\n\n")
		for _, r := range m.Roles {
			b.WriteString("- " + r.Title + "\n")
		}
		b.WriteString("\n")
	}
	if w := m.Workflow; w != nil {
		b.WriteString("**Workflow**\n\n")
		if w.Brief != nil {
			b.WriteString("- A project brief\n")
		}
		for _, s := range w.Stages {
			fmt.Fprintf(&b, "- Stage: %s (%s)\n", s.Name, s.Kind)
		}
		for _, r := range w.Recurring {
			fmt.Fprintf(&b, "- Recurring task: %s\n", r.Title)
		}
		if len(w.CommandRules) > 0 {
			fmt.Fprintf(&b, "- %d command rules\n", len(w.CommandRules))
		}
		if len(w.Memory) > 0 {
			fmt.Fprintf(&b, "- %d memory entries\n", len(w.Memory))
		}
		b.WriteString("\n")
	}
	if m.License != "" {
		fmt.Fprintf(&b, "License: %s\n", m.License)
	}
	return b.String()
}

// WritePackage writes hobstack.json and README.md into dir (created when missing), through a root so
// nothing can land outside it. A dir that is itself a symlink is refused.
func WritePackage(dir string, m *Manifest, readme string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("the folder is a link; choose a real folder")
		}
		if !info.IsDir() {
			return errors.New("that path is not a folder")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := root.WriteFile("hobstack.json", append(data, '\n'), 0o644); err != nil {
		return err
	}
	return root.WriteFile("README.md", []byte(readme), 0o644)
}
