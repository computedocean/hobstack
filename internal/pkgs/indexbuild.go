package pkgs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"

	"hobstack/internal/mods"
	"hobstack/internal/skillsrc"
)

const (
	searchPages    = 10 // the search API returns at most 1000 results anyway
	searchPerPage  = 100
	maxAPIResponse = 4 << 20
)

// Builder makes the gallery index from the GitHub repos tagged with the topic hobstack-package.
// It runs in the gallery's Action (cmd/hobstack-gallery), not inside the app.
type Builder struct {
	APIURL string // https://api.github.com
	RawURL string // https://raw.githubusercontent.com
	Token  string // optional; without it the search is rate limited much harder
	HTTP   *http.Client
	Log    func(format string, args ...any)
	// PrevMods is the mod list of the index built last time (nil = none). When the mod search fails, the
	// build keeps it instead of failing, so the packages still update.
	PrevMods []IndexEntry
}

type searchResult struct {
	Items []struct {
		FullName      string    `json:"full_name"`
		DefaultBranch string    `json:"default_branch"`
		Stars         int       `json:"stargazers_count"`
		PushedAt      time.Time `json:"pushed_at"`
		CreatedAt     time.Time `json:"created_at"`
	} `json:"items"`
}

// Build searches the repos and reads each hobstack.json. A problem with one repo is logged and the repo
// skipped; a failure of the package search itself (rate limit included) is an error, so the caller keeps the
// old index. A failure of the mod search is only logged: the mods stay as in PrevMods (or empty).
func (b *Builder) Build(ctx context.Context) (Index, error) {
	idx := Index{Schema: gallerySchema, Generated: time.Now().UTC(), Packages: []IndexEntry{}, Mods: []IndexEntry{}}
	// Packages and mods are searched by their own topic. A repo is kept once per kind (it may hold both).
	for _, kind := range []string{"package", "mod"} {
		into := &idx.Packages
		if kind == "mod" {
			into = &idx.Mods
		}
		if err := b.collect(ctx, into, kind); err != nil {
			if kind == "package" {
				return Index{}, err
			}
			b.logf("mods: search failed, keeping the previous %d mods: %v", len(b.PrevMods), err)
			idx.Mods = append([]IndexEntry{}, b.PrevMods...)
		}
	}
	for _, list := range [][]IndexEntry{idx.Packages, idx.Mods} {
		sort.SliceStable(list, func(i, j int) bool {
			a, c := list[i], list[j]
			if a.Stars != c.Stars {
				return a.Stars > c.Stars
			}
			return strings.ToLower(a.Name) < strings.ToLower(c.Name)
		})
	}
	return idx, nil
}

// collect adds the entries of one kind ("package" or "mod") found by the topic search.
func (b *Builder) collect(ctx context.Context, into *[]IndexEntry, kind string) error {
	seen := map[string]bool{} // the search can repeat a repo between pages; keep the first
	for page := 1; page <= searchPages; page++ {
		var res searchResult
		q := fmt.Sprintf("/search/repositories?q=topic:hobstack-%s&sort=stars&per_page=%d&page=%d", kind, searchPerPage, page)
		data, err := b.get(ctx, b.APIURL+q)
		if err == nil {
			err = json.Unmarshal(data, &res)
		}
		if err != nil {
			return fmt.Errorf("search page %d: %w", page, err)
		}
		if len(res.Items) == 0 {
			break
		}
		for _, it := range res.Items {
			if seen[it.FullName] {
				continue
			}
			seen[it.FullName] = true
			var e IndexEntry
			if kind == "mod" {
				e, err = b.modEntry(ctx, it.FullName, it.DefaultBranch)
			} else {
				e, err = b.entry(ctx, it.FullName, it.DefaultBranch)
			}
			if err != nil {
				b.logf("skipping %s: %v", it.FullName, err)
				continue
			}
			e.Stars = it.Stars
			e.UpdatedAt = it.PushedAt
			e.CreatedAt = it.CreatedAt
			*into = append(*into, e)
		}
	}
	return nil
}

