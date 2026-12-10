package web

import (
	"context"
	"errors"
	"net/http"

	"hobstack/internal/pkgs"
	"hobstack/internal/skillsrc"
	"hobstack/internal/themes"
)

const themeMarker = "theme.json" // the file that makes a folder of a repo a theme

// importThemeURL: POST /api/themes {url} imports the theme in a GitHub repo folder (owner/repo/folder or a github.com
// link), at the last commit that touched the folder. It goes through the same checks as an upload, and a theme with
// the same name is replaced, as with a zip (the page asks first; an agent's prompt says so).
func (s *Server) importThemeURL(w http.ResponseWriter, r *http.Request, st *themes.Store) {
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
		githubThemeErr(w, err)
		return
	}
	files, err := s.fetchGitHubFolder(r.Context(), src.Repo, src.Path, commit, themeMarker)
	if err != nil {
		githubThemeErr(w, err)
		return
	}
	th, err := st.ImportFiles(files)
	if err != nil {
		themeFail(w, err)
		return
	}
	s.themeImported(w, th)
}

// githubThemeErr: the errors of GitHub and of the themes store.
func githubThemeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, skillsrc.ErrRateLimited), errors.Is(err, skillsrc.ErrNotFound),
		errors.Is(err, skillsrc.ErrUnavailable), errors.Is(err, skillsrc.ErrTooLarge), errors.Is(err, skillsrc.ErrBadArchive),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		remoteErr(w, err, "")
	default:
		themeFail(w, err)
	}
}
