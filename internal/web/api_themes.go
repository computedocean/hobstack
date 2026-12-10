package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"hobstack/internal/appprefs"
	"hobstack/internal/themes"
)

// maxThemeUpload: the whole upload (the package limit is 10 MB uncompressed, plus the multipart overhead).
const maxThemeUpload = 12 << 20

// themeStore: the themes store, built on first use. The built-in themes are embedded under static/themes.
// nil when the app has no themes folder (tests that do not use themes).
func (s *Server) themeStore() *themes.Store {
	s.themeOnce.Do(func() {
		if s.dirs.Themes == "" {
			return
		}
		sub, _ := fs.Sub(staticFS, "static/themes")
		s.themeSt = themes.New(s.dirs.Themes, sub)
	})
	return s.themeSt
}

func (s *Server) themeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/themes", s.listThemes)
	mux.HandleFunc("POST /api/themes", s.importTheme)
	mux.HandleFunc("DELETE /api/themes/{slug}", s.deleteTheme)
	mux.HandleFunc("GET /api/themes/{slug}/export", s.exportTheme)
	mux.HandleFunc("GET /api/appearance", s.getAppearance)
	mux.HandleFunc("PUT /api/appearance", s.putAppearance)
	mux.HandleFunc("POST /api/appearance/migrate", s.migrateAppearance)
}

// themeFail maps the themes package's errors to HTTP answers.
func themeFail(w http.ResponseWriter, err error) {
	var ie *themes.ImportError
	var me *themes.ManifestError
	var ce *themes.CSSError
	switch {
	case errors.As(err, &ie), errors.As(err, &me), errors.As(err, &ce):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, themes.ErrBuiltin):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, themes.ErrNotFound):
		writeErr(w, http.StatusNotFound, "theme not found")
	default:
		log.Printf("themes: %v", err)
		writeErr(w, http.StatusInternalServerError, "internal error, see the server log")
	}
}

// themeStoreOr503 returns the store or answers 503.
func (s *Server) themeStoreOr503(w http.ResponseWriter) *themes.Store {
	st := s.themeStore()
	if st == nil {
		writeErr(w, http.StatusServiceUnavailable, "themes are not available")
	}
	return st
}

type themeView struct {
	Slug       string           `json:"slug"`
	Builtin    bool             `json:"builtin"`
	CustomCSS  bool             `json:"customCss"`
	Manifest   *themes.Manifest `json:"manifest"`
	PreviewURL string           `json:"previewUrl"`
	Rev        string           `json:"rev"` // changes on re-import; the page adds ?v=<rev> to the theme's file URLs
}

func viewTheme(t themes.Theme) themeView {
	v := themeView{Slug: t.Slug, Builtin: t.Builtin, CustomCSS: t.CustomCSS, Manifest: t.Manifest, Rev: t.Rev}
	if t.Manifest != nil && t.Manifest.Preview != "" {
		v.PreviewURL = "/themes/" + url.PathEscape(t.Slug) + "/" + t.Manifest.Preview
	}
	return v
}

func (s *Server) listThemes(w http.ResponseWriter, r *http.Request) {
	st := s.themeStoreOr503(w)
	if st == nil {
		return
	}
	list, err := st.List()
	if err != nil {
		themeFail(w, err)
		return
	}
	out := make([]themeView, 0, len(list))
	for _, t := range list {
		out = append(out, viewTheme(t))
	}
	writeJSON(w, http.StatusOK, out)
}

