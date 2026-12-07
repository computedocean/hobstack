package web

import (
	"encoding/json"
	"fmt"
	"hobstack/internal/mcp"
	"hobstack/internal/pkgs"
	"hobstack/internal/runner"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	wizard "hobstack/internal/setup" // alias: in the web package, "setup" is already the test helper
	"hobstack/internal/store"
)

func withSetup(t *testing.T) *env {
	e := setup(t)
	e.srv.SetSetup(wizard.New(nopStarter{}, "http://127.0.0.1:0", t.TempDir()))
	return e
}

func TestSetupStartValidation(t *testing.T) {
	e := withSetup(t)
	cases := []map[string]any{
		{"workdir": "", "description": "", "model": "sonnet"},
		{"workdir": filepath.Join(t.TempDir(), "does-not-exist"), "model": "sonnet"},
		{"description": "x", "model": "gpt-5"},
	}
	for _, c := range cases {
		if code, raw := e.do(t, "POST", "/api/setup", c); code != 400 {
			t.Errorf("%v: %d %s", c, code, raw)
		}
	}
	code, raw := e.do(t, "POST", "/api/setup", map[string]any{"description": "a blog", "model": "haiku"})
	var s struct{ ID, RunID, Status string }
	json.Unmarshal(raw, &s)
	if code != 201 || s.ID == "" || s.Status != "running" {
		t.Fatalf("%d %s", code, raw)
	}
	if code, _ := e.do(t, "GET", "/api/setup/"+s.ID, nil); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if code, _ := e.do(t, "GET", "/api/setup/inexistent", nil); code != 404 {
		t.Fatalf("get inexistent: %d", code)
	}
	if code, _ := e.do(t, "POST", "/api/setup/"+s.ID+"/stop", nil); code != http.StatusAccepted {
		t.Fatalf("stop: %d", code)
	}
}

func TestCreateProjectFromSetup(t *testing.T) {
	e := withSetup(t)
	proposal := map[string]any{
		"name": "Shop", "goal": "g", "context": "c",
		"agents": []map[string]any{
			{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""},
			{"name": "Bob", "role": "Backend", "model": "haiku", "reportsTo": "Ana", "reviewedBy": "Cia", "tools": []string{"write", "shell"}},
			{"name": "Cia", "role": "QA", "model": "haiku", "reportsTo": "Ana"},
		},
	}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"workdir": t.TempDir(), "proposal": proposal})
	var p struct{ ID int64 }
	json.Unmarshal(raw, &p)
	if code != 201 || p.ID == 0 {
		t.Fatalf("%d %s", code, raw)
	}
	d := e.detail(t, p.ID)
	if len(d.Agents) != 3 {
		t.Fatalf("agents: %d", len(d.Agents))
	}
	byName := map[string]int64{}
	for _, a := range d.Agents {
		byName[a.Name] = a.ID
	}
	for _, a := range d.Agents {
		if a.Name == "Bob" && (a.ParentID == nil || *a.ParentID != byName["Ana"] || a.ReviewerID == nil || *a.ReviewerID != byName["Cia"]) {
			t.Fatalf("Bob links: %+v", a)
		}
	}

	// cycle: 400 and nothing created
	before := len(e.projects(t))
	proposal["agents"].([]map[string]any)[0]["reportsTo"] = "Bob"
	code, raw = e.do(t, "POST", "/api/projects/setup", map[string]any{"workdir": t.TempDir(), "proposal": proposal})
	if code != 400 || !strings.Contains(string(raw), "cycle") {
		t.Fatalf("cycle: %d %s", code, raw)
	}
	if len(e.projects(t)) != before {
		t.Fatal("nothing should have been created")
	}
}

func (e *env) projects(t *testing.T) []json.RawMessage {
	_, raw := e.do(t, "GET", "/api/projects", nil)
	var out []json.RawMessage
	json.Unmarshal(raw, &out)
	return out
}

