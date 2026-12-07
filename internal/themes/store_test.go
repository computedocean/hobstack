package themes

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

const goodJSON = `{"schema":2,"name":"My Theme","vars":{"--bg":"#101010"},"fonts":[{"family":"Inter","file":"fonts/a.woff2","use":"text"}],"css":"theme.css","preview":"p.png"}`

func goodFiles() map[string][]byte {
	return map[string][]byte{
		"theme.json":    []byte(goodJSON),
		"theme.css":     []byte(`body{background:url(bg.svg)}`),
		"bg.svg":        []byte("<svg/>"),
		"fonts/a.woff2": []byte("font"),
		"p.png":         []byte("png"),
	}
}

func builtinFS() fstest.MapFS {
	mk := func(name string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"schema":2,"name":%q,"vars":{"--bg":"#000000"}}`, name))}
	}
	return fstest.MapFS{
		"sakura/theme.json":     mk("Sakura"),
		"default/theme.json":    {Data: []byte(`{"schema":2,"name":"Default"}`)},
		"neon-night/theme.json": mk("Neon night"),
	}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "themes"), builtinFS())
}

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(c)
	}
	zw.Close()
	return buf.Bytes()
}

func importZip(s *Store, b []byte) (*Theme, error) {
	return s.ImportZip(bytes.NewReader(b), int64(len(b)))
}

func TestImportZip(t *testing.T) {
	s := newStore(t)
	th, err := importZip(s, makeZip(t, goodFiles()))
	if err != nil {
		t.Fatal(err)
	}
	if th.Slug != "my-theme" || th.Builtin || !th.CustomCSS || th.Manifest.Name != "My Theme" {
		t.Fatalf("got %+v", th)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "my-theme", "fonts", "a.woff2")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.dir)
	if len(entries) != 1 {
		t.Fatalf("staging left behind: %v", entries)
	}
}

func TestImportFolderStripsTop(t *testing.T) {
	s := newStore(t)
	files := map[string][]byte{}
	for k, v := range goodFiles() {
		files["mytheme/"+k] = v
	}
	th, err := s.ImportFiles(files)
	if err != nil || th.Slug != "my-theme" {
		t.Fatalf("%v %+v", err, th)
	}
}

func TestImportJSONSchema1(t *testing.T) {
	s := newStore(t)
	th, err := s.ImportJSON([]byte(`{"schema":1,"name":"Old","vars":{"--bg":"#111111"}}`))
	if err != nil || th.Slug != "old" || th.CustomCSS {
		t.Fatalf("%v %+v", err, th)
	}
	if _, err := s.ImportJSON([]byte(goodJSON)); err == nil {
		t.Fatal("json with referenced files must fail")
	}
}

func TestImportReplaces(t *testing.T) {
	s := newStore(t)
	if _, err := s.ImportFiles(goodFiles()); err != nil {
		t.Fatal(err)
	}
	f := goodFiles()
	delete(f, "fonts/a.woff2")
	f["theme.json"] = []byte(`{"schema":2,"name":"My Theme","vars":{"--bg":"#222222"}}`)
	if _, err := s.ImportFiles(f); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "my-theme", "fonts")); !os.IsNotExist(err) {
		t.Fatal("old files must be gone")
	}
	th, _ := s.Get("my-theme")
	if th.Manifest.Vars["--bg"] != "#222222" {
		t.Fatalf("%+v", th.Manifest)
	}
}

// the rev changes when theme.css changes on a re-import (theme.json the same), and stays put between reads
func TestRevChangesOnReimport(t *testing.T) {
	s := newStore(t)
	first, err := s.ImportFiles(goodFiles())
	if err != nil {
		t.Fatal(err)
	}
	again, _ := s.Get("my-theme")
	if first.Rev == "" || again.Rev != first.Rev {
		t.Fatalf("rev %q then %q", first.Rev, again.Rev)
	}
	f := goodFiles()
	f["theme.css"] = []byte(`body{color:red}`)
	second, err := s.ImportFiles(f)
	if err != nil {
		t.Fatal(err)
	}
	if second.Rev == first.Rev {
		t.Fatal("rev must change on re-import")
	}
	b, _ := s.Get("sakura")
	if b.Rev == "" {
		t.Fatal("built-in themes have a rev too")
	}
}

func TestImportRefuses(t *testing.T) {
	big := bytes.Repeat([]byte("a"), 3<<20)
	with := func(k string, v []byte) map[string][]byte {
		f := goodFiles()
		f[k] = v
		return f
	}
	many := goodFiles()
	for i := 0; i < 50; i++ {
		many[fmt.Sprintf("f%d.png", i)] = []byte("x")
	}
	over := goodFiles()
	for i := 0; i < 6; i++ {
		over[fmt.Sprintf("big%d.png", i)] = bytes.Repeat([]byte("a"), 1900<<10)
	}
	noFont := goodFiles()
	delete(noFont, "fonts/a.woff2")
	badCSS := goodFiles()
	badCSS["theme.css"] = []byte(`@import "x.css";`)
	builtin := goodFiles()
	builtin["theme.json"] = []byte(`{"schema":1,"name":"Neon night","vars":{"--bg":"#111111"}}`)
	cssDir := goodFiles()
	delete(cssDir, "theme.css")
	cssDir["css/theme.css"] = []byte("a{}")
	cssDir["theme.json"] = []byte(`{"schema":2,"name":"My Theme","vars":{"--bg":"#101010"},"css":"css/theme.css"}`)
	cases := map[string]map[string][]byte{
		"case clash":    with("P.png", []byte("x")),
		"dir case":      with("Fonts/a.woff2", []byte("x")),
		"file and dir":  with("p.png/x.png", []byte("x")),
		"reserved":      with("CON.png", []byte("x")),
		"reserved dir":  with("nul/x.png", []byte("x")),
		"css in folder": cssDir,
		"zip slip":      with("../x.png", []byte("x")),
		"absolute":      with("/x.png", []byte("x")),
		"backslash":     with(`a\b.png`, []byte("x")),
		"51 files":      many,
		"11 MB":         over,
		"3 MB file":     with("big.png", big),
		"exe":           with("run.exe", []byte("x")),
		"missing":       noFont,
		"bad css":       badCSS,
		"builtin":       builtin,
		"no theme.json": {"a.png": []byte("x")},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			_, err := importZip(s, makeZip(t, files))
			var ie *ImportError
			if !errors.As(err, &ie) {
				t.Fatalf("want ImportError, got %v", err)
			}
			if name == "builtin" && ie.Msg != `"Neon night" is a built-in theme; rename yours` {
				t.Fatal(ie.Msg)
			}
			if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
				t.Fatalf("left behind: %v", entries)
			}
		})
	}
	t.Run("lying header", func(t *testing.T) {
		data := bytes.Repeat([]byte("a"), 3<<20)
		var comp bytes.Buffer
		fw, _ := flate.NewWriter(&comp, flate.BestCompression)
		fw.Write(data)
		fw.Close()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for n, c := range goodFiles() {
			w, _ := zw.Create(n)
			w.Write(c)
		}
		h := &zip.FileHeader{Name: "big.png", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(data),
			CompressedSize64: uint64(comp.Len()), UncompressedSize64: 10}
		w, err := zw.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(comp.Bytes())
		zw.Close()
		var ie *ImportError
		if _, err := importZip(newStore(t), buf.Bytes()); !errors.As(err, &ie) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for n, c := range goodFiles() {
			w, _ := zw.Create(n)
			w.Write(c)
		}
		h := &zip.FileHeader{Name: "link.png"}
		h.SetMode(os.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		w.Write([]byte("/etc/passwd"))
		zw.Close()
		var ie *ImportError
		if _, err := importZip(newStore(t), buf.Bytes()); !errors.As(err, &ie) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestListOrder(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"Zeta", "Alpha"} {
		if _, err := s.ImportJSON([]byte(fmt.Sprintf(`{"schema":1,"name":%q,"vars":{"--bg":"#111111"}}`, n))); err != nil {
			t.Fatal(err)
		}
	}
	// A broken imported folder is skipped.
	os.MkdirAll(filepath.Join(s.dir, "broken"), 0o755)
	os.WriteFile(filepath.Join(s.dir, "broken", "theme.json"), []byte("{"), 0o644)
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, th := range list {
		got = append(got, th.Slug)
	}
	if want := []string{"default", "neon-night", "sakura", "alpha", "zeta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if !list[0].Builtin || list[3].Builtin {
		t.Fatal("builtin flags")
	}
}

func TestDeleteBuiltin(t *testing.T) {
	s := newStore(t)
	if err := s.Delete("sakura"); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("got %v", err)
	}
	s.ImportFiles(goodFiles())
	if err := s.Delete("my-theme"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("my-theme"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.Get("my-theme"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestOpenOnlyAllowed(t *testing.T) {
	s := newStore(t)
	s.ImportFiles(goodFiles())
	os.WriteFile(filepath.Join(s.dir, "app.json"), []byte("{}"), 0o644)
	for _, slug := range []string{"my-theme", "sakura"} {
		f, err := s.Open(slug, "theme.json")
		if err != nil {
			t.Fatal(slug, err)
		}
		f.Close()
	}
	f, err := s.Open("my-theme", "fonts/a.woff2")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, bad := range []string{"fonts", "../app.json", "../../x.png", "/etc/passwd", "a.exe", "missing.png"} {
		if _, err := s.Open("my-theme", bad); err == nil {
			t.Fatalf("%q must be refused", bad)
		}
	}
	if _, err := s.Open("../x", "theme.json"); err == nil {
		t.Fatal("bad slug must be refused")
	}
}

func TestExportRoundTrip(t *testing.T) {
	s := newStore(t)
	s.ImportFiles(goodFiles())
	var buf bytes.Buffer
	if err := s.Export("my-theme", &buf); err != nil {
		t.Fatal(err)
	}
	s2 := newStore(t)
	th, err := s2.ImportZip(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || th.Slug != "my-theme" {
		t.Fatalf("%v %+v", err, th)
	}
	f, _ := s2.Open("my-theme", "fonts/a.woff2")
	b, _ := io.ReadAll(f)
	if string(b) != "font" {
		t.Fatal(string(b))
	}
	buf.Reset()
	if err := s.Export("sakura", &buf); err != nil || !strings.Contains(buf.String(), "theme.json") {
		t.Fatalf("builtin export: %v", err)
	}
}

func TestNewSweepsLeftovers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes")
	os.MkdirAll(filepath.Join(dir, ".staging-x"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".old-x"), 0o755)
	os.MkdirAll(filepath.Join(dir, "keep"), 0o755)
	New(dir, builtinFS())
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "keep" {
		t.Fatalf("got %v", entries)
	}
}

// A "neon-night" folder imported before the built-in existed (the old localStorage theme) is shadowed:
// List shows the built-in once, Get / Open resolve to it, and it cannot be removed or replaced.
func TestBuiltinShadowsImportedSlug(t *testing.T) {
	s := newStore(t)
	old := filepath.Join(s.dir, "neon-night")
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "theme.json"), []byte(`{"schema":1,"name":"Neon night","vars":{"--bg":"#123456"}}`), 0o644)

	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, th := range list {
		if th.Slug == "neon-night" {
			n++
			if !th.Builtin || th.Manifest.Vars["--bg"] != "#000000" {
				t.Fatalf("listed the imported copy: %+v", th)
			}
		}
	}
	if n != 1 {
		t.Fatalf("neon-night listed %d times", n)
	}
	th, err := s.Get("neon-night")
	if err != nil || !th.Builtin || th.Manifest.Vars["--bg"] != "#000000" {
		t.Fatalf("Get: %v %+v", err, th)
	}
	f, err := s.Open("neon-night", "theme.json")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if strings.Contains(string(b), "#123456") {
		t.Fatal("Open served the imported copy")
	}
	if err := s.Delete("neon-night"); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.ImportJSON([]byte(`{"schema":1,"name":"Neon night","vars":{"--bg":"#654321"}}`)); err == nil {
		t.Fatal("re-importing a built-in name must be refused")
	}
}

// A theme exported with its font license (OFL.txt) imports again; Finder junk is skipped in folder uploads.
func TestImportKeepsLicenseSkipsJunk(t *testing.T) {
	s := newStore(t)
	files := goodFiles()
	files["OFL.txt"] = []byte("SIL Open Font License")
	files[".DS_Store"] = []byte("junk")
	if _, err := s.ImportFiles(files); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "my-theme", "OFL.txt")); err != nil {
		t.Fatal("license not kept:", err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "my-theme", ".DS_Store")); err == nil {
		t.Fatal(".DS_Store kept")
	}
	if _, err := s.Open("my-theme", "OFL.txt"); err == nil {
		t.Fatal("the license must not be served")
	}
	var buf bytes.Buffer
	if err := s.Export("my-theme", &buf); err != nil || !strings.Contains(buf.String(), "OFL.txt") {
		t.Fatalf("export: %v", err)
	}
	bad := goodFiles()
	bad["notes.txt"] = []byte("x")
	if _, err := s.ImportFiles(bad); err == nil {
		t.Fatal("other .txt files stay refused")
	}
}

// repoFiles: goodFiles as a git checkout holds them, under prefix: a .git folder (60 files, more than
// MaxFiles), a .gitignore, a README.md and other Markdown.
func repoFiles(prefix string) map[string][]byte {
	files := map[string][]byte{}
	for name, data := range goodFiles() {
		files[prefix+name] = data
	}
	for i := 0; i < 60; i++ {
		files[fmt.Sprintf("%s.git/objects/%02d/obj", prefix, i)] = []byte("git")
	}
	files[prefix+".gitignore"] = []byte("*.zip")
	files[prefix+"README.md"] = []byte("# My theme")
	files[prefix+"docs/CHANGES.md"] = []byte("v1")
	files[prefix+"LICENSE.md"] = []byte("MIT")
	return files
}

// A folder that is a git checkout imports: hidden files and READMEs are skipped before the files are counted.
func TestImportFolderSkipsRepoFiles(t *testing.T) {
	s := newStore(t)
	if _, err := s.ImportFiles(repoFiles("my-theme/")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.dir, "my-theme")
	for _, gone := range []string{".git", ".gitignore", "README.md", "docs"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s kept", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "LICENSE.md")); err != nil {
		t.Error("the license must be kept:", err)
	}
}

// GitHub's "Download ZIP" puts everything under "<repo>-<branch>/"; a zip made from a checkout has .git too.
func TestImportZipSkipsRepoFiles(t *testing.T) {
	s := newStore(t)
	for _, prefix := range []string{"", "my-theme-main/"} {
		if _, err := importZip(s, makeZip(t, repoFiles(prefix))); err != nil {
			t.Fatalf("prefix %q: %v", prefix, err)
		}
	}
}

func TestIgnoredEntry(t *testing.T) {
	for name, want := range map[string]bool{
		".DS_Store": true, "a/.DS_Store": true, "__MACOSX/x": true, "Thumbs.db": true,
		".git/HEAD": true, "t/.github/workflows/x.yml": true, ".gitignore": true,
		"README.md": true, "readme.txt": true, "README": true, "t/notes.md": true,
		"theme.json": false, "bg.svg": false, "OFL.txt": false, "LICENSE.md": false, "LICENSE": false,
	} {
		if got := ignoredEntry(name); got != want {
			t.Errorf("ignoredEntry(%q) = %v, want %v", name, got, want)
		}
	}
}
