package web

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"hobstack/internal/themes"
)

// svgUnsafe: what a bundled background must not contain (scripts, event handlers, outside references).
var svgUnsafe = regexp.MustCompile(`(?i)<script|<foreignobject|\son[a-z]+\s*=|href\s*=\s*["']?\s*(?:https?:|data:|//|javascript:)|url\(\s*["']?\s*(?:https?:|data:|//)|@import`)

// TestBuiltinThemesValid reads every folder of static/themes through the embedded FS and checks it exactly like a
// user import (themes.ImportFiles: limits, allowed files, theme.json, theme.css, every referenced file present),
// plus what an import cannot see: woff2 fonts, a 640x400 PNG preview, safe and small SVGs, an explicit background opacity (it defaults to 1, but the built-ins say what they mean).
func TestBuiltinThemesValid(t *testing.T) {
	sub, err := fs.Sub(staticFS, "static/themes")
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := fs.ReadDir(sub, ".")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		if !d.IsDir() {
			t.Errorf("%s: only theme folders belong in static/themes", d.Name())
			continue
		}
		slug := d.Name()
		seen[slug] = true
		t.Run(slug, func(t *testing.T) { checkBuiltin(t, sub, slug) })
	}
	for _, want := range []string{"default", "neon-night", "sakura"} {
		if !seen[want] {
			t.Errorf("built-in %q is missing", want)
		}
	}
}

func checkBuiltin(t *testing.T, sub fs.FS, slug string) {
	files := map[string][]byte{}
	err := fs.WalkDir(sub, slug, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(sub, p)
		files[strings.TrimPrefix(p, slug+"/")] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// "Default" is reserved for the built-in, so its copy is checked under another name.
	var top map[string]any
	if err := json.Unmarshal(files["theme.json"], &top); err != nil {
		t.Fatal("theme.json:", err)
	}
	if slug == "default" {
		top["name"] = "Default copy"
		files["theme.json"], _ = json.Marshal(top)
	}
	m, err := themes.Parse(files["theme.json"])
	if err != nil {
		t.Fatal("theme.json:", err)
	}
	if slug != "default" && themes.Slug(m.Name) != slug {
		t.Errorf("the folder %q does not match the name %q (slug %q)", slug, m.Name, themes.Slug(m.Name))
	}
	// the same path as a user import; an empty built-in FS so the name does not clash with itself
	st := themes.New(filepath.Join(t.TempDir(), "themes"), fstest.MapFS{})
	if _, err := st.ImportFiles(files); err != nil {
		t.Fatal("import:", err)
	}

	if bg, ok := top["background"].(map[string]any); ok {
		if _, has := bg["opacity"]; !has {
			t.Error("background.opacity must be set explicitly in a built-in theme (it shows the intended value)")
		}
	}
	for _, f := range m.Fonts {
		if !bytes.HasPrefix(files[f.File], []byte("wOF2")) {
			t.Errorf("%s is not a woff2 file", f.File)
		}
	}
	if len(m.Fonts) > 0 && len(files["OFL.txt"]) == 0 {
		t.Error("a bundled font needs its license next to it (OFL.txt)")
	}
	if m.Preview != "" {
		cfg, err := png.DecodeConfig(bytes.NewReader(files[m.Preview]))
		// the size docs/themes.md recommends (The preview image), under its 500 KB
		if err != nil || cfg.Width != 1600 || cfg.Height != 1000 {
			t.Errorf("preview %s: want a 1600x1000 PNG, got %dx%d (%v)", m.Preview, cfg.Width, cfg.Height, err)
		}
		if n := len(files[m.Preview]); n > 500<<10 {
			t.Errorf("preview %s: %d KB, want at most 500 KB", m.Preview, n>>10)
		}
	}
	for name, data := range files {
		if path.Ext(name) != ".svg" {
			continue
		}
		if len(data) > 30<<10 {
			t.Errorf("%s is %d bytes; keep bundled SVGs under 30 KB", name, len(data))
		}
		if loc := svgUnsafe.FindIndex(data); loc != nil {
			t.Errorf("%s has %q", name, data[loc[0]:loc[1]])
		}
	}
}

// The old localStorage Neon night (schema 1) and a "neon-night" folder imported before the built-in existed:
// migrate imports nothing, the active theme is the built-in, and the list shows Neon night once.
func TestNeonNightBuiltinWinsOverOldImport(t *testing.T) {
	e := themeEnv(t)
	old := filepath.Join(e.srv.dirs.Themes, "neon-night")
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "theme.json"), []byte(`{"schema":1,"name":"Neon night","vars":{"--bg":"#123456"}}`), 0o644)

	body := map[string]any{
		"themes": []map[string]any{{"schema": 1, "name": "Neon night", "colorScheme": "dark",
			"vars": map[string]string{"--bg": "#0e0b1f", "--amber": "#ff3ea5"}}},
		"active": "Neon night",
	}
	code, raw := e.do(t, "POST", "/api/appearance/migrate", body)
	var out struct {
		Imported int    `json:"imported"`
		Theme    string `json:"theme"`
	}
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.Imported != 0 || out.Theme != "neon-night" {
		t.Fatalf("migrate: %d %s", code, raw)
	}

	_, raw = e.do(t, "GET", "/api/themes", nil)
	var list []themeView
	json.Unmarshal(raw, &list)
	n := 0
	for _, th := range list {
		if th.Slug == "neon-night" {
			n++
			if !th.Builtin || th.Manifest.Vars["--bg"] == "#123456" || len(th.Manifest.Fonts) == 0 {
				t.Fatalf("listed the old copy: %+v", th)
			}
		}
	}
	if n != 1 {
		t.Fatalf("neon-night listed %d times: %s", n, raw)
	}

	a := getAppearance(t, e)
	active, _ := a["active"].(map[string]any)
	if a["theme"] != "neon-night" || active == nil || active["builtin"] != true {
		t.Fatalf("active: %v", a)
	}
	// the theme's files come from the built-in
	res, err := http.Get(e.ts.URL + "/themes/neon-night/theme.css")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("theme.css: %v %v", err, res)
	}
	res.Body.Close()
}