func TestSetupListDismissAndCreate(t *testing.T) {
	e := withSetup(t)
	_, raw := e.do(t, "POST", "/api/setup", map[string]any{"description": "a blog", "model": "haiku"})
	var s struct{ ID string }
	json.Unmarshal(raw, &s)

	list := func() []struct{ ID, Title, Status string } {
		code, raw := e.do(t, "GET", "/api/setup", nil)
		var out []struct{ ID, Title, Status string }
		if code != 200 || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("list: %d %s", code, raw)
		}
		return out
	}
	if l := list(); len(l) != 1 || l[0].ID != s.ID || l[0].Title != "a blog" || l[0].Status != "running" {
		t.Fatalf("%+v", l)
	}

	// creating the project from the session removes it from the list
	proposal := map[string]any{"name": "Blog", "goal": "g", "context": "c",
		"agents": []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}}}
	if code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"setupId": s.ID, "workdir": t.TempDir(), "proposal": proposal}); code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	if l := list(); len(l) != 0 {
		t.Fatalf("after create: %+v", l)
	}

	_, raw = e.do(t, "POST", "/api/setup", map[string]any{"description": "another", "model": "haiku"})
	json.Unmarshal(raw, &s)
	if code, _ := e.do(t, "DELETE", "/api/setup/"+s.ID, nil); code != http.StatusNoContent {
		t.Fatalf("dismiss: %d", code)
	}
	if l := list(); len(l) != 0 {
		t.Fatalf("after dismiss: %+v", l)
	}
	if code, _ := e.do(t, "DELETE", "/api/setup/inexistent", nil); code != 404 {
		t.Fatalf("dismiss inexistent: %d", code)
	}
}

func TestCreateProjectFromSetupWithFolders(t *testing.T) {
	e := withSetup(t)
	client, landing := t.TempDir(), t.TempDir()
	proposal := map[string]any{
		"name": "Probe", "goal": "g", "context": "c",
		"folders": []map[string]any{{"path": client, "name": "Client", "context": "Go"}, {"path": landing, "name": "Landing"}},
		"agents": []map[string]any{
			{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""},
			{"name": "Lia", "role": "Web", "model": "haiku", "reportsTo": "Ana", "folder": "Landing"},
		},
	}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"proposal": proposal})
	var p struct{ ID int64 }
	json.Unmarshal(raw, &p)
	if code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	d := e.folders(t, p.ID)
	if len(d.Folders) != 2 || d.Folders[1].Path != landing || d.Folders[0].Context != "Go" {
		t.Fatalf("folders: %+v", d.Folders)
	}
	var lia *int64
	for _, a := range d.Agents {
		if a.FolderID != nil {
			lia = a.FolderID
		}
	}
	if lia == nil || *lia != d.Folders[1].ID {
		t.Fatalf("Lia should be in Landing: %+v", d.Agents)
	}
}

func TestCreateProjectFromSetupSingleFolderNoPath(t *testing.T) {
	e := withSetup(t)
	dir := t.TempDir()
	proposal := map[string]any{
		"name": "Solo", "goal": "g", "context": "c",
		"folders": []map[string]any{{"name": "Main"}},
		"agents":  []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}},
	}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"proposal": proposal, "workdir": dir})
	var p struct{ ID int64 }
	json.Unmarshal(raw, &p)
	if code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	if d := e.folders(t, p.ID); len(d.Folders) != 1 || d.Folders[0].Path != dir {
		t.Fatalf("folders: %+v", d.Folders)
	}
	// without workdir: new folder in workspaces (the old behavior)
	code, raw = e.do(t, "POST", "/api/projects/setup", map[string]any{"proposal": proposal})
	json.Unmarshal(raw, &p)
	if code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	if d := e.folders(t, p.ID); len(d.Folders) != 1 || d.Folders[0].Path == "" || d.Folders[0].Path == dir {
		t.Fatalf("new folder: %+v", d.Folders)
	}
}

