package store

import (
	"database/sql"
	"encoding/json"
	"time"
)

// Package: a community package downloaded (or imported) into HobStack. Manifest is the hobstack.json as fetched;
// Dir is the copy on disk; Latest / LatestVersion come from the update check.
type Package struct {
	ID            int64           `json:"id"`
	Source        string          `json:"source"`
	Repo          string          `json:"repo"`
	Path          string          `json:"path"`
	Ref           string          `json:"ref"`
	Version       string          `json:"version"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Author        string          `json:"author"`
	Manifest      json.RawMessage `json:"manifest"`
	Dir           string          `json:"dir"`
	Latest        string          `json:"latest"`
	LatestVersion string          `json:"latestVersion"`
	CheckedAt     *time.Time      `json:"checkedAt"`
	FetchedAt     *time.Time      `json:"fetchedAt"`
}

// ProjectPackage: a package applied to a project. Name and Version are copied, so the label survives
// a deleted package. Parts says what was applied (team / workflow / ..., the role -> agent mapping).
type ProjectPackage struct {
	ProjectID int64           `json:"projectId"`
	PackageID int64           `json:"packageId"`
	Name      string          `json:"name"`
	Version   string          `json:"version"`
	AppliedAt time.Time       `json:"appliedAt"`
	Parts     json.RawMessage `json:"parts"`
}

// PublishedPackage: where a project last published its package (to publish again to the same repo).
// Path is the local folder the package was published from (the git repo on disk), not a folder in the repo.
type PublishedPackage struct {
	ProjectID   int64     `json:"projectId"`
	Repo        string    `json:"repo"` // owner/name on GitHub
	Path        string    `json:"path"` // the local folder (published_packages.path)
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"publishedAt"`
}

const packageCols = `id, source, repo, path, ref, version, name, description, author, manifest, dir,
	latest, latest_version, checked_at, fetched_at`

