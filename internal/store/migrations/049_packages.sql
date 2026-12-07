-- Community packages: downloaded packages, where they were applied, and what a project published.
CREATE TABLE packages (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	source         TEXT NOT NULL,              -- github | local
	repo           TEXT NOT NULL DEFAULT '',
	path           TEXT NOT NULL DEFAULT '',
	ref            TEXT NOT NULL DEFAULT '',   -- installed commit (github) or fingerprint (local)
	version        TEXT NOT NULL DEFAULT '',
	name           TEXT NOT NULL DEFAULT '',
	description    TEXT NOT NULL DEFAULT '',
	author         TEXT NOT NULL DEFAULT '',
	manifest       TEXT NOT NULL DEFAULT '{}', -- hobstack.json as fetched
	dir            TEXT NOT NULL DEFAULT '',   -- copy on disk, relative to the data folder
	latest         TEXT NOT NULL DEFAULT '',   -- latest known commit
	latest_version TEXT NOT NULL DEFAULT '',
	checked_at     TEXT,
	fetched_at     TEXT NOT NULL,
	UNIQUE (source, repo, path, version)
);

-- One row per application. No foreign keys: the rows outlive a deleted package (name / version stay as text)
-- and DeleteProject removes the project's rows itself.
CREATE TABLE project_packages (
	project_id INTEGER NOT NULL,
	package_id INTEGER NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	version    TEXT NOT NULL DEFAULT '',
	applied_at TEXT NOT NULL,
	parts      TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX project_packages_project ON project_packages (project_id);
CREATE INDEX project_packages_package ON project_packages (package_id);

CREATE TABLE published_packages (
	project_id   INTEGER NOT NULL,
	repo         TEXT NOT NULL,
	path         TEXT NOT NULL DEFAULT '',
	version      TEXT NOT NULL,
	published_at TEXT NOT NULL
);
CREATE INDEX published_packages_project ON published_packages (project_id, published_at);
