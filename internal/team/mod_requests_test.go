package team

import (
	"errors"
	"strings"
	"testing"

	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// fakeModStager: a stager that answers with the manifest of the slug named by the folder (mods/<slug>).
type fakeModStager struct {
	calls  []string
	update bool
	err    error
}

func (s *fakeModStager) stage(projectID, agentID int64, dir string) (string, *mods.Manifest, bool, error) {
	s.calls = append(s.calls, dir)
	if s.err != nil {
		return "", nil, false, s.err
	}
	slug := dir[strings.LastIndex(dir, "/")+1:]
	return "", &mods.Manifest{Schema: 1, Name: "Mod " + slug, Slug: slug, Version: "1.0.0"}, s.update, nil
}

func modSetup(t *testing.T) (*fixture, *fakeModStager) {
	f := setup(t)
	s := &fakeModStager{}
	f.tm.SetModStager(s.stage)
	return f, s
}

func TestProposeModCreatesRequest(t *testing.T) {
	f, s := modSetup(t)
	task := f.task(t, "Build a mod", f.rook, store.StatusInProgress)
	text, err := f.tm.ProposeMod(f.workerCaller(f.rook, task.ID), "mods/open-prs", "  Shows the open PRs  ")
	if err != nil {
		t.Fatal(err)
	}
	if text != `Sent "Mod open-prs" to the user for approval. You will get a note when they install or decline it.` {
		t.Fatalf("answer: %q", text)
	}
	if len(s.calls) != 1 || s.calls[0] != "mods/open-prs" {
		t.Fatalf("stager calls: %v", s.calls)
	}
	reqs, err := f.st.OpenModRequests(f.p.ID)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("%+v %v", reqs, err)
	}
	r := reqs[0]
	if r.AgentID != f.rook.ID || r.Slug != "open-prs" || r.Name != "Mod open-prs" || r.Version != "1.0.0" ||
		r.Path != "mods/open-prs" || r.Note != "Shows the open PRs" || r.Update || r.TaskID == nil || *r.TaskID != task.ID {
		t.Fatalf("request: %+v", r)
	}
	if !hasEvent(t, f, task.ID, "mod_proposed", f.rook.Name, `Rook proposed the mod "Mod open-prs"`) {
		t.Fatal("no mod_proposed event")
	}

	// bad arguments never reach the stager
	c := f.workerCaller(f.rook, 0)
	for _, p := range []string{"", "/abs/mod", "../outside", "mods/../../x"} {
		if _, err := f.tm.ProposeMod(c, p, ""); err == nil {
			t.Fatalf("path %q must be refused", p)
		}
	}
	if _, err := f.tm.ProposeMod(c, "mods/x", strings.Repeat("n", 301)); err == nil {
		t.Fatal("a note over 300 characters must be refused")
	}
	if len(s.calls) != 1 {
		t.Fatalf("stager calls: %v", s.calls)
	}

	// the folder does not stage: the agent gets the reason, no request
	s.err = errors.New("The mod has no mod.json.")
	if _, err := f.tm.ProposeMod(c, "mods/broken", ""); err == nil || !strings.Contains(err.Error(), "mod.json") {
		t.Fatalf("stage error: %v", err)
	}
	if n, _ := f.st.CountOpenModRequests(f.p.ID); n != 1 {
		t.Fatalf("open: %d", n)
	}
}

// the same slug again from the same agent, still open: no second request (the user sees the current files anyway)
func TestProposeModSameSlugStillOpen(t *testing.T) {
	f, _ := modSetup(t)
	c := f.workerCaller(f.rook, 0)
	if _, err := f.tm.ProposeMod(c, "mods/open-prs", ""); err != nil {
		t.Fatal(err)
	}
	text, err := f.tm.ProposeMod(c, "mods/open-prs", "")
	if err != nil || !strings.Contains(text, "already") {
		t.Fatalf("%q %v", text, err)
	}
	if n, _ := f.st.CountOpenModRequests(f.p.ID); n != 1 {
		t.Fatalf("open: %d", n)
	}
}