func TestCreateProjectFromSetupNestedFolders(t *testing.T) {
	e := withSetup(t)
	outer := t.TempDir()
	proposal := map[string]any{
		"name": "Probe", "goal": "g", "context": "c",
		"folders": []map[string]any{{"path": outer, "name": "A"}, {"path": filepath.Join(outer, "web"), "name": "B"}},
		"agents":  []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}},
	}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"proposal": proposal})
	if code != 400 || !strings.Contains(string(raw), "is inside") {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestFolderSetupFlow(t *testing.T) {
	e := withSetup(t)
	client, landing := t.TempDir(), t.TempDir()
	_, raw := e.do(t, "POST", "/api/projects", map[string]any{"name": "Probe", "folders": []map[string]any{
		{"name": "Client", "path": client}, {"name": "Landing", "path": landing},
	}})
	var p store.Project
	json.Unmarshal(raw, &p)
	d := e.folders(t, p.ID)
	landingID, leadID := d.Folders[1].ID, d.Agents[0].ID

	// start
	code, raw := e.do(t, "POST", "/api/projects/"+itoa(p.ID)+"/folders/"+itoa(landingID)+"/setup", map[string]any{"description": "pricing page", "model": "haiku"})
	var s struct {
		ID        string
		ProjectID int64 `json:"projectId"`
		FolderID  int64 `json:"folderId"`
		Title     string
	}
	json.Unmarshal(raw, &s)
	if code != 201 || s.ProjectID != p.ID || s.FolderID != landingID || s.Title != "Probe · Landing" {
		t.Fatalf("%d %s", code, raw)
	}
	if code, _ := e.do(t, "POST", "/api/projects/"+itoa(p.ID)+"/folders/99999/setup", map[string]any{"model": "haiku"}); code != 404 {
		t.Fatalf("unknown folder: %d", code)
	}

	// Add agents: Lia under the existing Lead, Max under Lia; the folder's context updated
	proposal := map[string]any{"name": "Probe", "folders": []map[string]any{{"path": landing, "name": "Landing", "context": "Hugo"}},
		"agents": []map[string]any{
			{"name": "Lia", "role": "Landing lead", "model": "sonnet", "reportsTo": "Lead"},
			{"name": "Max", "role": "Web dev", "model": "haiku", "reportsTo": "Lia", "tools": []string{"write", "shell"}},
		}}
	path := "/api/projects/" + itoa(p.ID) + "/agents/setup"
	code, raw = e.do(t, "POST", path, map[string]any{"setupId": s.ID, "folderId": landingID, "updateContext": true, "proposal": proposal})
	if code != 201 {
		t.Fatalf("add: %d %s", code, raw)
	}
	d = e.folders(t, p.ID)
	if len(d.Agents) != 3 || d.Folders[1].Context != "Hugo" {
		t.Fatalf("after add: %+v", d)
	}
	for _, a := range d.Agents[1:] {
		if a.FolderID == nil || *a.FolderID != landingID {
			t.Fatalf("new agent in another folder: %+v", a)
		}
	}
	lead, _ := e.st.GetAgent(leadID)
	lia, _ := e.st.FindAgentByName(p.ID, "Lia")
	if lia.ParentID == nil || *lia.ParentID != lead.ID {
		t.Fatalf("Lia sub Lead: %+v", lia.ParentID)
	}
	// the session disappears from the list
	_, raw = e.do(t, "GET", "/api/setup", nil)
	if strings.Contains(string(raw), s.ID) {
		t.Fatal("the session should have been hidden")
	}

	// the second time: the names are taken -> 400, nothing new
	code, _ = e.do(t, "POST", path, map[string]any{"folderId": landingID, "proposal": proposal})
	if code != 400 {
		t.Fatalf("names taken: %d", code)
	}
	if d := e.folders(t, p.ID); len(d.Agents) != 3 {
		t.Fatalf("agents were created: %d", len(d.Agents))
	}
	// without updateContext: the context stays
	proposal["agents"] = []map[string]any{{"name": "Zed", "role": "x", "model": "haiku", "reportsTo": "Lead"}}
	proposal["folders"] = []map[string]any{{"path": landing, "context": "something else"}}
	if code, raw := e.do(t, "POST", path, map[string]any{"folderId": landingID, "proposal": proposal}); code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	if d := e.folders(t, p.ID); d.Folders[1].Context != "Hugo" {
		t.Fatal("the context should not have changed")
	}
}

// chatStarter keeps onDone, so we can finish the wizard's runs manually.
type chatStarter struct {
	mu    sync.Mutex
	specs []runner.Spec
	done  map[string]func(runner.Outcome)
}

func (c *chatStarter) Start(s runner.Spec, d func(runner.Outcome)) (*runner.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.specs = append(c.specs, s)
	c.done[s.ID] = d
	return nil, nil
}
func (c *chatStarter) Stop(string) error { return nil }

type noInner struct{ mcp.Backend }

func (noInner) Resolve(string) (mcp.Caller, bool) { return mcp.Caller{}, false }

func mcpToken(t *testing.T, s runner.Spec) string {
	t.Helper()
	for i, a := range s.Args {
		if a == "--mcp-config" {
			var cfg struct {
				MCPServers map[string]struct {
					URL string `json:"url"`
				} `json:"mcpServers"`
			}
			json.Unmarshal([]byte(s.Args[i+1]), &cfg)
			u := cfg.MCPServers["team"].URL
			return u[strings.LastIndex(u, "/")+1:]
		}
	}
	t.Fatal("no --mcp-config")
	return ""
}

const chatProposal = `{"name":"Shop","goal":"g","context":"c","agents":[{"name":"Ana","role":"Lead","reportsTo":""},{"name":"Bob","role":"Dev","reportsTo":"Ana"}]}`

func TestSetupChatAndUndo(t *testing.T) {
	e := setup(t)
	cs := &chatStarter{done: map[string]func(runner.Outcome){}}
	m := wizard.New(cs, "http://127.0.0.1:0", t.TempDir())
	e.srv.SetSetup(m)

	dir := t.TempDir()
	code, raw := e.do(t, "POST", "/api/setup", map[string]any{"workdirs": []string{dir}, "description": "a shop", "model": "sonnet"})
	if code != http.StatusAccepted && code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("start: %d %s", code, raw)
	}
	var s wizard.Session
	json.Unmarshal(raw, &s)
	var prop wizard.Proposal
	json.Unmarshal([]byte(chatProposal), &prop)
	chat := "/api/setup/" + s.ID + "/chat"

	// the analysis is still running: 409
	if code, _ := e.do(t, "POST", chat, map[string]any{"message": "hi", "proposal": prop}); code != 409 {
		t.Fatalf("not ready: %d", code)
	}
	// nothing to cancel: 409
	if code, _ := e.do(t, "POST", "/api/setup/"+s.ID+"/undo", nil); code != 409 {
		t.Fatalf("undo gol: %d", code)
	}

	// we bring the session to ready
	b := m.Wrap(noInner{})
	c, _ := b.Resolve(mcpToken(t, cs.specs[0]))
	if _, err := b.ProposeSetup(c, json.RawMessage(chatProposal)); err != nil {
		t.Fatal(err)
	}
	cs.done[s.RunID](runner.Outcome{RunID: s.RunID, Status: "done", SessionID: "sid-1"})

	if code, _ := e.do(t, "POST", chat, map[string]any{"message": "  ", "proposal": prop}); code != 400 {
		t.Fatalf("empty message: %d", code)
	}
	if code, _ := e.do(t, "POST", "/api/setup/does-not-exist/chat", map[string]any{"message": "hi", "proposal": prop}); code != 404 {
		t.Fatalf("404: %d", code)
	}
	code, raw = e.do(t, "POST", chat, map[string]any{"message": "rename", "proposal": prop})
	if code != http.StatusAccepted {
		t.Fatalf("chat: %d %s", code, raw)
	}
	// busy: 409 for both chat and undo
	if code, _ := e.do(t, "POST", chat, map[string]any{"message": "again", "proposal": prop}); code != 409 {
		t.Fatalf("busy chat: %d", code)
	}
	if code, _ := e.do(t, "POST", "/api/setup/"+s.ID+"/undo", nil); code != 409 {
		t.Fatalf("busy undo: %d", code)
	}

	// HobStack proposes a change, then the run ends
	spec := cs.specs[len(cs.specs)-1]
	c2, _ := b.Resolve(mcpToken(t, spec))
	changed := strings.Replace(chatProposal, `"Shop"`, `"Shop 2"`, 1)
	if _, err := b.ProposeSetup(c2, json.RawMessage(changed)); err != nil {
		t.Fatal(err)
	}
	cs.done[spec.ID](runner.Outcome{RunID: spec.ID, Status: "done", SessionID: "sid-2", Result: "Renamed."})

	code, raw = e.do(t, "POST", "/api/setup/"+s.ID+"/undo", nil)
	if code != 200 {
		t.Fatalf("undo: %d %s", code, raw)
	}
	var got wizard.Session
	json.Unmarshal(raw, &got)
	if got.Proposal == nil || got.Proposal.Name != "Shop" {
		t.Fatalf("undo: %+v", got.Proposal)
	}
	if code, _ := e.do(t, "POST", "/api/setup/"+s.ID+"/undo", nil); code != 409 {
		t.Fatalf("undo a second time: %d", code)
	}
}

