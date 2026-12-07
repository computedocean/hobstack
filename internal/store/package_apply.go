package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Applying a community package: everything the user picked (team, stages, recurring tasks, command rules,
// memory, brief) is written in one transaction, so a conflict leaves nothing behind. The planner (internal/pkgs)
// builds the bundle from the manifest and the user's choices; validation of the values is done there.

// MaxStages: the most stages (own columns) a project can have.
const MaxStages = 12

// AgentRef points at an agent of the bundle: New >= 0 is an index in PackageBundle.Agents (not created yet);
// otherwise ID is an agent that already exists in the project.
type AgentRef struct {
	New int
	ID  int64
}

// BundleStage is a stage to append after the project's existing stages.
type BundleStage struct {
	Name, Kind string
	Agents     []AgentRef // in the order in which they take tasks
}

// BundleRecurring is a recurring task; Task.NextRunAt is set by the caller. Assignee nil = the first stage.
type BundleRecurring struct {
	Task     RecurringTask
	Assignee *AgentRef
}

// PackageBundle is what a package adds to a project.
type PackageBundle struct {
	Agents        []NewMember   // as AddAgents (existing project, Folder = index in its folders) or CreateProjectWithTeam (new)
	Stages        []BundleStage // appended after the existing stages
	Recurring     []BundleRecurring
	Rules         []CommandRule  // upserted into the project's own rules (the same prefix replaces the mode)
	Memory        []MemoryWrite  // create-only: an active key is a conflict
	Goal, Context *string        // set only when the project's field is empty
	Record        ProjectPackage // ProjectID filled by the writer
}

// BundleConflictError: the bundle does not fit the project (a stage name taken, a memory key that exists, the
// memory full, too many stages, an agent name taken). Nothing was written.
type BundleConflictError struct{ What string }

func (e BundleConflictError) Error() string { return "cannot apply the package: " + e.What }

// ApplyBundle adds the bundle to an existing project in one transaction and returns the new agents (in the
// order of b.Agents). ErrNotFound for a missing project, BundleConflictError for a conflict.
func (s *Store) ApplyBundle(projectID int64, b PackageBundle) ([]Agent, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM projects WHERE id = ?`, projectID).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	folders, err := listFolders(tx, projectID)
	if err != nil {
		return nil, err
	}
	agents, err := applyBundle(tx, projectID, folders, b, true)
	if err != nil {
		return nil, err
	}
	return agents, tx.Commit()
}

// CreateProjectWithBundle creates the project, the bundle's team (without the default Lead) and the rest of the
// bundle in one transaction: on any error, not even the project row remains.
func (s *Store) CreateProjectWithBundle(p *Project, b PackageBundle) ([]Agent, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := insertProject(tx, p); err != nil {
		return nil, err
	}
	agents, err := applyBundle(tx, p.ID, p.Folders, b, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// the brief as written (only the empty fields were filled)
	if b.Goal != nil && strings.TrimSpace(p.Goal) == "" {
		p.Goal = *b.Goal
	}
	if b.Context != nil && strings.TrimSpace(p.Context) == "" {
		p.Context = *b.Context
	}
	return agents, nil
}

// applyBundle writes the bundle inside the transaction. existing = the project had agents before (links to
// them are allowed, as in AddAgents).
func applyBundle(tx *sql.Tx, projectID int64, folders []Folder, b PackageBundle, existing bool) ([]Agent, error) {
	if err := checkAgentNames(tx, projectID, b.Agents); err != nil {
		return nil, err
	}
	agents, err := insertTeam(tx, projectID, b.Agents, folderByIndex(folders), existing)
	if errors.Is(err, ErrConflict) { // checked above; only a race would get here
		return nil, BundleConflictError{"an agent name is already taken"}
	}
	if err != nil {
		return nil, err
	}
	// resolve: a new agent by index, or an agent of the project (checked)
	resolve := func(r AgentRef) (int64, error) {
		if r.New >= 0 {
			if r.New >= len(agents) {
				return 0, LinkError("the package refers to an agent it does not have")
			}
			return agents[r.New].ID, nil
		}
		if !inProject(tx, r.ID, projectID) {
			return 0, LinkError("the chosen agent is not in this project")
		}
		return r.ID, nil
	}

	if err := appendStages(tx, projectID, b.Stages, resolve); err != nil {
		return nil, err
	}

	for _, br := range b.Recurring {
		r := br.Task
		r.ID, r.ProjectID, r.AssigneeID = 0, projectID, nil
		if br.Assignee != nil {
			id, err := resolve(*br.Assignee)
			if err != nil {
				return nil, err
			}
			r.AssigneeID = &id
		}
		if err := insertRecurring(tx, &r); err != nil {
			return nil, err
		}
	}

	if err := upsertCommandRules(tx, projectID, b.Rules); err != nil {
		return nil, err
	}

	for _, w := range b.Memory {
		if err := checkMemoryWrite(&w); err != nil {
			return nil, err
		}
		_, _, _, err := setMemoryTx(tx, projectID, w, setOpts{createOnly: true})
		if errors.Is(err, ErrMemoryExists) {
			return nil, BundleConflictError{fmt.Sprintf("the memory key %q already exists", w.Key)}
		}
		if errors.Is(err, ErrMemoryFull) {
			return nil, BundleConflictError{ErrMemoryFull.Error()}
		}
		if err != nil {
			return nil, err
		}
	}

	// the brief: only the empty fields. "Empty" is checked in Go with strings.TrimSpace, as the planner does
	// (SQLite's TRIM removes only spaces, so a field with just a newline would count as set).
	if b.Goal != nil || b.Context != nil {
		var goal, context string
		if err := tx.QueryRow(`SELECT goal, context FROM projects WHERE id = ?`, projectID).Scan(&goal, &context); err != nil {
			return nil, err
		}
		if b.Goal != nil && strings.TrimSpace(goal) == "" {
			if _, err := tx.Exec(`UPDATE projects SET goal = ? WHERE id = ?`, *b.Goal, projectID); err != nil {
				return nil, err
			}
		}
		if b.Context != nil && strings.TrimSpace(context) == "" {
			if _, err := tx.Exec(`UPDATE projects SET context = ? WHERE id = ?`, *b.Context, projectID); err != nil {
				return nil, err
			}
		}
	}

	rec := b.Record
	rec.ProjectID = projectID
	if err := insertProjectPackage(tx, rec); err != nil {
		return nil, err
	}
	return agents, nil
}

// checkAgentNames: no new agent may take a name already in the project, or another new agent's name
// (case-insensitive, like the unique index on the name).
func checkAgentNames(tx *sql.Tx, projectID int64, team []NewMember) error {
	seen := map[string]bool{}
	for _, m := range team {
		key := strings.ToLower(m.Agent.Name)
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM agents WHERE project_id = ? AND name = ? COLLATE NOCASE`,
			projectID, m.Agent.Name).Scan(&n); err != nil {
			return err
		}
		if n > 0 || seen[key] {
			return BundleConflictError{fmt.Sprintf("an agent named %q already exists", m.Agent.Name)}
		}
		seen[key] = true
	}
	return nil
}

