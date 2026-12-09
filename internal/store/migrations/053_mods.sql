-- Mods: folders of trusted JS that add features to the web UI. The files live in <data>/mods/<slug>/;
-- this table keeps where each came from and its state. made_by_agent / made_in_project have no FK on
-- purpose: deleting an agent or a project must not delete the mod.
CREATE TABLE IF NOT EXISTS mods (
	slug            TEXT PRIMARY KEY,
	source          TEXT NOT NULL,              -- zip | folder | github | link | agent
	repo            TEXT NOT NULL DEFAULT '',
	path            TEXT NOT NULL DEFAULT '',
	ref             TEXT NOT NULL DEFAULT '',
	version         TEXT NOT NULL DEFAULT '',
	enabled         INTEGER NOT NULL DEFAULT 1,
	made_by_agent   INTEGER,
	made_in_project INTEGER,
	installed_at    TEXT NOT NULL,
	checked_at      TEXT,
	latest          TEXT NOT NULL DEFAULT '',
	latest_version  TEXT NOT NULL DEFAULT '',
	last_error      TEXT NOT NULL DEFAULT '',
	last_error_at   TEXT,
	last_error_rev  TEXT NOT NULL DEFAULT ''
);

-- An agent's proposal for a mod; only the user installs it (Needs you).
CREATE TABLE IF NOT EXISTS mod_requests (
	id         INTEGER PRIMARY KEY,
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	agent_id   INTEGER NOT NULL,
	task_id    INTEGER,
	slug       TEXT NOT NULL,
	name       TEXT NOT NULL,
	version    TEXT NOT NULL,
	token      TEXT NOT NULL,
	path       TEXT NOT NULL DEFAULT '',        -- the mod's folder, relative to the agent's folder
	note       TEXT NOT NULL DEFAULT '',
	is_update  INTEGER NOT NULL DEFAULT 0,
	status     TEXT NOT NULL DEFAULT 'open',    -- open | installed | declined
	created_at TEXT NOT NULL,
	closed_at  TEXT
);
CREATE INDEX IF NOT EXISTS idx_mod_requests_project ON mod_requests(project_id, status);
