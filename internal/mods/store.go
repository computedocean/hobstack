package mods

import (
	"archive/zip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Limits of one mod.
const (
	MaxFiles     = 200
	MaxTotalSize = 10 << 20
	MaxFileSize  = 2 << 20
	MaxDataSize  = 5 << 20 // data.json
)

// ErrNotFound is returned for an unknown mod, token or file.
var ErrNotFound = errors.New("mod not found")

// Mod is one installed mod.
type Mod struct {
	Slug     string
	Manifest *Manifest
	Rev      string // cache-buster for the page; changes when the files change
	Linked   string // absolute folder of a linked mod, "" = a copy in the store
	Missing  string // set (and Manifest nil) when a linked folder is gone or unreadable; the UI shows it and Delete removes the link
}

// Store keeps copied mods in dir/<slug>/, linked ones as dir/<slug>.link (the file holds the folder),
// staged uploads in dir/.staging-<token>/ and each mod's settings / data in <data>/mods-data/<slug>/.
type Store struct {
	dir        string
	dataDir    string
	appVersion string

	mu   sync.Mutex        // install, delete, link, settings and data writes
	revs map[string]string // last known Rev per slug (copied ones are hashed once)
}

// New makes a store. dir is <data>/mods; the per-mod data lives next to it in <data>/mods-data.
func New(dir, appVersion string) *Store {
	return &Store{
		dir:        dir,
		dataDir:    filepath.Join(filepath.Dir(dir), "mods-data"),
		appVersion: appVersion,
		revs:       map[string]string{},
	}
}

func validSlug(slug string) bool { return len(slug) > 0 && len(slug) <= 40 && slugRe.MatchString(slug) }

// ignoredEntry skips what is not part of a mod: Finder / Explorer junk and anything hidden
// (a segment that starts with ".": .git/, .gitignore, .DS_Store...). "." and ".." are not hidden files:
// they stay, so a path that climbs out is refused instead of skipped.
func ignoredEntry(name string) bool {
	if strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == "Thumbs.db" {
		return true
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") && seg != "." && seg != ".." {
			return true
		}
	}
	return false
}

// Ignored tells a reader of a mod folder (an agent's proposal) what Stage would skip anyway, so it is not read.
func Ignored(name string) bool { return ignoredEntry(name) }

// cleanName checks a relative file name: plain "a" or "dir/a", no "..", no absolute path, no backslash.
func cleanName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

// stripTop removes the one folder that holds everything, when mod.json is not at the top.
func stripTop(files map[string][]byte) map[string][]byte {
	if _, ok := files["mod.json"]; ok {
		return files
	}
	top := ""
	for name := range files {
		i := strings.Index(name, "/")
		if i <= 0 || (top != "" && name[:i] != top) {
			return files
		}
		top = name[:i]
	}
	out := make(map[string][]byte, len(files))
	for name, data := range files {
		out[name[len(top)+1:]] = data
	}
	return out
}

// check validates the files of a mod and returns its manifest.
func (s *Store) check(files map[string][]byte) (*Manifest, error) {
	if len(files) > MaxFiles {
		return nil, refuse("The mod has more than %d files.", MaxFiles)
	}
	total := 0
	for name, data := range files {
		if !cleanName(name) {
			return nil, refuse("%q is not a plain relative file name.", name)
		}
		if len(data) > MaxFileSize {
			return nil, refuse("%q is larger than %d MB.", name, MaxFileSize>>20)
		}
		total += len(data)
	}
	if total > MaxTotalSize {
		return nil, refuse("The mod is larger than %d MB.", MaxTotalSize>>20)
	}
	// Names that clash on a case-insensitive disk, or a file that is also a folder.
	lower := map[string]string{}
	for name := range files {
		l := strings.ToLower(name)
		if other, dup := lower[l]; dup {
			return nil, refuse("%q and %q differ only in letter case.", other, name)
		}
		lower[l] = name
	}
	for name := range files {
		for i := 0; i < len(name); i++ {
			if name[i] == '/' {
				if other, clash := lower[strings.ToLower(name[:i])]; clash {
					return nil, refuse("%q is both a file and a folder (%q).", other, name)
				}
			}
		}
	}
	raw, ok := files["mod.json"]
	if !ok {
		return nil, refuse("The mod has no mod.json.")
	}
	m, err := Parse(raw, s.appVersion)
	if err != nil {
		return nil, err
	}
	if m.Preview != "" {
		if _, ok := files[m.Preview]; !ok || !cleanName(m.Preview) {
			return nil, refuse("mod.json: the preview %q is not a file of the mod.", m.Preview)
		}
	}
	return m, nil
}

