package mods

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodManifest = `{"schema":1,"name":"Demo","slug":"demo"}`

func newStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "mods"), "dev")
}

func zipOf(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, c)
	}
	zw.Close()
	return bytes.NewReader(buf.Bytes())
}

func TestStageAndInstall(t *testing.T) {
	s := newStore(t)
	z := zipOf(t, map[string]string{"demo/mod.json": goodManifest, "demo/main.js": "export default 1"})
	token, m, err := s.StageZip(z, z.Size())
	if err != nil {
		t.Fatal(err)
	}
	if m.Slug != "demo" {
		t.Fatalf("slug %q", m.Slug)
	}
	files, _, err := s.StagedFiles(token)
	if err != nil || string(files["main.js"]) != "export default 1" {
		t.Fatalf("staged files: %v %v", files, err)
	}
	mod, err := s.Install(token)
	if err != nil {
		t.Fatal(err)
	}
	if mod.Rev == "" || mod.Linked != "" {
		t.Fatalf("mod %+v", mod)
	}
	f, err := s.Open("demo", "main.js")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "export default 1" {
		t.Fatalf("content %q", b)
	}
	list, _ := s.List()
	if len(list) != 1 || list[0].Slug != "demo" || list[0].Rev != mod.Rev {
		t.Fatalf("list %+v", list)
	}
	if _, _, err := s.StagedFiles(token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("staging should be gone: %v", err)
	}
}

func TestStageRefuses(t *testing.T) {
	s := newStore(t)
	many := map[string][]byte{"mod.json": []byte(goodManifest)}
	for i := 0; i < 200; i++ {
		many[fmt.Sprintf("f%d.js", i)] = []byte("x")
	}
	cases := map[string]map[string][]byte{
		"201 files":   many,
		"big file":    {"mod.json": []byte(goodManifest), "big.js": make([]byte, 3<<20)},
		"dotdot":      {"mod.json": []byte(goodManifest), "../x.js": []byte("x")},
		"absolute":    {"mod.json": []byte(goodManifest), "/abs.js": []byte("x")},
		"no mod.json": {"main.js": []byte("x")},
		"preview":     {"mod.json": []byte(`{"schema":1,"name":"D","slug":"d","preview":"p.png"}`)},
	}
	for name, files := range cases {
		_, _, err := s.Stage(files)
		var ie *ImportError
		if !errors.As(err, &ie) {
			t.Errorf("%s: want ImportError, got %v", name, err)
		}
	}
	_, _, err := s.Stage(map[string][]byte{"mod.json": []byte(`{"schema":1,"name":"D","slug":"Bad Slug"}`)})
	if err == nil || !strings.Contains(err.Error(), "slug") {
		t.Errorf("manifest message should pass through, got %v", err)
	}
	_, _, err = s.Stage(map[string][]byte{"mod.json": []byte(`{"schema":1,"name":"D","slug":"d","preview":"p.png"}`), "p.png": []byte("x")})
	if err != nil {
		t.Errorf("preview present should pass: %v", err)
	}
}

func TestStageSkipsHidden(t *testing.T) {
	s := newStore(t)
	files := map[string][]byte{"mod.json": []byte(goodManifest), ".DS_Store": []byte("x"), ".git/config": []byte("x")}
	for i := 0; i < 199; i++ { // 200 counted files only if hidden ones are not counted
		files[fmt.Sprintf("f%d.js", i)] = []byte("x")
	}
	token, _, err := s.Stage(files)
	if err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.StagedFiles(token)
	if _, ok := got[".DS_Store"]; ok || len(got) != 200 {
		t.Fatalf("got %d files", len(got))
	}
}

func linkedMod(t *testing.T, s *Store) (string, *Mod) {
	t.Helper()
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "mod.json"), []byte(goodManifest), 0o644)
	os.WriteFile(filepath.Join(folder, "main.js"), []byte("one"), 0o644)
	mod, err := s.Link(folder)
	if err != nil {
		t.Fatal(err)
	}
	return folder, mod
}

func TestOpenRefusesEscape(t *testing.T) {
	s := newStore(t)
	folder, _ := linkedMod(t, s)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("secret"), 0o644)
	if err := os.Symlink(outside, filepath.Join(folder, "link.txt")); err != nil {
		t.Skip("no symlinks")
	}
	for _, name := range []string{"link.txt", "a/../../x", "../x", ".hidden", "/etc/hosts"} {
		if f, err := s.Open("demo", name); err == nil {
			f.Close()
			t.Errorf("Open(%q) should fail", name)
		}
	}
	if f, err := s.Open("demo", "main.js"); err != nil {
		t.Errorf("main.js: %v", err)
	} else {
		f.Close()
	}
}

func TestLinkedChanged(t *testing.T) {
	s := newStore(t)
	folder, mod := linkedMod(t, s)
	if mod.Linked != folder {
		t.Fatalf("linked %q", mod.Linked)
	}
	if c := s.Changed(); len(c) != 0 {
		t.Fatalf("nothing changed yet: %v", c)
	}
	os.WriteFile(filepath.Join(folder, "main.js"), []byte("two!"), 0o644)
	if c := s.Changed(); len(c) != 1 || c[0] != "demo" {
		t.Fatalf("want [demo], got %v", c)
	}
	if c := s.Changed(); len(c) != 0 {
		t.Fatalf("second call: %v", c)
	}
	got, _ := s.Get("demo")
	if got.Rev == mod.Rev {
		t.Error("Rev should have changed")
	}
}

