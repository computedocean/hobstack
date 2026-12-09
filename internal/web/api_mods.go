package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"hobstack/internal/appprefs"
	"hobstack/internal/mods"
	"hobstack/internal/store"
)

// maxModUpload: the whole upload (the mod limit is 10 MB uncompressed, plus the multipart overhead).
const maxModUpload = 12 << 20

// modStageTTL: how long a staged preview waits for Install (the staged folders older than this are purged).
const modStageTTL = 30 * time.Minute

// maxDiffText: a file's text is sent with the diff only up to this size (larger or binary = the status only).
const maxDiffText = 200 << 10

// maxModError caps the stored error report (message + stack).
const maxModError = 8000

// SetMods enables mods (Settings > Mods and the /mods/ files) and the agents' propose_mod.
func (s *Server) SetMods(m *mods.Store) {
	s.mods = m
	if s.team != nil && m != nil {
		s.team.SetModStager(s.proposeModCheck)
	}
}

func (s *Server) modRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /mods/{slug}/{rev}/{file...}", s.modFile)
	mux.HandleFunc("GET /api/mods", s.listMods)
	mux.HandleFunc("PUT /api/mods", s.setModsLoad)
	mux.HandleFunc("POST /api/mods", s.stageMod)
	mux.HandleFunc("GET /api/mods/staged/{token}/file", s.stagedModFile)
	mux.HandleFunc("POST /api/mods/install", s.installMod)
	mux.HandleFunc("POST /api/mods/link", s.linkMod)
	mux.HandleFunc("PUT /api/mods/{slug}", s.setModEnabled)
	mux.HandleFunc("DELETE /api/mods/{slug}", s.deleteMod)
	mux.HandleFunc("POST /api/mods/{slug}/update/check", s.checkModUpdateAPI)
	mux.HandleFunc("POST /api/mods/{slug}/update/prepare", s.prepareModUpdate)
	mux.HandleFunc("GET /api/mods/{slug}/export", s.exportMod)
	mux.HandleFunc("GET /api/mods/{slug}/settings", s.getModSettings)
	mux.HandleFunc("PUT /api/mods/{slug}/settings", s.putModSettings)
	mux.HandleFunc("POST /api/mods/{slug}/error", s.modError)
	mux.HandleFunc("POST /api/mods/{slug}/ok", s.modOK)
	// the agents' propose_mod requests (api_mod_requests.go)
	mux.HandleFunc("GET /api/mod-requests/{id}", s.getModRequest)
	mux.HandleFunc("POST /api/mod-requests/{id}/install", s.installModRequest)
	mux.HandleFunc("POST /api/mod-requests/{id}/decline", s.declineModRequest)
}

// --- staged previews (in memory only) ---

// modStage is where a staged upload came from; Install writes it into the mods row.
// The files themselves are in the mods store (<data>/mods/.staging-<token>/).
type modStage struct {
	source    string // zip | folder | github | agent
	repo      string
	path      string
	ref       string
	projectID int64 // an agent's proposal: the project and the agent (0 = the user)
	agentID   int64
	requestID int64 // an agent's proposal: the mod_requests row the token was staged for
	created   time.Time
}

type modStages struct {
	mu sync.Mutex
	m  map[string]modStage
}

// add remembers the origin of a staged token and forgets the expired ones.
func (p *modStages) add(token string, st modStage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]modStage{}
	}
	for t, x := range p.m {
		if st.created.Sub(x.created) >= modStageTTL {
			delete(p.m, t)
		}
	}
	p.m[token] = st
}

// dropRequest forgets the tokens staged for a request and returns them (their copies are deleted by the caller).
func (p *modStages) dropRequest(requestID int64) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for t, x := range p.m {
		if x.requestID == requestID {
			delete(p.m, t)
			out = append(out, t)
		}
	}
	return out
}

// get returns the origin of a token that has not expired; take=true also removes it (only one Install wins).
func (p *modStages) get(token string, now time.Time, take bool) (modStage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok := p.m[token]
	if !ok {
		return modStage{}, false
	}
	if take || now.Sub(st.created) >= modStageTTL {
		delete(p.m, token)
	}
	if now.Sub(st.created) >= modStageTTL {
		return modStage{}, false
	}
	return st, true
}

// --- errors and helpers ---

// modFail maps the mods package's errors to HTTP answers.
func modFail(w http.ResponseWriter, err error) {
	var ie *mods.ImportError
	switch {
	case errors.As(err, &ie):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, mods.ErrNotFound), errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "mod not found")
	default:
		fail(w, err)
	}
}

