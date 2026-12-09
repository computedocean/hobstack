package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/pkgs"
	"hobstack/internal/skillsrc"
	"hobstack/internal/store"
)

const (
	pkgSHA  = "abc1234abc1234abc1234abc1234abc1234abc12"
	pkgSHA2 = "def5678def5678def5678def5678def5678def56"
	pkgSHA3 = "0123456789abcdef0123456789abcdef01234567" // version 1.0.0 again, other content
)

// pkgManifest: a team of two (Ana with shell, Bob under her), a "review" role matched by "review", one stage,
// one rule and one memory key.
const pkgManifest = `{
  "schema": 1, "name": "Review crew", "version": "1.0.0", "description": "Two agents and a review stage",
  "roles": [ { "id": "review", "title": "Reviewer", "match": ["review"] } ],
  "team": { "agents": [
    { "name": "Ana", "role": "Tech lead", "tools": ["write", "shell", "web"], "instructions": "Split the work." },
    { "name": "Bob", "role": "Backend dev", "reportsTo": "Ana", "tools": ["write"] }
  ] },
  "workflow": {
    "stages": [ { "name": "Review", "kind": "check", "roles": ["review"] } ],
    "commandRules": [ { "prefix": "rm -rf", "mode": "block" } ],
    "memory": [ { "key": "conventions.api", "summary": "REST" } ]
  }
}`

// pkgManifest2 is the next version: Bob is gone, Cara is new, the stage changed kind.
const pkgManifest2 = `{
  "schema": 1, "name": "Review crew", "version": "1.1.0",
  "roles": [ { "id": "review", "title": "Reviewer", "match": ["review"] } ],
  "team": { "agents": [
    { "name": "Ana", "role": "Tech lead", "tools": ["write", "shell", "web"], "instructions": "Split the work." },
    { "name": "Cara", "role": "Frontend dev", "reportsTo": "Ana", "tools": ["write"] }
  ] },
  "workflow": {
    "stages": [ { "name": "Review", "kind": "work", "roles": ["review"] } ],
    "commandRules": [ { "prefix": "rm -rf", "mode": "block" } ],
    "memory": [ { "key": "conventions.api", "summary": "REST" } ]
  }
}`

