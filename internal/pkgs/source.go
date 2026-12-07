package pkgs

import (
	"fmt"
	"strings"

	"hobstack/internal/skillsrc"
)

// Source is where a package lives on GitHub: a repo and an optional folder in it.
type Source struct {
	Repo string // "owner/repo"
	Path string // "" = the repo root
}

// ParseSource accepts "owner/repo", "owner/repo/sub/dir" and
// "https://github.com/owner/repo[/tree/<ref>/sub/dir]". The ref in a tree URL is ignored:
// packages are always read at the latest commit of the default branch.
func ParseSource(s string) (Source, error) {
	s = strings.TrimSpace(s)
	rest, isURL := strings.CutPrefix(s, "https://github.com/")
	if isURL {
		s = rest
	} else if strings.Contains(s, "://") {
		return Source{}, fmt.Errorf("only github.com sources are supported")
	}
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 {
		return Source{}, fmt.Errorf("a source looks like owner/repo or owner/repo/folder")
	}
	repo := parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
	if !skillsrc.ValidRepo(repo) {
		return Source{}, fmt.Errorf("invalid repository %q", repo)
	}
	sub := parts[2:]
	if isURL && len(sub) > 0 && sub[0] == "tree" {
		if len(sub) < 2 {
			return Source{}, fmt.Errorf("the link has no branch after /tree/")
		}
		sub = sub[2:] // drop "tree" and the ref
	}
	p := strings.Join(sub, "/")
	if !skillsrc.ValidRepoPath(p) {
		return Source{}, fmt.Errorf("invalid folder %q", p)
	}
	return Source{Repo: repo, Path: p}, nil
}
