package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hobstack/internal/skillsrc"
)

const (
	modSHA1 = "5555555eeee" // the last commit on mods/hello at install
	modSHA2 = "6666666ffff" // a newer commit on mods/hello
)

func helloManifestV(v string) string {
	return `{"schema":1,"name":"Hello","slug":"hello","version":"` + v + `"}`
}

type modGHEnv struct {
	*env
	gh   *fakeGitHub
	now  time.Time
	nowM sync.Mutex
}

func (e *modGHEnv) advance(d time.Duration) {
	e.nowM.Lock()
	e.now = e.now.Add(d)
	e.nowM.Unlock()
}

// setupModGitHub: the mods test server wired to the fake GitHub, with a mod in o/mods at mods/hello.
func setupModGitHub(t *testing.T) *modGHEnv {
	t.Helper()
	e := &modGHEnv{env: modsEnv(t), now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	e.gh = &fakeGitHub{
		head:    map[string]string{"o/mods": modSHA2},
		pathSHA: map[string]string{"o/mods:mods/hello": modSHA1},
		archives: map[string]map[string]string{
			"o/mods@" + modSHA1: {
				"README.md":            "repo",
				"mods/hello/mod.json":  helloManifestV("1.0.0"),
				"mods/hello/main.js":   "export function activate() {}",
				"mods/other/readme.md": "not a mod",
			},
			"o/mods@" + modSHA2: {
				"mods/hello/mod.json": helloManifestV("1.1.0"),
				"mods/hello/main.js":  "export function activate() { /* v2 */ }",
			},
		},
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// raw files (the update check reads only mod.json): /raw/<owner>/<repo>/<sha>/<path>
		if rest, ok := strings.CutPrefix(r.URL.Path, "/raw/o/mods/"); ok {
			sha, p, _ := strings.Cut(rest, "/")
			e.gh.mu.Lock()
			body, found := e.gh.archives["o/mods@"+sha][p]
			e.gh.mu.Unlock()
			if !found {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(body))
			return
		}
		e.gh.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	r := skillsrc.NewRemote()
	r.SkillsURL, r.APIURL, r.CodeloadURL, r.RawURL = ts.URL+"/sk", ts.URL+"/api", ts.URL+"/cl", ts.URL+"/raw"
	e.srv.skills = r
	e.srv.now = func() time.Time {
		e.nowM.Lock()
		defer e.nowM.Unlock()
		return e.now
	}
	return e
}

func (e *modGHEnv) stageURL(t *testing.T, url string) (int, stagedView, string) {
	t.Helper()
	code, raw := e.do(t, "POST", "/api/mods", map[string]string{"url": url})
	var v stagedView
	json.Unmarshal(raw, &v)
	return code, v, string(raw)
}

func (e *modGHEnv) installFromGitHub(t *testing.T) {
	t.Helper()
	code, staged, raw := e.stageURL(t, "https://github.com/o/mods/tree/main/mods/hello")
	if code != http.StatusOK {
		t.Fatalf("stage: %d %s", code, raw)
	}
	if code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token}); code != http.StatusOK {
		t.Fatalf("install: %d %s", code, raw)
	}
}

func TestModFromGitHubPinned(t *testing.T) {
	e := setupModGitHub(t)
	code, staged, raw := e.stageURL(t, "o/mods/mods/hello")
	if code != http.StatusOK {
		t.Fatalf("stage: %d %s", code, raw)
	}
	if staged.Source != "github" || staged.Manifest == nil || staged.Manifest.Slug != "hello" || len(staged.Files) != 2 {
		t.Fatalf("staged %+v", staged)
	}
	// the install screen shows where it comes from: repo, folder and the pinned commit
	if staged.Repo != "o/mods" || staged.Path != "mods/hello" || staged.Ref != modSHA1 {
		t.Fatalf("staged source %q %q %q", staged.Repo, staged.Path, staged.Ref)
	}
	if code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token}); code != http.StatusOK {
		t.Fatalf("install: %d %s", code, raw)
	}
	row, err := e.st.GetMod("hello")
	if err != nil {
		t.Fatal(err)
	}
	// the ref is the folder's commit, not the repo's HEAD
	if row.Source != "github" || row.Repo != "o/mods" || row.Path != "mods/hello" || row.Ref != modSHA1 {
		t.Fatalf("row %+v", row)
	}

	// a folder without mod.json, and a bad source
	e.gh.set(func(f *fakeGitHub) { f.pathSHA["o/mods:mods/other"] = modSHA1 })
	if code, _, _ := e.stageURL(t, "o/mods/mods/other"); code != http.StatusNotFound {
		t.Fatalf("no mod.json: %d", code)
	}
	if code, _, _ := e.stageURL(t, "https://example.com/o/mods"); code != http.StatusBadRequest {
		t.Fatalf("bad source: %d", code)
	}
}

