package themes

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
)

// Limits of one theme package.
const (
	MaxFiles     = 50
	MaxTotalSize = 10 << 20
	MaxFileSize  = 2 << 20
)

var (
	ErrNotFound = errors.New("theme not found")
	ErrBuiltin  = errors.New("built-in themes cannot be changed or removed")
)

// ImportError is a refused upload, with a message fit for the user.
type ImportError struct{ Msg string }

func (e *ImportError) Error() string { return e.Msg }

func refuse(format string, a ...any) error {
	return &ImportError{Msg: fmt.Sprintf(format, a...)}
}

// Theme is one built-in or imported theme.
type Theme struct {
	Slug      string
	Builtin   bool
	Manifest  *Manifest
	CustomCSS bool   // the theme ships a stylesheet
	Rev       string // changes when the theme is imported again (the page adds it to the file URLs as a cache-buster)
}

// Store keeps the imported themes in dir/<slug>/ and reads the built-in ones from an FS.
type Store struct {
	dir     string
	builtin fs.FS
	mu      sync.Mutex // import and delete
}

// New makes a store. builtin has one top folder per built-in theme (the folder name is the slug).
func New(dir string, builtin fs.FS) *Store {
	// Sweep what a crash during an import left behind.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".staging-") || strings.HasPrefix(e.Name(), ".old-") {
				os.RemoveAll(filepath.Join(dir, e.Name()))
			}
		}
	}
	return &Store{dir: dir, builtin: builtin}
}

// builtinOrder is how the built-in themes are listed; any others follow by name.
var builtinOrder = []string{"default", "neon-night", "sakura"}

var allExts = append(append(append([]string{}, imageExts...), fontExts...), cssExts...)

// allowedFile reports whether a file name inside a theme may be stored or served.
func allowedFile(name string) bool {
	if name != "theme.json" && checkFile("", name, allExts) != nil {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if reservedName(seg) {
			return false
		}
	}
	return true
}

// licenseFile is true for the license text a theme may carry next to a bundled font (OFL.txt, LICENSE...).
// It is kept with the theme and exported with it, but never served to the page.
func licenseFile(name string) bool {
	switch strings.ToUpper(name) {
	case "OFL.TXT", "LICENSE", "LICENSE.TXT", "LICENSE.MD":
		return true
	}
	return false
}

// reservedName is true for Windows device names (CON.png, nul.svg, COM1...), which cannot be files there.
func reservedName(seg string) bool {
	stem := strings.ToUpper(seg)
	if i := strings.Index(stem, "."); i >= 0 {
		stem = stem[:i]
	}
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9'
}

// validSlug is true for what Slug() can produce, so a slug is never a path.
func validSlug(slug string) bool { return slug != "" && Slug(slug) == slug }

func (s *Store) isBuiltin(slug string) bool {
	if !validSlug(slug) {
		return false
	}
	_, err := fs.Stat(s.builtin, slug+"/theme.json")
	return err == nil
}

// parseManifest reads a theme.json. The built-in "default" is named "Default",
// which Parse reserves for users, so built-ins are read without that check.
func parseManifest(raw []byte, builtin bool) (*Manifest, error) {
	if builtin {
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		return &m, nil
	}
	return Parse(raw)
}