func TestSetupWithAccount(t *testing.T) {
	e := withSetup(t)
	acct := e.addAccount(t, "Work", "sk-ant-oat01-token-1234")
	code, raw := e.do(t, "POST", "/api/setup", map[string]any{"description": "notes app", "model": "sonnet", "accountId": acct})
	var sess struct {
		ID        string
		AccountID int64
	}
	json.Unmarshal(raw, &sess)
	if code != http.StatusCreated || sess.AccountID != acct {
		t.Fatalf("POST /api/setup: %d %s", code, raw)
	}
	if code, _ := e.do(t, "POST", "/api/setup", map[string]any{"description": "x", "model": "sonnet", "accountId": 999}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	proposal := map[string]any{"name": "Notes", "goal": "g", "context": "c",
		"agents": []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}}}
	code, raw = e.do(t, "POST", "/api/projects/setup", map[string]any{"setupId": sess.ID, "workdir": t.TempDir(), "proposal": proposal})
	var p struct {
		ID        int64
		AccountID *int64
	}
	json.Unmarshal(raw, &p)
	if code != http.StatusCreated || p.AccountID == nil || *p.AccountID != acct {
		t.Fatalf("project from the wizard: %d %s", code, raw)
	}
}

// the wizard's session disappeared (restart / expired): the account comes from the body, it does not fall back to Default
func TestCreateFromSetupWithoutSessionKeepsAccount(t *testing.T) {
	e := withSetup(t)
	acct := e.addAccount(t, "Work", "sk-ant-oat01-token-1234")
	proposal := map[string]any{"name": "Notes", "goal": "g", "context": "c",
		"agents": []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}}}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"setupId": "gone", "accountId": acct, "workdir": t.TempDir(), "proposal": proposal})
	var p struct {
		AccountID *int64
	}
	json.Unmarshal(raw, &p)
	if code != http.StatusCreated || p.AccountID == nil || *p.AccountID != acct {
		t.Fatalf("no session: %d %s", code, raw)
	}
}

