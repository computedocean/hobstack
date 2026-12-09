package pkgs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const goodManifest = `{"schema":1,"name":"Good","version":"1.0.0","description":"d","author":"a","tags":["x"],
 "roles":[{"id":"lead","title":"Lead","description":"x","agent":"Ana","match":["lead"]}],
 "team":{"agents":[{"name":"Ana","role":"Tech lead","model":"opus","responsibilities":"r",
   "reportsTo":"","reviewedBy":"","background":"b","instructions":"i","doneDef":"d","tools":["write"]}]}}`

// galleryFake serves the search API, the commits API and raw files.
func galleryFake(t *testing.T, searchStatus int) *Builder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		if searchStatus != 200 {
			w.WriteHeader(searchStatus)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
		case "2": // the same repo again (the search can repeat results between pages)
			fmt.Fprint(w, `{"items":[{"full_name":"o/good","default_branch":"main","stargazers_count":8,"pushed_at":"2026-12-02T10:00:00Z"}]}`)
			return
		default:
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		fmt.Fprint(w, `{"items":[
		 {"full_name":"o/good","default_branch":"main","stargazers_count":7,"pushed_at":"2026-12-01T10:00:00Z","created_at":"2025-03-04T10:00:00Z"},
		 {"full_name":"o/bad","default_branch":"main","stargazers_count":9,"pushed_at":"2026-12-01T10:00:00Z"}]}`)
	})
	mux.HandleFunc("/repos/o/good/commits/main", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing token: %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"sha":"abcdef1234567"}`)
	})
	mux.HandleFunc("/repos/o/bad/commits/main", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"sha":"1234567abcdef"}`)
	})
	mux.HandleFunc("/o/good/abcdef1234567/hobstack.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, goodManifest)
	})
	mux.HandleFunc("/o/bad/1234567abcdef/hobstack.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{not json`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Builder{APIURL: srv.URL, RawURL: srv.URL, Token: "tok", HTTP: srv.Client(),
		Log: func(string, ...any) {}}
}

func TestIndexBuild(t *testing.T) {
	b := galleryFake(t, 200)
	idx, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if idx.Schema != 1 || len(idx.Packages) != 1 {
		t.Fatalf("want 1 package, got %+v", idx)
	}
	e := idx.Packages[0]
	if e.Repo != "o/good" || e.Stars != 7 || e.Commit != "abcdef1234567" || e.Name != "Good" ||
		e.Agents != 1 || e.Roles != 1 || strings.Join(e.Kinds, ",") != "team" || e.Path != "" ||
		e.UpdatedAt.Year() != 2026 || !e.CreatedAt.Equal(time.Date(2025, 3, 4, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("bad entry %+v", e)
	}
}

// A repo that appears on two search pages is listed once (the first).
func TestIndexBuildDedupe(t *testing.T) {
	idx, err := galleryFake(t, 200).Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Packages) != 1 || idx.Packages[0].Stars != 7 {
		t.Fatalf("want the first o/good only, got %+v", idx.Packages)
	}
}

func TestIndexBuildRateLimit(t *testing.T) {
	for _, status := range []int{403, 429} {
		b := galleryFake(t, status)
		if _, err := b.Build(context.Background()); err == nil {
			t.Fatalf("status %d: want an error", status)
		}
	}
}

func TestIndexBuildChanged(t *testing.T) {
	a := Index{Schema: 1, Generated: time.Now(), Packages: []IndexEntry{{Repo: "o/a", Stars: 1}}}
	b := Index{Schema: 1, Generated: time.Now().Add(time.Hour), Packages: []IndexEntry{{Repo: "o/a", Stars: 1}}}
	if IndexChanged(a, b) {
		t.Fatal("only generated differs: not changed")
	}
	b.Packages[0].Stars = 2
	if !IndexChanged(a, b) {
		t.Fatal("stars differ: changed")
	}
}

const goodMod = `{"schema":1,"name":"Clock","slug":"clock","version":"0.2.0","author":"zed","description":"A clock",
 "permissions":["data","notify"],"places":["sidebar","command"],"preview":"shot.png"}`

