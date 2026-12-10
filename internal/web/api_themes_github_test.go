package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hobstack/internal/skillsrc"
)

const themeSHA = "7777777aaaa" // the last commit on themes/mini

// themeGitHubEnv: the themes test server wired to a fake GitHub with a theme in o/looks at themes/mini.
func themeGitHubEnv(t *testing.T) *env {
	t.Helper()
	e := themeEnv(t)
	gh := &fakeGitHub{
		head:    map[string]string{"o/looks": themeSHA},
		pathSHA: map[string]string{"o/looks:themes/mini": themeSHA, "o/looks:themes/other": themeSHA},
		archives: map[string]map[string]string{
			"o/looks@" + themeSHA: {
				"README.md":              "repo",
				"themes/mini/theme.json": miniTheme,
				"themes/other/notes.md":  "not a theme",
			},
		},
	}
	ts := httptest.NewServer(gh)
	t.Cleanup(ts.Close)
	r := skillsrc.NewRemote()
	r.SkillsURL, r.APIURL, r.CodeloadURL, r.RawURL = ts.URL+"/sk", ts.URL+"/api", ts.URL+"/cl", ts.URL+"/raw"
	e.srv.skills = r
	return e
}

func TestThemeImportFromGitHub(t *testing.T) {
	e := themeGitHubEnv(t)
	code, raw := e.do(t, "POST", "/api/themes", map[string]string{"url": "https://github.com/o/looks/tree/main/themes/mini"})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, raw)
	}
	var v struct {
		Slug string `json:"slug"`
	}
	json.Unmarshal(raw, &v)
	if v.Slug != "mini" {
		t.Fatalf("slug = %q (%s)", v.Slug, raw)
	}
	// it is listed like an uploaded theme
	_, raw = e.do(t, "GET", "/api/themes", nil)
	if !strings.Contains(string(raw), `"slug":"mini"`) {
		t.Fatalf("list: %s", raw)
	}
	// owner/repo/folder works too, and importing again replaces it
	if code, raw := e.do(t, "POST", "/api/themes", map[string]string{"url": "o/looks/themes/mini"}); code != http.StatusOK {
		t.Fatalf("again: %d %s", code, raw)
	}
	// a folder without theme.json and a bad address are readable errors, not 500s
	if code, raw := e.do(t, "POST", "/api/themes", map[string]string{"url": "o/looks/themes/other"}); code < 400 || code >= 500 {
		t.Fatalf("no theme.json: %d %s", code, raw)
	}
	if code, raw := e.do(t, "POST", "/api/themes", map[string]string{"url": "not a link"}); code != http.StatusBadRequest {
		t.Fatalf("bad url: %d %s", code, raw)
	}
}