// withPackages turns on the package routes with a fake GitHub (o/r, folder "pkg") and a fake gallery index.
func (e *env) withPackages(t *testing.T) string {
	t.Helper()
	files := map[string]string{
		pkgSHA + "/pkg/hobstack.json":  pkgManifest,
		pkgSHA + "/pkg/README.md":      "# Review crew",
		pkgSHA + "/pkg/screenshot.png": "PNGDATA",
		pkgSHA2 + "/pkg/hobstack.json": pkgManifest2,
		pkgSHA3 + "/pkg/hobstack.json": strings.Replace(pkgManifest, "Two agents and a review stage", "Same version, new commit", 1),
	}
	index := `{"schema":1,"packages":[{"repo":"o/r","path":"pkg","name":"Review crew","version":"1.0.0","commit":"` +
		pkgSHA + `","kinds":["team","workflow"],"agents":2,"roles":1}]}`
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gallery/index.json":
			w.Write([]byte(index))
		case r.URL.Path == "/api/repos/o/r/commits" && r.URL.Query().Get("path") == "pkg":
			w.Write([]byte(`[{"sha":"` + pkgSHA + `"}]`))
		case strings.HasPrefix(r.URL.Path, "/raw/o/r/"):
			if body, ok := files[strings.TrimPrefix(r.URL.Path, "/raw/o/r/")]; ok {
				w.Write([]byte(body))
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	remote := skillsrc.NewRemote()
	remote.APIURL = gh.URL + "/api"
	remote.RawURL = gh.URL + "/raw"
	data := t.TempDir()
	e.srv.SetPackages(data, &pkgs.Fetcher{Remote: remote})
	e.srv.gallery.URL = gh.URL + "/gallery/index.json"
	return data
}

// installPkg installs o/r/pkg through the API and returns the row.
func (e *env) installPkg(t *testing.T) store.Package {
	t.Helper()
	code, raw := e.do(t, "POST", "/api/packages", map[string]string{"url": "https://github.com/o/r/tree/main/pkg"})
	if code != http.StatusCreated {
		t.Fatalf("install: %d %s", code, raw)
	}
	var out struct{ Package store.Package }
	json.Unmarshal(raw, &out)
	return out.Package
}

type previewOut struct {
	Preview     pkgs.Preview `json:"preview"`
	Choices     pkgs.Choices `json:"choices"`
	PreviewHash string       `json:"previewHash"`
	Error       string       `json:"error"`
}

func (e *env) previewPkg(t *testing.T, pkgID, projectID int64, choices *pkgs.Choices) previewOut {
	t.Helper()
	body := map[string]any{"projectId": projectID}
	if choices != nil {
		body["choices"] = choices
	}
	code, raw := e.do(t, "POST", "/api/packages/"+itoa(pkgID)+"/preview", body)
	if code != http.StatusOK {
		t.Fatalf("preview: %d %s", code, raw)
	}
	var out previewOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPackageInstallFromURL(t *testing.T) {
	e := setup(t)
	data := e.withPackages(t)
	p := e.installPkg(t)
	if p.ID == 0 || p.Source != "github" || p.Repo != "o/r" || p.Path != "pkg" || p.Ref != pkgSHA ||
		p.Version != "1.0.0" || p.Name != "Review crew" {
		t.Fatalf("package = %+v", p)
	}
	dir := filepath.Join(data, "packages", itoa(p.ID))
	for _, f := range []string{"hobstack.json", "README.md", "screenshot.png"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not installed: %v", f, err)
		}
	}
	// the same version again: the existing row, nothing new
	code, raw := e.do(t, "POST", "/api/packages", map[string]string{"url": "o/r/pkg"})
	if code != http.StatusOK || !strings.Contains(string(raw), `"id":`+itoa(p.ID)) {
		t.Fatalf("install again: %d %s", code, raw)
	}
	list, _ := e.st.ListPackages()
	if len(list) != 1 {
		t.Fatalf("packages = %d", len(list))
	}

	code, raw = e.do(t, "GET", "/api/packages/"+itoa(p.ID), nil)
	if code != http.StatusOK || !strings.Contains(string(raw), "# Review crew") {
		t.Fatalf("get: %d %s", code, raw)
	}

	code, _ = e.do(t, "DELETE", "/api/packages/"+itoa(p.ID), nil)
	if code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the files stay after delete: %v", err)
	}
	if code, _ := e.do(t, "GET", "/api/packages/"+itoa(p.ID), nil); code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", code)
	}
}

func TestPackageInstallFromFolder(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "hobstack.json"), []byte(pkgManifest), 0o644)
	code, raw := e.do(t, "POST", "/api/packages", map[string]string{"folder": src})
	if code != http.StatusCreated {
		t.Fatalf("import: %d %s", code, raw)
	}
	var out struct{ Package store.Package }
	json.Unmarshal(raw, &out)
	if out.Package.Source != "local" || out.Package.Ref == "" || out.Package.Name != "Review crew" {
		t.Fatalf("package = %+v", out.Package)
	}
}