// modsFake serves a mod repo found by topic:hobstack-mod, a package repo found by topic:hobstack-package
// and a mod repo whose mod.json is invalid (skipped).
func modsFake(t *testing.T) *Builder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		switch r.URL.Query().Get("q") {
		case "topic:hobstack-mod":
			fmt.Fprint(w, `{"items":[
			 {"full_name":"o/clock","default_branch":"main","stargazers_count":5,"pushed_at":"2026-12-03T10:00:00Z","created_at":"2026-01-01T10:00:00Z"},
			 {"full_name":"o/badmod","default_branch":"main","stargazers_count":1,"pushed_at":"2026-12-03T10:00:00Z"}]}`)
		default:
			fmt.Fprint(w, `{"items":[{"full_name":"o/good","default_branch":"main","stargazers_count":7,"pushed_at":"2026-12-01T10:00:00Z"}]}`)
		}
	})
	for repo, sha := range map[string]string{"o/clock": "c0ffee1234567", "o/good": "abcdef1234567", "o/badmod": "badbad1234567"} {
		mux.HandleFunc("/repos/"+repo+"/commits/main", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"sha":%q}`, sha)
		})
	}
	mux.HandleFunc("/o/clock/c0ffee1234567/mod.json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, goodMod) })
	mux.HandleFunc("/o/badmod/badbad1234567/mod.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"schema":1,"name":"X","slug":"Bad Slug"}`)
	})
	mux.HandleFunc("/o/good/abcdef1234567/hobstack.json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, goodManifest) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Builder{APIURL: srv.URL, RawURL: srv.URL, HTTP: srv.Client(), Log: func(string, ...any) {}}
}

func TestIndexIncludesMods(t *testing.T) {
	b := modsFake(t)
	idx, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// released clients read only "packages": it must hold no mod
	if len(idx.Packages) != 1 || idx.Packages[0].Kind != "package" || idx.Packages[0].Repo != "o/good" {
		t.Fatalf("packages must be only the package, got %+v", idx.Packages)
	}
	if len(idx.Mods) != 1 {
		t.Fatalf("want one mod, got %+v", idx.Mods)
	}
	mod := idx.Mods[0]
	if mod.Kind != "mod" || mod.Repo != "o/clock" || mod.Slug != "clock" || mod.Name != "Clock" || mod.Version != "0.2.0" || mod.Author != "zed" ||
		mod.Stars != 5 || mod.Commit != "c0ffee1234567" || mod.Path != "" ||
		strings.Join(mod.Places, ",") != "sidebar,command" || strings.Join(mod.Permissions, ",") != "data,notify" ||
		mod.Preview != b.RawURL+"/o/clock/c0ffee1234567/shot.png" {
		t.Fatalf("bad mod entry %+v", mod)
	}
}

// An index written before mods existed (no "mods" key) still loads, with an empty mod list.
func TestParseIndexWithoutMods(t *testing.T) {
	idx, err := parseIndex([]byte(`{"schema":1,"packages":[{"repo":"o/a","path":"","name":"A"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Packages) != 1 || idx.Mods == nil || len(idx.Mods) != 0 {
		t.Fatalf("bad index %+v", idx)
	}
}

func TestIndexChangedMods(t *testing.T) {
	a := Index{Schema: 1, Mods: []IndexEntry{{Repo: "o/m", Stars: 1}}}
	b := Index{Schema: 1, Mods: []IndexEntry{{Repo: "o/m", Stars: 2}}}
	if !IndexChanged(a, b) {
		t.Fatal("a mod changed: changed")
	}
}

// A failed mod search keeps the packages and the previous mods instead of failing the build.
func TestIndexModSearchFailureKeepsPackages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "topic:hobstack-mod" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("page") != "1" {
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		fmt.Fprint(w, `{"items":[{"full_name":"o/good","default_branch":"main","stargazers_count":7,"pushed_at":"2026-12-01T10:00:00Z"}]}`)
	})
	mux.HandleFunc("/repos/o/good/commits/main", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"sha":"abcdef1234567"}`) })
	mux.HandleFunc("/o/good/abcdef1234567/hobstack.json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, goodManifest) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	b := &Builder{APIURL: srv.URL, RawURL: srv.URL, HTTP: srv.Client(), Log: func(string, ...any) {}}
	idx, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Packages) != 1 || idx.Mods == nil || len(idx.Mods) != 0 {
		t.Fatalf("without a previous list: %+v", idx)
	}
	b.PrevMods = []IndexEntry{{Kind: "mod", Repo: "o/clock", Slug: "clock"}}
	idx, err = b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Packages) != 1 || len(idx.Mods) != 1 || idx.Mods[0].Repo != "o/clock" {
		t.Fatalf("with a previous list: %+v", idx)
	}
}