func scanPackage(sc scanner) (Package, error) {
	var p Package
	var manifest string
	var checked, fetched sql.NullString
	err := sc.Scan(&p.ID, &p.Source, &p.Repo, &p.Path, &p.Ref, &p.Version, &p.Name, &p.Description, &p.Author,
		&manifest, &p.Dir, &p.Latest, &p.LatestVersion, &checked, &fetched)
	if err == sql.ErrNoRows {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Manifest = json.RawMessage(manifest)
	if checked.Valid {
		t := parseTime(checked.String)
		p.CheckedAt = &t
	}
	if fetched.Valid {
		t := parseTime(fetched.String)
		p.FetchedAt = &t
	}
	return p, nil
}

// AddPackage saves a package. If (source, repo, path, version) already exists, p.ID is set to the existing
// row's id and nothing is changed (no error).
func (s *Store) AddPackage(p *Package) error {
	manifest := string(p.Manifest)
	if manifest == "" {
		manifest = "{}"
	}
	fetched := now()
	res, err := s.db.Exec(`INSERT INTO packages (source, repo, path, ref, version, name, description, author, manifest, dir, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Source, p.Repo, p.Path, p.Ref, p.Version, p.Name, p.Description, p.Author, manifest, p.Dir, fetched)
	if isUnique(err) {
		return s.db.QueryRow(`SELECT id FROM packages WHERE source = ? AND repo = ? AND path = ? AND version = ?`,
			p.Source, p.Repo, p.Path, p.Version).Scan(&p.ID)
	}
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	t := parseTime(fetched)
	p.FetchedAt = &t
	return nil
}

// UpdatePackageContent replaces the content of an installed package in place (the same source, repo, path
// and version came again with other content: a local folder edited without a version bump, or a new commit
// under the same version). It saves ref, manifest, name, description, author and a new fetched_at; the id,
// the folder and the update check stay. p.FetchedAt is set.
func (s *Store) UpdatePackageContent(id int64, p *Package) error {
	manifest := string(p.Manifest)
	if manifest == "" {
		manifest = "{}"
	}
	fetched := now()
	err := mustAffect(s.db.Exec(`UPDATE packages SET ref = ?, manifest = ?, name = ?, description = ?, author = ?,
		fetched_at = ? WHERE id = ?`, p.Ref, manifest, p.Name, p.Description, p.Author, fetched, id))
	if err != nil {
		return err
	}
	t := parseTime(fetched)
	p.FetchedAt = &t
	return nil
}

// GetPackage returns a package (ErrNotFound if it does not exist).
func (s *Store) GetPackage(id int64) (Package, error) {
	return scanPackage(s.db.QueryRow(`SELECT `+packageCols+` FROM packages WHERE id = ?`, id))
}

// ListPackages returns all the packages, the most recently fetched first.
func (s *Store) ListPackages() ([]Package, error) {
	rows, err := s.db.Query(`SELECT ` + packageCols + ` FROM packages ORDER BY fetched_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Package{}
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePackage removes a package. The project_packages rows stay (no FK): they keep package_id, name and
// version, so a project still shows where its team came from.
func (s *Store) DeletePackage(id int64) error {
	return mustAffect(s.db.Exec(`DELETE FROM packages WHERE id = ?`, id))
}

// SetPackageDir saves where the package's files are (relative to the data folder); the folder is named
// after the id, so it is known only after AddPackage.
func (s *Store) SetPackageDir(id int64, dir string) error {
	return mustAffect(s.db.Exec(`UPDATE packages SET dir = ? WHERE id = ?`, dir, id))
}

// SetPackageLatest saves the result of an update check: the latest commit and version seen at the source.
func (s *Store) SetPackageLatest(id int64, commit, version string, at time.Time) error {
	return mustAffect(s.db.Exec(`UPDATE packages SET latest = ?, latest_version = ?, checked_at = ? WHERE id = ?`,
		commit, version, at.UTC().Format(time.RFC3339Nano), id))
}

// insertProjectPackage records an application inside a caller's transaction (applying a package writes it
// together with the team it creates). AppliedAt zero = now.
func insertProjectPackage(tx *sql.Tx, pp ProjectPackage) error {
	parts := string(pp.Parts)
	if parts == "" {
		parts = "{}"
	}
	applied := now()
	if !pp.AppliedAt.IsZero() {
		applied = pp.AppliedAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := tx.Exec(`INSERT INTO project_packages (project_id, package_id, name, version, applied_at, parts)
		VALUES (?, ?, ?, ?, ?, ?)`, pp.ProjectID, pp.PackageID, pp.Name, pp.Version, applied, parts)
	return err
}

// ProjectPackages returns the packages applied to a project, the oldest first.
func (s *Store) ProjectPackages(projectID int64) ([]ProjectPackage, error) {
	rows, err := s.db.Query(`SELECT project_id, package_id, name, version, applied_at, parts
		FROM project_packages WHERE project_id = ? ORDER BY applied_at, rowid`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectPackage{}
	for rows.Next() {
		var pp ProjectPackage
		var applied, parts string
		if err := rows.Scan(&pp.ProjectID, &pp.PackageID, &pp.Name, &pp.Version, &applied, &parts); err != nil {
			return nil, err
		}
		pp.AppliedAt = parseTime(applied)
		pp.Parts = json.RawMessage(parts)
		out = append(out, pp)
	}
	return out, rows.Err()
}

// PackageUses counts the projects a package was applied to.
func (s *Store) PackageUses(packageID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT project_id) FROM project_packages WHERE package_id = ?`, packageID).Scan(&n)
	return n, err
}

// LastPublished returns the project's most recent publish, or nil if it never published.
func (s *Store) LastPublished(projectID int64) (*PublishedPackage, error) {
	var p PublishedPackage
	var at string
	err := s.db.QueryRow(`SELECT project_id, repo, path, version, published_at FROM published_packages
		WHERE project_id = ? ORDER BY published_at DESC, rowid DESC LIMIT 1`, projectID).
		Scan(&p.ProjectID, &p.Repo, &p.Path, &p.Version, &at)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.PublishedAt = parseTime(at)
	return &p, nil
}

// PublishedByOthers returns the publishes of every project except projectID (all of their rows), so a first
// publish can refuse a folder or a repo another project already uses.
func (s *Store) PublishedByOthers(projectID int64) ([]PublishedPackage, error) {
	rows, err := s.db.Query(`SELECT project_id, repo, path, version, published_at FROM published_packages
		WHERE project_id != ? ORDER BY published_at, rowid`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PublishedPackage{}
	for rows.Next() {
		var p PublishedPackage
		var at string
		if err := rows.Scan(&p.ProjectID, &p.Repo, &p.Path, &p.Version, &at); err != nil {
			return nil, err
		}
		p.PublishedAt = parseTime(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecordPublished saves that a project published its package (PublishedAt zero = now).
func (s *Store) RecordPublished(p PublishedPackage) error {
	at := now()
	if !p.PublishedAt.IsZero() {
		at = p.PublishedAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(`INSERT INTO published_packages (project_id, repo, path, version, published_at)
		VALUES (?, ?, ?, ?, ?)`, p.ProjectID, p.Repo, p.Path, p.Version, at)
	return err
}
