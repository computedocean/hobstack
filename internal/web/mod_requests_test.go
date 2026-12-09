package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/mcp"
	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// writeModFolder writes a mod's files under dir/rel.
func writeModFolder(t *testing.T, dir, rel string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// modProjectEnv: a project in a temporary folder and its lead, with mods enabled (in modsDir).
func modProjectEnv(t *testing.T) (*env, store.Project, string, store.Agent) {
	t.Helper()
	e := setup(t)
	e.modsDir = filepath.Join(t.TempDir(), "mods")
	e.srv.SetMods(mods.New(e.modsDir, "dev"))
	dir := t.TempDir()
	p := e.createProject(t, dir)
	agents, err := e.st.ListAgents(p.ID)
	if err != nil || len(agents) == 0 {
		t.Fatalf("%v", err)
	}
	return e, p, dir, agents[0]
}

func modRequestsOf(t *testing.T, e *env, pid int64) []modRequestView {
	t.Helper()
	code, raw := e.do(t, "GET", "/api/projects/"+itoa(pid), nil)
	var d struct {
		ModRequests []modRequestView `json:"modRequests"`
	}
	if err := json.Unmarshal(raw, &d); code != 200 || err != nil {
		t.Fatalf("%d %s", code, raw)
	}
	return d.ModRequests
}

// propose_mod -> Needs you -> the user opens it (staged again from the folder) -> installs exactly what they saw
func TestModRequestInstall(t *testing.T) {
	e, p, dir, lead := modProjectEnv(t)
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": helloManifest, "main.js": "export function activate() {}",
		".git/HEAD": "ignored"})
	c := mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}
	text, err := e.tm.ProposeMod(c, "mods/hello", "Says hello")
	if err != nil || !strings.Contains(text, `Sent "Hello" to the user`) {
		t.Fatalf("%q %v", text, err)
	}
	// propose_mod only checked the folder: nothing stays staged, nothing is installed
	if staged, _ := filepath.Glob(filepath.Join(e.modsDir, ".staging-*")); len(staged) != 0 {
		t.Fatalf("staged copies left: %v", staged)
	}
	reqs := modRequestsOf(t, e, p.ID)
	if len(reqs) != 1 || reqs[0].Slug != "hello" || reqs[0].Name != "Hello" || reqs[0].Version != "1.0.0" ||
		reqs[0].AgentName != lead.Name || reqs[0].Note != "Says hello" || reqs[0].Update {
		t.Fatalf("%+v", reqs)
	}
	var card []struct {
		ID          int64 `json:"id"`
		ModRequests int   `json:"modRequests"`
	}
	_, raw := e.do(t, "GET", "/api/projects", nil)
	json.Unmarshal(raw, &card)
	if len(card) != 1 || card[0].ModRequests != 1 {
		t.Fatalf("card: %s", raw)
	}
	id := itoa(reqs[0].ID)

	// the agent changes its folder after proposing: the review shows the current files
	writeModFolder(t, dir, "mods/hello", map[string]string{"main.js": "export function activate() { /* v2 */ }"})
	code, raw := e.do(t, "GET", "/api/mod-requests/"+id, nil)
	var v stagedView
	json.Unmarshal(raw, &v)
	if code != 200 || v.Token == "" || v.Source != "agent" || !strings.Contains(v.MainJS, "v2") || len(v.Files) != 2 {
		t.Fatalf("review: %d %s", code, raw)
	}
	// a token that is not this request's
	if code, _ := e.do(t, "POST", "/api/mod-requests/"+id+"/install", map[string]string{"token": "0123456789abcdef01234567"}); code != http.StatusConflict {
		t.Fatalf("unknown token: %d", code)
	}
	code, raw = e.do(t, "POST", "/api/mod-requests/"+id+"/install", map[string]string{"token": v.Token})
	if code != 200 {
		t.Fatalf("install: %d %s", code, raw)
	}
	row, err := e.st.GetMod("hello")
	if err != nil || row.Source != "agent" || row.MadeByAgent == nil || *row.MadeByAgent != lead.ID ||
		row.MadeInProject == nil || *row.MadeInProject != p.ID {
		t.Fatalf("row: %+v %v", row, err)
	}
	if files, _ := e.srv.mods.Files("hello"); !strings.Contains(string(files["main.js"]), "v2") {
		t.Fatalf("installed: %v", files)
	}
	got, _ := e.st.GetModRequest(reqs[0].ID)
	if got.Status != store.ModRequestInstalled || len(modRequestsOf(t, e, p.ID)) != 0 {
		t.Fatalf("request: %+v", got)
	}
	msgs, _ := e.st.ListMessages(lead.ID)
	if len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1].Text, `installed your mod "Hello"`) {
		t.Fatalf("no note: %+v", msgs)
	}
	// already decided
	if code, _ := e.do(t, "GET", "/api/mod-requests/"+id, nil); code != http.StatusConflict {
		t.Fatalf("review after install: %d", code)
	}
	if code, _ := e.do(t, "POST", "/api/mod-requests/"+id+"/decline", map[string]any{}); code != http.StatusConflict {
		t.Fatalf("decline after install: %d", code)
	}

	// the same agent proposes it again: an update of its own mod
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": strings.Replace(helloManifest, "1.0.0", "1.1.0", 1)})
	if _, err := e.tm.ProposeMod(c, "mods/hello", ""); err != nil {
		t.Fatal(err)
	}
	reqs = modRequestsOf(t, e, p.ID)
	if len(reqs) != 1 || !reqs[0].Update || reqs[0].Version != "1.1.0" {
		t.Fatalf("update: %+v", reqs)
	}
	// the folder is gone when the user opens it: 409 with the reason, then Decline
	os.RemoveAll(filepath.Join(dir, "mods"))
	if code, raw := e.do(t, "GET", "/api/mod-requests/"+itoa(reqs[0].ID), nil); code != http.StatusConflict || !strings.Contains(string(raw), "mods/hello") {
		t.Fatalf("gone: %d %s", code, raw)
	}
	if code, raw := e.do(t, "POST", "/api/mod-requests/"+itoa(reqs[0].ID)+"/decline", map[string]any{}); code != http.StatusNoContent {
		t.Fatalf("decline: %d %s", code, raw)
	}
	if code, _ := e.do(t, "GET", "/api/mod-requests/999", nil); code != http.StatusNotFound {
		t.Fatalf("unknown request: %d", code)
	}
}