// A local folder imported again with the same version but other content updates the same row and files.
func TestPackageReimportFolderSameVersion(t *testing.T) {
	e := setup(t)
	data := e.withPackages(t)
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "hobstack.json"), []byte(pkgManifest), 0o644)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Old readme"), 0o644)
	code, raw := e.do(t, "POST", "/api/packages", map[string]string{"folder": src})
	if code != http.StatusCreated {
		t.Fatalf("import: %d %s", code, raw)
	}
	var first struct{ Package store.Package }
	json.Unmarshal(raw, &first)

	edited := strings.Replace(pkgManifest, "Two agents and a review stage", "Edited description", 1)
	os.WriteFile(filepath.Join(src, "hobstack.json"), []byte(edited), 0o644)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# New readme"), 0o644)
	code, raw = e.do(t, "POST", "/api/packages", map[string]string{"folder": src})
	var second struct{ Package store.Package }
	json.Unmarshal(raw, &second)
	if code != http.StatusOK || second.Package.ID != first.Package.ID || second.Package.Ref == first.Package.Ref ||
		second.Package.Description != "Edited description" {
		t.Fatalf("import again: %d %s", code, raw)
	}
	code, raw = e.do(t, "GET", "/api/packages/"+itoa(first.Package.ID), nil)
	if code != http.StatusOK || !strings.Contains(string(raw), "Edited description") || !strings.Contains(string(raw), "# New readme") {
		t.Fatalf("get: %d %s", code, raw)
	}
	dir := filepath.Join(data, "packages", itoa(first.Package.ID))
	if b, _ := os.ReadFile(filepath.Join(dir, "hobstack.json")); !strings.Contains(string(b), "Edited description") {
		t.Fatalf("manifest file not replaced: %s", b)
	}
	// only the README changed: still updated (the ref covers all the package files)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Third readme"), 0o644)
	e.do(t, "POST", "/api/packages", map[string]string{"folder": src})
	if b, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(b) != "# Third readme" {
		t.Fatalf("readme not replaced: %s", b)
	}
	if list, _ := e.st.ListPackages(); len(list) != 1 {
		t.Fatalf("packages = %d", len(list))
	}
	// nothing left in the packages folder but the package and the cache
	entries, _ := os.ReadDir(filepath.Join(data, "packages"))
	for _, en := range entries {
		if en.Name() != "cache" && en.Name() != itoa(first.Package.ID) {
			t.Errorf("left behind: %s", en.Name())
		}
	}
}

// A new commit on GitHub under the same version replaces the installed content (same id).
func TestPackageReinstallGitHubSameVersion(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	code, raw := e.do(t, "POST", "/api/packages", map[string]string{"repo": "o/r", "path": "pkg", "commit": pkgSHA3})
	var out struct{ Package store.Package }
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.Package.ID != p.ID || out.Package.Ref != pkgSHA3 || out.Package.Description != "Same version, new commit" {
		t.Fatalf("install again: %d %s", code, raw)
	}
	_, raw = e.do(t, "GET", "/api/packages/"+itoa(p.ID), nil)
	if !strings.Contains(string(raw), "Same version, new commit") || strings.Contains(string(raw), "# Review crew") {
		t.Fatalf("get: %s", raw)
	}
}

func TestPackageInstallRefused(t *testing.T) {
	e := setup(t)
	data := e.withPackages(t)
	for _, body := range []map[string]string{
		{"url": "owner/repo/../x"},
		{"url": "https://gitlab.com/a/b"},
		{"folder": "relative/dir"},
		{},
	} {
		if code, raw := e.do(t, "POST", "/api/packages", body); code != http.StatusBadRequest {
			t.Errorf("%v: %d %s", body, code, raw)
		}
	}
	if list, _ := e.st.ListPackages(); len(list) != 0 {
		t.Fatalf("packages = %d", len(list))
	}
	entries, _ := os.ReadDir(filepath.Join(data, "packages"))
	for _, en := range entries {
		if en.Name() != "cache" {
			t.Errorf("left behind: %s", en.Name())
		}
	}
}

func TestPackagePostNeedsJSON(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/packages", bytes.NewReader([]byte(`{"url":"o/r/pkg"}`)))
	req.Header.Set("Content-Type", "text/plain")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d", res.StatusCode)
	}
}

