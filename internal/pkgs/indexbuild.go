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
// skipped; a failure of the search itself (rate limit included) is an error, so the caller keeps the old index.
func (b *Builder) Build(ctx context.Context) (Index, error) {
	idx := Index{Schema: gallerySchema, Generated: time.Now().UTC(), Packages: []IndexEntry{}}
	seen := map[string]bool{} // the search can repeat a repo between pages; keep the first
	for page := 1; page <= searchPages; page++ {
		var res searchResult
		q := fmt.Sprintf("/search/repositories?q=topic:hobstack-package&sort=stars&per_page=%d&page=%d", searchPerPage, page)
		data, err := b.get(ctx, b.APIURL+q)
		if err == nil {
			err = json.Unmarshal(data, &res)
		}
		if err != nil {
			return Index{}, fmt.Errorf("search page %d: %w", page, err)
		}
		if len(res.Items) == 0 {
			break
		}
		for _, it := range res.Items {
			if seen[it.FullName] {
				continue
			}
			seen[it.FullName] = true
			e, err := b.entry(ctx, it.FullName, it.DefaultBranch)
			if err != nil {
				b.logf("skipping %s: %v", it.FullName, err)
				continue
			}
			e.Stars = it.Stars
			e.UpdatedAt = it.PushedAt
			e.CreatedAt = it.CreatedAt
			idx.Packages = append(idx.Packages, e)
		}
	}
	sort.SliceStable(idx.Packages, func(i, j int) bool {
		a, c := idx.Packages[i], idx.Packages[j]
		if a.Stars != c.Stars {
			return a.Stars > c.Stars
		}
		return strings.ToLower(a.Name) < strings.ToLower(c.Name)
	})
	return idx, nil
}

// entry reads the manifest at the repo's default-branch head. The manifest is at the repo root (Path "").
func (b *Builder) entry(ctx context.Context, repo, branch string) (IndexEntry, error) {
	if !skillsrc.ValidRepo(repo) || branch == "" {
		return IndexEntry{}, fmt.Errorf("invalid repository %q", repo)
	}
	data, err := b.get(ctx, b.APIURL+"/repos/"+repo+"/commits/"+url.PathEscape(branch))
	if err != nil {
		return IndexEntry{}, fmt.Errorf("head commit: %w", err)
	}
	var c struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(data, &c); err != nil || c.SHA == "" {
		return IndexEntry{}, fmt.Errorf("head commit: unexpected answer")
	}
	raw, err := b.get(ctx, b.RawURL+"/"+repo+"/"+c.SHA+"/hobstack.json")
	if err != nil {
		return IndexEntry{}, fmt.Errorf("hobstack.json: %w", err)
	}
	m, err := Parse(raw) // enforces the size cap too
	if err != nil {
		return IndexEntry{}, err
	}
	e := IndexEntry{
		Repo: repo, Path: "", Name: m.Name, Description: m.Description, Author: m.Author,
		Version: m.Version, MinHobstack: m.MinHobstack, Commit: c.SHA,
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

// IndexChanged says whether the packages differ; Generated is ignored so the file is not
// rewritten (and committed) every 30 minutes for nothing.
func IndexChanged(old, next Index) bool {
	return old.Schema != next.Schema || !reflect.DeepEqual(old.Packages, next.Packages)
}
