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
	calls  []string
}

func (f *fakeGH) Login(ctx context.Context) (string, error) { return f.login, nil }
func (f *fakeGH) rec(tool string, args []string) (string, error) {
	c := tool + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.failOn != "" && strings.HasPrefix(c, f.failOn) {
		return "gh said no", errors.New("exit status 1")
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