func TestGalleryPackageRoutes(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	code, raw := e.do(t, "GET", "/api/gallery", nil)
	if code != http.StatusOK {
		t.Fatalf("gallery: %d %s", code, raw)
	}
	var g struct {
		Index     pkgs.Index         `json:"index"`
		Status    pkgs.GalleryStatus `json:"status"`
		Installed []map[string]any   `json:"installed"`
	}
	json.Unmarshal(raw, &g)
	if len(g.Index.Packages) != 1 || g.Index.Packages[0].Name != "Review crew" || g.Installed == nil || len(g.Installed) != 0 {
		t.Fatalf("gallery = %s", raw)
	}

	q := "?repo=o/r&path=pkg&commit=" + pkgSHA
	code, raw = e.do(t, "GET", "/api/gallery/package"+q, nil)
	if code != http.StatusOK {
		t.Fatalf("gallery package: %d %s", code, raw)
	}
	var gp struct {
		Manifest      pkgs.Manifest `json:"manifest"`
		Readme        string        `json:"readme"`
		ScreenshotURL string        `json:"screenshotUrl"`
		Kinds         []string      `json:"kinds"`
		Source        struct{ Repo, Path, Commit string }
		InstalledID   int64 `json:"installedId"`
	}
	json.Unmarshal(raw, &gp)
	if gp.Manifest.Name != "Review crew" || gp.Readme != "# Review crew" || gp.ScreenshotURL == "" ||
		len(gp.Kinds) != 2 || gp.Source.Commit != pkgSHA || gp.InstalledID != 0 {
		t.Fatalf("gallery package = %s", raw)
	}

	res, err := http.Get(e.ts.URL + gp.ScreenshotURL)
	if err != nil {
		t.Fatal(err)
	}
	var shot bytes.Buffer
	shot.ReadFrom(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || shot.String() != "PNGDATA" || res.Header.Get("Content-Security-Policy") != "sandbox" ||
		res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("screenshot: %d %q %v", res.StatusCode, shot.String(), res.Header)
	}

	// a bad commit is refused before anything is fetched
	if code, _ := e.do(t, "GET", "/api/gallery/package?repo=o/r&path=pkg&commit=../x", nil); code != http.StatusBadRequest {
		t.Fatalf("bad commit: %d", code)
	}

	// once installed, the gallery and the package page know it
	p := e.installPkg(t)
	_, raw = e.do(t, "GET", "/api/gallery/package"+q, nil)
	json.Unmarshal(raw, &gp)
	if gp.InstalledID != p.ID {
		t.Fatalf("installedId = %d, want %d", gp.InstalledID, p.ID)
	}
	_, raw = e.do(t, "GET", "/api/gallery", nil)
	json.Unmarshal(raw, &g)
	if len(g.Installed) != 1 || g.Installed[0]["repo"] != "o/r" || g.Installed[0]["uses"] != float64(0) {
		t.Fatalf("installed = %v", g.Installed)
	}
}

func TestPackagePreviewFlags(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj := e.createProject(t, t.TempDir())
	rita := e.addWorker(t, proj.ID, "Rita Reviewer")

	out := e.previewPkg(t, p.ID, proj.ID, nil)
	if out.Preview.Flags < 1 || len(out.Preview.Agents) != 2 || len(out.Preview.Agents[0].FlaggedTools) != 1 {
		t.Fatalf("preview = %+v", out.Preview)
	}
	if !out.Choices.Team || out.Choices.Roles["review"] != rita.ID || out.PreviewHash == "" {
		t.Fatalf("choices = %+v, hash %q", out.Choices, out.PreviewHash)
	}
	// the user's choices are planned as posted
	c := out.Choices
	c.SkipStages = []int{0}
	again := e.previewPkg(t, p.ID, proj.ID, &c)
	if again.Preview.Stages[0].Skip == "" || again.PreviewHash == out.PreviewHash {
		t.Fatalf("skipped stage: %+v", again.Preview.Stages)
	}
	if code, _ := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/preview", map[string]any{"projectId": 9999}); code != http.StatusNotFound {
		t.Fatalf("missing project: %d", code)
	}
}

