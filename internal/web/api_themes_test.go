package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hobstack/internal/appprefs"
)

// themeEnv: a server with Settings > App (the prefs folder) and a temporary themes folder.
func themeEnv(t *testing.T) *env {
	t.Helper()
	e, _ := appEnv(t)
	e.srv.dirs.Themes = filepath.Join(t.TempDir(), "themes")
	return e
}

const miniTheme = `{"schema":2,"name":"Mini","colorScheme":"dark","vars":{"--bg":"#101010"},"layout":{"nav":"side"}}`

// uploadTheme sends one multipart request; each part is field, filename, content.
func uploadTheme(t *testing.T, e *env, parts [][3]string) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+p[0]+`"; filename="`+p[1]+`"`)
		w, _ := mw.CreatePart(h)
		io.WriteString(w, p[2])
	}
	mw.Close()
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/themes", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-HobStack", "1") // the guard wants it on multipart
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, raw
}

func getAppearance(t *testing.T, e *env) map[string]any {
	t.Helper()
	code, raw := e.do(t, "GET", "/api/appearance", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/appearance: %d %s", code, raw)
	}
	var out map[string]any
	json.Unmarshal(raw, &out)
	return out
}

func TestThemesAPIImportListDelete(t *testing.T) {
	e := themeEnv(t)
	if code, raw := uploadTheme(t, e, [][3]string{{"json", "mini.json", miniTheme}}); code != http.StatusOK {
		t.Fatalf("import: %d %s", code, raw)
	}
	// a folder upload keeps the relative path of each file
	css := ".x { color: red }"
	files := `{"schema":2,"name":"Styled","css":"theme.css","preview":"p.svg"}`
	if code, raw := uploadTheme(t, e, [][3]string{{"files", "Styled/theme.json", files}, {"files", "Styled/theme.css", css},
		{"files", "Styled/p.svg", "<svg xmlns='http://www.w3.org/2000/svg'/>"}}); code != http.StatusOK {
		t.Fatalf("folder import: %d %s", code, raw)
	}
	// an invalid one is a readable 400
	code, raw := uploadTheme(t, e, [][3]string{{"json", "bad.json", `{"schema":2,"name":"Bad","layout":{"nav":"bottom"}}`}})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "error") {
		t.Fatalf("bad import: %d %s", code, raw)
	}

	code, raw = e.do(t, "GET", "/api/themes", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d %s", code, raw)
	}
	var list []map[string]any
	json.Unmarshal(raw, &list)
	bySlug := map[string]map[string]any{}
	for _, th := range list {
		bySlug[th["slug"].(string)] = th
	}
	if bySlug["default"] == nil || bySlug["default"]["builtin"] != true {
		t.Fatalf("default missing: %s", raw)
	}
	if bySlug["mini"] == nil || bySlug["styled"] == nil {
		t.Fatalf("imported missing: %s", raw)
	}
	if bySlug["styled"]["customCss"] != true || bySlug["styled"]["previewUrl"] != "/themes/styled/p.svg" {
		t.Fatalf("styled: %v", bySlug["styled"])
	}
	if bySlug["mini"]["previewUrl"] != "" {
		t.Fatalf("mini previewUrl: %v", bySlug["mini"]["previewUrl"])
	}

	// export is a zip
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/themes/mini/export", nil)
	res, _ := http.DefaultClient.Do(req)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Disposition"), "mini.zip") || !bytes.HasPrefix(body, []byte("PK")) {
		t.Fatalf("export: %d %v", res.StatusCode, res.Header)
	}

	if code, _ := e.do(t, "DELETE", "/api/themes/default", nil); code != http.StatusConflict {
		t.Fatalf("delete built-in: %d", code)
	}
	if code, _ := e.do(t, "DELETE", "/api/themes/nope", nil); code != http.StatusNotFound {
		t.Fatalf("delete unknown: %d", code)
	}
	// deleting the active theme resets it to Default
	if code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "mini"}); code != http.StatusOK {
		t.Fatalf("activate: %d %s", code, raw)
	}
	if code, raw := e.do(t, "DELETE", "/api/themes/mini", nil); code != http.StatusOK {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if a := getAppearance(t, e); a["theme"] != "" {
		t.Fatalf("theme after delete: %v", a)
	}
}

// rev: in the list and on the active theme, and it changes when the theme is imported again with another theme.css
func TestThemeRevChangesOnReimport(t *testing.T) {
	e := themeEnv(t)
	manifest := `{"schema":2,"name":"Styled","css":"theme.css"}`
	importCSS := func(css string) string {
		code, raw := uploadTheme(t, e, [][3]string{{"files", "Styled/theme.json", manifest}, {"files", "Styled/theme.css", css}})
		if code != http.StatusOK {
			t.Fatalf("import: %d %s", code, raw)
		}
		var v map[string]any
		json.Unmarshal(raw, &v)
		return v["rev"].(string)
	}
	first := importCSS(".x { color: red }")
	if code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "styled"}); code != http.StatusOK {
		t.Fatalf("activate: %d %s", code, raw)
	}
	active := getAppearance(t, e)["active"].(map[string]any)
	if first == "" || active["rev"] != first {
		t.Fatalf("rev %q, active %v", first, active["rev"])
	}
	second := importCSS(".x { color: blue }")
	active = getAppearance(t, e)["active"].(map[string]any)
	if second == first || active["rev"] != second {
		t.Fatalf("rev after re-import: %q (was %q), active %v", second, first, active["rev"])
	}
}