func TestCreateFromSetupWithCategory(t *testing.T) {
	e := withSetup(t)
	proposal := map[string]any{"name": "Notes", "goal": "g", "context": "c",
		"agents": []map[string]any{{"name": "Ana", "role": "Lead", "model": "sonnet", "reportsTo": ""}}}
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"workdir": t.TempDir(), "proposal": proposal, "category": " Work "})
	var p struct{ Category string }
	json.Unmarshal(raw, &p)
	if code != http.StatusCreated || p.Category != "Work" {
		t.Fatalf("category: %d %s", code, raw)
	}
	proposal["name"] = "Other"
	if code, _ := e.do(t, "POST", "/api/projects/setup", map[string]any{"workdir": t.TempDir(), "proposal": proposal, "category": strings.Repeat("c", 41)}); code != http.StatusBadRequest {
		t.Fatalf("too long: %d", code)
	}
}

// wizardPkgManifest: two agents, a "review" role bound to Bob, a stage on that role, a rule, a memory key and a brief.
const wizardPkgManifest = `{
  "schema": 1, "name": "Review crew", "version": "1.2.0", "description": "Two agents and a review stage",
  "roles": [ { "id": "review", "title": "Reviewer", "agent": "Bob", "match": ["review"] } ],
  "team": { "agents": [
    { "name": "Ana", "role": "Tech lead", "tools": ["write", "shell"] },
    { "name": "Bob", "role": "Reviewer", "reportsTo": "Ana", "tools": ["write"] }
  ] },
  "workflow": {
    "brief": { "goal": "Ship reviewed code", "context": "Every change is reviewed." },
    "stages": [ { "name": "Review", "kind": "check", "roles": ["review"] } ],
    "commandRules": [ { "prefix": "rm -rf", "mode": "block" } ],
    "memory": [ { "key": "conventions.api", "summary": "REST" } ]
  }
}`

// startFromPackage installs the package row and opens a wizard session from it on dir.
func startFromPackage(t *testing.T, e *env, dir string) (store.Package, wizard.Session) {
	t.Helper()
	pkg := store.Package{Source: "github", Repo: "o/r", Path: "pkg", Ref: "abc", Version: "1.2.0", Name: "Review crew",
		Manifest: json.RawMessage(wizardPkgManifest)}
	if err := e.st.AddPackage(&pkg); err != nil {
		t.Fatal(err)
	}
	code, raw := e.do(t, "POST", "/api/projects/setup/from-package", map[string]any{"packageId": pkg.ID, "workdirs": []string{dir}})
	var out struct{ Session wizard.Session }
	json.Unmarshal(raw, &out)
	if code != http.StatusCreated {
		t.Fatalf("from-package: %d %s", code, raw)
	}
	return pkg, out.Session
}

