package web

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"hobstack/internal/pkgs"
	"hobstack/internal/skillsrc"
	"hobstack/internal/store"
)

const (
	modMarker      = "mod.json" // the file that makes a folder of a repo a mod
	modRecheck     = 24 * time.Hour
	maxModManifest = 256 << 10 // the update check reads only this file
)

// fetchGitHubFolder downloads the folder repo/dir at the commit (it must hold marker) and returns its files by
// relative path. They go through a temporary folder: the mods and themes stores only take them as a map.
func (s *Server) fetchGitHubFolder(ctx context.Context, repo, dir, commit, marker string) (map[string][]byte, error) {
	tmp, err := os.MkdirTemp("", "hobstack-gh-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	// the archive is spooled next to the destination, so the destination is a subfolder
	dest := filepath.Join(tmp, "folder")
	if err := s.skills.FetchFolder(ctx, repo, commit, dir, marker, dest); err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	err = filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	return files, err
}

// stageGitHubMod downloads the folder repo/dir at the commit and stages it (the mods store applies its limits).
func (s *Server) stageGitHubMod(ctx context.Context, repo, dir, commit string) (string, error) {
	files, err := s.fetchGitHubFolder(ctx, repo, dir, commit, modMarker)
	if err != nil {
		return "", err
	}
	token, _, err := s.mods.Stage(files)
	return token, err
}

// stageGitHubView stages repo/dir at the commit, remembers where it came from and answers with the install screen.
func (s *Server) stageGitHubView(ctx context.Context, repo, dir, commit string) (stagedView, error) {
	token, err := s.stageGitHubMod(ctx, repo, dir, commit)
	if err != nil {
		return stagedView{}, err
	}
	st := modStage{source: "github", repo: repo, path: dir, ref: commit, created: s.now()}
	s.modStages.add(token, st)
	return s.stagedViewOf(token, st)
}

// githubModErr: the errors of GitHub and of the mods store.
func githubModErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, skillsrc.ErrRateLimited), errors.Is(err, skillsrc.ErrNotFound),
		errors.Is(err, skillsrc.ErrUnavailable), errors.Is(err, skillsrc.ErrTooLarge), errors.Is(err, skillsrc.ErrBadArchive),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		remoteErr(w, err, "")
	default:
		modFail(w, err)
	}
}

// stageModURL: POST /api/mods {url} (a mod in a GitHub repo, owner/repo[/folder] or a github.com link).
// It is pinned to the last commit that touched the folder.
func (s *Server) stageModURL(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	src, err := pkgs.ParseSource(in.URL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	commit, err := s.skills.PathCommit(r.Context(), src.Repo, src.Path)
	if err != nil {
		githubModErr(w, err)
		return
	}
	v, err := s.stageGitHubView(r.Context(), src.Repo, src.Path, commit)
	if err != nil {
		githubModErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// githubModRow returns the row of a mod that came from GitHub (400 for any other mod).
func (s *Server) githubModRow(w http.ResponseWriter, slug string) (store.ModRow, bool) {
	if s.modsOr503(w) == nil {
		return store.ModRow{}, false
	}
	row, err := s.st.GetMod(slug)
	if err != nil {
		modFail(w, err)
		return row, false
	}
	if row.Source != "github" || row.Repo == "" {
		writeErr(w, http.StatusBadRequest, "This mod did not come from GitHub, so there is nothing to check.")
		return row, false
	}
	return row, true
}

// checkModUpdate looks at the newest commit of the mod's folder and saves it with its version (only mod.json is
// downloaded, and only when the commit is new to us).
func (s *Server) checkModUpdate(ctx context.Context, row store.ModRow) error {
	commit, err := s.skills.PathCommit(ctx, row.Repo, row.Path)
	if err != nil {
		return err
	}
	version := row.Version
	switch {
	case commit == row.Ref:
	case commit == row.Latest && row.LatestVersion != "":
		version = row.LatestVersion
	default:
		raw, err := s.skills.RawFile(ctx, row.Repo, commit, path.Join(row.Path, modMarker), maxModManifest)
		if err != nil {
			return err
		}
		var head struct {
			Version string `json:"version"`
		}
		json.Unmarshal(raw, &head) // a broken mod.json leaves the version empty; Install will report it
		version = head.Version
	}
	return s.st.SetModLatest(row.Slug, commit, version, s.now())
}

// checkModUpdateAPI: POST /api/mods/{slug}/update/check -> the mod, with latestVersion when the folder has a newer commit.
func (s *Server) checkModUpdateAPI(w http.ResponseWriter, r *http.Request) {
	row, ok := s.githubModRow(w, r.PathValue("slug"))
	if !ok {
		return
	}
	if err := s.checkModUpdate(r.Context(), row); err != nil {
		githubModErr(w, err)
		return
	}
	s.publishMods(row.Slug)
	v, err := s.modViewOf(row.Slug)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// prepareModUpdate: POST /api/mods/{slug}/update/prepare -> the install screen for the newest commit of the folder,
// with what it replaces and the diff. Install then goes through POST /api/mods/install.
func (s *Server) prepareModUpdate(w http.ResponseWriter, r *http.Request) {
	row, ok := s.githubModRow(w, r.PathValue("slug"))
	if !ok {
		return
	}
	commit, err := s.skills.PathCommit(r.Context(), row.Repo, row.Path)
	if err != nil {
		githubModErr(w, err)
		return
	}
	v, err := s.stageGitHubView(r.Context(), row.Repo, row.Path, commit)
	if err != nil {
		githubModErr(w, err)
		return
	}
	if v.Manifest.Slug != row.Slug {
		// installing it would add another mod instead of updating this one
		s.mods.DropStaged(v.Token)
		writeErr(w, http.StatusConflict, "The folder now holds a different mod ("+v.Manifest.Slug+"), not an update of "+row.Slug+".")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// CheckModUpdates looks for new versions of the mods that came from GitHub, once per 24 h each. It stops quietly
// at the GitHub rate limit, keeping what it knew; run it every hour.
func (s *Server) CheckModUpdates(ctx context.Context) {
	if s.mods == nil {
		return
	}
	rows, err := s.st.ListMods()
	if err != nil {
		log.Printf("mod updates: %v", err)
		return
	}
	now := s.now()
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		if row.Source != "github" || row.Repo == "" || (row.CheckedAt != nil && now.Sub(*row.CheckedAt) < modRecheck) {
			continue
		}
		err := s.checkModUpdate(ctx, row)
		switch {
		case err == nil:
			s.publishMods(row.Slug)
		case errors.Is(err, skillsrc.ErrRateLimited):
			return
		case ctx.Err() != nil:
			return
		case errors.Is(err, skillsrc.ErrNotFound):
			// the repo or folder is gone: remember the check, keep what we knew
			s.st.SetModLatest(row.Slug, row.Latest, row.LatestVersion, now)
		default:
			log.Printf("mod updates: %s: %v", row.Slug, err)
		}
	}
}