func TestProposeModLimit(t *testing.T) {
	f, _ := modSetup(t)
	c := f.workerCaller(f.rook, 0)
	for _, slug := range []string{"a", "b", "c"} {
		if _, err := f.tm.ProposeMod(c, "mods/"+slug, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.tm.ProposeMod(c, "mods/d", ""); err == nil || !strings.Contains(err.Error(), "3 mod proposals") {
		t.Fatalf("4th: %v", err)
	}
	if n, _ := f.st.CountOpenModRequests(f.p.ID); n != 3 {
		t.Fatalf("open: %d", n)
	}
}

// the stager's ownership answer: a slug of another mod is refused, the agent's own is an update
func TestProposeModSlugTaken(t *testing.T) {
	f, s := modSetup(t)
	s.err = errors.New("the slug open-prs is taken by another mod, pick another")
	_, err := f.tm.ProposeMod(f.workerCaller(f.rook, 0), "mods/open-prs", "")
	if err == nil || !strings.Contains(err.Error(), "taken by another mod") {
		t.Fatalf("%v", err)
	}
	if n, _ := f.st.CountOpenModRequests(f.p.ID); n != 0 {
		t.Fatalf("open: %d", n)
	}
}

func TestProposeModUpdateBySameAgent(t *testing.T) {
	f, s := modSetup(t)
	s.update = true
	if _, err := f.tm.ProposeMod(f.workerCaller(f.rook, 0), "mods/open-prs", ""); err != nil {
		t.Fatal(err)
	}
	reqs, _ := f.st.OpenModRequests(f.p.ID)
	if len(reqs) != 1 || !reqs[0].Update {
		t.Fatalf("%+v", reqs)
	}
}

// Full autonomy and a lead asked from chat: still only a request (the user installs every agent mod)
func TestProposeModAlwaysAsksEvenWithAutonomy(t *testing.T) {
	f, _ := modSetup(t)
	autonomous(t, f)
	text, err := f.tm.ProposeMod(chatCaller(f, f.lead), "mods/open-prs", "")
	if err != nil || !strings.Contains(text, "for approval") {
		t.Fatalf("%q %v", text, err)
	}
	if n, _ := f.st.CountOpenModRequests(f.p.ID); n != 1 {
		t.Fatalf("open: %d", n)
	}
}

func TestProposeModWithoutStager(t *testing.T) {
	f := setup(t)
	if _, err := f.tm.ProposeMod(f.workerCaller(f.rook, 0), "mods/x", ""); err == nil {
		t.Fatal("without mods the tool must fail")
	}
}

func TestModRequestInstalledNotesAgent(t *testing.T) {
	f, _ := modSetup(t)
	task := f.task(t, "Build a mod", f.rook, store.StatusInProgress)
	if _, err := f.tm.ProposeMod(f.workerCaller(f.rook, task.ID), "mods/open-prs", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.tm.ProposeMod(f.workerCaller(f.vera, 0), "mods/other", ""); err != nil {
		t.Fatal(err)
	}
	reqs, _ := f.st.OpenModRequests(f.p.ID)
	if err := f.tm.ModRequestInstalled(reqs[0].ID); err != nil {
		t.Fatal(err)
	}
	if !f.hasMessage(f.rook.ID, `The user installed your mod "Mod open-prs"`) {
		t.Fatal("no note for Rook")
	}
	if !hasEvent(t, f, task.ID, "mod_installed", actorUser, `Installed the mod "Mod open-prs"`) {
		t.Fatal("no mod_installed event")
	}
	if err := f.tm.DeclineModRequest(reqs[1].ID); err != nil {
		t.Fatal(err)
	}
	if !f.hasMessage(f.vera.ID, `The user declined your mod "Mod other"`) {
		t.Fatal("no note for Vera")
	}
	// already decided
	if err := f.tm.DeclineModRequest(reqs[0].ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("decided twice: %v", err)
	}
	if err := f.tm.ModRequestInstalled(reqs[1].ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("decided twice: %v", err)
	}
	got1, _ := f.st.GetModRequest(reqs[0].ID)
	got2, _ := f.st.GetModRequest(reqs[1].ID)
	if got1.Status != store.ModRequestInstalled || got2.Status != store.ModRequestDeclined {
		t.Fatalf("%s %s", got1.Status, got2.Status)
	}
}
