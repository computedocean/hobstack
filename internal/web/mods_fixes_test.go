package web

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// An update is shown only for GitHub mods: a stale latest on a row of another source never shows one.
func TestViewModUpdateOnlyForGitHub(t *testing.T) {
	e := modsEnv(t)
	m := mods.Mod{Slug: "hello", Manifest: &mods.Manifest{Schema: 1, Name: "Hello", Slug: "hello"}}
	row := store.ModRow{Slug: "hello", Source: "zip", Ref: "a", Latest: "b", LatestVersion: "2.0.0"}
	if v := e.srv.viewMod(m, row); v.LatestVersion != "" {
		t.Fatalf("zip row shows an update: %+v", v)
	}
	row.Source = "github"
	if v := e.srv.viewMod(m, row); v.LatestVersion != "2.0.0" {
		t.Fatalf("github row hides its update: %+v", v)
	}
}

// A row left without files is deleted by DELETE /api/mods/{slug}, so the slug is free again.
func TestDeleteOrphanModRow(t *testing.T) {
	e := modsEnv(t)
	if err := e.st.UpsertMod(store.ModRow{Slug: "ghost", Source: "agent", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if code, raw := e.do(t, "DELETE", "/api/mods/ghost", nil); code != http.StatusOK {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if _, err := e.st.GetMod("ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row still there: %v", err)
	}
	// neither files nor row: 404
	if code, _ := e.do(t, "DELETE", "/api/mods/ghost", nil); code != http.StatusNotFound {
		t.Fatalf("second delete: %d", code)
	}
}

// A folder copied by hand (no row) starts off: listed disabled, not served, its host endpoints refused;
// turning it on works.
func TestHandCopiedModStartsOff(t *testing.T) {
	e := setup(t)
	e.modsDir = filepath.Join(t.TempDir(), "mods")
	e.srv.SetMods(mods.New(e.modsDir, "dev"))
	dir := filepath.Join(e.modsDir, "hello")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "mod.json"), []byte(`{"schema":1,"name":"Hello","slug":"hello","permissions":["data"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "main.js"), []byte("export function activate() {}"), 0o644)

	l := e.listMods(t)
	if len(l.Mods) != 1 || l.Mods[0].Enabled {
		t.Fatalf("hand copy listed as enabled: %+v", l.Mods)
	}
	if res, _ := get(t, e.ts.URL+"/mods/hello/"+l.Mods[0].Rev+"/main.js"); res.StatusCode != http.StatusNotFound {
		t.Fatalf("hand copy served: %d", res.StatusCode)
	}
	if code, _ := e.do(t, "GET", "/api/mods/hello/data", nil); code != http.StatusForbidden {
		t.Fatalf("data on a hand copy: %d", code)
	}
	if code, raw := e.do(t, "PUT", "/api/mods/hello", map[string]bool{"enabled": true}); code != http.StatusOK {
		t.Fatalf("enable: %d %s", code, raw)
	}
	if l := e.listMods(t); !l.Mods[0].Enabled {
		t.Fatal("not enabled after turning on")
	}
	if res, _ := get(t, e.ts.URL+"/mods/hello/"+l.Mods[0].Rev+"/main.js"); res.StatusCode != http.StatusOK {
		t.Fatalf("enabled mod not served: %d", res.StatusCode)
	}
}
