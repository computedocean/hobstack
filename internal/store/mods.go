package store

import (
	"database/sql"
	"errors"
	"time"
)

// ModRow is the record of an installed mod (the files are in <data>/mods/<slug>/).
type ModRow struct {
	Slug          string     `json:"slug"`
	Source        string     `json:"source"` // zip | folder | github | link | agent
	Repo          string     `json:"repo"`
	Path          string     `json:"path"`
	Ref           string     `json:"ref"`
	Version       string     `json:"version"`
	Enabled       bool       `json:"enabled"`
	MadeByAgent   *int64     `json:"madeByAgent"`
	MadeInProject *int64     `json:"madeInProject"`
	InstalledAt   time.Time  `json:"installedAt"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Latest        string     `json:"latest"`
	LatestVersion string     `json:"latestVersion"`
	LastError     string     `json:"lastError"`
	LastErrorAt   *time.Time `json:"lastErrorAt"`
	LastErrorRev  string     `json:"lastErrorRev"`
}

const modCols = `slug, source, repo, path, ref, version, enabled, made_by_agent, made_in_project, installed_at,
	checked_at, latest, latest_version, last_error, last_error_at, last_error_rev`

func scanMod(sc scanner) (ModRow, error) {
	var m ModRow
	var installed string
	var checked, errAt sql.NullString
	err := sc.Scan(&m.Slug, &m.Source, &m.Repo, &m.Path, &m.Ref, &m.Version, &m.Enabled, &m.MadeByAgent, &m.MadeInProject,
		&installed, &checked, &m.Latest, &m.LatestVersion, &m.LastError, &errAt, &m.LastErrorRev)
	if errors.Is(err, sql.ErrNoRows) {
		return ModRow{}, ErrNotFound
	}
	if err != nil {
		return ModRow{}, err
	}
	m.InstalledAt = parseTime(installed)
	if checked.Valid {
		t := parseTime(checked.String)
		m.CheckedAt = &t
	}
	if errAt.Valid {
		t := parseTime(errAt.String)
		m.LastErrorAt = &t
	}
	return m, nil
}

// UpsertMod inserts the mod or replaces its install data (source, version, enabled, author). The first install
// time and the last error stay as they were; the update check restarts from the new ref (latest = ref, no
// latest version, not checked yet), so an old "Update available" never outlives a reinstall.
func (s *Store) UpsertMod(r ModRow) error {
	_, err := s.db.Exec(`INSERT INTO mods (slug, source, repo, path, ref, version, enabled, made_by_agent, made_in_project, installed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(slug) DO UPDATE SET source = excluded.source, repo = excluded.repo, path = excluded.path, ref = excluded.ref,
			version = excluded.version, enabled = excluded.enabled, made_by_agent = excluded.made_by_agent,
			made_in_project = excluded.made_in_project, latest = excluded.ref, latest_version = '', checked_at = NULL`,
		r.Slug, r.Source, r.Repo, r.Path, r.Ref, r.Version, r.Enabled, nullPtr(r.MadeByAgent), nullPtr(r.MadeInProject), now())
	return err
}

func (s *Store) GetMod(slug string) (ModRow, error) {
	return scanMod(s.db.QueryRow(`SELECT `+modCols+` FROM mods WHERE slug = ?`, slug))
}

// ListMods: all the mods by slug (the list is always non-nil).
func (s *Store) ListMods() ([]ModRow, error) {
	rows, err := s.db.Query(`SELECT ` + modCols + ` FROM mods ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModRow{}
	for rows.Next() {
		m, err := scanMod(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// modExec runs an UPDATE / DELETE on one mod and returns ErrNotFound when no row matched.
func (s *Store) modExec(query string, args ...any) error {
	res, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetModEnabled(slug string, on bool) error {
	return s.modExec(`UPDATE mods SET enabled = ? WHERE slug = ?`, on, slug)
}

func (s *Store) DeleteMod(slug string) error {
	return s.modExec(`DELETE FROM mods WHERE slug = ?`, slug)
}

// SetModError records the last error of the mod and the revision (a hash of its files) that failed.
func (s *Store) SetModError(slug, rev, msg string) error {
	return s.modExec(`UPDATE mods SET last_error = ?, last_error_at = ?, last_error_rev = ? WHERE slug = ?`, msg, now(), rev, slug)
}

// ClearModError clears the stored error when a different revision than the one that failed activated fine.
// The same revision keeps the error: it can still be the one that fails.
func (s *Store) ClearModError(slug, rev string) error {
	_, err := s.db.Exec(`UPDATE mods SET last_error = '', last_error_at = NULL, last_error_rev = ''
		WHERE slug = ? AND last_error_rev != '' AND last_error_rev != ?`, slug, rev)
	return err
}

// SetModLatest saves what the last update check found and when it ran.
func (s *Store) SetModLatest(slug, latest, latestVersion string, at time.Time) error {
	return s.modExec(`UPDATE mods SET latest = ?, latest_version = ?, checked_at = ? WHERE slug = ?`,
		latest, latestVersion, at.UTC().Format(time.RFC3339Nano), slug)
}

// The states of a mod request.
const (
	ModRequestOpen      = "open"
	ModRequestInstalled = "installed"
	ModRequestDeclined  = "declined"
)

// ModRequest: an agent proposes a mod (a folder in its own folder, Path); only the user installs it. The folder is
// staged again when the user opens the request, so the request survives restarts and the user sees the current files.
// Token is kept for older rows only (a staged preview expires after 30 minutes).
type ModRequest struct {
	ID        int64     `json:"id"`
	ProjectID int64     `json:"projectId"`
	AgentID   int64     `json:"agentId"`
	TaskID    *int64    `json:"taskId"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Version   string    `json:"version"`
	Token     string    `json:"token"`
	Path      string    `json:"path"` // relative to the agent's folder
	Note      string    `json:"note"`
	Update    bool      `json:"update"` // replaces an installed mod of the same slug
	Status    string    `json:"status"` // open | installed | declined
	CreatedAt time.Time `json:"createdAt"`
}

const modRequestCols = `id, project_id, agent_id, task_id, slug, name, version, token, path, note, is_update, status, created_at`

func scanModRequest(sc scanner) (ModRequest, error) {
	var r ModRequest
	var created string
	err := sc.Scan(&r.ID, &r.ProjectID, &r.AgentID, &r.TaskID, &r.Slug, &r.Name, &r.Version, &r.Token, &r.Path, &r.Note, &r.Update,
		&r.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return ModRequest{}, ErrNotFound
	}
	if err != nil {
		return ModRequest{}, err
	}
	r.CreatedAt = parseTime(created)
	return r, nil
}

// AddModRequest saves an open request and returns its id.
func (s *Store) AddModRequest(r ModRequest) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO mod_requests (project_id, agent_id, task_id, slug, name, version, token, path, note, is_update, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?)`,
		r.ProjectID, r.AgentID, nullPtr(r.TaskID), r.Slug, r.Name, r.Version, r.Token, r.Path, r.Note, r.Update, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetModRequest(id int64) (ModRequest, error) {
	return scanModRequest(s.db.QueryRow(`SELECT `+modRequestCols+` FROM mod_requests WHERE id = ?`, id))
}

// OpenModRequests: the project's open requests, oldest first (the list is always non-nil).
func (s *Store) OpenModRequests(projectID int64) ([]ModRequest, error) {
	rows, err := s.db.Query(`SELECT `+modRequestCols+` FROM mod_requests WHERE project_id = ? AND status = 'open' ORDER BY id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModRequest{}
	for rows.Next() {
		r, err := scanModRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CountOpenModRequests(projectID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM mod_requests WHERE project_id = ? AND status = 'open'`, projectID).Scan(&n)
	return n, err
}

// CloseModRequest marks an open request installed or declined.
func (s *Store) CloseModRequest(id int64, status string) error {
	return s.modExec(`UPDATE mod_requests SET status = ?, closed_at = ? WHERE id = ? AND status = 'open'`, status, now(), id)
}
