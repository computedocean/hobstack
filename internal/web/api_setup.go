package web

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"hobstack/internal/pkgs"
	wizard "hobstack/internal/setup"
	"hobstack/internal/store"
)

// setupFail translates the wizard's validation errors into 400.
func setupFail(w http.ResponseWriter, err error) {
	var ve wizard.ValidationError
	if errors.As(err, &ve) {
		writeErr(w, http.StatusBadRequest, ve.Error())
		return
	}
	if errors.Is(err, wizard.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, wizard.ErrBusy) || errors.Is(err, wizard.ErrNotReady) || errors.Is(err, wizard.ErrNothingToUndo) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	fail(w, err)
}

func (s *Server) startSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotImplemented, "the wizard is not available")
		return
	}
	var in struct {
		Workdir     string   `json:"workdir"` // old: a single folder
		Workdirs    []string `json:"workdirs"`
		Description string   `json:"description"`
		Model       string   `json:"model"`
		AccountID   int64    `json:"accountId"` // 0 = Default
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if len(in.Workdirs) == 0 && in.Workdir != "" {
		in.Workdirs = []string{in.Workdir} // the old API: a single folder
	}
	acct, err := s.setupAccount(in.AccountID)
	if err != nil {
		fail(w, err)
		return
	}
	sess, err := s.wizard.StartAs(acct, in.Workdirs, in.Description, in.Model)
	if err != nil {
		setupFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

// setupAccount: the Claude account chosen at step 1 (0 = Default).
func (s *Server) setupAccount(id int64) (wizard.Account, error) {
	if id == 0 {
		return wizard.Account{}, nil
	}
	a, err := s.st.Account(id)
	if errors.Is(err, store.ErrNotFound) {
		return wizard.Account{}, badRequest("unknown Claude account; reload the page")
	} else if err != nil {
		return wizard.Account{}, err
	}
	return wizard.Account{ID: a.ID, Env: a.Env()}, nil
}

// startSetupFromPackage: POST {packageId, workdirs, accountId, category} -> 201 {session}. A new project from a
// community package: the session is Ready at once, with the package's team as the proposal (no analysis).
// The category is only checked here; the page keeps it and sends it again when it creates the project.
func (s *Server) startSetupFromPackage(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotImplemented, "the wizard is not available")
		return
	}
	var in struct {
		PackageID int64    `json:"packageId"`
		Workdirs  []string `json:"workdirs"`
		AccountID int64    `json:"accountId"` // 0 = Default
		Category  string   `json:"category"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := maxLen("category", strings.TrimSpace(in.Category), 40); err != nil {
		fail(w, err)
		return
	}
	pkg, m, ok := s.loadPackageByID(w, in.PackageID)
	if !ok {
		return
	}
	if m.Team == nil || len(m.Team.Agents) == 0 {
		fail(w, badRequest("this package has no team; use it on an existing project"))
		return
	}
	acct, err := s.setupAccount(in.AccountID)
	if err != nil {
		fail(w, err)
		return
	}
	sess, err := s.wizard.StartFromPackage(acct, in.Workdirs, wizard.PackageRef{ID: pkg.ID, Name: m.Name}, packageProposal(m))
	if err != nil {
		setupFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"session": sess})
}

// packageProposal: the wizard's proposal from a package: its name, the brief and the team.
func packageProposal(m *pkgs.Manifest) wizard.Proposal {
	p := wizard.Proposal{Name: m.Name, Rationale: m.Description, Agents: slices.Clone(m.Team.Agents)}
	if m.Workflow != nil && m.Workflow.Brief != nil {
		p.Goal, p.Context = m.Workflow.Brief.Goal, m.Workflow.Brief.Context
	}
	return p
}

// packageBundle builds the workflow of the session's package for the new project p. The team comes from the
// page's proposal (edited by the user or the chat), not from the manifest: the manifest's agents are replaced
// by it and Build checks the choices as on an existing project (a new project has no agents, so a role mapped
// to an agent id is refused). An error is the user's (400).
func (s *Server) packageBundle(ref wizard.PackageRef, p store.Project, prop wizard.Proposal, choices *pkgs.Choices) (store.PackageBundle, error) {
	pkg, err := s.st.GetPackage(ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return store.PackageBundle{}, badRequest("the package was removed; start again from the gallery")
	} else if err != nil {
		return store.PackageBundle{}, err
	}
	m, err := pkgs.Parse(pkg.Manifest)
	if err != nil {
		return store.PackageBundle{}, badRequest(err.Error())
	}
	mc, t, c, err := s.newProjectPlan(m, p, prop.Agents, choices)
	if err != nil {
		return store.PackageBundle{}, err
	}
	b, err := pkgs.Build(mc, t, c, time.Now())
	if err != nil {
		return b, badRequest(err.Error())
	}
	b.Record.PackageID = pkg.ID
	// Build puts every agent in one folder (packages carry none); keep the folders chosen in the proposal
	members := prop.Members()
	for i := range b.Agents {
		b.Agents[i].Folder = members[i].Folder
	}
	return b, nil
}

// newProjectPlan: what the planner needs for a package on a new project p: a copy of the manifest whose team is
// the wizard's (agents), the empty target (only the global rules apply) and the choices. The team always comes
// with a new project, as roots, and the names are edited in the proposal, so the choices cannot change that.
// The brief is never filled from the package either: the proposal's goal and context already come from it, and a
// field the user emptied in the wizard must stay empty. Shared by the wizard's preview and the create.
func (s *Server) newProjectPlan(m *pkgs.Manifest, p store.Project, agents []wizard.ProposedAgent, choices *pkgs.Choices) (*pkgs.Manifest, pkgs.Target, pkgs.Choices, error) {
	mc := *m // copy: only the team changes
	mc.Team = &pkgs.TeamPart{Agents: agents}
	t := pkgs.Target{Project: p, NewProject: true, MemoryKeys: map[string]bool{}}
	var err error
	if t.GlobalRules, err = s.st.CommandRules(0); err != nil {
		return nil, t, pkgs.Choices{}, err
	}
	c := pkgs.DefaultChoices(&mc, t)
	if choices != nil {
		c = *choices
	}
	// the folders come from the proposal (per agent), not from Choices.Folder
	c.Team, c.Under, c.Renames, c.Brief, c.Folder = true, nil, map[string]string{}, false, 0
	return &mc, t, c, nil
}

func (s *Server) getSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	sess, ok := s.wizard.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) listSetups(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeJSON(w, http.StatusOK, []wizard.Session{})
		return
	}
	writeJSON(w, http.StatusOK, s.wizard.List())
}

func (s *Server) dismissSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	if err := s.wizard.Dismiss(r.PathValue("id")); err != nil {
		setupFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) stopSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	if err := s.wizard.Stop(r.PathValue("id")); err != nil {
		setupFail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// createProjectFromSetup creates the project and the team from the (edited) proposal
// of the wizard, in a single transaction.
func (s *Server) createProjectFromSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupID string `json:"setupId"` // the session it comes from; it disappears from the list after creation
		Workdir string `json:"workdir"`
		// AccountID: the account chosen at step 1, also sent by the page; matters when the session is gone (restart, expired)
		AccountID int64           `json:"accountId"`
		Proposal  wizard.Proposal `json:"proposal"`
		// Category: the category chosen at step 3 (not part of the analyst's proposal)
		Category string `json:"category"`
		// Choices: the workflow of the package, for a session made from a package (nil = the defaults)
		Choices *pkgs.Choices `json:"choices"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	// the user can also tick shell/web, so no strictTools
	if err := wizard.ValidateProposal(&in.Proposal, false, nil); err != nil {
		setupFail(w, err)
		return
	}
	var sess wizard.Session
	hasSession := false
	if s.wizard != nil && in.SetupID != "" {
		sess, hasSession = s.wizard.Get(in.SetupID)
	}
	if in.Choices != nil && (!hasSession || sess.Package == nil) {
		// without the session we do not know the package: refuse rather than drop the workflow silently
		fail(w, badRequest("the setup session from the package is gone; open the package again"))
		return
	}
	folders := slices.Clone(in.Proposal.Folders) // copy: we do not modify the proposal
	if len(folders) == 0 {
		folders = []wizard.ProposedFolder{{Path: in.Workdir}} // empty = new folder in ~/HobStack
	} else if len(folders) == 1 && folders[0].Path == "" {
		folders[0].Path = in.Workdir // the analyst left the path empty: the folder chosen by the user
	}
	p := store.Project{Name: in.Proposal.Name, Goal: in.Proposal.Goal, Context: in.Proposal.Context, Category: strings.TrimSpace(in.Category)}
	if err := maxLen("category", p.Category, 40); err != nil {
		fail(w, err)
		return
	}
	// a package's workflow: built (and its choices checked) before any folder is created
	var bundle *store.PackageBundle
	if hasSession && sess.Package != nil {
		b, err := s.packageBundle(*sess.Package, p, in.Proposal, in.Choices)
		if err != nil {
			fail(w, err)
			return
		}
		bundle = &b
	}
	seen := map[string]bool{}
	for i, f := range folders {
		hint := in.Proposal.Name
		if i > 0 {
			hint += " " + f.Name
		}
		dir, err := resolveWorkdir(f.Path, hint, s.dirs.Workspaces)
		if err != nil {
			fail(w, err)
			return
		}
		if seen[dir] {
			fail(w, badRequest("two folders with the path "+dir))
			return
		}
		seen[dir] = true
		if err := checkNotNested(p.Folders, dir); err != nil {
			fail(w, err)
			return
		}
		name := f.Name
		if name == "" {
			name = store.FolderName(dir)
		}
		p.Folders = append(p.Folders, store.Folder{Name: name, Path: dir, Context: f.Context})
	}
	// the account chosen at step 1: from the session (also when the wizard page was reopened); without a session
	// (restart, expired) from the body, so the project does not end up on Default without you knowing
	accountID := in.AccountID
	if hasSession {
		accountID = sess.AccountID
	}
	ref, err := s.accountRef(accountID)
	if err != nil {
		fail(w, err)
		return
	}
	p.AccountID = ref
	var agents []store.Agent
	if bundle != nil {
		// the project, the team and the package's workflow in one transaction
		agents, err = s.st.CreateProjectWithBundle(&p, *bundle)
		var bce store.BundleConflictError
		if errors.As(err, &bce) || errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		_, err = s.st.CreateProjectWithTeam(&p, in.Proposal.Members())
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusBadRequest, "an agent with this name already exists in the project")
			return
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	// as in createProject: a folder left over from an old project with the same id
	if err := os.RemoveAll(filepath.Join(s.dirs.Projects, strconv.FormatInt(p.ID, 10))); err != nil {
		log.Printf("cleaning up old project folder %d: %v", p.ID, err)
	}
	if bundle != nil {
		s.afterBundle(p.ID, agents, *bundle)
	}
	if s.wizard != nil && in.SetupID != "" {
		s.wizard.Dismiss(in.SetupID) // the session may have expired; it does not matter
	}
	writeJSON(w, http.StatusCreated, p)
}

// projectFolder loads the project and the folder {fid} from it (404 if missing).
func (s *Server) projectFolder(w http.ResponseWriter, r *http.Request, folderID int64) (store.Project, store.Folder, bool) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return store.Project{}, store.Folder{}, false
	}
	p, err := s.st.GetProject(pid)
	if err != nil {
		fail(w, err)
		return store.Project{}, store.Folder{}, false
	}
	for _, f := range p.Folders {
		if f.ID == folderID {
			return p, f, true
		}
	}
	writeErr(w, http.StatusNotFound, "the folder no longer exists in this project")
	return store.Project{}, store.Folder{}, false
}

