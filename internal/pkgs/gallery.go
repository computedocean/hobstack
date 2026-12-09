package pkgs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"hobstack/internal/config"
	"hobstack/internal/skillsrc"
)

const (
	galleryTTL    = 10 * time.Minute // how long the index is kept in memory
	maxIndexBytes = 8 << 20
	gallerySchema = 1
)

// IndexEntry is one package or one mod listed in the gallery index. Kind is "package" or "mod"; an entry
// without a kind (an index written before mods existed) is a package.
type IndexEntry struct {
	Kind        string    `json:"kind,omitempty"`
	Repo        string    `json:"repo"`
	Path        string    `json:"path"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Author      string    `json:"author"`
	Version     string    `json:"version"`
	MinHobstack string    `json:"minHobstack"`
	Commit      string    `json:"commit"`
	Tags        []string  `json:"tags"`
	Kinds       []string  `json:"kinds"`
	Agents      int       `json:"agents"`
	Roles       int       `json:"roles"`
	Stars       int       `json:"stars"`
	UpdatedAt   time.Time `json:"updatedAt"`
	CreatedAt   time.Time `json:"createdAt"` // when the repo was created (the gallery's "New" sort); zero in older indexes

	// Only for mods (Kind "mod"), read from mod.json.
	Slug        string   `json:"slug,omitempty"`
	Places      []string `json:"places,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Preview     string   `json:"preview,omitempty"` // raw GitHub URL of mod.json's preview image at Commit
}

// Index is the gallery's index.json. Mods is a separate list so that released versions, which only read Packages, never see mod entries.
type Index struct {
	Schema    int          `json:"schema"`
	Generated time.Time    `json:"generated"`
	Packages  []IndexEntry `json:"packages"`
	Mods      []IndexEntry `json:"mods"`
}

// GalleryStatus says how fresh the index is: Offline = the network failed and the last good copy
// is shown; Error is then the reason.
type GalleryStatus struct {
	FetchedAt time.Time `json:"fetchedAt"`
	Offline   bool      `json:"offline"`
	Error     string    `json:"error,omitempty"`
}

// Gallery reads the community index: 10 minutes in memory, the last good copy on disk.
type Gallery struct {
	URL      string
	HTTP     *http.Client
	DiskPath string           // <data>/packages/gallery.json
	Now      func() time.Time // for tests

	mu    sync.Mutex
	idx   Index
	at    time.Time // when idx was fetched; zero = nothing in memory
	fresh bool      // idx came from the network (false = from disk, retry the network next time)
}

// NewGallery makes a Gallery that keeps its disk copy in <dataDir>/packages/gallery.json.
func NewGallery(dataDir string) *Gallery {
	return &Gallery{
		URL:      config.GalleryURL(),
		HTTP:     &http.Client{Timeout: 20 * time.Second},
		DiskPath: filepath.Join(dataDir, "packages", "gallery.json"),
		Now:      time.Now,
	}
}

// Index returns the index. Within 10 minutes of the last fetch the memory copy is returned; otherwise
// it is fetched again. If that fails, the last good copy (memory or disk) is returned with Offline set;
// with no copy at all the error is returned.
func (g *Gallery) Index(ctx context.Context) (Index, GalleryStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.Now()
	if g.fresh && now.Sub(g.at) < galleryTTL {
		return g.copyIdx(), GalleryStatus{FetchedAt: g.at}, nil
	}
	idx, err := g.fetch(ctx)
	if err == nil {
		g.idx, g.at, g.fresh = idx, now, true
		g.save(idx)
		return g.copyIdx(), GalleryStatus{FetchedAt: now}, nil
	}
	if ctx.Err() != nil {
		return Index{}, GalleryStatus{}, ctx.Err()
	}
	// the network failed: the last good copy
	if !g.at.IsZero() {
		g.fresh = false
		return g.copyIdx(), GalleryStatus{FetchedAt: g.at, Offline: true, Error: err.Error()}, nil
	}
	if disk, at, derr := g.load(); derr == nil {
		g.idx, g.at, g.fresh = disk, at, false
		return g.copyIdx(), GalleryStatus{FetchedAt: at, Offline: true, Error: err.Error()}, nil
	}
	return Index{}, GalleryStatus{}, err
}

// copyIdx returns the index with its own Packages slice, so callers may sort or filter it.
func (g *Gallery) copyIdx() Index {
	idx := g.idx
	idx.Packages = slices.Clone(idx.Packages)
	return idx
}

func (g *Gallery) fetch(ctx context.Context) (Index, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.URL, nil)
	if err != nil {
		return Index{}, err
	}
	req.Header.Set("User-Agent", "HobStack")
	client := g.HTTP
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Index{}, fmt.Errorf("cannot reach the gallery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Index{}, fmt.Errorf("the gallery answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxIndexBytes+1))
	if err != nil {
		return Index{}, err
	}
	if len(data) > maxIndexBytes {
		return Index{}, errors.New("the gallery index is too large")
	}
	return parseIndex(data)
}

// parseIndex decodes the index and drops the entries whose repo or path is not valid.
func parseIndex(data []byte) (Index, error) {
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return Index{}, fmt.Errorf("the gallery index is not valid: %w", err)
	}
	if idx.Schema > gallerySchema {
		return Index{}, errors.New("The gallery needs a newer HobStack")
	}
	idx.Packages = validEntries(idx.Packages)
	idx.Mods = validEntries(idx.Mods)
	return idx, nil
}

// validEntries keeps the entries whose repo and path are valid (never nil, so the JSON has [] not null).
func validEntries(list []IndexEntry) []IndexEntry {
	kept := []IndexEntry{}
	for _, e := range list {
		if skillsrc.ValidRepo(e.Repo) && skillsrc.ValidRepoPath(e.Path) && e.Name != "" {
			kept = append(kept, e)
		}
	}
	return kept
}

// save keeps the last good index on disk (best effort), written through a root in the packages folder.
func (g *Gallery) save(idx Index) {
	if g.DiskPath == "" {
		return
	}
	data, err := json.Marshal(idx)
	if err != nil {
		return
	}
	dir := filepath.Dir(g.DiskPath)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	name := filepath.Base(g.DiskPath)
	tmp := name + ".tmp"
	if root.WriteFile(tmp, data, 0o644) != nil {
		return
	}
	if root.Rename(tmp, name) != nil {
		root.Remove(tmp)
	}
}

// load reads the disk copy and its time (the file's modification time).
func (g *Gallery) load() (Index, time.Time, error) {
	data, err := os.ReadFile(g.DiskPath)
	if err != nil {
		return Index{}, time.Time{}, err
	}
	info, err := os.Stat(g.DiskPath)
	if err != nil {
		return Index{}, time.Time{}, err
	}
	idx, err := parseIndex(data)
	return idx, info.ModTime(), err
}
