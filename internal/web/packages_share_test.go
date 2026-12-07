package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/pkgs"
)

type shareOut struct {
	Picks    pkgs.SharePicks `json:"picks"`
	Manifest *pkgs.Manifest  `json:"manifest"`
	Readme   string          `json:"readme"`
	Warnings []pkgs.Warning  `json:"warnings"`
	Dir      string          `json:"dir"`
}

func TestShareDraftPreviewAndSave(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	e.srv.home = func() (string, error) { return home, nil }
	fo := &fakeOpener{}
	e.srv.opener = fo
	p := e.createProject(t, t.TempDir())
	base := "/api/projects/" + itoa(p.ID) + "/share"

	code, raw := e.do(t, "GET", base, nil)
	if code != http.StatusOK {
		t.Fatalf("draft: %d %s", code, raw)
	}
	var d shareOut
	json.Unmarshal(raw, &d)
	if d.Picks.Version != "1.0.0" || d.Picks.Name != "ApiUnit" || d.Manifest == nil || d.Manifest.Team == nil || d.Readme == "" {
		t.Fatalf("draft: %s", raw)
	}
	if !strings.Contains(string(raw), `"gh"`) {
		t.Fatalf("no gh status: %s", raw)
	}

	// preview with edited picks; an invalid name is an error the UI can show
	d.Picks.Name = "My crew"
	code, raw = e.do(t, "POST", base+"/preview", map[string]any{"picks": d.Picks})
	var pv shareOut
	json.Unmarshal(raw, &pv)
	if code != http.StatusOK || pv.Manifest.Name != "My crew" {
		t.Fatalf("preview: %d %s", code, raw)
	}
	d.Picks.Name = ""
	if code, _ = e.do(t, "POST", base+"/preview", map[string]any{"picks": d.Picks}); code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name: %d", code)
	}
	d.Picks.Name = "My crew"

	// save to the default folder ~/HobStack/packages/my-crew, then reveal it
	code, raw = e.do(t, "POST", base+"/save", map[string]any{"picks": d.Picks, "readme": "# edited readme"})
	var sv shareOut
	json.Unmarshal(raw, &sv)
	want := filepath.Join(home, "HobStack", "packages", "my-crew")
	if code != http.StatusOK || sv.Dir != want {
		t.Fatalf("save: %d %s", code, raw)
	}
	if b, _ := os.ReadFile(filepath.Join(want, "README.md")); string(b) != "# edited readme" {
		t.Fatalf("readme: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(want, "hobstack.json")); !strings.Contains(string(b), `"My crew"`) {
		t.Fatalf("manifest: %s", b)
	}
	if len(fo.calls) != 1 || fo.calls[0] != "reveal:"+want {
		t.Fatalf("opener: %v", fo.calls)
	}

	// a relative dir is refused
	if code, _ = e.do(t, "POST", base+"/save", map[string]any{"picks": d.Picks, "dir": "rel/x"}); code != http.StatusBadRequest {
		t.Fatalf("relative dir: %d", code)
	}
}

// An unknown home folder does not fail the share; it is logged once.
func TestShareUnknownHomeLoggedOnce(t *testing.T) {
	e := setup(t)
	e.srv.home = func() (string, error) { return "", errors.New("no HOME") }
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	p := e.createProject(t, t.TempDir())
	for range 2 {
		if code, raw := e.do(t, "GET", "/api/projects/"+itoa(p.ID)+"/share", nil); code != http.StatusOK {
			t.Fatalf("draft: %d %s", code, raw)
		}
	}
	if n := strings.Count(buf.String(), "home folder is unknown"); n != 1 {
		t.Fatalf("logged %d times: %s", n, buf.String())
	}
}

// fakeGH is a pkgs.GH that records the calls and can fail on one command.
type fakeGH struct {
	login  string
	failOn string
	origin string // "git remote get-url origin" answers this when set
	calls  []string
}

func (f *fakeGH) Login(ctx context.Context) (string, error) { return f.login, nil }
func (f *fakeGH) rec(tool string, args []string) (string, error) {
	c := tool + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.failOn != "" && strings.HasPrefix(c, f.failOn) {
		return "gh said no", errors.New("exit status 1")
	}
	if c == "git log --format=%s" {
		return "v1.0.0\n", nil // only commits a publish made
	}
	if c == "git remote get-url origin" && f.origin != "" {
		return f.origin + "\n", nil
	}
	if c == "git status --porcelain" {
		return "?? hobstack.json\n", nil // always something to commit
	}
	if strings.HasPrefix(c, "gh repo view") {
		return "not found", errors.New("exit status 1") // the repo does not exist yet
	}
	return "done\n", nil
}
func (f *fakeGH) Run(ctx context.Context, dir string, args ...string) (string, error) {
	return f.rec("gh", args)
}
func (f *fakeGH) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return f.rec("git", args)
}