func (s *Store) load(slug string) (*Theme, error) {
	if !validSlug(slug) {
		return nil, ErrNotFound
	}
	builtin := s.isBuiltin(slug)
	var raw []byte
	var err error
	if builtin {
		raw, err = fs.ReadFile(s.builtin, slug+"/theme.json")
	} else {
		raw, err = os.ReadFile(filepath.Join(s.dir, slug, "theme.json"))
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	m, err := parseManifest(raw, builtin)
	if err != nil {
		return nil, err
	}
	return &Theme{Slug: slug, Builtin: builtin, Manifest: m, CustomCSS: m.CSS != "", Rev: s.rev(slug, builtin, raw, m)}, nil
}

// rev: a short hash of theme.json and theme.css, plus the folder's time for an imported theme (an import writes
// a new folder, so a changed font or image changes it too). Built-in themes change only with the binary.
func (s *Store) rev(slug string, builtin bool, manifest []byte, m *Manifest) string {
	h := sha256.New()
	h.Write(manifest)
	if m.CSS != "" {
		var css []byte
		if builtin {
			css, _ = fs.ReadFile(s.builtin, slug+"/"+m.CSS)
		} else {
			css, _ = os.ReadFile(filepath.Join(s.dir, slug, filepath.FromSlash(m.CSS)))
		}
		h.Write(css)
	}
	if !builtin {
		if st, err := os.Stat(filepath.Join(s.dir, slug)); err == nil {
			fmt.Fprintf(h, "|%d", st.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Get returns one theme by slug.
func (s *Store) Get(slug string) (*Theme, error) { return s.load(slug) }

// List returns the built-in themes (default, neon-night, sakura first) and then the
// imported ones by name. An imported folder that no longer parses is skipped.
func (s *Store) List() ([]Theme, error) {
	var out []Theme
	seen := map[string]bool{}
	add := func(slug string) {
		if seen[slug] {
			return
		}
		seen[slug] = true
		th, err := s.load(slug)
		if err != nil {
			log.Printf("themes: skipping %q: %v", slug, err)
			return
		}
		out = append(out, *th)
	}
	for _, slug := range builtinOrder {
		if s.isBuiltin(slug) {
			add(slug)
		}
	}
	if entries, err := fs.ReadDir(s.builtin, "."); err == nil {
		for _, e := range entries {
			if e.IsDir() && s.isBuiltin(e.Name()) {
				add(e.Name())
			}
		}
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var imported []Theme
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || seen[e.Name()] {
			continue
		}
		th, err := s.load(e.Name())
		if err != nil {
			log.Printf("themes: skipping %q: %v", e.Name(), err)
			continue
		}
		imported = append(imported, *th)
	}
	sort.Slice(imported, func(i, j int) bool {
		return strings.ToLower(imported[i].Manifest.Name) < strings.ToLower(imported[j].Manifest.Name)
	})
	return append(out, imported...), nil
}

// Open opens one file of a theme: theme.json or an allowed asset. Imported themes
// are opened through os.OpenRoot, so nothing outside the theme folder can be reached.
func (s *Store) Open(slug, file string) (fs.File, error) {
	if !validSlug(slug) || !allowedFile(file) {
		return nil, ErrNotFound
	}
	if s.isBuiltin(slug) {
		return s.builtin.Open(slug + "/" + file)
	}
	root, err := os.OpenRoot(filepath.Join(s.dir, slug))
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

// ImportZip imports a theme from a zip archive.
func (s *Store) ImportZip(r io.ReaderAt, size int64) (*Theme, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, refuse("This is not a valid zip file.")
	}
	var entries []*zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || ignoredEntry(f.Name) {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 || !f.Mode().IsRegular() {
			return nil, refuse("%q is a link or special file; only plain files are allowed.", f.Name)
		}
		entries = append(entries, f)
	}
	if len(entries) > MaxFiles {
		return nil, refuse("The theme has more than %d files.", MaxFiles)
	}
	// The size is counted while reading: the sizes in the zip headers can lie.
	files := map[string][]byte{}
	total := 0
	for _, f := range entries {
		if _, dup := files[f.Name]; dup {
			return nil, refuse("%q is in the zip twice.", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, refuse("%q cannot be read from the zip.", f.Name)
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxFileSize+1))
		rc.Close()
		if err != nil {
			return nil, refuse("%q cannot be read from the zip.", f.Name)
		}
		if len(data) > MaxFileSize {
			return nil, refuse("%q is larger than %d MB.", f.Name, MaxFileSize>>20)
		}
		total += len(data)
		if total > MaxTotalSize {
			return nil, refuse("The theme is larger than %d MB.", MaxTotalSize>>20)
		}
		files[f.Name] = data
	}
	return s.ImportFiles(files)
}

// ignoredEntry skips what is not part of a theme but often travels with one: the junk Finder and Explorer add
// to archives, anything hidden (a segment that starts with ".": .git/, .gitignore, .DS_Store...) and READMEs or
// other Markdown files. The license files (licenseFile) are kept. Skipped before the files are counted.
func ignoredEntry(name string) bool {
	if strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == "Thumbs.db" {
		return true
	}
	for _, seg := range strings.Split(name, "/") {
		// "." and ".." are not hidden files: they stay, so a path that climbs out is refused, not skipped
		if strings.HasPrefix(seg, ".") && seg != "." && seg != ".." {
			return true
		}
	}
	base := path.Base(name)
	if licenseFile(base) {
		return false
	}
	upper := strings.ToUpper(base)
	return strings.HasPrefix(upper, "README") || strings.HasSuffix(upper, ".MD")
}

// ImportJSON imports a bare theme.json (a theme that needs no other file).
func (s *Store) ImportJSON(raw []byte) (*Theme, error) {
	return s.ImportFiles(map[string][]byte{"theme.json": raw})
}

// ImportFiles imports a theme from relative path -> content (a folder upload).
// A single folder around everything is stripped.
func (s *Store) ImportFiles(files map[string][]byte) (*Theme, error) {
	kept := make(map[string][]byte, len(files))
	for name, data := range files {
		if !ignoredEntry(name) { // .DS_Store and the like, also in a folder upload
			kept[name] = data
		}
	}
	files = stripTop(kept)
	if len(files) > MaxFiles {
		return nil, refuse("The theme has more than %d files.", MaxFiles)
	}
	total := 0
	for name, data := range files {
		if !allowedFile(name) && !licenseFile(name) {
			return nil, refuse("%q is not allowed in a theme (only plain file names, and: %s).", name, strings.Join(allExts, ", "))
		}
		if len(data) > MaxFileSize {
			return nil, refuse("%q is larger than %d MB.", name, MaxFileSize>>20)
		}
		total += len(data)
	}
	if total > MaxTotalSize {
		return nil, refuse("The theme is larger than %d MB.", MaxTotalSize>>20)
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
	raw, ok := files["theme.json"]
	if !ok {
		return nil, refuse("The theme has no theme.json.")
	}
	m, err := Parse(raw)
	if err != nil {
		return nil, &ImportError{Msg: err.Error()}
	}
	slug := Slug(m.Name)
	if slug == "" {
		return nil, refuse("The theme name needs at least one letter or number.")
	}
	if s.isBuiltin(slug) {
		return nil, refuse("%q is a built-in theme; rename yours", m.Name)
	}
	if strings.Contains(m.CSS, "/") {
		return nil, refuse("The stylesheet %q must be in the top folder of the theme.", m.CSS)
	}
	for _, f := range m.Files() {
		if _, ok := files[f]; !ok {
			return nil, refuse("theme.json refers to %q, which is not in the upload.", f)
		}
	}
	has := func(p string) bool { _, ok := files[p]; return ok }
	for name, data := range files {
		if strings.HasSuffix(strings.ToLower(name), ".css") {
			if err := CheckCSS(data, has); err != nil {
				return nil, &ImportError{Msg: name + ": " + err.Error()}
			}
		}
	}
	if err := s.write(slug, files); err != nil {
		return nil, err
	}
	return &Theme{Slug: slug, Manifest: m, CustomCSS: m.CSS != "", Rev: s.rev(slug, false, raw, m)}, nil
}

// stripTop removes the one folder that holds everything, when theme.json is not at the top.
func stripTop(files map[string][]byte) map[string][]byte {
	if _, ok := files["theme.json"]; ok {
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

// write puts the files in a staging folder and swaps it in for <dir>/<slug>.
// The names were checked, so they are plain "name" or "dir/name".
func (s *Store) write(slug string, files map[string][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	var b [6]byte
	rand.Read(b[:])
	staging := filepath.Join(s.dir, ".staging-"+hex.EncodeToString(b[:]))
	if err := os.Mkdir(staging, 0o755); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(staging)
		}
	}()
	for name, data := range files {
		p := filepath.Join(staging, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	dest := filepath.Join(s.dir, slug)
	// Keep the old folder aside until the new one is in place.
	old := filepath.Join(s.dir, ".old-"+hex.EncodeToString(b[:]))
	hadOld := os.Rename(dest, old) == nil
	if err := os.Rename(staging, dest); err != nil {
		if hadOld {
			os.Rename(old, dest)
		}
		return err
	}
	ok = true
	if hadOld {
		os.RemoveAll(old)
	}
	return nil
}

// Delete removes an imported theme.
func (s *Store) Delete(slug string) error {
	if s.isBuiltin(slug) {
		return ErrBuiltin
	}
	if !validSlug(slug) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dest := filepath.Join(s.dir, slug)
	if _, err := os.Stat(dest); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(dest)
}

// Export writes the theme folder as a zip (built-in themes too).
func (s *Store) Export(slug string, w io.Writer) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	var src fs.FS
	if s.isBuiltin(slug) {
		sub, err := fs.Sub(s.builtin, slug)
		if err != nil {
			return err
		}
		src = sub
	} else {
		if _, err := os.Stat(filepath.Join(s.dir, slug, "theme.json")); err != nil {
			return ErrNotFound
		}
		src = os.DirFS(filepath.Join(s.dir, slug))
	}
	zw := zip.NewWriter(w)
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := src.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		zf, err := zw.Create(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}