func TestSetupFromPackage(t *testing.T) {
	e := setup(t)
	cs := &chatStarter{done: map[string]func(runner.Outcome){}}
	e.srv.SetSetup(wizard.New(cs, "http://127.0.0.1:0", t.TempDir()))
	dir := t.TempDir()
	pkg, sess := startFromPackage(t, e, dir)
	if len(cs.specs) != 0 {
		t.Fatalf("no analysis should run: %d", len(cs.specs))
	}
	if sess.Status != wizard.StatusReady || sess.Package == nil || sess.Package.ID != pkg.ID || sess.Proposal == nil ||
		len(sess.Proposal.Agents) != 2 || sess.Proposal.Name != "Review crew" || sess.Proposal.Goal != "Ship reviewed code" {
		t.Fatalf("session: %+v %+v", sess, sess.Proposal)
	}
	if code, _ := e.do(t, "POST", "/api/projects/setup/from-package", map[string]any{"packageId": 999, "workdirs": []string{dir}}); code != http.StatusNotFound {
		t.Fatalf("unknown package: %d", code)
	}

	// the page's proposal (edited: a third agent) is the team; the choices bring the workflow
	prop := *sess.Proposal
	prop.Agents = append(prop.Agents, wizard.ProposedAgent{Name: "Cy", Role: "Tester", ReportsTo: "Ana"})
	choices := map[string]any{"team": true, "roles": map[string]int64{"review": 0}, "brief": true}
	code, raw := e.do(t, "POST", "/api/projects/setup",
		map[string]any{"setupId": sess.ID, "workdir": dir, "proposal": prop, "choices": choices, "category": "Work"})
	var p store.Project
	json.Unmarshal(raw, &p)
	if code != http.StatusCreated || p.ID == 0 || p.Category != "Work" {
		t.Fatalf("create: %d %s", code, raw)
	}
	agents, _ := e.st.ListAgents(p.ID)
	byName := map[string]int64{}
	for _, a := range agents {
		byName[a.Name] = a.ID
	}
	if len(agents) != 3 || byName["Cy"] == 0 {
		t.Fatalf("agents: %+v", agents)
	}
	stages, _ := e.st.ListStages(p.ID)
	if len(stages) != 1 || stages[0].Name != "Review" || len(stages[0].AgentIDs) != 1 || stages[0].AgentIDs[0] != byName["Bob"] {
		t.Fatalf("stages: %+v", stages)
	}
	pps, _ := e.st.ProjectPackages(p.ID)
	if len(pps) != 1 || pps[0].PackageID != pkg.ID || pps[0].Version != "1.2.0" {
		t.Fatalf("project packages: %+v", pps)
	}
	if mem, _ := e.st.ListMemory(p.ID, false); len(mem) != 1 {
		t.Fatalf("memory: %+v", mem)
	}
	if rules, _ := e.st.CommandRules(p.ID); len(rules) != 1 || rules[0].Prefix != "rm -rf" {
		t.Fatalf("rules: %+v", rules)
	}
	// the session is used up
	if _, raw := e.do(t, "GET", "/api/setup", nil); strings.Contains(string(raw), sess.ID) {
		t.Fatalf("the session should be gone from the list: %s", raw)
	}
}

// a role mapped to an agent id is invalid on a new project (it has no agents yet): 400 and nothing created
func TestSetupFromPackageInvalidChoice(t *testing.T) {
	e := withSetup(t)
	dir := t.TempDir()
	_, sess := startFromPackage(t, e, dir)
	before := len(e.projects(t))
	choices := map[string]any{"team": true, "roles": map[string]int64{"review": 5}}
	code, raw := e.do(t, "POST", "/api/projects/setup",
		map[string]any{"setupId": sess.ID, "workdir": dir, "proposal": sess.Proposal, "choices": choices})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "review") {
		t.Fatalf("invalid choice: %d %s", code, raw)
	}
	// choices without a package session: refused, not created without the workflow
	code, raw = e.do(t, "POST", "/api/projects/setup",
		map[string]any{"setupId": "gone", "workdir": dir, "proposal": sess.Proposal, "choices": map[string]any{"team": true}})
	if code != http.StatusBadRequest {
		t.Fatalf("choices without a session: %d %s", code, raw)
	}
	if len(e.projects(t)) != before {
		t.Fatal("nothing should have been created")
	}
}

