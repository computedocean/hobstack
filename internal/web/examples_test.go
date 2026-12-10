package web

import (
	"os"
	"path/filepath"
	"testing"

	"hobstack/internal/mods"
)

// The themes and mods in examples/ (published with every release tag and offered on the landing page) must import
// like a user's: each theme goes through the same checks as the built-ins, each mod through the install staging.
func TestExampleThemesValid(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "themes")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("%s: only theme folders belong in examples/themes", e.Name())
			continue
		}
		t.Run(e.Name(), func(t *testing.T) { checkBuiltin(t, os.DirFS(dir), e.Name()) })
	}
}

func TestExampleModsValid(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "mods")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("%s: only mod folders belong in examples/mods", e.Name())
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			root := filepath.Join(dir, e.Name())
			files := map[string][]byte{}
			err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(root, p)
				data, err := os.ReadFile(p)
				files[filepath.ToSlash(rel)] = data
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			_, m, err := mods.New(filepath.Join(t.TempDir(), "mods"), "dev").Stage(files)
			if err != nil {
				t.Fatal("stage:", err)
			}
			if m.Slug != e.Name() {
				t.Errorf("the folder %q does not match the slug %q", e.Name(), m.Slug)
			}
		})
	}
}