func TestLinkRefusesCopiedSlug(t *testing.T) {
	s := newStore(t)
	token, _, _ := s.Stage(map[string][]byte{"mod.json": []byte(goodManifest)})
	if _, err := s.Install(token); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "mod.json"), []byte(goodManifest), 0o644)
	var ie *ImportError
	if _, err := s.Link(folder); !errors.As(err, &ie) {
		t.Fatalf("want ImportError, got %v", err)
	}
}

func TestInstallReplacesLinkAndDelete(t *testing.T) {
	s := newStore(t)
	linkedMod(t, s)
	token, _, _ := s.Stage(map[string][]byte{"mod.json": []byte(goodManifest)})
	mod, err := s.Install(token)
	if err != nil || mod.Linked != "" {
		t.Fatalf("%v %+v", err, mod)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "demo.link")); err == nil {
		t.Error("link should be removed")
	}
	s.SetSettings("demo", map[string]any{"a": 1})
	if err := s.Delete("demo", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("demo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want not found, got %v", err)
	}
	if v, _ := s.Settings("demo"); v["a"] == nil {
		t.Error("keepData should keep settings")
	}
	token, _, _ = s.Stage(map[string][]byte{"mod.json": []byte(goodManifest)})
	s.Install(token)
	s.Delete("demo", false)
	if v, _ := s.Settings("demo"); len(v) != 0 {
		t.Error("settings should be gone")
	}
}

func TestExport(t *testing.T) {
	s := newStore(t)
	token, _, _ := s.Stage(map[string][]byte{"mod.json": []byte(goodManifest), "main.js": []byte("x")})
	s.Install(token)
	var buf bytes.Buffer
	if err := s.Export("demo", &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("zip: %v", err)
	}
}

func TestSettingsMode0600(t *testing.T) {
	s := newStore(t)
	if err := s.SetSettings("demo", map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings("demo", map[string]any{"k": "w"}); err != nil { // overwrite keeps 0600
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(s.DataDir("demo"), "settings.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st, err)
	}
	if v, _ := s.Settings("demo"); v["k"] != "w" {
		t.Fatalf("%v", v)
	}
	if err := s.SetData("demo", "x", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(filepath.Join(s.DataDir("demo"), "data.json"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("data mode %v", st.Mode())
	}
}

func TestDataLimit(t *testing.T) {
	s := newStore(t)
	chunk := json.RawMessage(`"` + strings.Repeat("a", 3<<20) + `"`)
	if err := s.SetData("demo", "a", chunk); err != nil {
		t.Fatal(err)
	}
	var ie *ImportError
	if err := s.SetData("demo", "b", chunk); !errors.As(err, &ie) {
		t.Fatalf("want ImportError over 5 MB, got %v", err)
	}
	d, _ := s.Data("demo")
	if _, ok := d["b"]; ok || len(d) != 1 {
		t.Fatalf("b should not be stored: %d keys", len(d))
	}
	if err := s.DeleteData("demo", "a"); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Data("demo"); len(d) != 0 {
		t.Fatal("a should be deleted")
	}
}

func TestPurgeStaging(t *testing.T) {
	s := newStore(t)
	token, _, _ := s.Stage(map[string][]byte{"mod.json": []byte(goodManifest)})
	PurgeStaging(s.dir, time.Hour)
	if _, _, err := s.StagedFiles(token); err != nil {
		t.Fatalf("fresh staging must stay: %v", err)
	}
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(s.dir, ".staging-"+token), old, old)
	PurgeStaging(s.dir, time.Hour)
	if _, _, err := s.StagedFiles(token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old staging must go: %v", err)
	}
}

func TestDanglingLink(t *testing.T) {
	s := newStore(t)
	folder, _ := linkedMod(t, s)
	os.RemoveAll(folder)
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].Missing == "" || list[0].Manifest != nil || list[0].Slug != "demo" {
		t.Fatalf("list %+v %v", list, err)
	}
	if m, err := s.Get("demo"); err != nil || m.Missing == "" {
		t.Fatalf("get %+v %v", m, err)
	}
	if err := s.Delete("demo", false); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
}

// A linked folder whose mod.json now names another slug stays listed as Missing, and Delete removes the link.
func TestLinkedSlugChanged(t *testing.T) {
	s := newStore(t)
	folder, _ := linkedMod(t, s)
	os.WriteFile(filepath.Join(folder, "mod.json"), []byte(`{"schema":1,"name":"Other","slug":"other"}`), 0o644)
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].Slug != "demo" || list[0].Manifest != nil ||
		!strings.Contains(list[0].Missing, `"other"`) {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := s.Delete("demo", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "demo.link")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".link still there: %v", err)
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
}

func TestFilesDirAndSettingsCap(t *testing.T) {
	s := newStore(t)
	s.SetSettings("demo", map[string]any{"k": "v"})
	files := s.FilesDir("demo")
	if files == s.DataDir("demo") || filepath.Dir(files) != s.DataDir("demo") {
		t.Fatalf("files dir %q", files)
	}
	if _, err := os.Stat(filepath.Join(files, "settings.json")); err == nil {
		t.Error("settings.json must not be in the files dir")
	}
	var ie *ImportError
	big := map[string]any{"k": strings.Repeat("a", 65<<10)}
	if err := s.SetSettings("demo", big); !errors.As(err, &ie) {
		t.Fatalf("want ImportError, got %v", err)
	}
}
