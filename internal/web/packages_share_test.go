package web

import (
	"encoding/json"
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