func TestThemesUploadTooBig(t *testing.T) {
	e := themeEnv(t)
	code, _ := uploadTheme(t, e, [][3]string{{"json", "big.json", strings.Repeat("x", 13<<20)}})
	if code != http.StatusRequestEntityTooLarge && code != http.StatusBadRequest {
		t.Fatalf("got %d", code)
	}
}

func TestThemeFileServing(t *testing.T) {
	e := themeEnv(t)
	uploadTheme(t, e, [][3]string{{"files", "Styled/theme.json", `{"schema":2,"name":"Styled","css":"theme.css","preview":"p.svg"}`},
		{"files", "Styled/theme.css", ".x{color:red}"}, {"files", "Styled/p.svg", "<svg xmlns='http://www.w3.org/2000/svg'/>"}})
	get := func(path string) (*http.Response, string) {
		res, err := http.Get(e.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	res, body := get("/themes/styled/theme.css")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/css") ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Cache-Control") != "no-cache" || body != ".x{color:red}" {
		t.Fatalf("css: %d %v %q", res.StatusCode, res.Header, body)
	}
	res, _ = get("/themes/styled/p.svg")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("svg: %d %v", res.StatusCode, res.Header)
	}
	// a built-in theme comes from the store, not the static file server
	res, body = get("/themes/default/theme.json")
	if res.StatusCode != 200 || !strings.Contains(body, `"Default"`) || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("built-in: %d %v", res.StatusCode, res.Header)
	}
	for _, p := range []string{"/themes/styled/../../x", "/themes/styled/..%2Ftheme.json", "/themes/styled/nope.css",
		"/themes/styled/theme.exe", "/themes/nope/theme.css", "/themes/styled/sub/theme.css"} {
		if res, _ := get(p); res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", p, res.StatusCode)
		}
	}
}

func TestAppearancePutValidates(t *testing.T) {
	e := themeEnv(t)
	for name, body := range map[string]map[string]any{
		"zone":     {"overrides": map[string]any{"nav": "bottom"}},
		"theme":    {"theme": "ghost"},
		"fx":       {"overrides": map[string]any{"fx": map[string]bool{"fire": true}}},
		"density":  {"overrides": map[string]any{"density": "huge"}},
		"projects": {"overrides": map[string]any{"projects": "grid"}},
		"menu":     {"overrides": map[string]any{"menu": "left"}},
		"brand":    {"overrides": map[string]any{"brand": "logo"}},
	} {
		if code, raw := e.do(t, "PUT", "/api/appearance", body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}
	ok := map[string]any{"theme": "default", "overrides": map[string]any{"nav": "side", "projects": "list", "menu": "side", "brand": "name", "card": "", "fx": map[string]bool{"glow": true}}}
	if code, raw := e.do(t, "PUT", "/api/appearance", ok); code != http.StatusOK {
		t.Fatalf("valid: %d %s", code, raw)
	}
	a := getAppearance(t, e)
	ov, _ := a["overrides"].(map[string]any)
	if a["theme"] != "default" || ov["nav"] != "side" || a["active"] == nil {
		t.Fatalf("%v", a)
	}
	// without "theme" the saved theme is kept; an empty string goes back to Default
	e.do(t, "PUT", "/api/appearance", map[string]any{"overrides": map[string]any{}})
	if a := getAppearance(t, e); a["theme"] != "default" {
		t.Fatalf("theme lost: %v", a)
	}
	e.do(t, "PUT", "/api/appearance", map[string]any{"theme": ""})
	if a := getAppearance(t, e); a["theme"] != "" || a["active"] != nil {
		t.Fatalf("reset: %v", a)
	}
}

func TestAppearanceNeedsApp(t *testing.T) {
	e := setup(t)
	if code, _ := e.do(t, "GET", "/api/appearance", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", code)
	}
}

func TestAppearanceMissingThemeFallsBack(t *testing.T) {
	e := themeEnv(t)
	// the saved theme no longer exists (its folder was removed by hand)
	appprefs.Update(e.srv.app.root, func(p *appprefs.Prefs) { p.Theme = "ghost" })
	a := getAppearance(t, e)
	if a["theme"] != "" || a["active"] != nil {
		t.Fatalf("%v", a)
	}
}

func TestAppearanceEvent(t *testing.T) {
	e := themeEnv(t)
	ch, cancel := e.srv.hub.Subscribe(1)
	defer cancel()
	if code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "default"}); code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	select {
	case msg := <-ch:
		if !strings.Contains(string(msg), `"appearance"`) {
			t.Fatalf("got %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no appearance event")
	}
}