// headCommit returns the sha of the default branch's head.
func (b *Builder) headCommit(ctx context.Context, repo, branch string) (string, error) {
	if !skillsrc.ValidRepo(repo) || branch == "" {
		return "", fmt.Errorf("invalid repository %q", repo)
	}
	data, err := b.get(ctx, b.APIURL+"/repos/"+repo+"/commits/"+url.PathEscape(branch))
	if err != nil {
		return "", fmt.Errorf("head commit: %w", err)
	}
	var c struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(data, &c); err != nil || c.SHA == "" {
		return "", fmt.Errorf("head commit: unexpected answer")
	}
	return c.SHA, nil
}

// modEntry reads mod.json at the repo's default-branch head (the mod is at the repo root, like packages).
func (b *Builder) modEntry(ctx context.Context, repo, branch string) (IndexEntry, error) {
	sha, err := b.headCommit(ctx, repo, branch)
	if err != nil {
		return IndexEntry{}, err
	}
	raw, err := b.get(ctx, b.RawURL+"/"+repo+"/"+sha+"/mod.json")
	if err != nil {
		return IndexEntry{}, fmt.Errorf("mod.json: %w", err)
	}
	m, err := mods.Parse(raw, "dev") // "dev" skips the minHobstack check: the app checks it at install
	if err != nil {
		return IndexEntry{}, err
	}
	e := IndexEntry{
		Kind: "mod", Repo: repo, Name: m.Name, Slug: m.Slug, Description: m.Description, Author: m.Author,
		Version: m.Version, MinHobstack: m.MinHobstack, Commit: sha,
		Places: m.Places, Permissions: m.Permissions,
	}
	if m.Preview != "" && !strings.Contains(m.Preview, "..") && !strings.HasPrefix(m.Preview, "/") {
		e.Preview = b.RawURL + "/" + repo + "/" + sha + "/" + m.Preview
	}
	return e, nil
}

// entry reads the manifest at the repo's default-branch head. The manifest is at the repo root (Path "").
func (b *Builder) entry(ctx context.Context, repo, branch string) (IndexEntry, error) {
	sha, err := b.headCommit(ctx, repo, branch)
	if err != nil {
		return IndexEntry{}, err
	}
	raw, err := b.get(ctx, b.RawURL+"/"+repo+"/"+sha+"/hobstack.json")
	if err != nil {
		return IndexEntry{}, fmt.Errorf("hobstack.json: %w", err)
	}
	m, err := Parse(raw) // enforces the size cap too
	if err != nil {
		return IndexEntry{}, err
	}
	e := IndexEntry{
		Kind: "package", Repo: repo, Path: "", Name: m.Name, Description: m.Description, Author: m.Author,
		Version: m.Version, MinHobstack: m.MinHobstack, Commit: sha,
		Tags: m.Tags, Kinds: m.Kinds(), Roles: len(m.Roles),
	}
	if e.Tags == nil {
		e.Tags = []string{}
	}
	if m.Team != nil {
		e.Agents = len(m.Team.Agents)
	}
	return e, nil
}

// get reads one URL (a 200 answer, at most maxAPIResponse bytes). A 403/429 from the search API
// (rate limit) comes back as an error like any other non-200 status.
func (b *Builder) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "hobstack-gallery")
	if b.Token != "" {
		req.Header.Set("Authorization", "Bearer "+b.Token)
	}
	resp, err := b.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse))
}

func (b *Builder) logf(format string, args ...any) {
	if b.Log != nil {
		b.Log(format, args...)
	}
}

// IndexChanged says whether the packages or mods differ; Generated is ignored so the file is not
// rewritten (and committed) every 30 minutes for nothing.
func IndexChanged(old, next Index) bool {
	return old.Schema != next.Schema || !reflect.DeepEqual(old.Packages, next.Packages) || !reflect.DeepEqual(old.Mods, next.Mods)
}