// the wizard's workflow section: the preview of a package for the new project, planned on the page's team
func TestPackagePreviewNewProject(t *testing.T) {
	e := withSetup(t)
	pkg, sess := startFromPackage(t, e, t.TempDir())
	type answer struct {
		Preview pkgs.Preview
		Choices pkgs.Choices
	}
	url := fmt.Sprintf("/api/packages/%d/preview", pkg.ID)
	preview := func(body map[string]any) answer {
		t.Helper()
		code, raw := e.do(t, "POST", url, body)
		if code != http.StatusOK {
			t.Fatalf("preview: %d %s", code, raw)
		}
		var a answer
		json.Unmarshal(raw, &a)
		return a
	}
	a := preview(map[string]any{"newProject": true, "agents": sess.Proposal.Agents})
	// the brief is never added: the wizard's Goal / Shared context already hold it
	if !a.Choices.Team || a.Choices.Brief || a.Choices.Roles["review"] != 0 || a.Choices.Under != nil {
		t.Fatalf("default choices: %+v", a.Choices)
	}
	if len(a.Preview.Stages) != 1 || a.Preview.Stages[0].Skip != "" || len(a.Preview.Roles) != 1 || a.Preview.Roles[0].Bound != "Bob" {
		t.Fatalf("preview: %+v", a.Preview)
	}
	// Bob renamed in the wizard: the role bound to him is unmapped and its stage skipped
	agents := slices.Clone(sess.Proposal.Agents)
	agents[1].Name = "Bobby"
	a = preview(map[string]any{"newProject": true, "agents": agents,
		"choices": map[string]any{"team": false, "under": 3, "roles": map[string]int64{"review": 0}}})
	if len(a.Preview.Stages) != 1 || a.Preview.Stages[0].Skip != "role review not mapped" {
		t.Fatalf("renamed: %+v", a.Preview.Stages)
	}
	// the team always comes with a new project, as roots, whatever the choices say
	if !a.Choices.Team || a.Choices.Under != nil || len(a.Preview.Agents) != 2 {
		t.Fatalf("forced team: %+v %+v", a.Choices, a.Preview.Agents)
	}
	// the role mapped to another agent of the wizard's team, by name
	a = preview(map[string]any{"newProject": true, "agents": agents,
		"choices": map[string]any{"roles": map[string]int64{"review": 0}, "roleAgents": map[string]string{"review": "Ana"}}})
	if a.Preview.Stages[0].Skip != "" || a.Preview.Stages[0].Detail != "check · Ana" {
		t.Fatalf("role on Ana: %+v", a.Preview.Stages)
	}
	// a new project without its team is refused (the wizard always sends it), and so is one over the limit
	if code, raw := e.do(t, "POST", url, map[string]any{"newProject": true}); code != http.StatusBadRequest {
		t.Fatalf("no agents: %d %s", code, raw)
	}
	many := make([]wizard.ProposedAgent, pkgs.MaxAgents+1)
	for i := range many {
		many[i] = wizard.ProposedAgent{Name: fmt.Sprintf("A%d", i)}
	}
	if code, raw := e.do(t, "POST", url, map[string]any{"newProject": true, "agents": many}); code != http.StatusBadRequest {
		t.Fatalf("too many agents: %d %s", code, raw)
	}
}

// create from a package without choices: an emptied goal is not filled again from the package's brief
func TestSetupFromPackageKeepsEmptiedBrief(t *testing.T) {
	e := withSetup(t)
	dir := t.TempDir()
	_, sess := startFromPackage(t, e, dir)
	prop := *sess.Proposal
	prop.Goal = ""
	code, raw := e.do(t, "POST", "/api/projects/setup", map[string]any{"setupId": sess.ID, "workdir": dir, "proposal": prop})
	var p store.Project
	json.Unmarshal(raw, &p)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}
	got, _ := e.st.GetProject(p.ID)
	if got.Goal != "" || got.Context != "Every change is reviewed." {
		t.Fatalf("brief: goal %q context %q", got.Goal, got.Context)
	}
}