func TestPackageApply(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj := e.createProject(t, t.TempDir())
	rita := e.addWorker(t, proj.ID, "Rita Reviewer")
	before, _ := e.st.ListAgents(proj.ID)

	out := e.previewPkg(t, p.ID, proj.ID, nil)
	code, raw := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": out.Choices, "previewHash": out.PreviewHash})
	if code != http.StatusCreated {
		t.Fatalf("apply: %d %s", code, raw)
	}
	var res struct{ Agents []store.Agent }
	json.Unmarshal(raw, &res)
	if len(res.Agents) != 2 || res.Agents[0].Name != "Ana" {
		t.Fatalf("agents = %+v", res.Agents)
	}
	after, _ := e.st.ListAgents(proj.ID)
	if len(after) != len(before)+2 {
		t.Fatalf("agents %d -> %d", len(before), len(after))
	}
	stages, _ := e.st.ListStages(proj.ID)
	if len(stages) != 1 || stages[0].Name != "Review" || len(stages[0].AgentIDs) != 1 || stages[0].AgentIDs[0] != rita.ID {
		t.Fatalf("stages = %+v", stages)
	}
	pps, _ := e.st.ProjectPackages(proj.ID)
	if len(pps) != 1 || pps[0].PackageID != p.ID || pps[0].Version != "1.0.0" {
		t.Fatalf("project packages = %+v", pps)
	}
	if mem, _ := e.st.ListMemory(proj.ID, false); len(mem) != 1 {
		t.Fatalf("memory = %+v", mem)
	}

	code, raw = e.do(t, "GET", "/api/projects/"+itoa(proj.ID)+"/packages", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"name":"Review crew"`) ||
		!strings.Contains(string(raw), `"packageId":`+itoa(p.ID)) || !strings.Contains(string(raw), `"changes":null`) {
		t.Fatalf("project packages: %d %s", code, raw)
	}
	// the gallery counts the use
	_, raw = e.do(t, "GET", "/api/gallery", nil)
	if !strings.Contains(string(raw), `"uses":1`) {
		t.Fatalf("gallery installed = %s", raw)
	}
}

// On a project with two folders, the team goes into the folder the user picked; an unknown folder is a 409.
func TestPackageApplyFolder(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj, _, _ := twoFolders(t, e)
	web := proj.Folders[1]

	c := e.previewPkg(t, p.ID, proj.ID, nil).Choices
	c.Folder = 99999
	code, raw := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/preview", map[string]any{"projectId": proj.ID, "choices": c})
	var bad previewOut
	json.Unmarshal(raw, &bad)
	code, raw = e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": c, "previewHash": bad.PreviewHash})
	var conflict previewOut
	json.Unmarshal(raw, &conflict)
	if code != http.StatusConflict || conflict.Choices.Folder != 0 {
		t.Fatalf("unknown folder: %d %s", code, raw)
	}

	c.Folder = web.ID
	out := e.previewPkg(t, p.ID, proj.ID, &c)
	if out.Preview.Folder != "web" {
		t.Fatalf("preview folder = %q", out.Preview.Folder)
	}
	code, raw = e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": out.Choices, "previewHash": out.PreviewHash})
	if code != http.StatusCreated {
		t.Fatalf("apply: %d %s", code, raw)
	}
	var res struct{ Agents []store.Agent }
	json.Unmarshal(raw, &res)
	if len(res.Agents) != 2 {
		t.Fatalf("agents = %+v", res.Agents)
	}
	for _, a := range res.Agents {
		got, _ := e.st.GetAgent(a.ID)
		if got.FolderID == nil || *got.FolderID != web.ID {
			t.Fatalf("%s folder_id = %v, want %d", got.Name, got.FolderID, web.ID)
		}
	}
}

// TestApplyStaleChoicesConflict: the "under" agent is deleted between the preview and the apply. The apply
// re-plans, answers 409 with a fresh preview and default choices, and writes nothing.
func TestApplyStaleChoicesConflict(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj := e.createProject(t, t.TempDir())
	e.addWorker(t, proj.ID, "Rita Reviewer")
	mentor := e.addWorker(t, proj.ID, "Mentor")

	first := e.previewPkg(t, p.ID, proj.ID, nil)
	c := first.Choices
	c.Under = &mentor.ID
	out := e.previewPkg(t, p.ID, proj.ID, &c)

	if code, raw := e.do(t, "DELETE", "/api/agents/"+itoa(mentor.ID), nil); code != http.StatusNoContent {
		t.Fatalf("delete mentor: %d %s", code, raw)
	}
	before, _ := e.st.ListAgents(proj.ID)

	code, raw := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": out.Choices, "previewHash": out.PreviewHash})
	if code != http.StatusConflict {
		t.Fatalf("apply: %d %s", code, raw)
	}
	var conflict previewOut
	json.Unmarshal(raw, &conflict)
	if conflict.Error == "" || len(conflict.Preview.Agents) != 2 || conflict.Choices.Under != nil || conflict.PreviewHash == "" {
		t.Fatalf("conflict = %s", raw)
	}

	after, _ := e.st.ListAgents(proj.ID)
	stages, _ := e.st.ListStages(proj.ID)
	pps, _ := e.st.ProjectPackages(proj.ID)
	mem, _ := e.st.ListMemory(proj.ID, false)
	if len(after) != len(before) || len(stages) != 0 || len(pps) != 0 || len(mem) != 0 {
		t.Fatalf("written: agents %d->%d, stages %d, records %d, memory %d", len(before), len(after), len(stages), len(pps), len(mem))
	}

	// the fresh preview and choices apply
	code, raw = e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": conflict.Choices, "previewHash": conflict.PreviewHash})
	if code != http.StatusCreated {
		t.Fatalf("apply after conflict: %d %s", code, raw)
	}
}

// A stage with the package's stage name appears after the preview: the hash no longer matches.
func TestApplyChangedProjectConflict(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj := e.createProject(t, t.TempDir())
	e.addWorker(t, proj.ID, "Rita Reviewer")
	out := e.previewPkg(t, p.ID, proj.ID, nil)

	if code, raw := e.do(t, "PUT", "/api/projects/"+itoa(proj.ID)+"/stages",
		map[string]any{"stages": []map[string]any{{"name": "review", "kind": "work"}}}); code != http.StatusOK {
		t.Fatalf("stages: %d %s", code, raw)
	}
	code, raw := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": out.Choices, "previewHash": out.PreviewHash})
	if code != http.StatusConflict {
		t.Fatalf("apply: %d %s", code, raw)
	}
	var conflict previewOut
	json.Unmarshal(raw, &conflict)
	if conflict.Preview.Stages[0].Skip == "" || conflict.Choices.Roles["review"] == 0 {
		t.Fatalf("conflict = %s", raw)
	}
	if pps, _ := e.st.ProjectPackages(proj.ID); len(pps) != 0 {
		t.Fatalf("records = %d", len(pps))
	}
}

func TestProjectPackagesChanges(t *testing.T) {
	e := setup(t)
	e.withPackages(t)
	p := e.installPkg(t)
	proj := e.createProject(t, t.TempDir())
	out := e.previewPkg(t, p.ID, proj.ID, nil)
	if code, raw := e.do(t, "POST", "/api/packages/"+itoa(p.ID)+"/apply",
		map[string]any{"projectId": proj.ID, "choices": out.Choices, "previewHash": out.PreviewHash}); code != http.StatusCreated {
		t.Fatalf("apply: %d %s", code, raw)
	}
	if err := e.st.SetPackageLatest(p.ID, pkgSHA2, "1.1.0", p.FetchedAt.UTC()); err != nil {
		t.Fatal(err)
	}

	type row struct {
		Name          string `json:"name"`
		Version       string `json:"version"`
		LatestVersion string `json:"latestVersion"`
		Changes       *struct {
			Added, Removed, Changed []string
		} `json:"changes"`
	}
	get := func() row {
		code, raw := e.do(t, "GET", "/api/projects/"+itoa(proj.ID)+"/packages", nil)
		var rows []row
		json.Unmarshal(raw, &rows)
		if code != http.StatusOK || len(rows) != 1 {
			t.Fatalf("project packages: %d %s", code, raw)
		}
		return rows[0]
	}
	// the latest manifest is not on disk yet: no changes
	if r := get(); r.LatestVersion != "1.1.0" || r.Changes != nil {
		t.Fatalf("before the cache: %+v", r)
	}
	// browsing the new version puts it in the cache
	if code, raw := e.do(t, "GET", "/api/gallery/package?repo=o/r&path=pkg&commit="+pkgSHA2, nil); code != http.StatusOK {
		t.Fatalf("gallery package: %d %s", code, raw)
	}
	r := get()
	if r.Changes == nil || strings.Join(r.Changes.Added, ",") != "Agent Cara" ||
		strings.Join(r.Changes.Removed, ",") != "Agent Bob" || strings.Join(r.Changes.Changed, ",") != "Stage Review" {
		t.Fatalf("changes = %+v", r.Changes)
	}
	// the package removed from "Your packages": the project keeps its origin, no longer installed
	if code, raw := e.do(t, "DELETE", "/api/packages/"+itoa(p.ID), nil); code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", code, raw)
	}
	code, raw := e.do(t, "GET", "/api/projects/"+itoa(proj.ID)+"/packages", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"installed":false`) || !strings.Contains(string(raw), `"name":"Review crew"`) {
		t.Fatalf("after remove: %d %s", code, raw)
	}
}
