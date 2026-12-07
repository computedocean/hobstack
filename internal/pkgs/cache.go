package pkgs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// maxCached is how many browsed packages stay in <data>/packages/cache/.
const maxCached = 50

// Cache keeps the packages the user looked at (hobstack.json, README, screenshot), one folder per
// (repo, path, commit), so the preview does not download again. The 50 most recently used stay.
type Cache struct {
	Dir     string // <data>/packages/cache
	Fetcher *Fetcher
	Now     func() time.Time // for tests; nil = time.Now

	mu sync.Mutex // one Get at a time: the miss path (remove, fetch, rename) and prune must not interleave
}

// commitRe: the commit comes from the untrusted gallery index and becomes part of a path.
var commitRe = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// pathFor is the folder of one package version: a short hash of repo + path, then the commit.
func (c *Cache) pathFor(src Source, commit string) string {
	sum := sha256.Sum256([]byte(src.Repo + "\x00" + src.Path))
	return filepath.Join(c.Dir, hex.EncodeToString(sum[:6])+"-"+commit)
}

// Get returns the package at commit and the folder where its files are. A hit is read from disk;
// otherwise the files are fetched into a fresh temporary folder and renamed into place (never into a
// folder that already has files). Afterwards the cache is pruned to the 50 most recently used.
func (c *Cache) Get(ctx context.Context, src Source, commit string) (*Fetched, string, error) {
	if !commitRe.MatchString(commit) {
		return nil, "", fmt.Errorf("invalid commit %q", commit)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()

	final := c.pathFor(src, commit)
	name := filepath.Base(final)
	if f, err := loadCached(final, commit); err == nil {
		t := c.now()
		root.Chtimes(name, t, t) // used now: it stays longer
		return f, final, nil
	}
	root.RemoveAll(name) // a broken copy, if any

	var rnd [6]byte
	rand.Read(rnd[:])
	tmp := ".tmp-" + hex.EncodeToString(rnd[:])
	defer root.RemoveAll(tmp) // nothing is left behind on any path (a no-op after the rename)
	f, err := c.Fetcher.GitHub(ctx, src, commit, filepath.Join(c.Dir, tmp))
	if err != nil {
		return nil, "", err
	}
	if err := root.Rename(tmp, name); err != nil {
		// another process may have put the same package there: use it if it is good
		if f, lerr := loadCached(final, commit); lerr == nil {
			return f, final, nil
		}
		return nil, "", err
	}
	t := c.now()
	root.Chtimes(name, t, t)
	c.prune(root)
	return f, final, nil
}

// Lookup returns a package version only if it is already in the cache (nothing is downloaded);
// a miss or a broken copy is an error.
func (c *Cache) Lookup(src Source, commit string) (*Fetched, string, error) {
	if !commitRe.MatchString(commit) {
		return nil, "", fmt.Errorf("invalid commit %q", commit)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	dir := c.pathFor(src, commit)
	f, err := loadCached(dir, commit)
	if err != nil {
		return nil, "", err
	}
	return f, dir, nil
}

// loadCached reads a cached package folder back.
func loadCached(dir, commit string) (*Fetched, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readRegular(root, manifestFile, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	out := &Fetched{Commit: commit}
	if out.Manifest, err = Parse(data); err != nil {
		return nil, err
	}
	if readme, err := readRegular(root, readmeFile, MaxReadmeBytes); err == nil {
		out.Readme = readme
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, shot := range screenshotFiles {
		if _, err := root.Lstat(shot); err == nil {
			out.Screenshot = shot
			break
		}
	}
	return out, nil
}

// prune removes the oldest folders over the limit (temporary .tmp- folders are not counted).
func (c *Cache) prune(root *os.Root) {
	entries, err := os.ReadDir(c.Dir)
	if err != nil {
		return
	}
	type cached struct {
		name string
		at   time.Time
	}
	var dirs []cached
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
			continue
		}
		if info, err := e.Info(); err == nil {
			dirs = append(dirs, cached{e.Name(), info.ModTime()})
		}
	}
	if len(dirs) <= maxCached {
		return
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].at.Before(dirs[j].at) })
	for _, d := range dirs[:len(dirs)-maxCached] {
		if err := root.RemoveAll(d.name); err != nil {
			log.Printf("packages cache: %v", err)
		}
	}
}