func TestSharePublish(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	e.srv.home = func() (string, error) { return home, nil }
	gh := &fakeGH{login: "yzy", failOn: "gh repo create"}
	e.srv.newGH = func() pkgs.GH { return gh }
	p := e.createProject(t, t.TempDir())
	base := "/api/projects/" + itoa(p.ID) + "/share"

	_, raw := e.do(t, "GET", base, nil)
	var d shareOut
	json.Unmarshal(raw, &d)
	if !strings.Contains(string(raw), `"login":"yzy"`) || !strings.Contains(string(raw), `"found":true`) {
		t.Fatalf("gh status: %s", raw)
	}

	// a failing gh repo create: an error with gh's output, nothing recorded
	code, raw := e.do(t, "POST", base+"/publish", map[string]any{"picks": d.Picks})
	if code == http.StatusOK || !strings.Contains(string(raw), "gh said no") || !strings.Contains(string(raw), `"output"`) {
		t.Fatalf("failed publish: %d %s", code, raw)
	}
	if last, _ := e.st.LastPublished(p.ID); last != nil {
		t.Fatalf("recorded after a failure: %+v", last)
	}
	if _, err := os.Stat(filepath.Join(home, "HobStack", "packages", pkgs.Slug(d.Picks.Name), "hobstack.json")); err != nil {
		t.Fatalf("not saved first: %v", err)
	}

	// success
	gh.failOn = ""
	code, raw = e.do(t, "POST", base+"/publish", map[string]any{"picks": d.Picks})
	var out struct{ Repo, URL, Output string }
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.Repo != "yzy/"+pkgs.Slug(d.Picks.Name) || out.URL == "" || out.Output == "" {
		t.Fatalf("publish: %d %s", code, raw)
	}
	last, _ := e.st.LastPublished(p.ID)
	if last == nil || last.Repo != out.Repo || last.Version != d.Picks.Version {
		t.Fatalf("record: %+v", last)
	}
}

// sharePicks reads the default picks of a project's share draft.
func sharePicks(t *testing.T, e *env, pid int64) pkgs.SharePicks {
	t.Helper()
	_, raw := e.do(t, "GET", "/api/projects/"+itoa(pid)+"/share", nil)
	var d shareOut
	json.Unmarshal(raw, &d)
	return d.Picks
}

// A first publish never reuses another project's folder or repo, nor a folder connected to another repo; the
// default folder of a second project with the same package name gets the project id.
func TestSharePublishOtherProjects(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	e.srv.home = func() (string, error) { return home, nil }
	gh := &fakeGH{login: "yzy"}
	e.srv.newGH = func() pkgs.GH { return gh }
	a := e.createProject(t, t.TempDir())
	b := e.createProject(t, t.TempDir())
	picksA := sharePicks(t, e, a.ID)
	if code, raw := e.do(t, "POST", "/api/projects/"+itoa(a.ID)+"/share/publish", map[string]any{"picks": picksA}); code != http.StatusOK {
		t.Fatalf("publish A: %d %s", code, raw)
	}
	dirA := filepath.Join(home, "HobStack", "packages", pkgs.Slug(picksA.Name))
	baseB := "/api/projects/" + itoa(b.ID) + "/share"

	// B with the same package name: its default folder is not A's, and the repo would be A's -> 409
	picksB := sharePicks(t, e, b.ID)
	picksB.Name = picksA.Name
	code, raw := e.do(t, "POST", baseB+"/save", map[string]any{"picks": picksB})
	var sv shareOut
	json.Unmarshal(raw, &sv)
	if code != http.StatusOK || sv.Dir != dirA+"-"+itoa(b.ID) {
		t.Fatalf("save B: %d %s", code, raw)
	}
	code, raw = e.do(t, "POST", baseB+"/publish", map[string]any{"picks": picksB})
	if code != http.StatusConflict || !strings.Contains(string(raw), "Another project already published") {
		t.Fatalf("same repo: %d %s", code, raw)
	}

	// B with another name but A's folder -> 409, and A's files stay as they were
	before, _ := os.ReadFile(filepath.Join(dirA, "hobstack.json"))
	picksB.Name = "Other crew"
	code, raw = e.do(t, "POST", baseB+"/publish", map[string]any{"picks": picksB, "dir": dirA})
	if code != http.StatusConflict || !strings.Contains(string(raw), "Another project already published") {
		t.Fatalf("same folder: %d %s", code, raw)
	}
	if after, _ := os.ReadFile(filepath.Join(dirA, "hobstack.json")); string(after) != string(before) {
		t.Fatal("A's package was overwritten")
	}

	// a folder that is a git repo connected to another repo -> 409; connected to the repo this publish makes -> ok
	dirB := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(filepath.Join(dirB, ".git"), 0o755)
	gh.origin = "git@github.com:someone/else.git"
	code, raw = e.do(t, "POST", baseB+"/publish", map[string]any{"picks": picksB, "dir": dirB})
	if code != http.StatusConflict || !strings.Contains(string(raw), "someone/else") {
		t.Fatalf("other origin: %d %s", code, raw)
	}
	if _, err := os.Stat(filepath.Join(dirB, "hobstack.json")); err == nil {
		t.Fatal("written before the refusal")
	}
	gh.origin = "https://github.com/yzy/other-crew.git"
	if code, raw = e.do(t, "POST", baseB+"/publish", map[string]any{"picks": picksB, "dir": dirB}); code != http.StatusOK {
		t.Fatalf("own origin: %d %s", code, raw)
	}
	if last, _ := e.st.LastPublished(b.ID); last == nil || last.Repo != "yzy/other-crew" || last.Path != dirB {
		t.Fatalf("record B: %+v", last)
	}
}

