package team

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"hobstack/internal/mcp"
	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// propose_mod: an agent built a mod (a folder with mod.json and main.js in its own folder) and asks the user to
// install it. It is ALWAYS a request in Needs you, even with Full autonomy and even when the user asked for it in
// chat: a mod runs code in the HobStack page and can call the mod host (commands, network), so only the user
// installs it, after seeing its files. The request keeps only the folder's path: when the user opens it, web stages
// the folder again, so the user installs exactly the files they reviewed, and the request survives restarts.

// maxOpenModRequests: how many propose_mod requests can wait at once in a project.
const maxOpenModRequests = 3

// maxModNote: the optional note for the user.
const maxModNote = 300

// ModStager reads the mod folder dir (relative to the agent's folder), checks and stages it and decides the slug's
// owner: a slug already installed is an update only when this agent made that mod (isUpdate), otherwise an error.
// The token is the staged copy; the stager given to SetModStager by web drops it at once and returns "" (propose_mod
// only checks the folder, the user's review stages it again).
type ModStager func(projectID, agentID int64, dir string) (token string, m *mods.Manifest, isUpdate bool, err error)

// cleanModPath checks the folder path: relative to the agent's folder and staying inside it.
func cleanModPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", errors.New("path: the mod's folder, relative to your folder, e.g. mods/open-prs")
	}
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(p))), nil
}

// ProposeMod is the propose_mod tool.
func (t *Team) ProposeMod(c mcp.Caller, path, note string) (string, error) {
	if t.stageMod == nil {
		return "", errors.New("mods are not available in this HobStack")
	}
	dir, err := cleanModPath(path)
	if err != nil {
		return "", err
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > maxModNote {
		return "", fmt.Errorf("note: at most %d characters", maxModNote)
	}
	// the folder is read and checked without the lock (up to 10 MB of files)
	_, m, isUpdate, err := t.stageMod(c.ProjectID, c.AgentID, dir)
	if err != nil {
		return "", err
	}

	t.work.Lock()
	defer t.work.Unlock()
	a, err := t.st.GetAgent(c.AgentID)
	if err != nil {
		return "", errors.New("your agent no longer exists")
	}
	open, err := t.st.OpenModRequests(c.ProjectID)
	if err != nil {
		return "", err
	}
	for _, r := range open {
		if r.AgentID == c.AgentID && r.Slug == m.Slug {
			return fmt.Sprintf("You already proposed %q; the user has not decided yet. When they open it they see the "+
				"folder's current files, so your changes are included. Continue with other work meanwhile.", r.Name), nil
		}
	}
	if len(open) >= maxOpenModRequests {
		return "", fmt.Errorf("%d mod proposals already wait for the user in this project; wait for their decision", len(open))
	}
	r := store.ModRequest{ProjectID: c.ProjectID, AgentID: a.ID, Slug: m.Slug, Name: m.Name, Version: m.Version,
		Path: dir, Note: note, Update: isUpdate, Status: store.ModRequestOpen}
	task := t.callerTask(c.TaskID)
	if task != nil {
		id := task.ID
		r.TaskID = &id
	}
	if r.ID, err = t.st.AddModRequest(r); err != nil {
		return "", err
	}
	r.CreatedAt = t.Now()
	if task != nil {
		t.taskEvent(*task, "mod_proposed", a.Name, fmt.Sprintf("%s proposed the mod %q", a.Name, r.Name))
	}
	t.emit(c.ProjectID, "mod_request", r)
	return fmt.Sprintf("Sent %q to the user for approval. You will get a note when they install or decline it.", r.Name), nil
}

// ModRequestInstalled: the user installed the mod; the agent learns on its next run (note in the queue + Kick).
func (t *Team) ModRequestInstalled(id int64) error {
	return t.closeModRequest(id, store.ModRequestInstalled)
}

// DeclineModRequest: the user declined the mod; the agent learns and continues without it.
func (t *Team) DeclineModRequest(id int64) error {
	return t.closeModRequest(id, store.ModRequestDeclined)
}

// closeModRequest closes an open request (store.ErrConflict when it was already decided) and tells the agent.
func (t *Team) closeModRequest(id int64, status string) error {
	t.work.Lock()
	r, err := t.st.GetModRequest(id)
	if err == nil && r.Status != store.ModRequestOpen {
		err = store.ErrConflict
	}
	if err == nil {
		err = t.st.CloseModRequest(id, status)
		if errors.Is(err, store.ErrNotFound) {
			err = store.ErrConflict // closed meanwhile
		}
	}
	if err != nil {
		t.work.Unlock()
		return err
	}
	text := fmt.Sprintf("The user installed your mod %q (%s). It runs in their HobStack now.", r.Name, r.Slug)
	kind, event := "mod_installed", fmt.Sprintf("Installed the mod %q", r.Name)
	if status == store.ModRequestDeclined {
		text = fmt.Sprintf("The user declined your mod %q (%s). Continue without it.", r.Name, r.Slug)
		kind, event = "mod_declined", fmt.Sprintf("Declined the mod %q", r.Name)
	}
	t.note(r.ProjectID, r.AgentID, text, false)
	if r.TaskID != nil {
		if task := t.callerTask(*r.TaskID); task != nil {
			t.taskEvent(*task, kind, actorUser, event)
		}
	}
	r.Status = status
	t.emit(r.ProjectID, "mod_request", r)
	t.work.Unlock()
	t.Kick(r.ProjectID)
	return nil
}