// modsOr503 returns the store or answers 503.
func (s *Server) modsOr503(w http.ResponseWriter) *mods.Store {
	if s.mods == nil {
		writeErr(w, http.StatusServiceUnavailable, "mods are not available")
	}
	return s.mods
}

// noRow is the row of a mod on disk without one (a folder copied by hand into the mods folder): it starts
// turned off, so nothing runs until the user turns it on in Settings > Mods. Every install path (zip, folder,
// GitHub, link, an agent's proposal) writes its row before announcing the mod, so only hand copies get here.
func noRow(slug string) store.ModRow {
	return store.ModRow{Slug: slug, Source: "folder", Enabled: false}
}

// modRow returns the mod's row, or noRow for a mod on disk without one.
func (s *Server) modRow(slug string) (store.ModRow, error) {
	row, err := s.st.GetMod(slug)
	if errors.Is(err, store.ErrNotFound) {
		return noRow(slug), nil
	}
	return row, err
}

// ensureModRow writes the row of a mod that has none yet, so its state (on/off, errors) can be saved.
func (s *Server) ensureModRow(m *mods.Mod) error {
	if _, err := s.st.GetMod(m.Slug); !errors.Is(err, store.ErrNotFound) {
		return err
	}
	r := noRow(m.Slug)
	if m.Linked != "" {
		r.Source, r.Path = "link", m.Linked
	}
	if m.Manifest != nil {
		r.Version = m.Manifest.Version
	}
	return s.st.UpsertMod(r)
}

func (s *Server) publishMods(slug string) {
	s.hub.PublishApp("mods", map[string]string{"slug": slug})
}

// --- views ---

type modSettingView struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Options []string `json:"options,omitempty"`
	Default any      `json:"default,omitempty"`
	Set     bool     `json:"set"` // a value is saved (for a secret, the only thing the page learns)
}

type modMadeBy struct {
	AgentID   int64  `json:"agentId"`
	AgentName string `json:"agentName"`
	ProjectID int64  `json:"projectId"`
}

type modErrorView struct {
	At      time.Time `json:"at"`
	Rev     string    `json:"rev"`
	Message string    `json:"message"`
}

type modView struct {
	Slug          string           `json:"slug"`
	Name          string           `json:"name"`
	Version       string           `json:"version"`
	Author        string           `json:"author"`
	Description   string           `json:"description"`
	Permissions   []string         `json:"permissions"`
	Network       []string         `json:"network"`
	Places        []string         `json:"places"`
	Settings      []modSettingView `json:"settings"`
	Preview       string           `json:"preview,omitempty"` // a file of the mod, served at /mods/<slug>/<rev>/<preview>
	Rev           string           `json:"rev"`
	Enabled       bool             `json:"enabled"`
	Source        string           `json:"source"`
	Repo          string           `json:"repo"`
	Path          string           `json:"path"`
	Ref           string           `json:"ref"`
	MadeBy        *modMadeBy       `json:"madeBy,omitempty"`
	LatestVersion string           `json:"latestVersion,omitempty"`
	LastError     *modErrorView    `json:"lastError,omitempty"`
	Linked        bool             `json:"linked"`
	Missing       string           `json:"missing,omitempty"` // a linked folder that is gone: shown, never served
}

type modsList struct {
	Load bool      `json:"load"`
	Mods []modView `json:"mods"`
}