// importTheme: POST /api/themes, multipart with "zip" (one file), "json" (one file) or "files" (many; the
// file name is the relative path inside the theme), or JSON {url} for a theme on GitHub (api_themes_github.go).
func (s *Server) importTheme(w http.ResponseWriter, r *http.Request) {
	st := s.themeStoreOr503(w)
	if st == nil {
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		s.importThemeURL(w, r, st) // {url}: a theme folder in a GitHub repo
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxThemeUpload)
	if err := r.ParseMultipartForm(maxThemeUpload); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "The upload is larger than 12 MB.")
			return
		}
		writeErr(w, http.StatusBadRequest, "The upload could not be read.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	form := r.MultipartForm

	var th *themes.Theme
	var err error
	switch {
	case len(form.File["zip"]) == 1:
		var raw []byte
		if raw, err = readUpload(form.File["zip"][0]); err == nil {
			th, err = st.ImportZip(bytes.NewReader(raw), int64(len(raw)))
		}
	case len(form.File["json"]) == 1:
		var raw []byte
		if raw, err = readUpload(form.File["json"][0]); err == nil {
			th, err = st.ImportJSON(raw)
		}
	case len(form.File["files"]) > 0:
		files := map[string][]byte{}
		for _, fh := range form.File["files"] {
			var raw []byte
			if raw, err = readUpload(fh); err != nil {
				break
			}
			files[uploadPath(fh.Header.Get("Content-Disposition"), fh.Filename)] = raw
		}
		if err == nil {
			th, err = st.ImportFiles(files)
		}
	default:
		writeErr(w, http.StatusBadRequest, "Send a zip, a theme.json or the theme's files.")
		return
	}
	if err != nil {
		themeFail(w, err)
		return
	}
	s.themeImported(w, th)
}

// themeImported answers an import; a new version of the active theme makes the other open pages reload it, as after
// PUT /api/appearance.
func (s *Server) themeImported(w http.ResponseWriter, th *themes.Theme) {
	if root := s.prefsRoot(); root != "" && appprefs.Load(root).Theme == th.Slug {
		s.hub.PublishAll("appearance", nil)
	}
	writeJSON(w, http.StatusOK, viewTheme(*th))
}