// a slug of a mod the agent did not make is refused; an invalid folder never becomes a request
func TestModRequestSlugTaken(t *testing.T) {
	e, p, dir, lead := modProjectEnv(t)
	e.installMod(t, map[string]string{"mod.json": helloManifest, "main.js": "x"}) // the user's own mod
	worker := e.addWorker(t, p.ID, "Rook")
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": helloManifest, "main.js": "y"})
	for _, a := range []store.Agent{lead, worker} {
		_, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: a.ID}, "mods/hello", "")
		if err == nil || err.Error() != "the slug hello is taken by another mod, pick another" {
			t.Fatalf("%s: %v", a.Name, err)
		}
	}
	writeModFolder(t, dir, "mods/empty", map[string]string{"main.js": "z"})
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}, "mods/empty", ""); err == nil || !strings.Contains(err.Error(), "mod.json") {
		t.Fatalf("no manifest: %v", err)
	}
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}, "mods/missing", ""); err == nil {
		t.Fatal("a missing folder must be refused")
	}
	if n, _ := e.st.CountOpenModRequests(p.ID); n != 0 {
		t.Fatalf("open: %d", n)
	}
	if staged, _ := filepath.Glob(filepath.Join(e.modsDir, ".staging-*")); len(staged) != 0 {
		t.Fatalf("staged copies left: %v", staged)
	}
}

// a mod made by one agent: another agent cannot take its slug, the author can update it
func TestModRequestUpdateBySameAgent(t *testing.T) {
	e, p, dir, lead := modProjectEnv(t)
	worker := e.addWorker(t, p.ID, "Rook")
	if err := e.st.UpsertMod(store.ModRow{Slug: "hello", Source: "agent", Version: "1.0.0", Enabled: true,
		MadeByAgent: &worker.ID, MadeInProject: &p.ID}); err != nil {
		t.Fatal(err)
	}
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": helloManifest, "main.js": "y"})
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}, "mods/hello", ""); err == nil ||
		!strings.Contains(err.Error(), "taken by another mod") {
		t.Fatalf("lead: %v", err)
	}
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: worker.ID}, "mods/hello", ""); err != nil {
		t.Fatal(err)
	}
	if reqs := modRequestsOf(t, e, p.ID); len(reqs) != 1 || !reqs[0].Update || reqs[0].AgentID != worker.ID {
		t.Fatalf("%+v", reqs)
	}
}

