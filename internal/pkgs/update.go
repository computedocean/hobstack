package pkgs

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"path"
	"time"

	"hobstack/internal/skillsrc"
	"hobstack/internal/store"
)

// updateRecheck is how often a package is checked for a newer version.
const updateRecheck = 24 * time.Hour

// CheckUpdates looks at the source of each GitHub package not checked in the last 24 h: the newest
// commit of its folder and, if it is new, the version in that commit's hobstack.json (only that file
// is downloaded). It stops quietly at the GitHub rate limit, without touching the packages left.
func CheckUpdates(ctx context.Context, st *store.Store, f *Fetcher, now time.Time) error {
	list, err := st.ListPackages()
	if err != nil {
		return err
	}
	for _, p := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.Source != "github" || (p.CheckedAt != nil && now.Sub(*p.CheckedAt) < updateRecheck) {
			continue
		}
		commit, version, err := latestOf(ctx, f, Source{Repo: p.Repo, Path: p.Path}, p)
		switch {
		case err == nil:
			if err := st.SetPackageLatest(p.ID, commit, version, now); err != nil {
				return err
			}
		case errors.Is(err, skillsrc.ErrRateLimited):
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, skillsrc.ErrNotFound):
			// the repo or folder is gone: remember the check, keep what we knew
			if err := st.SetPackageLatest(p.ID, p.Latest, p.LatestVersion, now); err != nil {
				return err
			}
		default:
			log.Printf("package updates: %s: %v", p.Repo, err)
		}
	}
	return nil
}

// latestOf returns the newest commit and its manifest version. When the commit is already known
// (the installed Ref, or the Latest seen before) the version we have is reused: no download.
func latestOf(ctx context.Context, f *Fetcher, src Source, p store.Package) (commit, version string, err error) {
	commit, err = f.Latest(ctx, src)
	if err != nil {
		return "", "", err
	}
	if commit == p.Latest && p.LatestVersion != "" {
		return commit, p.LatestVersion, nil
	}
	if commit == p.Ref {
		return commit, p.Version, nil
	}
	data, err := f.Remote.RawFile(ctx, src.Repo, commit, path.Join(src.Path, manifestFile), MaxManifestBytes)
	if err != nil {
		return "", "", err
	}
	m, err := Parse(data)
	if err != nil {
		// a manifest this build cannot use (e.g. it needs a newer HobStack): still remember the commit and,
		// when the JSON decodes, its version, so it is not downloaded and logged again at every check
		var head struct {
			Version string `json:"version"`
		}
		json.Unmarshal(data, &head) // a broken JSON leaves the version empty
		log.Printf("package updates: %s: the latest hobstack.json: %v", src.Repo, err)
		return commit, head.Version, nil
	}
	return commit, m.Version, nil
}

// SyncUpdates runs CheckUpdates at startup and then every hour until ctx ends.
func SyncUpdates(ctx context.Context, st *store.Store, f *Fetcher) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := CheckUpdates(ctx, st, f, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("package updates: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