// A re-publish checks the version before writing, and stops with a clear error when the folder of the last
// publish is no longer a git repo.
func TestShareRepublishChecks(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	e.srv.home = func() (string, error) { return home, nil }
	gh := &fakeGH{login: "yzy"}
	e.srv.newGH = func() pkgs.GH { return gh }
	p := e.createProject(t, t.TempDir())
	base := "/api/projects/" + itoa(p.ID) + "/share"
	picks := sharePicks(t, e, p.ID)
	if code, raw := e.do(t, "POST", base+"/publish", map[string]any{"picks": picks, "readme": "# v1"}); code != http.StatusOK {
		t.Fatalf("publish: %d %s", code, raw)
	}
	last, _ := e.st.LastPublished(p.ID)
	os.MkdirAll(filepath.Join(last.Path, ".git"), 0o755) // the fake gh does not make one

	// the same version: refused, and nothing written
	code, raw := e.do(t, "POST", base+"/publish", map[string]any{"picks": picks, "readme": "# v2"})
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(raw), "version must be higher") {
		t.Fatalf("same version: %d %s", code, raw)
	}
	if b, _ := os.ReadFile(filepath.Join(last.Path, "README.md")); string(b) != "# v1" {
		t.Fatalf("README changed on a refused publish: %q", b)
	}

	// the folder lost its .git: a clear 409
	os.RemoveAll(filepath.Join(last.Path, ".git"))
	picks.Version = "1.1.0"
	code, raw = e.do(t, "POST", base+"/publish", map[string]any{"picks": picks})
	if code != http.StatusConflict || !strings.Contains(string(raw), "The folder of the last publish is gone") {
		t.Fatalf("no .git: %d %s", code, raw)
	}
	os.MkdirAll(filepath.Join(last.Path, ".git"), 0o755)
	if code, raw = e.do(t, "POST", base+"/publish", map[string]any{"picks": picks}); code != http.StatusOK {
		t.Fatalf("republish: %d %s", code, raw)
	}
}

// A README over 256 KB is refused by save and publish.
func TestShareLargeReadme(t *testing.T) {
	e := setup(t)
	home := t.TempDir()
	e.srv.home = func() (string, error) { return home, nil }
	e.srv.newGH = func() pkgs.GH { return &fakeGH{login: "yzy"} }
	p := e.createProject(t, t.TempDir())
	base := "/api/projects/" + itoa(p.ID) + "/share"
	body := map[string]any{"picks": sharePicks(t, e, p.ID), "readme": strings.Repeat("x", pkgs.MaxReadmeBytes+1)}
	for _, route := range []string{"/save", "/publish"} {
		if code, raw := e.do(t, "POST", base+route, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", route, code, raw)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "HobStack")); err == nil {
		t.Fatal("written")
	}
}