func newToken() string {
	var b [12]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func validToken(t string) bool {
	if len(t) != 24 {
		return false
	}
	_, err := hex.DecodeString(t)
	return err == nil
}

// Stage validates the files (relative path -> content, as from a folder upload) and writes them to
// <dir>/.staging-<token>/. Nothing is installed until Install(token).
func (s *Store) Stage(files map[string][]byte) (string, *Manifest, error) {
	kept := make(map[string][]byte, len(files))
	for name, data := range files {
		if !ignoredEntry(name) {
			kept[name] = data
		}
	}
	files = stripTop(kept)
	m, err := s.check(files)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", nil, err
	}
	token := newToken()
	staging := filepath.Join(s.dir, ".staging-"+token)
	if err := writeFiles(staging, files); err != nil {
		os.RemoveAll(staging)
		return "", nil, err
	}
	return token, m, nil
}

// StageZip is Stage for a zip archive.
func (s *Store) StageZip(r io.ReaderAt, size int64) (string, *Manifest, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return "", nil, refuse("This is not a valid zip file.")
	}
	var entries []*zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || ignoredEntry(f.Name) {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 || !f.Mode().IsRegular() {
			return "", nil, refuse("%q is a link or special file; only plain files are allowed.", f.Name)
		}
		entries = append(entries, f)
	}
	if len(entries) > MaxFiles {
		return "", nil, refuse("The mod has more than %d files.", MaxFiles)
	}
	// The size is counted while reading: the sizes in the zip headers can lie.
	files := map[string][]byte{}
	total := 0
	for _, f := range entries {
		if _, dup := files[f.Name]; dup {
			return "", nil, refuse("%q is in the zip twice.", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return "", nil, refuse("%q cannot be read from the zip.", f.Name)
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxFileSize+1))
		rc.Close()
		if err != nil {
			return "", nil, refuse("%q cannot be read from the zip.", f.Name)
		}
		if len(data) > MaxFileSize {
			return "", nil, refuse("%q is larger than %d MB.", f.Name, MaxFileSize>>20)
		}
		total += len(data)
		if total > MaxTotalSize {
			return "", nil, refuse("The mod is larger than %d MB.", MaxTotalSize>>20)
		}
		files[f.Name] = data
	}
	return s.Stage(files)
}

