package pkgs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/skillsrc"
)

const miniManifest = `{"schema":1,"name":"Mini","version":"1.0.0","description":"d",
 "team":{"agents":[{"name":"Ana","role":"Lead","responsibilities":"r","instructions":"i","doneDef":"d","tools":["write"]}]}}`

func TestParseSource(t *testing.T) {
	ok := map[string]Source{
		"owner/repo":                               {Repo: "owner/repo"},
		"owner/repo/sub/dir":                       {Repo: "owner/repo", Path: "sub/dir"},
		"https://github.com/owner/repo":            {Repo: "owner/repo"},
		"https://github.com/owner/repo/":           {Repo: "owner/repo"},
		"https://github.com/o/r/tree/main/sub/dir": {Repo: "o/r", Path: "sub/dir"},
		"https://github.com/o/r.git":               {Repo: "o/r"},
	}
	for in, want := range ok {
		got, err := ParseSource(in)
		if err != nil || got != want {
			t.Errorf("ParseSource(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"owner/repo/../x", "owner", "http://evil.com/a/b", "owner/repo/.git", "", "https://gitlab.com/a/b"} {
		if _, err := ParseSource(in); err == nil {
			t.Errorf("ParseSource(%q) should fail", in)
		}
	}
}

// fakeGitHub serves raw files for o/r at commit abc1234.
func fakeGitHub(t *testing.T, files map[string]string) *Fetcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := strings.TrimPrefix(req.URL.Path, "/raw/o/r/abc1234/")
		if body, ok := files[p]; ok && p != req.URL.Path {
			w.Write([]byte(body))
			return
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(srv.Close)
	r := skillsrc.NewRemote()
	r.RawURL = srv.URL + "/raw"
	return &Fetcher{Remote: r}
}

func dirNames(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return strings.Join(out, ",")
}

func TestFetchGitHub(t *testing.T) {
	ctx := context.Background()
	f := fakeGitHub(t, map[string]string{
		"pkg/hobstack.json":  miniManifest,
		"pkg/README.md":      "# Hello",
		"pkg/screenshot.png": "PNG",
		"pkg/other.sh":       "rm -rf /",
	})
	dest := t.TempDir()
	got, err := f.GitHub(ctx, Source{Repo: "o/r", Path: "pkg"}, "abc1234", dest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Manifest.Name != "Mini" || string(got.Readme) != "# Hello" || got.Screenshot != "screenshot.png" || got.Commit != "abc1234" {
		t.Errorf("fetched: %+v", got)
	}
	if n := dirNames(t, dest); n != "README.md,hobstack.json,screenshot.png" {
		t.Errorf("files in destDir: %v", n)
	}

	// no README: fine
	f = fakeGitHub(t, map[string]string{"hobstack.json": miniManifest})
	got, err = f.GitHub(ctx, Source{Repo: "o/r"}, "abc1234", t.TempDir())
	if err != nil || got.Readme != nil || got.Screenshot != "" {
		t.Errorf("no readme: %+v %v", got, err)
	}

	// no manifest
	f = fakeGitHub(t, map[string]string{"README.md": "x"})
	if _, err := f.GitHub(ctx, Source{Repo: "o/r"}, "abc1234", t.TempDir()); err == nil || !strings.Contains(err.Error(), "no hobstack.json") {
		t.Errorf("missing manifest: %v", err)
	}

	// a 3 MB screenshot is ignored, the next one is used
	f = fakeGitHub(t, map[string]string{
		"hobstack.json":  miniManifest,
		"screenshot.png": strings.Repeat("x", 3<<20),
		"screenshot.jpg": "JPG",
	})
	dest = t.TempDir()
	got, err = f.GitHub(ctx, Source{Repo: "o/r"}, "abc1234", dest)
	if err != nil || got.Screenshot != "screenshot.jpg" {
		t.Errorf("big screenshot: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "screenshot.png")); err == nil {
		t.Error("big screenshot was written")
	}

	// invalid manifest
	f = fakeGitHub(t, map[string]string{"hobstack.json": `{"schema":1}`})
	_, err = f.GitHub(ctx, Source{Repo: "o/r"}, "abc1234", t.TempDir())
	var me ManifestError
	if !errors.As(err, &me) {
		t.Errorf("want ManifestError, got %v", err)
	}
}

// A README over 256 KB is left out (the package still installs), from GitHub and from a folder.
func TestFetchLargeReadme(t *testing.T) {
	big := strings.Repeat("x", MaxReadmeBytes+1)
	f := fakeGitHub(t, map[string]string{"hobstack.json": miniManifest, "README.md": big})
	dest := t.TempDir()
	got, err := f.GitHub(context.Background(), Source{Repo: "o/r"}, "abc1234", dest)
	if err != nil {
		t.Fatalf("github: %v", err)
	}
	if got.Readme != nil {
		t.Fatalf("github readme: %d bytes", len(got.Readme))
	}
	if n := dirNames(t, dest); n != "hobstack.json" {
		t.Errorf("github dest: %v", n)
	}

	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "hobstack.json"), []byte(miniManifest), 0o644)
	os.WriteFile(filepath.Join(src, "README.md"), []byte(big), 0o644)
	dest = t.TempDir()
	got, err = ReadFolder(src, dest)
	if err != nil {
		t.Fatalf("folder: %v", err)
	}
	if got.Readme != nil {
		t.Fatalf("folder readme: %d bytes", len(got.Readme))
	}
	if n := dirNames(t, dest); n != "hobstack.json" {
		t.Errorf("folder dest: %v", n)
	}
}

func TestReadFolder(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "hobstack.json"), []byte(miniManifest), 0o644)
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# Hi"), 0o644)
	os.WriteFile(filepath.Join(src, "other.sh"), []byte("x"), 0o644)
	dest := t.TempDir()
	got, err := ReadFolder(src, dest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Manifest.Name != "Mini" || string(got.Readme) != "# Hi" || got.Commit != "" || got.Screenshot != "" {
		t.Errorf("fetched: %+v", got)
	}
	if n := dirNames(t, dest); n != "README.md,hobstack.json" {
		t.Errorf("dest: %v", n)
	}

	// a symlinked manifest is refused
	src2 := t.TempDir()
	real := filepath.Join(t.TempDir(), "real.json")
	os.WriteFile(real, []byte(miniManifest), 0o644)
	if err := os.Symlink(real, filepath.Join(src2, "hobstack.json")); err != nil {
		t.Skip("no symlinks")
	}
	if _, err := ReadFolder(src2, t.TempDir()); err == nil {
		t.Error("symlinked hobstack.json accepted")
	}
	// no manifest
	if _, err := ReadFolder(t.TempDir(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "no hobstack.json") {
		t.Errorf("empty folder: %v", err)
	}
}
