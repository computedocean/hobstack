package pkgs

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hobstack/internal/prompt"
	"hobstack/internal/setup"
	"hobstack/internal/store"
)

// Applying a package to a project: pure logic, no store access.
//
// The flow: the web layer reads the project into a Target, sends DefaultChoices to the UI, the user edits
// them, Plan shows what would change (with the flags), and Build turns the same inputs into the
// store.PackageBundle that ApplyBundle / CreateProjectWithBundle write. Plan and Build share the same
// computation, so the bundle holds exactly the items the preview shows without a Skip reason.
// The manifest must already be validated (Parse / Validate): names trimmed, rule prefixes normalized.

// Target is the state of the project the package is applied to.
type Target struct {
	Project      store.Project
	Agents       []store.Agent       // only live agents (store.ListAgents)
	Stages       []store.Stage       // the project's existing stages
	ProjectRules []store.CommandRule // the project's own command rules
	GlobalRules  []store.CommandRule // the global command rules
	MemoryKeys   map[string]bool     // the active memory keys
	NewProject   bool                // the project is created together with the package
}

// Choices is what the user picked on the apply page.
// RoleAgents: role -> the original name of a package agent that does the role's work, any agent of the team (not
// only the bound one). It counts only when the team is applied, and an entry overrides Roles. A name that is not
// in the team leaves the role unmapped in Plan and is an error in Build.
type Choices struct {
	Team          bool              `json:"team"`          // apply the package's team
	Under         *int64            `json:"under"`         // existing agent the package's roots report to; nil = as roots
	Renames       map[string]string `json:"renames"`       // package agent name -> final name (missing = the same name)
	Roles         map[string]int64  `json:"roles"`         // role -> existing agent id; 0 = the package agent bound to it; -1 (or missing) = unmapped
	RoleAgents    map[string]string `json:"roleAgents"`    // role -> package agent's original name (see above)
	SkipStages    []int             `json:"skipStages"`    // indexes in workflow.stages
	SkipRecurring []int             `json:"skipRecurring"` // indexes in workflow.recurring
	SkipMemory    []string          `json:"skipMemory"`    // memory keys
	AcceptRules   []string          `json:"acceptRules"`   // flagged prefixes the user ticked
	SkipRules     []string          `json:"skipRules"`     // unflagged prefixes the user unticked
	Brief         bool              `json:"brief"`         // fill the empty brief fields
	Folder        int64             `json:"folder"`        // the project folder (id) the team works in; 0 = the first folder
}

// Preview is what applying would change.
type Preview struct {
	Agents    []PreviewAgent `json:"agents"`
	Roles     []PreviewRole  `json:"roles"`
	Stages    []PreviewItem  `json:"stages"`
	Recurring []PreviewItem  `json:"recurring"`
	Memory    []PreviewItem  `json:"memory"`
	Rules     []PreviewRule  `json:"rules"`
	Brief     *PreviewItem   `json:"brief"`
	Folder    string         `json:"folder"` // the folder the team goes into (its name; "" = no team or no folders)
	Flags     int            `json:"flags"`  // agents with flagged tools + flagged rules; not the agents' instructions (the UI counts those)
}

// PreviewAgent is a package agent that would be created (only when the team is applied).
type PreviewAgent struct {
	Name         string   `json:"name"`
	FinalName    string   `json:"finalName"`
	Role         string   `json:"role"`
	Tools        []string `json:"tools"`
	FlaggedTools []string `json:"flaggedTools"` // packages, web
	Instructions string   `json:"instructions"`
}

// PreviewRole: Suggested is the agent SuggestRoles picks (0 = none); Bound is the package agent the role is
// bound to, set only when the team is applied (so the UI can offer it).
type PreviewRole struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Suggested   int64  `json:"suggested"`
	Bound       string `json:"bound"`
}