// startFolderSetup: the analyst proposes agents for a folder of an existing project.
func (s *Server) startFolderSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotImplemented, "the wizard is not available")
		return
	}
	fid, err := strconv.ParseInt(r.PathValue("fid"), 10, 64)
	if err != nil {
		fail(w, badRequest("invalid folder id"))
		return
	}
	p, folder, ok := s.projectFolder(w, r, fid)
	if !ok {
		return
	}
	var in struct {
		Description string `json:"description"`
		Model       string `json:"model"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	team, err := s.st.ListAgents(p.ID)
	if err != nil {
		fail(w, err)
		return
	}
	env, err := s.projectEnv(p.ID)
	if err != nil {
		fail(w, err)
		return
	}
	sess, err := s.wizard.StartFolder(wizard.FolderInput{Project: p, Folder: folder, Team: team, Env: env}, in.Description, in.Model)
	if err != nil {
		setupFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

// addAgentsFromSetup adds the proposed (edited) agents to the existing project.
func (s *Server) addAgentsFromSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupID       string          `json:"setupId"`
		FolderID      int64           `json:"folderId"`
		UpdateContext bool            `json:"updateContext"`
		Proposal      wizard.Proposal `json:"proposal"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	p, folder, ok := s.projectFolder(w, r, in.FolderID)
	if !ok {
		return
	}
	team, err := s.st.ListAgents(p.ID)
	if err != nil {
		fail(w, err)
		return
	}
	names := make([]string, 0, len(team))
	for _, a := range team {
		names = append(names, a.Name)
	}
	// in folder mode "agents[].folder" is ignored
	for i := range in.Proposal.Agents {
		in.Proposal.Agents[i].Folder = ""
	}
	// the user can also tick shell/web, so no strictTools
	if err := wizard.ValidateProposal(&in.Proposal, false, names); err != nil {
		setupFail(w, err)
		return
	}
	var ctx *string
	if in.UpdateContext {
		c := ""
		if len(in.Proposal.Folders) > 0 {
			c = in.Proposal.Folders[0].Context
		}
		ctx = &c
	}
	agents, err := s.st.AddAgents(p.ID, folder.ID, in.Proposal.MembersIn(team), ctx)
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "an agent with this name already exists in the project")
		return
	} else if err != nil {
		fail(w, err)
		return
	}
	if s.wizard != nil && in.SetupID != "" {
		s.wizard.Dismiss(in.SetupID) // the session may have expired; it does not matter
	}
	s.hub.Publish(p.ID, "agent", map[string]int64{"id": agents[0].ID})
	s.hub.Publish(p.ID, "project", map[string]int64{"id": p.ID})
	writeJSON(w, http.StatusCreated, agents)
}

// chatSetup sends a message to HobStack, together with the current proposal (with the user's edits).
func (s *Server) chatSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	var in struct {
		Message  string          `json:"message"`
		Proposal wizard.Proposal `json:"proposal"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	sess, err := s.wizard.Chat(r.PathValue("id"), in.Message, in.Proposal)
	if err != nil {
		setupFail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, sess)
}

// undoSetup brings back the proposal from before HobStack's last change.
func (s *Server) undoSetup(w http.ResponseWriter, r *http.Request) {
	if s.wizard == nil {
		writeErr(w, http.StatusNotFound, wizard.ErrNotFound.Error())
		return
	}
	sess, err := s.wizard.Undo(r.PathValue("id"))
	if err != nil {
		setupFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}