// an agent's staged token belongs to its request: not installable from the generic Install, nor from another
// request; a new review drops the previous copy; a declined request installs nothing
func TestModRequestTokens(t *testing.T) {
	e, p, dir, lead := modProjectEnv(t)
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": helloManifest, "main.js": "x"})
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}, "mods/hello", ""); err != nil {
		t.Fatal(err)
	}
	// a second open request on the same folder (written directly: propose_mod would answer "already proposed")
	id2, err := e.st.AddModRequest(store.ModRequest{ProjectID: p.ID, AgentID: lead.ID, Slug: "hello", Name: "Hello",
		Version: "1.0.0", Path: "mods/hello"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := modRequestsOf(t, e, p.ID)
	if len(reqs) != 2 {
		t.Fatalf("%+v", reqs)
	}
	id1 := itoa(reqs[0].ID)
	review := func(id string) stagedView {
		t.Helper()
		code, raw := e.do(t, "GET", "/api/mod-requests/"+id, nil)
		var v stagedView
		json.Unmarshal(raw, &v)
		if code != 200 || v.Token == "" {
			t.Fatalf("review: %d %s", code, raw)
		}
		return v
	}
	staged := func() int {
		list, _ := filepath.Glob(filepath.Join(e.modsDir, ".staging-*"))
		return len(list)
	}

	// repeated opens keep one staged copy per request
	review(id1)
	v1 := review(id1)
	if n := staged(); n != 1 {
		t.Fatalf("staged copies: %d", n)
	}
	// the generic Install refuses it and does not consume it
	code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": v1.Token})
	if code != http.StatusConflict || !strings.Contains(string(raw), "Needs you") {
		t.Fatalf("generic install: %d %s", code, raw)
	}
	if _, err := e.st.GetMod("hello"); err == nil {
		t.Fatal("installed through the generic Install")
	}
	// another request of the same agent and folder cannot use it
	if code, _ := e.do(t, "POST", "/api/mod-requests/"+itoa(id2)+"/install", map[string]string{"token": v1.Token}); code != http.StatusConflict {
		t.Fatalf("other request: %d", code)
	}
	// declined meanwhile: nothing is installed
	v2 := review(itoa(id2))
	if code, _ := e.do(t, "POST", "/api/mod-requests/"+itoa(id2)+"/decline", map[string]any{}); code != http.StatusNoContent {
		t.Fatalf("decline: %d", code)
	}
	if code, _ := e.do(t, "POST", "/api/mod-requests/"+itoa(id2)+"/install", map[string]string{"token": v2.Token}); code != http.StatusConflict {
		t.Fatalf("install after decline: %d", code)
	}
	if _, err := e.st.GetMod("hello"); err == nil {
		t.Fatal("installed after decline")
	}
	// the right request installs its own token (still valid after the refusals above)
	if code, raw := e.do(t, "POST", "/api/mod-requests/"+id1+"/install", map[string]string{"token": v1.Token}); code != 200 {
		t.Fatalf("install: %d %s", code, raw)
	}
}

// a failure that is not about the folder (here the mods store cannot write) is a server error, not a 409
func TestModRequestReviewServerError(t *testing.T) {
	if os.Getuid() == 0 || filepath.Separator != '/' {
		t.Skip("needs a folder the test cannot write")
	}
	e, p, dir, lead := modProjectEnv(t)
	writeModFolder(t, dir, "mods/hello", map[string]string{"mod.json": helloManifest, "main.js": "x"})
	if _, err := e.tm.ProposeMod(mcp.Caller{ProjectID: p.ID, AgentID: lead.ID}, "mods/hello", ""); err != nil {
		t.Fatal(err)
	}
	reqs := modRequestsOf(t, e, p.ID)
	if err := os.MkdirAll(e.modsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(e.modsDir, 0o500)
	t.Cleanup(func() { os.Chmod(e.modsDir, 0o755) })
	if code, raw := e.do(t, "GET", "/api/mod-requests/"+itoa(reqs[0].ID), nil); code != http.StatusInternalServerError {
		t.Fatalf("%d %s", code, raw)
	}
}