// appendStages adds the stages after the existing ones. A name already used (case-insensitive) or more than
// MaxStages in all = BundleConflictError.
func appendStages(tx *sql.Tx, projectID int64, stages []BundleStage, resolve func(AgentRef) (int64, error)) error {
	if len(stages) == 0 {
		return nil
	}
	old, err := listStages(tx, projectID)
	if err != nil {
		return err
	}
	if len(old)+len(stages) > MaxStages {
		return BundleConflictError{fmt.Sprintf("a project can have at most %d stages (it has %d, the package adds %d)",
			MaxStages, len(old), len(stages))}
	}
	taken := map[string]bool{}
	next := 0 // the position after the last existing stage
	for _, o := range old {
		taken[strings.ToLower(o.Name)] = true
		if o.Position >= next {
			next = o.Position + 1
		}
	}
	for _, bs := range stages {
		if taken[strings.ToLower(bs.Name)] {
			return BundleConflictError{fmt.Sprintf("a stage named %q already exists", bs.Name)}
		}
		taken[strings.ToLower(bs.Name)] = true
		ids := make([]int64, 0, len(bs.Agents))
		for _, r := range bs.Agents {
			id, err := resolve(r)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		st := Stage{ProjectID: projectID, Position: next, Name: bs.Name, Kind: bs.Kind}
		next++
		if err := insertStage(tx, &st); err != nil {
			return err
		}
		if err := setStageAgents(tx, st.ID, ids); err != nil {
			return err
		}
	}
	return nil
}