// viewMod joins the files on disk with the row.
func (s *Server) viewMod(m mods.Mod, row store.ModRow) modView {
	v := modView{Slug: m.Slug, Name: m.Slug, Rev: m.Rev, Enabled: row.Enabled, Source: row.Source, Repo: row.Repo,
		Path: row.Path, Ref: row.Ref, Linked: m.Linked != "", Missing: m.Missing,
		Permissions: []string{}, Network: []string{}, Places: []string{}, Settings: []modSettingView{}}
	if mf := m.Manifest; mf != nil {
		v.Name, v.Version, v.Author, v.Description, v.Preview = mf.Name, mf.Version, mf.Author, mf.Description, mf.Preview
		v.Permissions = append(v.Permissions, mf.Permissions...)
		v.Network = append(v.Network, mf.Network...)
		v.Places = append(v.Places, mf.Places...)
		saved := map[string]any{}
		if s.mods != nil && len(mf.Settings) > 0 {
			if vals, err := s.mods.Settings(m.Slug); err == nil {
				saved = vals
			}
		}
		for _, st := range mf.Settings {
			_, set := saved[st.Key]
			v.Settings = append(v.Settings, modSettingView{Key: st.Key, Label: st.Label, Type: st.Type, Options: st.Options, Default: st.Default, Set: set})
		}
	}
	if row.MadeByAgent != nil {
		mb := &modMadeBy{AgentID: *row.MadeByAgent}
		if row.MadeInProject != nil {
			mb.ProjectID = *row.MadeInProject
		}
		if a, err := s.st.GetAgent(*row.MadeByAgent); err == nil {
			mb.AgentName = a.Name
		}
		v.MadeBy = mb
	}
	// Only GitHub mods are checked for updates; a row of another source never shows one.
	if row.Source == "github" && row.Latest != "" && row.Latest != row.Ref {
		v.LatestVersion = row.LatestVersion
	}
	if row.LastError != "" {
		e := &modErrorView{Rev: row.LastErrorRev, Message: row.LastError}
		if row.LastErrorAt != nil {
			e.At = *row.LastErrorAt
		}
		v.LastError = e
	}
	return v
}

// modViewOf reads one installed mod and its row.
func (s *Server) modViewOf(slug string) (modView, error) {
	m, err := s.mods.Get(slug)
	if err != nil {
		return modView{}, err
	}
	row, err := s.modRow(slug)
	if err != nil {
		return modView{}, err
	}
	return s.viewMod(*m, row), nil
}

// --- list and the global switch ---

// modsLoad: the global "Load mods" switch (on when there is no app.json to read).
func (s *Server) modsLoad() bool {
	root := s.prefsRoot()
	if root == "" {
		return true
	}
	off := appprefs.Load(root).ModsOff
	return off == nil || !*off
}

func (s *Server) listMods(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	list, err := ms.List()
	if err != nil {
		modFail(w, err)
		return
	}
	rows, err := s.st.ListMods()
	if err != nil {
		fail(w, err)
		return
	}
	bySlug := map[string]store.ModRow{}
	for _, r := range rows {
		bySlug[r.Slug] = r
	}
	out := modsList{Load: s.modsLoad(), Mods: []modView{}}
	for _, m := range list {
		row, ok := bySlug[m.Slug]
		if !ok {
			row = noRow(m.Slug)
		}
		out.Mods = append(out.Mods, s.viewMod(m, row))
	}
	writeJSON(w, http.StatusOK, out)
}