func TestMigrate(t *testing.T) {
	e := themeEnv(t)
	body := map[string]any{
		"themes": []map[string]any{
			{"schema": 1, "name": "Ocean", "colorScheme": "dark", "vars": map[string]string{"--bg": "#001122"}},
			{"schema": 1, "name": "Default", "vars": map[string]string{}}, // a built-in name: skipped
			{"schema": 1, "name": "", "vars": map[string]string{}},        // invalid: skipped
		},
		"active": "Ocean",
	}
	code, raw := e.do(t, "POST", "/api/appearance/migrate", body)
	var out struct {
		Imported int    `json:"imported"`
		Theme    string `json:"theme"`
	}
	json.Unmarshal(raw, &out)
	if code != 200 || out.Imported != 1 || out.Theme != "ocean" {
		t.Fatalf("%d %s", code, raw)
	}
	if a := getAppearance(t, e); a["theme"] != "ocean" {
		t.Fatalf("%v", a)
	}
	// an existing imported slug is never replaced, and an active theme is only set while none is chosen
	body["themes"] = []map[string]any{{"schema": 1, "name": "Ocean", "vars": map[string]string{"--bg": "#abcdef"}}}
	body["active"] = "Default"
	code, raw = e.do(t, "POST", "/api/appearance/migrate", body)
	json.Unmarshal(raw, &out)
	if code != 200 || out.Imported != 0 || out.Theme != "ocean" {
		t.Fatalf("second: %d %s", code, raw)
	}
	e.do(t, "GET", "/api/themes", nil)
	_, raw = e.do(t, "GET", "/api/themes", nil)
	if !strings.Contains(string(raw), "#001122") || strings.Contains(string(raw), "#abcdef") {
		t.Fatalf("replaced: %s", raw)
	}
	// with nothing chosen, an active built-in name maps to that built-in
	e.do(t, "PUT", "/api/appearance", map[string]any{"theme": ""})
	code, raw = e.do(t, "POST", "/api/appearance/migrate", map[string]any{"themes": []any{}, "active": "Default"})
	json.Unmarshal(raw, &out)
	if code != 200 || out.Theme != "default" {
		t.Fatalf("builtin: %d %s", code, raw)
	}
}

// waitAppearance: true when an "appearance" event reaches ch within a short wait.
func waitAppearance(ch <-chan []byte) bool {
	for {
		select {
		case msg := <-ch:
			if strings.Contains(string(msg), `"appearance"`) {
				return true
			}
		case <-time.After(300 * time.Millisecond):
			return false
		}
	}
}

// Importing the active theme again tells the other open pages; importing another theme does not.
func TestReimportActiveThemePublishes(t *testing.T) {
	e := themeEnv(t)
	if code, raw := uploadTheme(t, e, [][3]string{{"json", "mini.json", miniTheme}}); code != http.StatusOK {
		t.Fatalf("import: %d %s", code, raw)
	}
	ch, cancel := e.srv.hub.Subscribe(1)
	defer cancel()
	other := `{"schema":2,"name":"Other","vars":{"--bg":"#202020"}}`
	if code, raw := uploadTheme(t, e, [][3]string{{"json", "other.json", other}}); code != http.StatusOK {
		t.Fatalf("import other: %d %s", code, raw)
	}
	if waitAppearance(ch) {
		t.Fatal("an inactive theme's import must not publish")
	}
	if code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "mini"}); code != http.StatusOK {
		t.Fatalf("activate: %d %s", code, raw)
	}
	waitAppearance(ch) // the PUT's own event
	if code, raw := uploadTheme(t, e, [][3]string{{"json", "mini.json", miniTheme}}); code != http.StatusOK {
		t.Fatalf("reimport: %d %s", code, raw)
	}
	if !waitAppearance(ch) {
		t.Fatal("no appearance event after re-importing the active theme")
	}
}

// A theme whose theme.json no longer parses is "cannot be read", not "does not exist".
func TestAppearancePutUnreadableTheme(t *testing.T) {
	e := themeEnv(t)
	dir := filepath.Join(e.srv.dirs.Themes, "broken")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "theme.json"), []byte("{not json"), 0o644)
	code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "broken"})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "cannot be read") {
		t.Fatalf("broken: %d %s", code, raw)
	}
	code, raw = e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "ghost"})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "does not exist") {
		t.Fatalf("ghost: %d %s", code, raw)
	}
}

// Deleting the active theme when app.json cannot be saved is a 500 that says so.
func TestDeleteThemePrefsError(t *testing.T) {
	e := themeEnv(t)
	if code, raw := uploadTheme(t, e, [][3]string{{"json", "mini.json", miniTheme}}); code != http.StatusOK {
		t.Fatalf("import: %d %s", code, raw)
	}
	if code, raw := e.do(t, "PUT", "/api/appearance", map[string]any{"theme": "mini"}); code != http.StatusOK {
		t.Fatalf("activate: %d %s", code, raw)
	}
	root := e.srv.app.root
	if err := os.Chmod(root, 0o500); err != nil { // app.json is saved through a temp file in root
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o700) })
	code, raw := e.do(t, "DELETE", "/api/themes/mini", nil)
	if code != http.StatusInternalServerError || !strings.Contains(string(raw), "could not be saved") {
		t.Fatalf("delete: %d %s", code, raw)
	}
}
