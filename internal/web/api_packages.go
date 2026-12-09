package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"hobstack/internal/pkgs"
	"hobstack/internal/selfupdate"
	wizard "hobstack/internal/setup" // alias: in the web package, "setup" is a test helper
	"hobstack/internal/skillsrc"
	"hobstack/internal/store"
)

// Community packages: the gallery (browsing reads through the cache, nothing is installed), installing a
// package (a packages row + its files in <data>/packages/<id>/), the preview of applying it to a project
// and the apply itself.

// SetPackages enables the gallery and the packages; dataDir is the app's data folder (~/.hobstack).
func (s *Server) SetPackages(dataDir string, f *pkgs.Fetcher) {
	s.pkgDir = filepath.Join(dataDir, "packages")
	s.fetcher = f
	s.gallery = pkgs.NewGallery(dataDir)
	s.pkgCache = &pkgs.Cache{Dir: filepath.Join(s.pkgDir, "cache"), Fetcher: f}
}

// the files a package folder may hold (as pkgs writes them)
var packageFiles = []string{"hobstack.json", "README.md", "screenshot.png", "screenshot.jpg", "screenshot.webp"}

// commitRe: a commit from the query string becomes part of a cache path (pkgs.Cache checks it too).
var pkgCommitRe = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// packagesReady answers 503 when SetPackages was not called (some tests).
func (s *Server) packagesReady(w http.ResponseWriter) bool {
	if s.fetcher == nil {
		writeErr(w, http.StatusServiceUnavailable, "packages are not available")
		return false
	}
	return true
}

// packageErr translates the errors of fetching a package: GitHub's as for skills, an invalid hobstack.json
// and the other fetch errors (no hobstack.json, a link in the folder) as 422 with the message.
func packageErr(w http.ResponseWriter, err error) {
	var me pkgs.ManifestError
	var br badRequest
	switch {
	case errors.As(err, &br):
		writeErr(w, http.StatusBadRequest, br.Error())
	case errors.As(err, &me):
		writeErr(w, http.StatusUnprocessableEntity, me.Error())
	case errors.Is(err, skillsrc.ErrRateLimited), errors.Is(err, skillsrc.ErrNotFound),
		errors.Is(err, skillsrc.ErrUnavailable), errors.Is(err, skillsrc.ErrTooLarge),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		remoteErr(w, err, "")
	default:
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	}
}

// --- the gallery ---

// installedView is a package in the gallery's "Your packages".
type installedView struct {
	ID      int64  `json:"id"`
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Version string `json:"version"`
	Uses    int    `json:"uses"`
}

func (s *Server) getGallery(w http.ResponseWriter, r *http.Request) {
	if !s.packagesReady(w) {
		return
	}
	idx, status, err := s.gallery.Index(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	list, err := s.st.ListPackages()
	if err != nil {
		fail(w, err)
		return
	}
	installed := []installedView{}
	for _, p := range list {
		uses, err := s.st.PackageUses(p.ID)
		if err != nil {
			fail(w, err)
			return
		}
		installed = append(installed, installedView{ID: p.ID, Repo: p.Repo, Path: p.Path, Version: p.Version, Uses: uses})
	}
	if idx.Packages == nil {
		idx.Packages = []pkgs.IndexEntry{}
	}
	if idx.Mods == nil {
		idx.Mods = []pkgs.IndexEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"index": idx, "status": status, "installed": installed})
}

// sourceQuery reads ?repo=&path=&commit= (commit "" = the latest commit of the package's folder).
func (s *Server) sourceQuery(r *http.Request) (pkgs.Source, string, error) {
	q := r.URL.Query()
	src := pkgs.Source{Repo: q.Get("repo"), Path: strings.Trim(q.Get("path"), "/")}
	if !skillsrc.ValidRepo(src.Repo) || !skillsrc.ValidRepoPath(src.Path) {
		return src, "", badRequest("invalid repository or folder")
	}
	commit := q.Get("commit")
	if commit == "" {
		latest, err := s.fetcher.Latest(r.Context(), src)
		return src, latest, err
	}
	if !pkgCommitRe.MatchString(commit) {
		return src, "", badRequest("invalid commit")
	}
	return src, commit, nil
}

// getGalleryPackage reads a package from GitHub into the browsing cache (nothing is installed).
func (s *Server) getGalleryPackage(w http.ResponseWriter, r *http.Request) {
	if !s.packagesReady(w) {
		return
	}
	src, commit, err := s.sourceQuery(r)
	if err != nil {
		packageErr(w, err)
		return
	}
	f, _, err := s.pkgCache.Get(r.Context(), src, commit)
	if err != nil {
		packageErr(w, err)
		return
	}
	installed, err := s.installedVersion("github", src, f.Manifest.Version)
	if err != nil {
		fail(w, err)
		return
	}
	shot := ""
	if f.Screenshot != "" {
		shot = "/api/gallery/package/screenshot?" + url.Values{"repo": {src.Repo}, "path": {src.Path}, "commit": {commit}}.Encode()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"manifest":      f.Manifest,
		"readme":        string(f.Readme),
		"screenshotUrl": shot,
		"kinds":         f.Manifest.Kinds(),
		"source":        map[string]string{"repo": src.Repo, "path": src.Path, "commit": commit},
		"installedId":   installed,
	})
}