// setModsLoad: PUT /api/mods {load}.
func (s *Server) setModsLoad(w http.ResponseWriter, r *http.Request) {
	root := s.prefsRoot()
	if root == "" {
		writeErr(w, http.StatusServiceUnavailable, "settings are not available")
		return
	}
	var in struct {
		Load *bool `json:"load"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if in.Load == nil {
		writeErr(w, http.StatusBadRequest, "load is required")
		return
	}
	err := appprefs.Update(root, func(p *appprefs.Prefs) {
		if *in.Load {
			p.ModsOff = nil
		} else {
			off := true
			p.ModsOff = &off
		}
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.publishMods("")
	writeJSON(w, http.StatusOK, map[string]bool{"load": *in.Load})
}

// --- staging and install ---

type stagedFile struct {
	Path string `json:"path"`
	Size int    `json:"size"`
}

type diffEntry struct {
	Path   string  `json:"path"`
	Status string  `json:"status"` // added | changed | removed
	Before *string `json:"before,omitempty"`
	After  *string `json:"after,omitempty"`
}

type stagedView struct {
	Token    string         `json:"token"`
	Manifest *mods.Manifest `json:"manifest"`
	Source   string         `json:"source"`
	Repo     string         `json:"repo,omitempty"` // github: owner/repo, the folder and the pinned commit
	Path     string         `json:"path,omitempty"` // (an agent's proposal: the folder inside the agent's folder)
	Ref      string         `json:"ref,omitempty"`
	Files    []stagedFile   `json:"files"`
	MainJS   string         `json:"mainJs"`
	Readme   string         `json:"readme,omitempty"`
	Replaces *modView       `json:"replaces,omitempty"`
	Diff     []diffEntry    `json:"diff,omitempty"`
}

// isText: small enough and readable as text, so the install screen can show it.
func isText(b []byte) bool {
	return len(b) <= maxDiffText && utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

func textPtr(b []byte) *string {
	if !isText(b) {
		return nil
	}
	s := string(b)
	return &s
}

// modDiff compares the installed files with the staged ones.
func modDiff(old, cur map[string][]byte) []diffEntry {
	out := []diffEntry{}
	for p, after := range cur {
		before, had := old[p]
		switch {
		case !had:
			out = append(out, diffEntry{Path: p, Status: "added", After: textPtr(after)})
		case !bytes.Equal(before, after):
			d := diffEntry{Path: p, Status: "changed"}
			if isText(before) && isText(after) {
				d.Before, d.After = textPtr(before), textPtr(after)
			}
			out = append(out, d)
		}
	}
	for p, before := range old {
		if _, ok := cur[p]; !ok {
			out = append(out, diffEntry{Path: p, Status: "removed", Before: textPtr(before)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// stagedViewOf builds the install screen's data for a staged token: the files, main.js, the README and, when the
// slug is already installed, what it replaces and the diff.
func (s *Server) stagedViewOf(token string, st modStage) (stagedView, error) {
	files, m, err := s.mods.StagedFiles(token)
	if err != nil {
		return stagedView{}, err
	}
	v := stagedView{Token: token, Manifest: m, Source: st.source, Repo: st.repo, Path: st.path, Ref: st.ref, Files: []stagedFile{}}
	for p, data := range files {
		v.Files = append(v.Files, stagedFile{Path: p, Size: len(data)})
		if p == "main.js" {
			v.MainJS = string(data)
		}
		if strings.EqualFold(p, "README.md") && isText(data) {
			v.Readme = string(data)
		}
	}
	sort.Slice(v.Files, func(i, j int) bool { return v.Files[i].Path < v.Files[j].Path })
	if cur, err := s.modViewOf(m.Slug); err == nil {
		v.Replaces = &cur
		if old, err := s.mods.Files(m.Slug); err == nil {
			v.Diff = modDiff(old, files)
		}
	}
	return v, nil
}

// stageMod: POST /api/mods, multipart with "zip" (one file) or "files" (a folder's files; the file name is the
// relative path), or JSON {url} for a mod on GitHub. Nothing is installed: the answer is the install screen.
func (s *Server) stageMod(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		s.stageModURL(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxModUpload)
	if err := r.ParseMultipartForm(maxModUpload); err != nil {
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

	var token, source string
	var err error
	switch {
	case len(form.File["zip"]) == 1:
		source = "zip"
		var raw []byte
		if raw, err = readUpload(form.File["zip"][0]); err == nil {
			token, _, err = ms.StageZip(bytes.NewReader(raw), int64(len(raw)))
		}
	case len(form.File["files"]) > 0:
		source = "folder"
		if len(form.File["files"]) > mods.MaxFiles*2 {
			writeErr(w, http.StatusBadRequest, "The folder has too many files.")
			return
		}
		files := map[string][]byte{}
		for _, fh := range form.File["files"] {
			var raw []byte
			if raw, err = readUpload(fh); err != nil {
				break
			}
			files[uploadPath(fh.Header.Get("Content-Disposition"), fh.Filename)] = raw
		}
		if err == nil {
			token, _, err = ms.Stage(files)
		}
	default:
		writeErr(w, http.StatusBadRequest, "Send a zip or the mod's files.")
		return
	}
	if err != nil {
		modFail(w, err)
		return
	}
	st := modStage{source: source, created: s.now()}
	s.modStages.add(token, st)
	v, err := s.stagedViewOf(token, st)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// stagedModFile: GET /api/mods/staged/{token}/file?path= -> {path, size, text?, binary}, for the install screen's viewer.
func (s *Server) stagedModFile(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	token := r.PathValue("token")
	if _, ok := s.modStages.get(token, s.now(), false); !ok {
		writeErr(w, http.StatusNotFound, "This preview expired; add the mod again.")
		return
	}
	files, _, err := ms.StagedFiles(token)
	if err != nil {
		modFail(w, err)
		return
	}
	p := r.URL.Query().Get("path")
	data, ok := files[p]
	if !ok {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	out := map[string]any{"path": p, "size": len(data), "binary": !isText(data)}
	if isText(data) {
		out["text"] = string(data)
	}
	writeJSON(w, http.StatusOK, out)
}

// installMod: POST /api/mods/install {token}. An update keeps the mod's on/off state.
func (s *Server) installMod(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	// an agent's proposal is installed only from its request (which checks the slug and closes the request);
	// the token is not consumed, so the request can still install it
	if st, ok := s.modStages.get(in.Token, s.now(), false); ok && st.source == "agent" {
		writeErr(w, http.StatusConflict, "Install this mod from its request in Needs you.")
		return
	}
	st, ok := s.modStages.get(in.Token, s.now(), true)
	if !ok {
		writeErr(w, http.StatusNotFound, "This preview expired; add the mod again.")
		return
	}
	v, err := s.installStaged(in.Token, st)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// installStaged installs a staged token and writes its row (shared with the agents' proposals).
func (s *Server) installStaged(token string, st modStage) (modView, error) {
	m, err := s.mods.Install(token)
	if err != nil {
		return modView{}, err
	}
	enabled := true
	if old, err := s.st.GetMod(m.Slug); err == nil {
		enabled = old.Enabled
	}
	row := store.ModRow{Slug: m.Slug, Source: st.source, Repo: st.repo, Path: st.path, Ref: st.ref,
		Version: m.Manifest.Version, Enabled: enabled}
	if st.agentID != 0 {
		row.MadeByAgent, row.MadeInProject = &st.agentID, &st.projectID
	}
	if err := s.st.UpsertMod(row); err != nil {
		return modView{}, err
	}
	s.publishMods(m.Slug)
	return s.modViewOf(m.Slug)
}

// linkMod: POST /api/mods/link {path} (development: the mod is served from its folder and reloads on change).
func (s *Server) linkMod(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	m, err := ms.Link(strings.TrimSpace(in.Path))
	if err != nil {
		modFail(w, err)
		return
	}
	enabled := true
	if old, err := s.st.GetMod(m.Slug); err == nil {
		enabled = old.Enabled
	}
	if err := s.st.UpsertMod(store.ModRow{Slug: m.Slug, Source: "link", Path: m.Linked, Version: m.Manifest.Version, Enabled: enabled}); err != nil {
		fail(w, err)
		return
	}
	s.publishMods(m.Slug)
	v, err := s.modViewOf(m.Slug)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// --- one mod ---

// setModEnabled: PUT /api/mods/{slug} {enabled}.
func (s *Server) setModEnabled(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	slug := r.PathValue("slug")
	m, err := ms.Get(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	if in.Enabled != nil {
		if err := s.ensureModRow(m); err != nil {
			fail(w, err)
			return
		}
		if err := s.st.SetModEnabled(slug, *in.Enabled); err != nil {
			fail(w, err)
			return
		}
		s.publishMods(slug)
	}
	v, err := s.modViewOf(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// deleteMod: DELETE /api/mods/{slug}?keepData=1 (keepData keeps its settings and data for a later install).
func (s *Server) deleteMod(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	slug := r.PathValue("slug")
	if err := ms.Delete(slug, r.URL.Query().Get("keepData") == "1"); err != nil {
		// No files but a row left over: delete the row anyway, or the slug stays taken for agents.
		if !errors.Is(err, mods.ErrNotFound) {
			modFail(w, err)
			return
		}
		if derr := s.st.DeleteMod(slug); derr != nil {
			modFail(w, derr) // store.ErrNotFound -> 404: neither files nor row
			return
		}
		s.publishMods(slug)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if err := s.st.DeleteMod(slug); err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	}
	s.publishMods(slug)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) exportMod(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	slug := r.PathValue("slug")
	// into memory first, so an error can still become a proper status
	var buf bytes.Buffer
	if err := ms.Export(slug, &buf); err != nil {
		modFail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+slug+`.zip"`)
	w.Write(buf.Bytes())
}

// --- settings ---

// modManifest returns the manifest of an installed mod (a dangling link has none: 404).
func (s *Server) modManifest(w http.ResponseWriter, slug string) *mods.Manifest {
	ms := s.modsOr503(w)
	if ms == nil {
		return nil
	}
	m, err := ms.Get(slug)
	if err == nil && m.Manifest == nil {
		err = mods.ErrNotFound
	}
	if err != nil {
		modFail(w, err)
		return nil
	}
	return m.Manifest
}

// getModSettings: GET /api/mods/{slug}/settings -> {values}. A secret is never sent back: {set: true|false}.
func (s *Server) getModSettings(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	mf := s.modManifest(w, slug)
	if mf == nil {
		return
	}
	saved, err := s.mods.Settings(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	out := map[string]any{}
	for _, st := range mf.Settings {
		val, ok := saved[st.Key]
		switch {
		case st.Type == "secret":
			out[st.Key] = map[string]bool{"set": ok}
		case ok:
			out[st.Key] = val
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"values": out})
}

// checkSetting: the value fits the setting's type.
func checkSetting(st mods.Setting, raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, badRequest("invalid value for " + st.Key)
	}
	ok := false
	switch st.Type {
	case "text", "secret":
		_, ok = v.(string)
	case "bool":
		_, ok = v.(bool)
	case "number":
		_, ok = v.(float64)
	case "select":
		str, isStr := v.(string)
		ok = isStr && slices.Contains(st.Options, str)
	}
	if !ok {
		return nil, badRequest(st.Label + ": the value does not fit the setting's type (" + st.Type + ")")
	}
	return v, nil
}

// putModSettings: PUT /api/mods/{slug}/settings {values}. Keys left out keep their value, null clears one,
// and a secret sent as "" keeps the saved secret (the page never has it).
func (s *Server) putModSettings(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	mf := s.modManifest(w, slug)
	if mf == nil {
		return
	}
	var in struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	defs := map[string]mods.Setting{}
	for _, st := range mf.Settings {
		defs[st.Key] = st
	}
	saved, err := s.mods.Settings(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	for key, raw := range in.Values {
		st, ok := defs[key]
		if !ok {
			writeErr(w, http.StatusBadRequest, "The mod has no setting "+key+".")
			return
		}
		if string(bytes.TrimSpace(raw)) == "null" {
			delete(saved, key)
			continue
		}
		v, err := checkSetting(st, raw)
		if err != nil {
			fail(w, err)
			return
		}
		if st.Type == "secret" && v == "" {
			continue
		}
		saved[key] = v
	}
	if err := s.mods.SetSettings(slug, saved); err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- errors reported by the pages ---

// modError: POST /api/mods/{slug}/error {rev, message, stack}. The newest report wins.
func (s *Server) modError(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Rev     string `json:"rev"`
		Message string `json:"message"`
		Stack   string `json:"stack"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	slug := r.PathValue("slug")
	m, err := ms.Get(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	if err := s.ensureModRow(m); err != nil {
		fail(w, err)
		return
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		msg = "Unknown error"
	}
	if st := strings.TrimSpace(in.Stack); st != "" && !strings.Contains(msg, st) {
		msg += "\n\n" + st
	}
	if len(msg) > maxModError {
		msg = strings.ToValidUTF8(msg[:maxModError], "") + "…"
	}
	if err := s.st.SetModError(slug, in.Rev, msg); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// modOK: POST /api/mods/{slug}/ok {rev}: the rev activated fine; an error of another rev is cleared.
func (s *Server) modOK(w http.ResponseWriter, r *http.Request) {
	ms := s.modsOr503(w)
	if ms == nil {
		return
	}
	var in struct {
		Rev string `json:"rev"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := s.st.ClearModError(r.PathValue("slug"), in.Rev); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- the files ---

// modTypes: the types a mod's files are served with; anything else is not served.
var modTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".svg": "image/svg+xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif",
	".woff2": "font/woff2", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
}

// modFile: GET /mods/{slug}/{rev}/{file...}. Only enabled mods. The rev is in the path so a mod's relative
// imports change URL on reload too; a stale rev still gets the current file (no 404 in the middle of a reload),
// just without the long cache.
func (s *Server) modFile(w http.ResponseWriter, r *http.Request) {
	slug, file := r.PathValue("slug"), r.PathValue("file")
	ctype := modTypes[strings.ToLower(path.Ext(file))]
	if s.mods == nil || ctype == "" {
		http.NotFound(w, r)
		return
	}
	m, err := s.mods.Get(slug)
	if err != nil || m.Missing != "" {
		http.NotFound(w, r)
		return
	}
	if row, err := s.modRow(slug); err != nil || !row.Enabled {
		http.NotFound(w, r)
		return
	}
	f, err := s.mods.Open(slug, file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	if m.Linked == "" && r.PathValue("rev") == m.Rev {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if ctype == "image/svg+xml" {
		// an SVG opened directly must not run script on the app's origin
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	io.Copy(w, f)
}

// WatchMods polls the linked mods every second and tells the pages which one changed, so they reload it.
func (s *Server) WatchMods(ctx context.Context) {
	if s.mods == nil {
		return
	}
	s.mods.Changed() // the starting point
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, slug := range s.mods.Changed() {
				log.Printf("mods: %s changed, reloading", slug)
				s.publishMods(slug)
			}
		}
	}
}
