package pkgs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hobstack/internal/config"
	"hobstack/internal/skillsrc"
	"hobstack/internal/store"
)

const galleryJSON = `{"schema":1,"generated":"2026-12-01T00:00:00Z","packages":[
 {"repo":"o/r","path":"team","name":"Good","version":"1.0.0","commit":"abc1234","stars":3},
 {"repo":"not a repo","name":"Bad"},
 {"repo":"o/r2","path":"../x","name":"BadPath"}]}`

func TestGalleryIndexCachedAndOffline(t *testing.T) {
	var hits atomic.Int32
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "boom", 500)
			return
		}
		w.Write([]byte(galleryJSON))
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	g := &Gallery{URL: srv.URL, HTTP: srv.Client(), DiskPath: filepath.Join(dir, "packages", "gallery.json"),
		Now: func() time.Time { return now }}

	idx, st, err := g.Index(context.Background())
	if err != nil || st.Offline {
		t.Fatalf("first: %v %+v", err, st)
	}
	if len(idx.Packages) != 1 || idx.Packages[0].Name != "Good" {
		t.Fatalf("invalid entries should be dropped: %+v", idx.Packages)
	}
	// within 10 minutes: no new request
	now = now.Add(5 * time.Minute)
	if _, _, err := g.Index(context.Background()); err != nil || hits.Load() != 1 {
		t.Fatalf("should be cached: %v, %d requests", err, hits.Load())
	}
	// after 10 minutes with the server down: the copy from disk, offline
	now = now.Add(10 * time.Minute)
	fail.Store(true)
	g2 := &Gallery{URL: srv.URL, HTTP: srv.Client(), DiskPath: g.DiskPath, Now: func() time.Time { return now }}
	idx, st, err = g2.Index(context.Background())
	if err != nil || !st.Offline || st.Error == "" || len(idx.Packages) != 1 {
		t.Fatalf("offline: %v %+v %+v", err, st, idx)
	}
	// the same Gallery with an expired memory copy also falls back
	if _, st, err = g.Index(context.Background()); err != nil || !st.Offline {
		t.Fatalf("offline (memory): %v %+v", err, st)
	}
	// no copy at all and the server down: an error
	g3 := &Gallery{URL: srv.URL, HTTP: srv.Client(), DiskPath: filepath.Join(dir, "none", "g.json"), Now: g.Now}
	if _, _, err := g3.Index(context.Background()); err == nil {
		t.Fatal("expected an error with no copy")
	}
}

func TestGalleryURLFromEnv(t *testing.T) {
	t.Setenv("HOBSTACK_GALLERY_URL", "file:///x")
	if g := NewGallery(t.TempDir()); !strings.HasPrefix(g.URL, "https://raw.githubusercontent.com/") {
		t.Errorf("file:// should be ignored: %q", g.URL)
	}
	t.Setenv("HOBSTACK_GALLERY_URL", "http://127.0.0.1:1/i.json")
	if g := NewGallery(t.TempDir()); g.URL != "http://127.0.0.1:1/i.json" {
		t.Errorf("http should be accepted: %q", g.URL)
	}
}

// commitServer serves hobstack.json for any repo and commit and counts the requests per kind.
func commitServer(t *testing.T, version string) (*Fetcher, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var manifests, others atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/hobstack.json"):
			manifests.Add(1)
			w.Write([]byte(strings.Replace(miniManifest, `"1.0.0"`, `"`+version+`"`, 1)))
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Write([]byte(`[{"sha":"def5678"}]`))
		default:
			others.Add(1)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	rm := skillsrc.NewRemote()
	rm.RawURL, rm.APIURL = srv.URL+"/raw", srv.URL+"/api"
	return &Fetcher{Remote: rm}, &manifests, &others
}

func TestCachePrunesToFifty(t *testing.T) {
	f, _, _ := commitServer(t, "1.0.0")
	base := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	n := 0
	c := &Cache{Dir: filepath.Join(t.TempDir(), "cache"), Fetcher: f,
		Now: func() time.Time { n++; return base.Add(time.Duration(n) * time.Minute) }}
	src := Source{Repo: "o/r"}
	for i := 0; i < 51; i++ {
		got, dir, err := c.Get(context.Background(), src, fmt.Sprintf("abc%04d", i))
		if err != nil || got.Manifest.Name != "Mini" || dir == "" {
			t.Fatalf("get %d: %v", i, err)
		}
	}
	es, _ := os.ReadDir(c.Dir)
	if len(es) != 50 {
		t.Fatalf("%d dirs remain, want 50", len(es))
	}
	// the oldest (commit 0) is gone, the newest stays and a hit is read from disk
	if _, err := os.Stat(c.pathFor(src, "abc0000")); err == nil {
		t.Error("the oldest should have been pruned")
	}
	got, _, err := c.Get(context.Background(), src, "abc0050")
	if err != nil || got.Manifest.Name != "Mini" || got.Commit != "abc0050" {
		t.Fatalf("hit: %v %+v", err, got)
	}
}