func (s *Server) galleryScreenshot(w http.ResponseWriter, r *http.Request) {
	if !s.packagesReady(w) {
		return
	}
	src, commit, err := s.sourceQuery(r)
	if err != nil {
		packageErr(w, err)
		return
	}
	f, dir, err := s.pkgCache.Get(r.Context(), src, commit)
	if err != nil {
		packageErr(w, err)
		return
	}
	serveScreenshot(w, dir, f.Screenshot)
}

// serveScreenshot sends the package's screenshot as an image, sandboxed (it is content from a stranger).
func serveScreenshot(w http.ResponseWriter, dir, name string) {
	types := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp"}
	ctype := types[path.Ext(name)]
	if name == "" || ctype == "" {
		writeErr(w, http.StatusNotFound, "the package has no screenshot")
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		writeErr(w, http.StatusNotFound, "the package has no screenshot")
		return
	}
	defer root.Close()
	data, err := root.ReadFile(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "the package has no screenshot")
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

// installedVersion: the id of the installed package with this source and version, 0 = none.
func (s *Server) installedVersion(source string, src pkgs.Source, version string) (int64, error) {
	list, err := s.st.ListPackages()
	if err != nil {
		return 0, err
	}
	for _, p := range list {
		if p.Source == source && p.Repo == src.Repo && p.Path == src.Path && p.Version == version {
			return p.ID, nil
		}
	}
	return 0, nil
}

// --- installed packages ---

// packageView is an installed package with the number of projects it was applied to.
type packageView struct {
	store.Package
	Uses int `json:"uses"`
}

func (s *Server) viewPackage(p store.Package) (packageView, error) {
	uses, err := s.st.PackageUses(p.ID)
	return packageView{Package: p, Uses: uses}, err
}

// installPackage: POST {url} (a GitHub link or owner/repo[/folder]), {folder} (an absolute local path) or
// {repo, path, commit} (a gallery card). 201 with the new package, 200 when that version is already installed.
func (s *Server) installPackage(w http.ResponseWriter, r *http.Request) {
	if !s.packagesReady(w) {
		return
	}
	var in struct {
		URL    string `json:"url"`
		Folder string `json:"folder"`
		Repo   string `json:"repo"`
		Path   string `json:"path"`
		Commit string `json:"commit"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	var row store.Package
	var fill func(dir string) (*pkgs.Fetched, error)
	switch {
	case strings.TrimSpace(in.URL) != "" || in.Repo != "":
		src, commit, err := s.githubSource(r.Context(), in.URL, in.Repo, in.Path, in.Commit)
		if err != nil {
			packageErr(w, err)
			return
		}
		row = store.Package{Source: "github", Repo: src.Repo, Path: src.Path, Ref: commit}
		fill = func(dir string) (*pkgs.Fetched, error) {
			f, cached, err := s.pkgCache.Get(r.Context(), src, commit)
			if err != nil {
				return nil, err
			}
			return f, copyPackageFiles(cached, dir)
		}
	case in.Folder != "":
		if !filepath.IsAbs(in.Folder) {
			fail(w, badRequest("the folder must be an absolute path"))
			return
		}
		row = store.Package{Source: "local", Path: filepath.Clean(in.Folder)}
		fill = func(dir string) (*pkgs.Fetched, error) { return pkgs.ReadFolder(row.Path, dir) }
	default:
		fail(w, badRequest("give a GitHub link, a folder or a repository"))
		return
	}
	p, created, err := s.addPackage(row, fill)
	if err != nil {
		packageErr(w, err)
		return
	}
	view, err := s.viewPackage(p)
	if err != nil {
		fail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"package": view})
}

// githubSource: the source and commit from a link, or from repo / path / commit ("" = the latest commit).
func (s *Server) githubSource(ctx context.Context, link, repo, dir, commit string) (pkgs.Source, string, error) {
	var src pkgs.Source
	if strings.TrimSpace(link) != "" {
		var err error
		if src, err = pkgs.ParseSource(link); err != nil {
			return src, "", badRequest(err.Error())
		}
		commit = ""
	} else {
		src = pkgs.Source{Repo: repo, Path: strings.Trim(dir, "/")}
		if !skillsrc.ValidRepo(src.Repo) || !skillsrc.ValidRepoPath(src.Path) {
			return src, "", badRequest("invalid repository or folder")
		}
	}
	if commit == "" {
		latest, err := s.fetcher.Latest(ctx, src)
		return src, latest, err
	}
	if !pkgCommitRe.MatchString(commit) {
		return src, "", badRequest("invalid commit")
	}
	return src, commit, nil
}

// addPackage writes the package files into a fresh staging folder (fill), then saves the row and moves the
// folder to <data>/packages/<id>. An already installed version keeps its row and files (created = false).
// On any error nothing stays behind.
func (s *Server) addPackage(p store.Package, fill func(dir string) (*pkgs.Fetched, error)) (store.Package, bool, error) {
	if err := os.MkdirAll(s.pkgDir, 0o755); err != nil {
		return p, false, err
	}
	root, err := os.OpenRoot(s.pkgDir)
	if err != nil {
		return p, false, err
	}
	defer root.Close()
	var rnd [6]byte
	rand.Read(rnd[:])
	staging := ".staging-" + hex.EncodeToString(rnd[:])
	defer root.RemoveAll(staging) // a no-op after the rename

	f, err := fill(filepath.Join(s.pkgDir, staging))
	if err != nil {
		return p, false, err
	}
	raw, err := root.ReadFile(path.Join(staging, "hobstack.json"))
	if err != nil {
		return p, false, err
	}
	m := f.Manifest
	p.Version, p.Name, p.Description, p.Author, p.Manifest = m.Version, m.Name, m.Description, m.Author, raw
	if p.Source == "local" {
		// a local folder has no commit: the ref is a hash of all its package files, so any edit shows
		if p.Ref, err = hashPackageFiles(root, staging); err != nil {
			return p, false, err
		}
	}

	id, err := s.installedVersion(p.Source, pkgs.Source{Repo: p.Repo, Path: p.Path}, p.Version)
	if err != nil {
		return p, false, err
	}
	if id == 0 {
		if err := s.st.AddPackage(&p); err != nil {
			return p, false, err
		}
		if p.FetchedAt != nil { // a new row: its files go to <data>/packages/<id>
			name := strconv.FormatInt(p.ID, 10)
			if err := root.Rename(staging, name); err != nil {
				s.st.DeletePackage(p.ID)
				return p, false, err
			}
			p.Dir = filepath.ToSlash(filepath.Join("packages", name)) // relative to the data folder
			if err := s.st.SetPackageDir(p.ID, p.Dir); err != nil {
				return p, false, err
			}
			return p, true, nil
		}
		id = p.ID // AddPackage found the row (installed meanwhile): treat it as installed
	}

	old, err := s.st.GetPackage(id)
	if err != nil || old.Ref == p.Ref {
		return old, false, err // the same content: keep the row and its files
	}
	// the same version with other content (a local folder edited without a version bump, a new commit
	// under the same version): replace the files and the row's content in place, keeping the id
	if err := replacePackageFiles(root, staging, strconv.FormatInt(id, 10)); err != nil {
		return old, false, err
	}
	if err := s.st.UpdatePackageContent(id, &p); err != nil {
		return old, false, err
	}
	updated, err := s.st.GetPackage(id)
	return updated, false, err
}

// hashPackageFiles is the sha256 of the package files in dir (inside root): each present file's name and
// content, in the order of packageFiles.
func hashPackageFiles(root *os.Root, dir string) (string, error) {
	h := sha256.New()
	for _, name := range packageFiles {
		data, err := root.ReadFile(path.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// replacePackageFiles puts the staging folder in the place of an installed package's folder (both inside
// root). The old folder is moved aside first and put back if the swap fails.
func replacePackageFiles(root *os.Root, staging, name string) error {
	aside := staging + "-old"
	hadOld := true
	if err := root.Rename(name, aside); errors.Is(err, os.ErrNotExist) {
		hadOld = false // the files were gone: the new ones just take the place
	} else if err != nil {
		return err
	}
	if err := root.Rename(staging, name); err != nil {
		if hadOld {
			root.Rename(aside, name)
		}
		return err
	}
	if hadOld {
		root.RemoveAll(aside)
	}
	return nil
}

// --- Share as template ---

// shareSource loads what pkgs.Export reads: the project's own rules (not the global ones) and the active memory.
func (s *Server) shareSource(pid int64) (pkgs.ShareSource, error) {
	var src pkgs.ShareSource
	var err error
	if src.Project, err = s.st.GetProject(pid); err != nil {
		return src, err
	}
	if src.Agents, err = s.st.ListAgents(pid); err != nil {
		return src, err
	}
	if src.Stages, err = s.st.ListStages(pid); err != nil {
		return src, err
	}
	if src.Recurring, err = s.st.ListRecurring(pid); err != nil {
		return src, err
	}
	if src.Rules, err = s.st.CommandRules(pid); err != nil {
		return src, err
	}
	if src.Memory, err = s.st.ListMemory(pid, false); err != nil {
		return src, err
	}
	// without the home folder the scan cannot find the personal paths (only "~/"): the share still works,
	// and the log says why once
	if src.Home, err = s.home(); err != nil {
		src.Home = ""
		s.homeWarn.Do(func() { log.Printf("share: the home folder is unknown, the scan skips home paths: %v", err) })
	}
	return src, nil
}

// sharePreview is the answer of the preview: the manifest, its README and the warnings.
func sharePreview(src pkgs.ShareSource, picks pkgs.SharePicks) (map[string]any, error) {
	m, warns, err := pkgs.Export(src, picks)
	if err != nil {
		return nil, err
	}
	if warns == nil {
		warns = []pkgs.Warning{}
	}
	return map[string]any{"manifest": m, "readme": pkgs.Readme(m), "warnings": warns}, nil
}

// getShare is the draft of the share form: default picks, what they give and the state of `gh`.
func (s *Server) getShare(w http.ResponseWriter, r *http.Request) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	src, err := s.shareSource(pid)
	if err != nil {
		fail(w, err)
		return
	}
	last, err := s.st.LastPublished(pid)
	if err != nil {
		fail(w, err)
		return
	}
	picks := pkgs.DefaultPicks(src, last)
	out, err := sharePreview(src, picks)
	if err != nil {
		// a project with nothing to share yet still gets its form; the error is shown beside it
		out = map[string]any{"manifest": nil, "readme": "", "warnings": []pkgs.Warning{}, "error": err.Error()}
	}
	out["picks"] = picks
	out["gh"] = s.ghStatus(r)
	writeJSON(w, http.StatusOK, out)
}

type sharePicksIn struct {
	Picks  pkgs.SharePicks `json:"picks"`
	Readme string          `json:"readme"`
	Dir    string          `json:"dir"`
}

func (s *Server) previewShare(w http.ResponseWriter, r *http.Request) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var in sharePicksIn
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	src, err := s.shareSource(pid)
	if err != nil {
		fail(w, err)
		return
	}
	out, err := sharePreview(src, in.Picks)
	if err != nil {
		packageErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// shareDraft is what a save or a publish writes: the exported manifest, the folder and the README.
type shareDraft struct {
	m      *pkgs.Manifest
	dir    string
	readme string
}

// prepareShare exports the picks and picks the folder (default ~/HobStack/packages/<slug>/, see
// defaultShareDir) and the README (the user's edited one, else the generated one). Nothing is written yet.
// It answers the error itself.
func (s *Server) prepareShare(w http.ResponseWriter, pid int64, in sharePicksIn) (shareDraft, bool) {
	var d shareDraft
	src, err := s.shareSource(pid)
	if err != nil {
		fail(w, err)
		return d, false
	}
	if d.m, _, err = pkgs.Export(src, in.Picks); err != nil {
		packageErr(w, err)
		return d, false
	}
	d.dir = strings.TrimSpace(in.Dir)
	if d.dir == "" {
		if d.dir, err = s.defaultShareDir(pid, d.m); err != nil {
			fail(w, err)
			return d, false
		}
	} else if !filepath.IsAbs(d.dir) {
		fail(w, badRequest("the folder must be an absolute path"))
		return d, false
	}
	d.dir = filepath.Clean(d.dir)
	d.readme = in.Readme
	if strings.TrimSpace(d.readme) == "" {
		d.readme = pkgs.Readme(d.m)
	}
	if len(d.readme) > pkgs.MaxReadmeBytes {
		fail(w, badRequest(fmt.Sprintf("the README is larger than %d KB", pkgs.MaxReadmeBytes>>10)))
		return d, false
	}
	return d, true
}

// defaultShareDir is ~/HobStack/packages/<slug>, or <slug>-<project id> when another project already
// published from that folder (two projects never share a package folder by default).
func (s *Server) defaultShareDir(pid int64, m *pkgs.Manifest) (string, error) {
	home, err := s.home()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "HobStack", "packages", shareSlug(m))
	others, err := s.st.PublishedByOthers(pid)
	if err != nil {
		return "", err
	}
	for _, o := range others {
		if samePath(o.Path, dir) {
			return dir + "-" + strconv.FormatInt(pid, 10), nil
		}
	}
	return dir, nil
}

// shareSlug is the folder and repo name of a package ("package" for a name with no usable letters).
func shareSlug(m *pkgs.Manifest) string {
	if slug := pkgs.Slug(m.Name); slug != "" {
		return slug
	}
	return "package"
}

// samePath compares two folders, ignoring case (macOS and Windows folders usually do).
func samePath(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// writeShareDraft writes hobstack.json and README.md to the draft's folder. It answers the error itself.
func writeShareDraft(w http.ResponseWriter, d shareDraft) bool {
	if err := pkgs.WritePackage(d.dir, d.m, d.readme); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return false
	}
	return true
}

// saveShare writes the package to a folder and reveals it.
func (s *Server) saveShare(w http.ResponseWriter, r *http.Request) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var in sharePicksIn
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	d, ok := s.prepareShare(w, pid, in)
	if !ok || !writeShareDraft(w, d) {
		return
	}
	if s.opener != nil {
		if err := s.opener.Reveal(d.dir); err != nil {
			log.Printf("share: reveal %s: %v", d.dir, err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": d.dir})
}

// publishTimeout bounds a whole publish (git + gh, which pushes over the network).
const publishTimeout = 2 * time.Minute

// ghClient is the GH used by the share routes: the injected one in tests, otherwise the real gh.
func (s *Server) ghClient() pkgs.GH {
	if s.newGH != nil {
		return s.newGH()
	}
	return pkgs.NewGH(s.ghBin())
}

// ghBin is the path of gh ("" = not installed); tests replace findGH so none of them looks for or runs gh.
func (s *Server) ghBin() string {
	if s.findGH != nil {
		return s.findGH()
	}
	return pkgs.FindGH()
}

// ghStatus is the "gh" part of the share draft; a missing or logged out gh never fails the draft.
func (s *Server) ghStatus(r *http.Request) map[string]any {
	st := map[string]any{"found": false, "login": "", "error": ""}
	if s.newGH == nil && s.ghBin() == "" {
		return st
	}
	st["found"] = true
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	login, err := s.ghClient().Login(ctx)
	if err != nil {
		st["error"] = err.Error()
		return st
	}
	st["login"] = login
	return st
}

// publishShare saves the package, then publishes it to GitHub through gh and records where. Everything that
// can be refused is checked before a file is written: the version (a re-publish), the folder of the last
// publish (still a git repo), and on a first publish the folder and the repo (not another project's).
func (s *Server) publishShare(w http.ResponseWriter, r *http.Request) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var in sharePicksIn
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	last, err := s.st.LastPublished(pid)
	if err != nil {
		fail(w, err)
		return
	}
	if last != nil && last.Path != "" {
		// a re-publish pushes from the folder the repo was made in, whatever dir the request names
		in.Dir = last.Path
	}
	d, ok := s.prepareShare(w, pid, in)
	if !ok {
		return
	}
	if last != nil {
		if !selfupdate.Newer(d.m.Version, last.Version) {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Sprintf("version must be higher than %s", last.Version))
			return
		}
		if _, err := os.Stat(filepath.Join(d.dir, ".git")); last.Path != "" && err != nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("The folder of the last publish is gone: %s (it is no longer a git "+
				"repository). Put the repo back there (git clone https://github.com/%s.git \"%s\"), then publish again.",
				d.dir, last.Repo, d.dir))
			return
		}
	}

	// the publish goes on when the page is closed: not the request's context, only the timeout
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	gh := s.ghClient()
	if last == nil {
		msg, err := s.firstPublishConflict(ctx, gh, pid, d)
		if err != nil {
			fail(w, err)
			return
		}
		if msg != "" {
			writeErr(w, http.StatusConflict, msg)
			return
		}
	}
	if !writeShareDraft(w, d) {
		return
	}
	res, err := pkgs.Publish(ctx, gh, d.dir, d.m, last)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "output": res.Output})
		return
	}
	// only after every command worked
	if err := s.st.RecordPublished(store.PublishedPackage{ProjectID: pid, Repo: res.Repo, Path: d.dir, Version: d.m.Version}); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": res.Repo, "url": res.URL, "output": res.Output})
}

// errSharedPublish is the answer when a first publish would reuse another project's folder or repo.
const errSharedPublish = "Another project already published from this folder or to this repo; change the package name or pick another folder"

// firstPublishConflict says why a project's first publish must not go on ("" = it may): another project
// published from the same folder or to the same repo (<login>/<slug>), or the folder is already a git repo
// connected to another repo. An origin that is the repo this publish makes is fine: an earlier attempt that
// failed half-way left it. Without a gh login the repo is not compared (Publish fails on the login anyway).
func (s *Server) firstPublishConflict(ctx context.Context, gh pkgs.GH, pid int64, d shareDraft) (string, error) {
	repo := ""
	if login, err := gh.Login(ctx); err == nil {
		repo = login + "/" + shareSlug(d.m)
	}
	others, err := s.st.PublishedByOthers(pid)
	if err != nil {
		return "", err
	}
	for _, o := range others {
		if samePath(o.Path, d.dir) || (repo != "" && strings.EqualFold(o.Repo, repo)) {
			return errSharedPublish, nil
		}
	}
	if _, err := os.Stat(filepath.Join(d.dir, ".git")); err != nil {
		return "", nil // not a git repo yet
	}
	out, err := gh.Git(ctx, d.dir, "remote", "get-url", "origin")
	if err != nil {
		return "", nil // a repo with no origin: an earlier attempt stopped before the GitHub repo was made
	}
	if origin := githubRepoOf(out); repo == "" || !strings.EqualFold(origin, repo) {
		return fmt.Sprintf("The folder %s is already a git repository connected to %s; pick another folder",
			d.dir, strings.TrimSpace(out)), nil
	}
	return "", nil
}

// githubRepoOf turns a git remote URL into "owner/name" for github.com (https or ssh, with or without .git);
// "" for anything else.
func githubRepoOf(remote string) string {
	u := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(remote), "/"), ".git")
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "ssh://git@github.com/", "git@github.com:"} {
		if rest, ok := strings.CutPrefix(u, prefix); ok && strings.Count(rest, "/") == 1 {
			return rest
		}
	}
	return ""
}

// copyPackageFiles copies the package files from one folder into another (both through a root).
func copyPackageFiles(from, to string) error {
	src, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	dst, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, name := range packageFiles {
		info, err := src.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", name)
		}
		data, err := src.ReadFile(name)
		if err != nil {
			return err
		}
		if err := dst.WriteFile(name, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) listPackages(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListPackages()
	if err != nil {
		fail(w, err)
		return
	}
	out := []packageView{}
	for _, p := range list {
		v, err := s.viewPackage(p)
		if err != nil {
			fail(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// getPackage: the package with its parsed manifest and README (the same shape as a gallery package).
func (s *Server) getPackage(w http.ResponseWriter, r *http.Request) {
	p, m, ok := s.loadPackage(w, r)
	if !ok {
		return
	}
	view, err := s.viewPackage(p)
	if err != nil {
		fail(w, err)
		return
	}
	readme, shot := "", ""
	if root, err := os.OpenRoot(s.packageDir(p.ID)); err == nil {
		if data, err := root.ReadFile("README.md"); err == nil {
			readme = string(data)
		}
		if screenshotIn(root) != "" {
			shot = "/api/packages/" + strconv.FormatInt(p.ID, 10) + "/screenshot"
		}
		root.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"package": view, "manifest": m, "readme": readme,
		"screenshotUrl": shot, "kinds": m.Kinds()})
}

func (s *Server) packageScreenshot(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	dir := s.packageDir(id)
	name := ""
	if root, err := os.OpenRoot(dir); err == nil {
		name = screenshotIn(root)
		root.Close()
	}
	serveScreenshot(w, dir, name)
}

// screenshotIn: the name of the screenshot in a package folder, "" = none.
func screenshotIn(root *os.Root) string {
	for _, name := range packageFiles[2:] {
		if _, err := root.Lstat(name); err == nil {
			return name
		}
	}
	return ""
}

// packageDir: where an installed package's files are.
func (s *Server) packageDir(id int64) string {
	return filepath.Join(s.pkgDir, strconv.FormatInt(id, 10))
}

// deletePackage removes the row and its files; the projects keep what was applied.
func (s *Server) deletePackage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.st.DeletePackage(id); err != nil {
		fail(w, err)
		return
	}
	if s.pkgDir != "" {
		if root, err := os.OpenRoot(s.pkgDir); err == nil {
			root.RemoveAll(strconv.FormatInt(id, 10))
			root.Close()
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// loadPackage reads the package of the path and parses its manifest (an answer is written on failure).
func (s *Server) loadPackage(w http.ResponseWriter, r *http.Request) (store.Package, *pkgs.Manifest, bool) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return store.Package{}, nil, false
	}
	return s.loadPackageByID(w, id)
}

// loadPackageByID reads the package id and parses its manifest (an answer is written on failure).
func (s *Server) loadPackageByID(w http.ResponseWriter, id int64) (store.Package, *pkgs.Manifest, bool) {
	p, err := s.st.GetPackage(id)
	if err != nil {
		fail(w, err)
		return p, nil, false
	}
	m, err := pkgs.Parse(p.Manifest)
	if err != nil {
		packageErr(w, err)
		return p, nil, false
	}
	return p, m, true
}

// --- preview and apply ---

// packageTarget reads the project as the planner needs it (only live agents).
func (s *Server) packageTarget(pid int64) (pkgs.Target, error) {
	var t pkgs.Target
	var err error
	if t.Project, err = s.st.GetProject(pid); err != nil {
		return t, err
	}
	if t.Agents, err = s.st.ListAgents(pid); err != nil {
		return t, err
	}
	if t.Stages, err = s.st.ListStages(pid); err != nil {
		return t, err
	}
	if t.ProjectRules, err = s.st.CommandRules(pid); err != nil {
		return t, err
	}
	if t.GlobalRules, err = s.st.CommandRules(0); err != nil {
		return t, err
	}
	mem, err := s.st.ListMemory(pid, false)
	if err != nil {
		return t, err
	}
	t.MemoryKeys = map[string]bool{}
	for _, e := range mem {
		t.MemoryKeys[e.Key] = true
	}
	return t, nil
}

// previewHash: the sha256 of the preview's JSON; the apply compares it with a fresh plan.
func previewHash(pv pkgs.Preview) string {
	data, _ := json.Marshal(pv) // a Preview has only plain fields: it always encodes
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// previewPackage: POST {projectId, choices?} -> {preview, choices, previewHash}; no choices = the defaults.
// The wizard's new project sends {newProject: true, agents, choices?} instead: no project yet, and the team is the
// wizard's proposal (a renamed agent unmaps the role bound to it, as the create will).
func (s *Server) previewPackage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID  int64                  `json:"projectId"`
		Choices    *pkgs.Choices          `json:"choices"`
		NewProject bool                   `json:"newProject"`
		Agents     []wizard.ProposedAgent `json:"agents"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	_, m, ok := s.loadPackage(w, r)
	if !ok {
		return
	}
	if in.NewProject {
		if len(in.Agents) == 0 {
			fail(w, badRequest("a new project from a package needs its team"))
			return
		}
		if len(in.Agents) > pkgs.MaxAgents {
			fail(w, badRequest(fmt.Sprintf("at most %d agents", pkgs.MaxAgents)))
			return
		}
		mc, t, c, err := s.newProjectPlan(m, store.Project{}, in.Agents, in.Choices)
		if err != nil {
			fail(w, err)
			return
		}
		pv := pkgs.Plan(mc, t, c)
		writeJSON(w, http.StatusOK, map[string]any{"preview": pv, "choices": c, "previewHash": previewHash(pv)})
		return
	}
	t, err := s.packageTarget(in.ProjectID)
	if err != nil {
		fail(w, err)
		return
	}
	c := pkgs.DefaultChoices(m, t)
	if in.Choices != nil {
		c = *in.Choices
	}
	pv := pkgs.Plan(m, t, c)
	writeJSON(w, http.StatusOK, map[string]any{"preview": pv, "choices": c, "previewHash": previewHash(pv)})
}

// applyPackage: POST {projectId, choices, previewHash} -> 201 {agents}. The project is read again and planned
// with the posted choices; when the plan differs from the preview the user saw, or the choices no longer fit
// the project (an agent deleted, a name taken), the answer is 409 {error, preview, choices, previewHash} with a
// fresh plan, and nothing is written.
func (s *Server) applyPackage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID   int64        `json:"projectId"`
		Choices     pkgs.Choices `json:"choices"`
		PreviewHash string       `json:"previewHash"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	p, m, ok := s.loadPackage(w, r)
	if !ok {
		return
	}
	t, err := s.packageTarget(in.ProjectID)
	if err != nil {
		fail(w, err)
		return
	}
	if previewHash(pkgs.Plan(m, t, in.Choices)) != in.PreviewHash {
		applyConflict(w, m, t, in.Choices, "The project changed since the preview. Check the new preview and apply again.")
		return
	}
	b, err := pkgs.Build(m, t, in.Choices, time.Now())
	if err != nil {
		applyConflict(w, m, t, in.Choices, err.Error())
		return
	}
	b.Record.PackageID = p.ID
	agents, err := s.st.ApplyBundle(t.Project.ID, b)
	var bce store.BundleConflictError
	var le store.LinkError
	if errors.As(err, &bce) || errors.As(err, &le) {
		// the project changed between the plan and the transaction: plan again on what is there now
		if fresh, terr := s.packageTarget(in.ProjectID); terr == nil {
			t = fresh
		}
		applyConflict(w, m, t, in.Choices, err.Error())
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.afterBundle(t.Project.ID, agents, b)
	writeJSON(w, http.StatusCreated, map[string]any{"agents": agents})
}

// afterBundle tells the open pages what a written bundle changed and wakes the project's team.
func (s *Server) afterBundle(pid int64, agents []store.Agent, b store.PackageBundle) {
	if len(agents) > 0 {
		s.hub.Publish(pid, "agent", map[string]int64{"id": agents[0].ID})
	}
	if len(b.Stages) > 0 {
		s.hub.Publish(pid, "stages", map[string]int64{"id": pid})
	}
	if len(b.Memory) > 0 {
		s.hub.Publish(pid, "memory", map[string]int64{"id": 0})
	}
	s.hub.Publish(pid, "project", map[string]int64{"id": pid})
	s.team.Kick(pid)
}

// applyConflict answers 409 with a fresh plan. Choices that point at agents no longer in the project are
// replaced by the defaults (the preview would not show the gone agent, e.g. the "add under" one).
func applyConflict(w http.ResponseWriter, m *pkgs.Manifest, t pkgs.Target, c pkgs.Choices, msg string) {
	if staleChoices(c, t) {
		c = pkgs.DefaultChoices(m, t)
	}
	pv := pkgs.Plan(m, t, c)
	writeJSON(w, http.StatusConflict, map[string]any{"error": msg, "preview": pv, "choices": c, "previewHash": previewHash(pv)})
}

// staleChoices: the choices name an agent (under, a role) that is not a live agent of the project, or a
// folder that is not one of its folders.
func staleChoices(c pkgs.Choices, t pkgs.Target) bool {
	if c.Folder != 0 && !slices.ContainsFunc(t.Project.Folders, func(f store.Folder) bool { return f.ID == c.Folder }) {
		return true
	}
	live := map[int64]bool{}
	for _, a := range t.Agents {
		live[a.ID] = true
	}
	if c.Under != nil && !live[*c.Under] {
		return true
	}
	for _, id := range c.Roles {
		if id > 0 && !live[id] {
			return true
		}
	}
	return false
}

// --- the packages applied to a project ---

// manifestChanges: what changed between two versions of a package, by section ("Agent Bob", "Stage Review").
type manifestChanges struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// projectPackageView is a package applied to a project; Changes is nil when the latest manifest is not on disk.
type projectPackageView struct {
	Name          string           `json:"name"`
	Version       string           `json:"version"`
	PackageID     int64            `json:"packageId"`
	AppliedAt     time.Time        `json:"appliedAt"`
	LatestVersion string           `json:"latestVersion"`
	Changes       *manifestChanges `json:"changes"`
	Installed     bool             `json:"installed"` // false: removed from "Your packages" (the origin stays, without a link)
}

func (s *Server) listProjectPackages(w http.ResponseWriter, r *http.Request) {
	pid, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err := s.st.GetProject(pid); err != nil {
		fail(w, err)
		return
	}
	applied, err := s.st.ProjectPackages(pid)
	if err != nil {
		fail(w, err)
		return
	}
	list, err := s.st.ListPackages()
	if err != nil {
		fail(w, err)
		return
	}
	byID := map[int64]store.Package{}
	for _, p := range list {
		byID[p.ID] = p
	}
	out := []projectPackageView{}
	for _, pp := range applied {
		v := projectPackageView{Name: pp.Name, Version: pp.Version, PackageID: pp.PackageID, AppliedAt: pp.AppliedAt}
		if p, ok := byID[pp.PackageID]; ok {
			v.Installed = true
			v.LatestVersion = p.LatestVersion
			if p.LatestVersion != "" && p.LatestVersion != pp.Version {
				v.Changes = s.packageChanges(p, list)
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// packageChanges compares the applied manifest with the latest one, when the latest is on disk: another
// installed row with that version, or the browsing cache at the latest commit. nil = not known.
func (s *Server) packageChanges(p store.Package, list []store.Package) *manifestChanges {
	old, err := pkgs.Parse(p.Manifest)
	if err != nil {
		return nil
	}
	var latest *pkgs.Manifest
	for _, o := range list {
		if o.Source == p.Source && o.Repo == p.Repo && o.Path == p.Path && o.Version == p.LatestVersion {
			if m, err := pkgs.Parse(o.Manifest); err == nil {
				latest = m
			}
		}
	}
	if latest == nil && p.Source == "github" && p.Latest != "" && s.pkgCache != nil {
		if f, _, err := s.pkgCache.Lookup(pkgs.Source{Repo: p.Repo, Path: p.Path}, p.Latest); err == nil {
			latest = f.Manifest
		}
	}
	if latest == nil {
		return nil
	}
	return diffManifests(old, latest)
}

// manifestItem is one comparable part of a manifest: a label and its JSON.
type manifestItem struct {
	label string
	value string
}

// manifestItems lists the sections compared for "update available": agents, stages, recurring tasks,
// command rules, memory keys and the brief.
func manifestItems(m *pkgs.Manifest) []manifestItem {
	var out []manifestItem
	add := func(label string, v any) {
		data, _ := json.Marshal(v)
		out = append(out, manifestItem{label, string(data)})
	}
	if m.Team != nil {
		for _, a := range m.Team.Agents {
			add("Agent "+a.Name, a)
		}
	}
	if w := m.Workflow; w != nil {
		for _, st := range w.Stages {
			add("Stage "+st.Name, st)
		}
		for _, r := range w.Recurring {
			add("Recurring task "+r.Title, r)
		}
		for _, r := range w.CommandRules {
			add("Command rule "+r.Prefix, r)
		}
		for _, e := range w.Memory {
			add("Memory "+e.Key, e)
		}
		if w.Brief != nil {
			add("Brief", w.Brief)
		}
	}
	return out
}

// diffManifests: the items added, removed and changed from old to new (labels compared without case).
func diffManifests(old, new *pkgs.Manifest) *manifestChanges {
	out := &manifestChanges{Added: []string{}, Removed: []string{}, Changed: []string{}}
	before := map[string]string{}
	for _, it := range manifestItems(old) {
		before[strings.ToLower(it.label)] = it.value
	}
	after := map[string]bool{}
	for _, it := range manifestItems(new) {
		key := strings.ToLower(it.label)
		after[key] = true
		prev, had := before[key]
		switch {
		case !had:
			out.Added = append(out.Added, it.label)
		case prev != it.value:
			out.Changed = append(out.Changed, it.label)
		}
	}
	for _, it := range manifestItems(old) {
		if !after[strings.ToLower(it.label)] {
			out.Removed = append(out.Removed, it.label)
		}
	}
	return out
}
