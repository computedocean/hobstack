package web

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// The agents' propose_mod requests, in "Needs you". A request keeps only the folder's path (relative to the agent's
// folder): opening it stages the folder again (GET), so the user reviews the current files, and Install takes
// exactly that reviewed token. A mod made by an agent is always installed by the user, even with Full autonomy.

type modRequestView struct {
	ID        int64     `json:"id"`
	AgentID   int64     `json:"agentId"`
	AgentName string    `json:"agentName"`
	TaskID    *int64    `json:"taskId"`
	Ref       string    `json:"ref"` // the task's T-N ("" = proposed from chat)
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Version   string    `json:"version"`
	Path      string    `json:"path"`
	Update    bool      `json:"update"` // replaces a mod the same agent made before
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Server) modRequestViews(projectID int64, agents []store.Agent, tasks []store.Task) ([]modRequestView, error) {
	reqs, err := s.st.OpenModRequests(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]modRequestView, 0, len(reqs))
	for _, r := range reqs {
		v := modRequestView{ID: r.ID, AgentID: r.AgentID, TaskID: r.TaskID, Slug: r.Slug, Name: r.Name, Version: r.Version,
			Path: r.Path, Update: r.Update, Note: r.Note, CreatedAt: r.CreatedAt}
		if a, ok := store.FindAgent(agents, r.AgentID); ok {
			v.AgentName = a.Name
		}
		if r.TaskID != nil {
			for _, t := range tasks {
				if t.ID == *r.TaskID {
					v.Ref = t.Ref()
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// proposeModCheck is team's ModStager: propose_mod only checks the folder, so the staged copy is dropped at once.
func (s *Server) proposeModCheck(projectID, agentID int64, dir string) (string, *mods.Manifest, bool, error) {
	token, m, isUpdate, err := s.stageAgentMod(projectID, agentID, dir)
	if err != nil {
		return "", nil, false, err
	}
	s.mods.DropStaged(token)
	return "", m, isUpdate, nil
}

// stageAgentMod reads the agent's mod folder, stages it and checks who owns the slug (see agentModSlug).
func (s *Server) stageAgentMod(projectID, agentID int64, dir string) (string, *mods.Manifest, bool, error) {
	files, err := s.readAgentModFolder(projectID, agentID, dir)
	if err != nil {
		return "", nil, false, err
	}
	token, m, err := s.mods.Stage(files)
	if err != nil {
		return "", nil, false, err
	}
	isUpdate, err := s.agentModSlug(m.Slug, agentID)
	if err != nil {
		s.mods.DropStaged(token)
		return "", nil, false, err
	}
	return token, m, isUpdate, nil
}

// agentModSlug: a free slug is a new mod; a slug already installed is an update only when this agent made it.
// Anything else (the user's mod, another agent's, a folder without a row) is refused.
func (s *Server) agentModSlug(slug string, agentID int64) (isUpdate bool, err error) {
	row, err := s.st.GetMod(slug)
	switch {
	case err == nil:
		if row.MadeByAgent != nil && *row.MadeByAgent == agentID {
			return true, nil
		}
	case errors.Is(err, store.ErrNotFound):
		// no row: free only when there is no folder of that slug either (a mod copied by hand has none)
		if _, err := s.mods.Get(slug); errors.Is(err, mods.ErrNotFound) {
			return false, nil
		}
	default:
		return false, err
	}
	return false, slugTakenError{slug}
}

// slugTakenError: the proposed mod's slug belongs to another mod (the agent must pick another).
type slugTakenError struct{ slug string }

func (e slugTakenError) Error() string {
	return fmt.Sprintf("the slug %s is taken by another mod, pick another", e.slug)
}

// reviewProblem: an error that is about the folder itself (gone, invalid, slug taken), so the user can only decline.
func reviewProblem(err error) bool {
	var ie *mods.ImportError
	var st slugTakenError
	return errors.As(err, &ie) || errors.As(err, &st)
}

// readAgentModFolder reads the files of dir, relative to the agent's own folder, through os.OpenRoot: a path or a
// link that leads out of the agent's folder is refused. The mod limits are checked while reading (the hidden entries
// Stage would skip are not read at all, so a .git folder does not count).
func (s *Server) readAgentModFolder(projectID, agentID int64, dir string) (map[string][]byte, error) {
	a, err := s.st.GetAgent(agentID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.ProjectID != projectID) {
		return nil, &mods.ImportError{Msg: "The agent who proposed the mod no longer exists."}
	}
	if err != nil {
		return nil, err
	}
	folders, err := s.st.ListFolders(projectID)
	if err != nil {
		return nil, err
	}
	home := store.HomeFolder(a, folders)
	if home.Path == "" {
		return nil, &mods.ImportError{Msg: "The agent has no folder."}
	}
	gone := &mods.ImportError{Msg: fmt.Sprintf("The mod folder %s is missing or is not a folder inside the agent's folder.", dir)}
	root, err := os.OpenRoot(home.Path)
	if err != nil {
		return nil, gone
	}
	defer root.Close()
	sub, err := root.OpenRoot(filepath.FromSlash(dir))
	if err != nil {
		return nil, gone
	}
	defer sub.Close()

	files := map[string][]byte{}
	total := 0
	err = fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if mods.Ignored(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// links and special files are left out (a link could point anywhere)
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if len(files) >= mods.MaxFiles {
			return &mods.ImportError{Msg: fmt.Sprintf("The mod has more than %d files.", mods.MaxFiles)}
		}
		f, err := sub.Open(filepath.FromSlash(p))
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, mods.MaxFileSize+1))
		f.Close()
		if err != nil {
			return err
		}
		if len(data) > mods.MaxFileSize {
			return &mods.ImportError{Msg: fmt.Sprintf("%q is larger than %d MB.", p, mods.MaxFileSize>>20)}
		}
		if total += len(data); total > mods.MaxTotalSize {
			return &mods.ImportError{Msg: fmt.Sprintf("The mod is larger than %d MB.", mods.MaxTotalSize>>20)}
		}
		files[p] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// openModRequest loads an open request; it answers 404 / 409 itself and returns false.
func (s *Server) openModRequest(w http.ResponseWriter, r *http.Request) (store.ModRequest, bool) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return store.ModRequest{}, false
	}
	req, err := s.st.GetModRequest(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "request not found")
		return req, false
	}
	if err != nil {
		fail(w, err)
		return req, false
	}
	if req.Status != store.ModRequestOpen {
		writeErr(w, http.StatusConflict, "this request was already decided")
		return req, false
	}
	return req, true
}

// getModRequest: GET /api/mod-requests/{id} -> the install screen (stagedView) of the folder as it is now.
// A folder that is gone or no longer valid = 409 with the reason (the user can still decline).
func (s *Server) getModRequest(w http.ResponseWriter, r *http.Request) {
	if s.modsOr503(w) == nil {
		return
	}
	req, ok := s.openModRequest(w, r)
	if !ok {
		return
	}
	// a new review replaces the previous one: its staged copy goes, so repeated opens do not pile up
	for _, old := range s.modStages.dropRequest(req.ID) {
		s.mods.DropStaged(old)
	}
	token, _, _, err := s.stageAgentMod(req.ProjectID, req.AgentID, req.Path)
	if reviewProblem(err) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	st := modStage{source: "agent", path: req.Path, projectID: req.ProjectID, agentID: req.AgentID, requestID: req.ID,
		created: s.now()}
	s.modStages.add(token, st)
	v, err := s.stagedViewOf(token, st)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// installModRequest: POST /api/mod-requests/{id}/install {token}: installs the token the user reviewed (from GET).
func (s *Server) installModRequest(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	req, ok := s.openModRequest(w, r)
	if !ok {
		return
	}
	st, ok := s.modStages.get(in.Token, s.now(), false)
	if !ok || st.source != "agent" || st.requestID != req.ID || st.agentID != req.AgentID || st.projectID != req.ProjectID || st.path != req.Path {
		writeErr(w, http.StatusConflict, "This preview expired or belongs to another request; open the request again.")
		return
	}
	// the slug is checked again: another mod may have taken it since the review
	_, m, err := ms.StagedFiles(in.Token)
	if err == nil {
		_, err = s.agentModSlug(m.Slug, req.AgentID)
	}
	if reviewProblem(err) || errors.Is(err, mods.ErrNotFound) {
		ms.DropStaged(in.Token)
		s.modStages.get(in.Token, s.now(), true)
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if _, ok := s.modStages.get(in.Token, s.now(), true); !ok {
		writeErr(w, http.StatusConflict, "This preview was already installed.")
		return
	}
	// decided meanwhile (declined in another window): nothing is installed
	if cur, err := s.st.GetModRequest(req.ID); err != nil || cur.Status != store.ModRequestOpen {
		ms.DropStaged(in.Token)
		writeErr(w, http.StatusConflict, "this request was already decided")
		return
	}
	v, err := s.installStaged(in.Token, st)
	if err != nil {
		modFail(w, err)
		return
	}
	if err := s.team.ModRequestInstalled(req.ID); err != nil && !errors.Is(err, store.ErrConflict) {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// declineModRequest: POST /api/mod-requests/{id}/decline.
func (s *Server) declineModRequest(w http.ResponseWriter, r *http.Request) {
	req, ok := s.openModRequest(w, r)
	if !ok {
		return
	}
	if err := s.team.DeclineModRequest(req.ID); errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "this request was already decided")
		return
	} else if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