func TestCacheConcurrentGetSameKey(t *testing.T) {
	f, manifests, _ := commitServer(t, "1.0.0")
	c := &Cache{Dir: filepath.Join(t.TempDir(), "cache"), Fetcher: f}
	src := Source{Repo: "o/r"}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, dir, err := c.Get(context.Background(), src, "abc1234")
			if err != nil || got.Manifest.Name != "Mini" {
				t.Errorf("get: %v", err)
				return
			}
			if _, err := os.Stat(filepath.Join(dir, "hobstack.json")); err != nil {
				t.Errorf("returned dir is gone: %v", err)
			}
		}()
	}
	wg.Wait()
	if n := manifests.Load(); n != 1 {
		t.Errorf("manifest served %d times, want 1", n)
	}
}

func TestCacheRejectsBadCommit(t *testing.T) {
	f, _, _ := commitServer(t, "1.0.0")
	c := &Cache{Dir: filepath.Join(t.TempDir(), "cache"), Fetcher: f}
	for _, bad := range []string{"x/../../y", "../abc1234", "abc", "zzzzzzz", "", strings.Repeat("a", 41)} {
		if _, _, err := c.Get(context.Background(), Source{Repo: "o/r"}, bad); err == nil {
			t.Errorf("commit %q should be refused", bad)
		}
	}
}

func TestGalleryIndexReturnsCopy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(galleryJSON)) }))
	defer srv.Close()
	g := &Gallery{URL: srv.URL, HTTP: srv.Client(), Now: time.Now}
	a, _, _ := g.Index(context.Background())
	a.Packages[0].Name = "changed"
	b, _, _ := g.Index(context.Background())
	if b.Packages[0].Name != "Good" {
		t.Error("callers share the slice")
	}
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCheckUpdates(t *testing.T) {
	f, manifests, others := commitServer(t, "2.0.0")
	st := openTestStore(t)
	p := &store.Package{Source: "github", Repo: "o/r", Path: "team", Version: "1.0.0", Name: "Mini", Ref: "abc1234"}
	if err := st.AddPackage(p); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	if err := CheckUpdates(context.Background(), st, f, now); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetPackage(p.ID)
	if got.Latest != "def5678" || got.LatestVersion != "2.0.0" || got.CheckedAt == nil {
		t.Fatalf("%+v", got)
	}
	if manifests.Load() != 1 || others.Load() != 0 {
		t.Errorf("only hobstack.json should be fetched: %d manifests, %d others", manifests.Load(), others.Load())
	}
	// checked less than 24 h ago: no request
	if err := CheckUpdates(context.Background(), st, f, now.Add(time.Hour)); err != nil || manifests.Load() != 1 {
		t.Fatalf("should be skipped: %v %d", err, manifests.Load())
	}
	// after 24 h: checked again (the commit lookup), but the commit is the same, so no new download
	later := now.Add(25 * time.Hour)
	if err := CheckUpdates(context.Background(), st, f, later); err != nil || manifests.Load() != 1 {
		t.Fatalf("should recheck without a download: %v %d", err, manifests.Load())
	}
	if got, _ = st.GetPackage(p.ID); got.CheckedAt == nil || !got.CheckedAt.Equal(later) {
		t.Errorf("checked_at should move to %v: %+v", later, got.CheckedAt)
	}
}

// A latest manifest this build cannot parse (it needs a newer HobStack) still records the check, the commit and
// its version, so the next check does not download it again.
func TestCheckUpdatesUnparsableLatest(t *testing.T) {
	old := config.Version
	t.Cleanup(func() { config.Version = old })
	config.Version = "1.0.0"
	var manifests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/hobstack.json"):
			manifests.Add(1)
			w.Write([]byte(strings.Replace(miniManifest, `"1.0.0"`, `"2.0.0","minHobstack":"99.0.0"`, 1)))
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Write([]byte(`[{"sha":"def5678"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	rm := skillsrc.NewRemote()
	rm.RawURL, rm.APIURL = srv.URL+"/raw", srv.URL+"/api"
	f := &Fetcher{Remote: rm}

	st := openTestStore(t)
	p := &store.Package{Source: "github", Repo: "o/r", Path: "team", Version: "1.0.0", Name: "Mini", Ref: "abc1234"}
	if err := st.AddPackage(p); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	if err := CheckUpdates(context.Background(), st, f, now); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetPackage(p.ID)
	if got.CheckedAt == nil || got.Latest != "def5678" || got.LatestVersion != "2.0.0" {
		t.Fatalf("not recorded: %+v", got)
	}
	// a day later the commit is the same: no new download
	if err := CheckUpdates(context.Background(), st, f, now.Add(25*time.Hour)); err != nil || manifests.Load() != 1 {
		t.Fatalf("downloaded again: %v %d", err, manifests.Load())
	}
}

func TestCheckUpdatesRateLimited(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	rm := skillsrc.NewRemote()
	rm.RawURL, rm.APIURL = srv.URL+"/raw", srv.URL+"/api"
	st := openTestStore(t)
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if err := st.AddPackage(&store.Package{Source: "github", Repo: "o/r", Path: "t", Version: v, Name: "M"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := CheckUpdates(context.Background(), st, &Fetcher{Remote: rm}, time.Now()); err != nil {
		t.Fatalf("rate limit is not an error: %v", err)
	}
	if calls.Load() != 1 {
		t.Errorf("should stop at the limit: %d calls", calls.Load())
	}
	list, _ := st.ListPackages()
	for _, p := range list {
		if p.CheckedAt != nil || p.Latest != "" {
			t.Errorf("state must not change: %+v", p)
		}
	}
}