// writeFiles writes the (already checked) files under dir.
func writeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// readFiles reads every regular, non-hidden file under root (at most MaxFiles + 1, so a caller can tell it is too many).
func readFiles(root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if ignoredEntry(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if len(files) > MaxFiles {
			return errors.New("too many files")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	return files, err
}

// StagedFiles returns the files and manifest of a staged upload.
func (s *Store) StagedFiles(token string) (map[string][]byte, *Manifest, error) {
	if !validToken(token) {
		return nil, nil, ErrNotFound
	}
	dir := filepath.Join(s.dir, ".staging-"+token)
	if _, err := os.Stat(dir); err != nil {
		return nil, nil, ErrNotFound
	}
	files, err := readFiles(dir)
	if err != nil {
		return nil, nil, err
	}
	m, err := s.check(files)
	if err != nil {
		return nil, nil, err
	}
	return files, m, nil
}

// DropStaged deletes a staged upload that will not be installed.
func (s *Store) DropStaged(token string) {
	if validToken(token) {
		os.RemoveAll(filepath.Join(s.dir, ".staging-"+token))
	}
}

// contentRev is the Rev of a copied mod: a hash of its file names and contents.
func contentRev(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		fmt.Fprintf(h, "%s|%d|", n, len(files[n]))
		h.Write(files[n])
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Install moves a staged upload into <dir>/<slug>, replacing an existing copy, and removes a link of the same slug.
func (s *Store) Install(token string) (*Mod, error) {
	files, m, err := s.StagedFiles(token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	staging := filepath.Join(s.dir, ".staging-"+token)
	dest := filepath.Join(s.dir, m.Slug)
	// Keep the old folder aside until the new one is in place.
	old := filepath.Join(s.dir, ".old-"+newToken())
	hadOld := os.Rename(dest, old) == nil
	if err := os.Rename(staging, dest); err != nil {
		if hadOld {
			os.Rename(old, dest)
		}
		return nil, err
	}
	if hadOld {
		os.RemoveAll(old)
	}
	os.Remove(filepath.Join(s.dir, m.Slug+".link"))
	rev := contentRev(files)
	s.revs[m.Slug] = rev
	return &Mod{Slug: m.Slug, Manifest: m, Rev: rev}, nil
}

// linkTarget reads the folder a .link file points to ("" when there is no link).
func (s *Store) linkTarget(slug string) string {
	raw, err := os.ReadFile(filepath.Join(s.dir, slug+".link"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// source is the folder a mod is read from, and whether it is linked.
func (s *Store) source(slug string) (folder, linked string, err error) {
	if !validSlug(slug) {
		return "", "", ErrNotFound
	}
	copyDir := filepath.Join(s.dir, slug)
	if st, err := os.Stat(filepath.Join(copyDir, "mod.json")); err == nil && st.Mode().IsRegular() {
		return copyDir, "", nil
	}
	if t := s.linkTarget(slug); t != "" {
		return t, t, nil
	}
	return "", "", ErrNotFound
}

// readManifest reads mod.json from a folder through os.OpenRoot.
func (s *Store) readManifest(folder string) (*Manifest, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open("mod.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxFileSize))
	if err != nil {
		return nil, err
	}
	return Parse(raw, s.appVersion)
}

// folderRev computes the Rev of a folder. Linked: path|size|mtime of up to 200 files (cheap to poll).
// Copied: the file contents (hashed once, then cached).
func folderRev(folder string, linked bool) string {
	type entry struct {
		path        string
		size, mtime int64
	}
	var entries []entry
	files := map[string][]byte{}
	filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(folder, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if ignoredEntry(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if len(entries) >= MaxFiles && linked || len(files) >= MaxFiles && !linked {
			return filepath.SkipAll
		}
		if linked {
			if info, err := d.Info(); err == nil {
				entries = append(entries, entry{rel, info.Size(), info.ModTime().UnixNano()})
			}
		} else if data, err := os.ReadFile(p); err == nil {
			files[rel] = data
		}
		return nil
	})
	if !linked {
		return contentRev(files)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%s|%d|%d\n", e.path, e.size, e.mtime)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Get returns one installed mod (copied or linked).
func (s *Store) Get(slug string) (*Mod, error) {
	folder, linked, err := s.source(slug)
	if err != nil {
		return nil, err
	}
	m, err := s.readManifest(folder)
	if err != nil {
		if linked != "" {
			// Keep a dangling link visible, so it can be shown and removed.
			return &Mod{Slug: slug, Linked: linked, Missing: "The linked folder is missing or unreadable: " + linked + " (" + err.Error() + ")"}, nil
		}
		return nil, err
	}
	if m.Slug != slug {
		if linked != "" {
			// The linked folder's mod.json now names another mod: keep the link visible (like a dangling
			// one), so the user sees why and can remove it.
			return &Mod{Slug: slug, Linked: linked, Missing: fmt.Sprintf("The folder now holds the mod %q; unlink and link again.", m.Slug)}, nil
		}
		return nil, refuse("The folder of %q holds a mod named %q.", slug, m.Slug)
	}
	// The Rev is cached: a copy never changes, a linked folder is re-checked by Changed.
	s.mu.Lock()
	rev, known := s.revs[slug]
	if !known {
		rev = folderRev(folder, linked != "")
		s.revs[slug] = rev
	}
	s.mu.Unlock()
	return &Mod{Slug: slug, Manifest: m, Rev: rev, Linked: linked}, nil
}

// List returns all installed mods by name. A folder that no longer parses is skipped.
func (s *Store) List() ([]Mod, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	seen := map[string]bool{}
	var out []Mod
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		slug := strings.TrimSuffix(name, ".link")
		if seen[slug] || !validSlug(slug) {
			continue
		}
		seen[slug] = true
		mod, err := s.Get(slug)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				log.Printf("mods: skipping %q: %v", slug, err)
			}
			continue
		}
		out = append(out, *mod)
	}
	label := func(m Mod) string {
		if m.Manifest == nil {
			return strings.ToLower(m.Slug)
		}
		return strings.ToLower(m.Manifest.Name)
	}
	sort.Slice(out, func(i, j int) bool { return label(out[i]) < label(out[j]) })
	return out, nil
}

// Open opens one file of a mod through os.OpenRoot on the copy or the linked folder, so a ".." or a
// symlink that leaves the folder fails. Hidden names and anything that is not a regular file are refused.
func (s *Store) Open(slug, file string) (fs.File, error) {
	folder, _, err := s.source(slug)
	if err != nil || !cleanName(file) {
		return nil, ErrNotFound
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, ErrNotFound
	}
	defer root.Close() // a file opened from it stays open
	f, err := root.Open(file)
	if err != nil {
		return nil, ErrNotFound
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

// Link makes the folder at path an installed mod without copying it: <dir>/<slug>.link holds the folder.
func (s *Store) Link(p string) (*Mod, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return nil, refuse("%q is not a folder.", p)
	}
	m, err := s.readManifest(abs)
	if err != nil {
		var ie *ImportError
		if errors.As(err, &ie) {
			return nil, err
		}
		return nil, refuse("The folder has no readable mod.json.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, err := os.Stat(filepath.Join(s.dir, m.Slug)); err == nil && st.IsDir() {
		return nil, refuse("A mod named %q is already installed as a copy; remove it first.", m.Slug)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(s.dir, m.Slug+".link"), []byte(abs), 0o644); err != nil {
		return nil, err
	}
	rev := folderRev(abs, true)
	s.revs[m.Slug] = rev
	return &Mod{Slug: m.Slug, Manifest: m, Rev: rev, Linked: abs}, nil
}

// Changed re-stats the linked mods, updates their Rev and returns the slugs that changed since the last call.
func (s *Store) Changed() []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var changed []string
	for _, e := range entries {
		slug, ok := strings.CutSuffix(e.Name(), ".link")
		if !ok || !validSlug(slug) {
			continue
		}
		target := s.linkTarget(slug)
		if target == "" {
			continue
		}
		rev := folderRev(target, true)
		if old, known := s.revs[slug]; known && old != rev {
			changed = append(changed, slug)
		}
		s.revs[slug] = rev
	}
	sort.Strings(changed)
	return changed
}

// Delete removes a mod (copy or link) and, unless keepData, its settings and data.
func (s *Store) Delete(slug string, keepData bool) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	copyDir := filepath.Join(s.dir, slug)
	linkFile := filepath.Join(s.dir, slug+".link")
	_, errCopy := os.Stat(copyDir)
	_, errLink := os.Stat(linkFile)
	if errCopy != nil && errLink != nil {
		return ErrNotFound
	}
	if err := os.RemoveAll(copyDir); err != nil {
		return err
	}
	if err := os.Remove(linkFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	delete(s.revs, slug)
	if !keepData {
		return os.RemoveAll(filepath.Join(s.dataDir, slug))
	}
	return nil
}

// Files returns the files of an installed mod (the linked folder for a linked mod), e.g. to compare with an update.
func (s *Store) Files(slug string) (map[string][]byte, error) {
	folder, _, err := s.source(slug)
	if err != nil {
		return nil, err
	}
	return readFiles(folder)
}

// Export writes the mod's files as a zip (the linked folder for a linked mod).
func (s *Store) Export(slug string, w io.Writer) error {
	folder, _, err := s.source(slug)
	if err != nil {
		return err
	}
	files, err := readFiles(folder)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	zw := zip.NewWriter(w)
	for _, n := range names {
		zf, err := zw.Create(n)
		if err != nil {
			return err
		}
		if _, err := zf.Write(files[n]); err != nil {
			return err
		}
	}
	return zw.Close()
}

// DataDir is the folder of a mod's settings.json and data.json. It is created on demand.
func (s *Store) DataDir(slug string) string {
	dir := filepath.Join(s.dataDir, slug)
	os.MkdirAll(dir, 0o700)
	return dir
}

// FilesDir is the default working folder of a mod's commands: <data>/mods-data/<slug>/files, apart from
// settings.json (which may hold secrets). Created on demand.
func (s *Store) FilesDir(slug string) string {
	dir := filepath.Join(s.DataDir(slug), "files")
	os.MkdirAll(dir, 0o700)
	return dir
}

// MaxSettingsSize caps settings.json.
const MaxSettingsSize = 64 << 10

// writePrivate writes a file with mode 0600 through a temporary file, so a crash leaves the old one.
func writePrivate(file string, data []byte) error {
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil { // WriteFile keeps the mode of an existing file
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, file)
}

// readJSONFile reads a JSON object file; a missing file is an empty object.
func readJSONFile[T any](file string) (map[string]T, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]T{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]T{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Settings returns the values the user saved for the mod (empty when none).
func (s *Store) Settings(slug string) (map[string]any, error) {
	if !validSlug(slug) {
		return nil, ErrNotFound
	}
	return readJSONFile[any](filepath.Join(s.DataDir(slug), "settings.json"))
}

// SetSettings replaces the saved settings.
func (s *Store) SetSettings(slug string, vals map[string]any) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	raw, err := json.Marshal(vals)
	if err != nil {
		return err
	}
	if len(raw) > MaxSettingsSize {
		return refuse("The settings are larger than %d KB.", MaxSettingsSize>>10)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writePrivate(filepath.Join(s.DataDir(slug), "settings.json"), raw)
}

// Data returns the mod's key/value data (data.json).
func (s *Store) Data(slug string) (map[string]json.RawMessage, error) {
	if !validSlug(slug) {
		return nil, ErrNotFound
	}
	return readJSONFile[json.RawMessage](filepath.Join(s.DataDir(slug), "data.json"))
}

// writeData saves data.json, refusing more than MaxDataSize.
func (s *Store) writeData(slug string, d map[string]json.RawMessage) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(raw) > MaxDataSize {
		return refuse("The mod's data is larger than %d MB.", MaxDataSize>>20)
	}
	return writePrivate(filepath.Join(s.DataDir(slug), "data.json"), raw)
}

// SetData stores one key. v must be valid JSON.
func (s *Store) SetData(slug, key string, v json.RawMessage) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	if !json.Valid(v) {
		return refuse("The value is not valid JSON.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.Data(slug)
	if err != nil {
		return err
	}
	d[key] = v
	return s.writeData(slug, d)
}

// DeleteData removes one key (no error when it is not there).
func (s *Store) DeleteData(slug, key string) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.Data(slug)
	if err != nil {
		return err
	}
	if _, ok := d[key]; !ok {
		return nil
	}
	delete(d, key)
	return s.writeData(slug, d)
}

// PurgeStaging removes staged uploads (and leftovers of a crashed install) older than olderThan.
func PurgeStaging(dir string, olderThan time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".staging-") && !strings.HasPrefix(e.Name(), ".old-") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > olderThan {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