func readUpload(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// uploadPath: the relative path a browser put in the file name of a folder upload. Go's multipart reader
// keeps only the last segment in FileHeader.Filename, so the raw Content-Disposition header is read instead.
func uploadPath(disposition, fallback string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil && params["filename"] != "" {
		return strings.ReplaceAll(params["filename"], "\\", "/")
	}
	return fallback
}

func (s *Server) deleteTheme(w http.ResponseWriter, r *http.Request) {
	st := s.themeStoreOr503(w)
	if st == nil {
		return
	}
	slug := r.PathValue("slug")
	if err := st.Delete(slug); err != nil {
		themeFail(w, err)
		return
	}
	// the active theme is gone: back to Default
	if root := s.prefsRoot(); root != "" {
		wasActive := false
		err := appprefs.Update(root, func(p *appprefs.Prefs) {
			if p.Theme == slug {
				p.Theme, wasActive = "", true
			}
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "The theme was removed, but the switch back to Default could not be saved: "+err.Error())
			return
		}
		if wasActive {
			s.hub.PublishAll("appearance", nil)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) exportTheme(w http.ResponseWriter, r *http.Request) {
	st := s.themeStoreOr503(w)
	if st == nil {
		return
	}
	slug := r.PathValue("slug")
	// into memory first, so an error can still become a proper status
	var buf bytes.Buffer
	if err := st.Export(slug, &buf); err != nil {
		themeFail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+slug+`.zip"`)
	w.Write(buf.Bytes())
}

// themeTypes: the types of the files a theme may hold (the system's table does not know all of them).
var themeTypes = map[string]string{
	".css": "text/css; charset=utf-8", ".json": "application/json", ".woff2": "font/woff2",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".webp": "image/webp", ".avif": "image/avif", ".gif": "image/gif",
}

// themeFile: GET /themes/{slug}/{file...}. Built-in and imported themes both go through the store.
func (s *Server) themeFile(w http.ResponseWriter, r *http.Request) {
	st := s.themeStore()
	file := r.PathValue("file")
	ctype := themeTypes[strings.ToLower(path.Ext(file))]
	if st == nil || ctype == "" {
		http.NotFound(w, r)
		return
	}
	f, err := st.Open(r.PathValue("slug"), file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	if strings.HasSuffix(strings.ToLower(file), ".svg") {
		// an SVG opened directly must not run script on the app's origin
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	io.Copy(w, f)
}

// appearanceView: GET /api/appearance.
type appearanceView struct {
	Theme     string              `json:"theme"`
	Overrides appprefs.Appearance `json:"overrides"`
	Active    *themeView          `json:"active"`
}

// appearanceState reads the saved appearance; a theme slug that no longer exists counts as Default ("").
func (s *Server) appearanceState(root string) appearanceView {
	p := appprefs.Load(root)
	v := appearanceView{}
	if p.Appearance != nil {
		v.Overrides = *p.Appearance
	}
	if p.Theme != "" {
		if t, err := s.themeStore().Get(p.Theme); err == nil {
			tv := viewTheme(*t)
			v.Theme, v.Active = p.Theme, &tv
		}
	}
	return v
}

// appearanceRoot: the prefs folder, or "" after answering 503 (no Settings > App, or no themes folder).
func (s *Server) appearanceRoot(w http.ResponseWriter) string {
	root := s.prefsRoot()
	if root == "" || s.themeStore() == nil {
		writeErr(w, http.StatusServiceUnavailable, "appearance is not available")
		return ""
	}
	return root
}

func (s *Server) getAppearance(w http.ResponseWriter, r *http.Request) {
	root := s.appearanceRoot(w)
	if root == "" {
		return
	}
	writeJSON(w, http.StatusOK, s.appearanceState(root))
}

// checkAppearance: every override must be one of the zone's variants. (An old "fx" in the body is ignored.)
func checkAppearance(a appprefs.Appearance) error {
	for zone, val := range map[string]string{"nav": a.Nav, "board": a.Board, "chat": a.Chat, "card": a.Card, "density": a.Density, "projects": a.Projects, "brand": a.Brand, "menu": a.Menu} {
		if val == "" {
			continue
		}
		if !slices.Contains(themes.Zones[zone], val) {
			return badRequest(zone + " must be one of: " + strings.Join(themes.Zones[zone], ", "))
		}
	}
	return nil
}

// putAppearance: PUT /api/appearance {theme?, overrides?}; what is missing stays as saved.
func (s *Server) putAppearance(w http.ResponseWriter, r *http.Request) {
	root := s.appearanceRoot(w)
	if root == "" {
		return
	}
	var in struct {
		Theme     *string              `json:"theme"`
		Overrides *appprefs.Appearance `json:"overrides"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if in.Theme != nil && *in.Theme != "" {
		if _, err := s.themeStore().Get(*in.Theme); errors.Is(err, themes.ErrNotFound) {
			writeErr(w, http.StatusBadRequest, "That theme does not exist.")
			return
		} else if err != nil {
			writeErr(w, http.StatusBadRequest, "That theme cannot be read: "+err.Error())
			return
		}
	}
	if in.Overrides != nil {
		if err := checkAppearance(*in.Overrides); err != nil {
			fail(w, err)
			return
		}
	}
	err := appprefs.Update(root, func(p *appprefs.Prefs) {
		if in.Theme != nil {
			p.Theme = *in.Theme
		}
		if in.Overrides != nil {
			if in.Overrides.Empty() {
				p.Appearance = nil
			} else {
				a := *in.Overrides
				p.Appearance = &a
			}
		}
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.hub.PublishAll("appearance", nil)
	writeJSON(w, http.StatusOK, s.appearanceState(root))
}

// migrateAppearance: POST /api/appearance/migrate {themes: [schema 1 objects], active}. The browser sends the
// themes it kept in localStorage before themes lived on the server.
func (s *Server) migrateAppearance(w http.ResponseWriter, r *http.Request) {
	root := s.appearanceRoot(w)
	if root == "" {
		return
	}
	var in struct {
		Themes []map[string]any `json:"themes"`
		Active string           `json:"active"`
	}
	if err := decodeMax(r, &in, maxThemeUpload); err != nil {
		fail(w, err)
		return
	}
	st := s.themeStore()
	imported := 0
	for _, obj := range in.Themes {
		name, _ := obj["name"].(string)
		slug := themes.Slug(name)
		if slug == "" {
			continue
		}
		if _, err := st.Get(slug); err == nil {
			continue // a built-in, or one already imported: never replaced
		}
		raw, err := json.Marshal(obj)
		if err != nil {
			continue
		}
		if _, err := st.ImportJSON(raw); err != nil {
			continue // an invalid theme is skipped
		}
		imported++
	}

	changed := false
	cur := ""
	err := appprefs.Update(root, func(p *appprefs.Prefs) {
		empty := p.Appearance == nil || p.Appearance.Empty()
		if p.Theme == "" && empty && in.Active != "" {
			if t, err := st.Get(themes.Slug(in.Active)); err == nil {
				p.Theme, changed = t.Slug, true
			}
		}
		cur = p.Theme
	})
	if err != nil {
		fail(w, err)
		return
	}
	if changed {
		s.hub.PublishAll("appearance", nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "theme": cur})
}