// PreviewItem: Index is the position in the manifest's list; Skip is the reason it is not applied ("" = applied).
type PreviewItem struct {
	Index  int    `json:"index"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Skip   string `json:"skip"`
}

// PreviewRule: Effective is the mode of the effective rule that covers the prefix (the longest whole-word
// prefix match, so "sudo: block" covers "sudo apt"; "" = no rule); Flag is "allow" (an
// allow where there is no rule) or "loosens" (less strict than the effective rule); Checked = it will be added.
type PreviewRule struct {
	Prefix    string `json:"prefix"`
	Mode      string `json:"mode"`
	Effective string `json:"effective"`
	Flag      string `json:"flag"`
	Checked   bool   `json:"checked"`
}

// The Skip reasons.
const (
	skipNotSelected = "not selected"
	skipStageExists = "a stage with this name exists"
	skipNeedsStage  = "needs a stage"
	skipMemoryKey   = "this key already exists in the memory"
	skipBriefSet    = "the project already has a brief"
)

func skipRole(id string) string { return "role " + id + " not mapped" }

// flaggedTools: tools that reach outside the agent's folder; the preview points them out. Shell is not
// flagged: every agent has it (store.AlwaysTools) and it goes through the command rules.
var flaggedTools = []string{"packages", "web"}

const maxAgentName = 40 // as setup.ValidateProposal

// SuggestRoles picks, for each role, the agent whose name, role and responsibilities share the most words
// with the role's Match words (a word matches exactly, or as the start of a longer word for words of 3+
// letters: "test" matches "tester"). Ties go to the first agent in the list; 0 = no match.
func SuggestRoles(roles []Role, agents []store.Agent) map[string]int64 {
	words := make([][]string, len(agents))
	for i, a := range agents {
		words[i] = splitWords(a.Name + " " + a.Role + " " + a.Responsibilities)
	}
	out := map[string]int64{}
	for _, r := range roles {
		var match []string
		for _, w := range r.Match {
			match = append(match, splitWords(w)...)
		}
		best, bestScore := int64(0), 0
		for i, a := range agents {
			score := 0
			for _, m := range match {
				if slices.ContainsFunc(words[i], func(w string) bool {
					return w == m || (utf8.RuneCountInString(m) >= 3 && strings.HasPrefix(w, m))
				}) {
					score++
				}
			}
			if score > bestScore {
				best, bestScore = a.ID, score
			}
		}
		out[r.ID] = best
	}
	return out
}

// splitWords: the lowercase words of s (letters and digits).
func splitWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// DefaultChoices is what the apply page starts with: the team on (as roots), clashing names renamed with
// " 2" (" 3"...), each role on the suggested agent, else on the package agent bound to it (team applied),
// else unmapped; everything else on except the flagged rules; the brief only on a new project.
func DefaultChoices(m *Manifest, t Target) Choices {
	c := Choices{
		Team:       m.Team != nil,
		Renames:    map[string]string{},
		Roles:      map[string]int64{},
		RoleAgents: map[string]string{},
		Brief:      t.NewProject,
	}
	if m.Team != nil {
		taken := map[string]bool{}
		for _, a := range t.Agents {
			taken[strings.ToLower(a.Name)] = true
		}
		// the package's own names stay reserved, so a rename does not take another package agent's name
		own := map[string]bool{}
		for _, a := range m.Team.Agents {
			own[strings.ToLower(a.Name)] = true
		}
		for _, a := range m.Team.Agents {
			if !taken[strings.ToLower(a.Name)] {
				taken[strings.ToLower(a.Name)] = true
				continue
			}
			for n := 2; ; n++ {
				name := withSuffix(a.Name, fmt.Sprintf(" %d", n))
				key := strings.ToLower(name)
				if !taken[key] && !own[key] {
					c.Renames[a.Name] = name
					taken[key] = true
					break
				}
			}
		}
	}
	suggested := SuggestRoles(m.Roles, t.Agents)
	for _, r := range m.Roles {
		switch {
		case suggested[r.ID] != 0:
			c.Roles[r.ID] = suggested[r.ID]
		case c.Team && r.Agent != "":
			c.Roles[r.ID] = 0
		default:
			c.Roles[r.ID] = -1
		}
	}
	return c
}

// withSuffix appends suffix, cutting the name so the result stays within maxAgentName characters.
func withSuffix(name, suffix string) string {
	r := []rune(name)
	if keep := maxAgentName - utf8.RuneCountInString(suffix); len(r) > keep {
		r = r[:keep]
	}
	return strings.TrimSpace(string(r)) + suffix
}

// roleTarget: the agent a role lands on.
type roleTarget struct {
	ref  store.AgentRef
	name string // the agent's (final) name, for the preview
}

// planner holds what Plan and Build share.
type planner struct {
	m       *Manifest
	t       Target
	c       Choices
	team    bool                   // the package's team is applied
	finals  []string               // final names of the package agents (when team)
	roles   map[string]*roleTarget // missing = unmapped
	folder  int                    // the index of the chosen folder in t.Project.Folders; -1 = not a folder of the project
	preview Preview
}

func newPlanner(m *Manifest, t Target, c Choices) *planner {
	p := &planner{m: m, t: t, c: c, team: c.Team && m.Team != nil, roles: map[string]*roleTarget{}}
	if p.team {
		for _, a := range m.Team.Agents {
			name := a.Name
			if r := strings.TrimSpace(c.Renames[a.Name]); r != "" {
				name = r
			}
			p.finals = append(p.finals, name)
		}
	}
	for _, r := range m.Roles {
		if name := strings.TrimSpace(c.RoleAgents[r.ID]); p.team && name != "" {
			// a package agent picked for the role: by its original name (unknown = unmapped)
			if i := p.packageAgent(name); i >= 0 {
				p.roles[r.ID] = &roleTarget{ref: store.AgentRef{New: i}, name: p.finals[i]}
			}
			continue
		}
		id, ok := c.Roles[r.ID]
		switch {
		case !ok || id < 0:
		case id > 0:
			if a := p.agent(id); a != nil {
				p.roles[r.ID] = &roleTarget{ref: store.AgentRef{New: -1, ID: id}, name: a.Name}
			}
		case p.team && r.Agent != "": // 0: the package agent bound to the role
			for i, a := range m.Team.Agents {
				if strings.EqualFold(a.Name, r.Agent) {
					p.roles[r.ID] = &roleTarget{ref: store.AgentRef{New: i}, name: p.finals[i]}
				}
			}
		}
	}
	p.folder = folderIndex(t.Project.Folders, c.Folder)
	p.plan()
	return p
}

// folderIndex: the index of the folder with this id (0 = the first folder), -1 when it is not in folders.
func folderIndex(folders []store.Folder, id int64) int {
	if id == 0 {
		return 0
	}
	return slices.IndexFunc(folders, func(f store.Folder) bool { return f.ID == id })
}

// packageAgent: the index of the package agent with this original name (any case), -1 = not in the team.
func (p *planner) packageAgent(name string) int {
	for i, a := range p.m.Team.Agents {
		if strings.EqualFold(a.Name, name) {
			return i
		}
	}
	return -1
}

// agent finds an agent of the target by id; nil = not in the project.
func (p *planner) agent(id int64) *store.Agent {
	for i := range p.t.Agents {
		if p.t.Agents[i].ID == id {
			return &p.t.Agents[i]
		}
	}
	return nil
}

// unmapped: the Skip reason for the first role that has no agent, "" when all are mapped.
func (p *planner) unmapped(roles ...string) string {
	for _, r := range roles {
		if r != "" && p.roles[r] == nil {
			return skipRole(r)
		}
	}
	return ""
}

// plan fills p.preview.
func (p *planner) plan() {
	pv := Preview{Agents: []PreviewAgent{}, Roles: []PreviewRole{}, Stages: []PreviewItem{},
		Recurring: []PreviewItem{}, Memory: []PreviewItem{}, Rules: []PreviewRule{}}
	m, t, c := p.m, p.t, p.c

	if p.team {
		for i, a := range m.Team.Agents {
			pa := PreviewAgent{Name: a.Name, FinalName: p.finals[i], Role: a.Role,
				Tools: append([]string{}, a.Tools...), FlaggedTools: []string{}, Instructions: a.Instructions}
			for _, tool := range a.Tools {
				if slices.Contains(flaggedTools, tool) {
					pa.FlaggedTools = append(pa.FlaggedTools, tool)
				}
			}
			if len(pa.FlaggedTools) > 0 {
				pv.Flags++
			}
			pv.Agents = append(pv.Agents, pa)
		}
		if p.folder >= 0 && p.folder < len(t.Project.Folders) {
			f := t.Project.Folders[p.folder]
			pv.Folder = f.Name
			if pv.Folder == "" {
				pv.Folder = f.Path
			}
		}
	}

	suggested := SuggestRoles(m.Roles, t.Agents)
	for _, r := range m.Roles {
		pr := PreviewRole{ID: r.ID, Title: r.Title, Description: r.Description, Suggested: suggested[r.ID]}
		if p.team {
			pr.Bound = r.Agent
		}
		pv.Roles = append(pv.Roles, pr)
	}

	w := m.Workflow
	if w == nil {
		p.preview = pv
		return
	}

	// stages: appended after the existing ones; a name is taken by an existing stage or by an earlier stage of
	// the package (even one that is skipped, so the second of two same-named stages never applies)
	taken := map[string]bool{}
	for _, s := range t.Stages {
		taken[strings.ToLower(s.Name)] = true
	}
	count, added := len(t.Stages), 0
	for i, s := range w.Stages {
		it := PreviewItem{Index: i, Label: s.Name, Detail: p.stageDetail(s)}
		key := strings.ToLower(s.Name)
		switch {
		case slices.Contains(c.SkipStages, i):
			it.Skip = skipNotSelected
		case taken[key]:
			it.Skip = skipStageExists
		case p.unmapped(s.Roles...) != "":
			it.Skip = p.unmapped(s.Roles...)
		case count >= store.MaxStages:
			it.Skip = fmt.Sprintf("a project can have at most %d stages", store.MaxStages)
		default:
			count++
			added++
		}
		taken[key] = true
		pv.Stages = append(pv.Stages, it)
	}

	hasStage := len(t.Stages) > 0 || added > 0
	for i, r := range w.Recurring {
		it := PreviewItem{Index: i, Label: r.Title}
		if spec, err := r.Schedule.Spec(); err == nil {
			it.Detail = spec.String()
		}
		if r.Role == "" {
			it.Detail += " · the first stage"
		} else if rt := p.roles[r.Role]; rt != nil {
			it.Detail += " · " + rt.name
		}
		switch {
		case slices.Contains(c.SkipRecurring, i):
			it.Skip = skipNotSelected
		case p.unmapped(r.Role) != "":
			it.Skip = p.unmapped(r.Role)
		case r.Role == "" && !hasStage:
			it.Skip = skipNeedsStage
		}
		pv.Recurring = append(pv.Recurring, it)
	}

	// rules: compared with the effective rules (global + project); no rule counts as allow
	// (the longest whole-word prefix that covers the package's prefix decides, as for a real command:
	// "sudo: block" covers "sudo apt")
	effective := prompt.EffectiveRules(t.GlobalRules, t.ProjectRules)
	for _, r := range w.CommandRules {
		eff, has := prompt.EffectiveMode(effective, r.Prefix)
		pr := PreviewRule{Prefix: r.Prefix, Mode: r.Mode, Effective: eff}
		cmp := eff
		if !has {
			cmp = store.CmdAllow
		}
		switch {
		case r.Mode == store.CmdAllow && !has:
			pr.Flag = "allow"
		case strictness(r.Mode) < strictness(cmp):
			pr.Flag = "loosens"
		}
		if pr.Flag != "" {
			pv.Flags++
			pr.Checked = slices.Contains(c.AcceptRules, r.Prefix)
		} else {
			pr.Checked = !slices.Contains(c.SkipRules, r.Prefix)
		}
		pv.Rules = append(pv.Rules, pr)
	}

	for i, e := range w.Memory {
		it := PreviewItem{Index: i, Label: e.Key, Detail: e.Summary}
		switch {
		case slices.Contains(c.SkipMemory, e.Key):
			it.Skip = skipNotSelected
		case t.MemoryKeys[e.Key]:
			it.Skip = skipMemoryKey
		}
		pv.Memory = append(pv.Memory, it)
	}

	if b := w.Brief; b != nil {
		goal, context := p.briefFills()
		it := &PreviewItem{Label: "Brief"}
		switch {
		case goal && context:
			it.Detail = "Fills the goal and the context"
		case goal:
			it.Detail = "Fills the goal"
		case context:
			it.Detail = "Fills the context"
		}
		switch {
		case !c.Brief:
			it.Skip = skipNotSelected
		case !goal && !context:
			it.Skip = skipBriefSet
		}
		pv.Brief = it
	}
	p.preview = pv
}

// briefFills: which brief fields the package would fill (it has a value, the project's field is empty).
func (p *planner) briefFills() (goal, context bool) {
	b := p.m.Workflow.Brief
	goal = b.Goal != "" && strings.TrimSpace(p.t.Project.Goal) == ""
	context = b.Context != "" && strings.TrimSpace(p.t.Project.Context) == ""
	return goal, context
}

// stageDetail: "check · Quinn, Ana 2" (or "not mapped" for a role with no agent, "no agents").
func (p *planner) stageDetail(s StagePart) string {
	names := []string{}
	for _, r := range s.Roles {
		if rt := p.roles[r]; rt != nil {
			names = append(names, rt.name)
		} else {
			names = append(names, r+": not mapped")
		}
	}
	if len(names) == 0 {
		return s.Kind + " · no agents"
	}
	return s.Kind + " · " + strings.Join(names, ", ")
}

// strictness: block > ask > allow.
func strictness(mode string) int {
	switch mode {
	case store.CmdBlock:
		return 2
	case store.CmdAsk:
		return 1
	}
	return 0
}

// Plan shows what applying the package with these choices would change. Same inputs, same result (the web
// layer hashes the JSON to detect a stale apply).
func Plan(m *Manifest, t Target, c Choices) Preview {
	return newPlanner(m, t, c).preview
}

// appliedParts is the shape of ProjectPackage.Parts: what was applied (counts of the workflow items) and
// the role -> agent name mapping (unmapped roles are left out).
type appliedParts struct {
	Team      bool              `json:"team"`
	Agents    int               `json:"agents"`
	Stages    int               `json:"stages"`
	Recurring int               `json:"recurring"`
	Rules     int               `json:"rules"`
	Memory    int               `json:"memory"`
	Brief     bool              `json:"brief"`
	Roles     map[string]string `json:"roles"`
}

// Build turns the choices into the bundle the store writes. It returns an error for choices that do not fit
// the project: an agent (Under, a role) that is not in Target.Agents, or a final agent name that is empty,
// too long, reserved or taken. Record.PackageID is left 0: the caller sets it.
func Build(m *Manifest, t Target, c Choices, now time.Time) (store.PackageBundle, error) {
	var b store.PackageBundle
	p := newPlanner(m, t, c)
	if err := p.check(); err != nil {
		return b, err
	}
	pv := p.preview

	if p.team {
		prop := setup.Proposal{Agents: m.Team.Agents}
		b.Agents = prop.Members() // links by index; packages carry no folders: all go into the chosen one
		for i := range b.Agents {
			b.Agents[i].Agent.Name = p.finals[i]
			b.Agents[i].Folder = p.folder // check: a folder of the project
			if b.Agents[i].Parent == -1 && c.Under != nil {
				id := *c.Under
				b.Agents[i].ParentID = &id
			}
		}
	}

	w := m.Workflow
	if w != nil {
		for _, it := range pv.Stages {
			if it.Skip != "" {
				continue
			}
			s := w.Stages[it.Index]
			bs := store.BundleStage{Name: s.Name, Kind: s.Kind, Agents: []store.AgentRef{}}
			for _, r := range s.Roles {
				ref := p.roles[r].ref // mapped: the item is not skipped
				if !slices.Contains(bs.Agents, ref) {
					bs.Agents = append(bs.Agents, ref)
				}
			}
			b.Stages = append(b.Stages, bs)
		}

		for _, it := range pv.Recurring {
			if it.Skip != "" {
				continue
			}
			r := w.Recurring[it.Index]
			spec, err := r.Schedule.Spec()
			if err != nil {
				return b, err
			}
			br := store.BundleRecurring{Task: store.RecurringTask{
				Title: r.Title, Description: r.Description, Schedule: spec, AutoAccept: r.AutoAccept,
				Enabled: true, NextRunAt: spec.Next(now),
			}}
			if r.Role != "" {
				ref := p.roles[r.Role].ref
				br.Assignee = &ref
			}
			b.Recurring = append(b.Recurring, br)
		}

		var rules []store.CommandRule
		for _, r := range pv.Rules {
			if r.Checked {
				rules = append(rules, store.CommandRule{Prefix: r.Prefix, Mode: r.Mode})
			}
		}
		if len(rules) > 0 {
			// the store writes them as they are: normalize here
			valid, err := prompt.ValidateRules(rules)
			if err != nil {
				return b, err
			}
			b.Rules = valid
		}

		for _, it := range pv.Memory {
			if it.Skip != "" {
				continue
			}
			e := w.Memory[it.Index]
			b.Memory = append(b.Memory, store.MemoryWrite{Key: e.Key, Summary: e.Summary, Body: e.Body,
				AuthorName: "Package " + m.Name})
		}

		if pv.Brief != nil && pv.Brief.Skip == "" {
			goal, context := p.briefFills()
			if goal {
				v := w.Brief.Goal
				b.Goal = &v
			}
			if context {
				v := w.Brief.Context
				b.Context = &v
			}
		}
	}

	parts := appliedParts{Team: p.team, Agents: len(b.Agents), Stages: len(b.Stages), Recurring: len(b.Recurring),
		Rules: len(b.Rules), Memory: len(b.Memory), Brief: b.Goal != nil || b.Context != nil, Roles: map[string]string{}}
	for _, r := range m.Roles {
		if rt := p.roles[r.ID]; rt != nil {
			parts.Roles[r.ID] = rt.name
		}
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		return b, err
	}
	b.Record = store.ProjectPackage{Name: m.Name, Version: m.Version, AppliedAt: now, Parts: raw}
	return b, nil
}

// check rejects the choices that point outside the project or give clashing names.
func (p *planner) check() error {
	if p.team && p.folder < 0 {
		return errors.New("the chosen folder is not in this project")
	}
	if p.team && p.c.Under != nil && p.agent(*p.c.Under) == nil {
		return errors.New("the agent to add the team under is not in this project")
	}
	for _, r := range p.m.Roles {
		if name := strings.TrimSpace(p.c.RoleAgents[r.ID]); p.team && name != "" {
			if p.packageAgent(name) < 0 {
				return fmt.Errorf("role %s: %q is not in the package's team", r.ID, name)
			}
			continue
		}
		if id := p.c.Roles[r.ID]; id > 0 && p.agent(id) == nil {
			return fmt.Errorf("role %s: the chosen agent is not in this project", r.ID)
		}
	}
	taken := map[string]bool{}
	for _, a := range p.t.Agents {
		taken[strings.ToLower(a.Name)] = true
	}
	for _, name := range p.finals {
		switch {
		case name == "":
			return errors.New("every agent needs a name")
		case utf8.RuneCountInString(name) > maxAgentName:
			return fmt.Errorf("%s: at most %d characters", name, maxAgentName)
		case store.ReservedAgentName(name):
			return errors.New(store.ErrReservedName)
		case taken[strings.ToLower(name)]:
			return fmt.Errorf("an agent named %q already exists; choose another name", name)
		}
		taken[strings.ToLower(name)] = true
	}
	return nil
}