func TestModUpdateAvailable(t *testing.T) {
	e := setupModGitHub(t)
	e.installFromGitHub(t)
	// nothing new yet
	code, raw := e.do(t, "POST", "/api/mods/hello/update/check", nil)
	var v modView
	json.Unmarshal(raw, &v)
	if code != http.StatusOK || v.LatestVersion != "" {
		t.Fatalf("no update: %d %s", code, raw)
	}

	// a new commit on the folder
	e.gh.set(func(f *fakeGitHub) { f.pathSHA["o/mods:mods/hello"] = modSHA2 })
	code, raw = e.do(t, "POST", "/api/mods/hello/update/check", nil)
	json.Unmarshal(raw, &v)
	if code != http.StatusOK || v.LatestVersion != "1.1.0" {
		t.Fatalf("update: %d %s", code, raw)
	}

	// prepare: the staged new version with what it replaces and the diff
	code, raw = e.do(t, "POST", "/api/mods/hello/update/prepare", nil)
	var sv stagedView
	json.Unmarshal(raw, &sv)
	if code != http.StatusOK || sv.Replaces == nil || len(sv.Diff) == 0 || sv.Manifest.Version != "1.1.0" {
		t.Fatalf("prepare: %d %s", code, raw)
	}
	if code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": sv.Token}); code != http.StatusOK {
		t.Fatalf("install update: %d %s", code, raw)
	}
	row, _ := e.st.GetMod("hello")
	if row.Ref != modSHA2 || row.Version != "1.1.0" {
		t.Fatalf("row after update %+v", row)
	}

	// a mod that did not come from GitHub has no update source
	e.installMod(t, map[string]string{"z/mod.json": `{"schema":1,"name":"Z","slug":"zed","version":"1.0.0"}`, "z/main.js": ""})
	if code, _ := e.do(t, "POST", "/api/mods/zed/update/check", nil); code != http.StatusBadRequest {
		t.Fatalf("zip mod check: %d", code)
	}
}

func TestCheckModUpdates(t *testing.T) {
	e := setupModGitHub(t)
	e.installFromGitHub(t)
	e.gh.set(func(f *fakeGitHub) { f.pathSHA["o/mods:mods/hello"] = modSHA2 })
	ctx := context.Background()

	e.srv.CheckModUpdates(ctx)
	row, _ := e.st.GetMod("hello")
	if row.Latest != modSHA2 || row.LatestVersion != "1.1.0" || row.CheckedAt == nil {
		t.Fatalf("after check %+v", row)
	}

	// checked again only after 24 h
	calls := func() int { e.gh.mu.Lock(); defer e.gh.mu.Unlock(); return e.gh.apiCalls }
	n := calls()
	e.advance(time.Hour)
	e.srv.CheckModUpdates(ctx)
	if calls() != n {
		t.Fatal("checked again within 24 h")
	}
	e.advance(24 * time.Hour)
	e.srv.CheckModUpdates(ctx)
	if calls() == n {
		t.Fatal("not checked after 24 h")
	}

	// the GitHub limit stops quietly and keeps what was known
	e.gh.set(func(f *fakeGitHub) { f.limited = true })
	e.advance(25 * time.Hour)
	e.srv.CheckModUpdates(ctx)
	row, _ = e.st.GetMod("hello")
	if row.Latest != modSHA2 {
		t.Fatalf("limit lost the known update: %+v", row)
	}
}
