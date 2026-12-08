package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	maxAvatarBytes  = 512 << 10 // the uploaded PNG
	maxAvatarSide   = 1024      // px, width and height
	avatarFormExtra = 64 << 10  // room for the multipart framing around the file
)

var avatarFileRe = regexp.MustCompile(`^[0-9a-f]{16}\.png$`)

// avatarLock returns the lock of one project: two quick avatar changes of the same project
// must not delete each other's file. The locks are never removed (one small mutex per project).
func (s *Server) avatarLock(id int64) *sync.Mutex {
	s.avatarMu.Lock()
	defer s.avatarMu.Unlock()
	if s.avatarLocks == nil {
		s.avatarLocks = map[int64]*sync.Mutex{}
	}
	m, ok := s.avatarLocks[id]
	if !ok {
		m = &sync.Mutex{}
		s.avatarLocks[id] = m
	}
	return m
}

// avatarDir is where the project's avatar image lives: <data>/projects/<pid>/avatar.
func (s *Server) avatarDir(id int64) string {
	return filepath.Join(s.dirs.Projects, strconv.FormatInt(id, 10), "avatar")
}

// setAvatar saves an uploaded image (multipart field "image").
func (s *Server) setAvatar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	proj, err := s.st.GetProject(id)
	if err != nil {
		fail(w, err)
		return
	}
	prev := proj.Avatar
	lock := s.avatarLock(id)
	lock.Lock()
	defer lock.Unlock()

	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "multipart/form-data" {
		fail(w, badRequest("send the picture in the field \"image\""))
		return
	}
	value, err := s.storeAvatarImage(w, r, id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.st.SetProjectAvatar(id, value); err != nil {
		// the new file may already be in the folder: keep only the previous row's image
		s.cleanAvatarDir(id, strings.TrimPrefix(prev, "image:"))
		fail(w, err)
		return
	}
	s.cleanAvatarDir(id, strings.TrimPrefix(value, "image:"))
	writeJSON(w, http.StatusOK, map[string]string{"avatar": value})
}

// storeAvatarImage checks the uploaded PNG, re-encodes it and writes it to the avatar folder.
// What is stored (and served) is only what the server encoded itself, never the uploaded bytes.
func (s *Server) storeAvatarImage(w http.ResponseWriter, r *http.Request, id int64) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+avatarFormExtra)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return "", badRequest("the image is missing or too large (512 KB at most)")
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile("image")
	if err != nil {
		return "", badRequest("send the picture in the field \"image\"")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxAvatarBytes+1))
	if err != nil || len(raw) > maxAvatarBytes {
		return "", badRequest("the image is too large (512 KB at most)")
	}
	if http.DetectContentType(raw) != "image/png" {
		return "", badRequest("the avatar must be a PNG")
	}
	// the size first (cheap), so a huge declared image is never decoded
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", badRequest("the PNG is not valid")
	}
	if cfg.Width > maxAvatarSide || cfg.Height > maxAvatarSide {
		return "", badRequest("the image is too big (1024 x 1024 px at most)")
	}
	img, err := png.Decode(bytes.NewReader(raw)) // a full decode: a truncated file fails here
	if err != nil {
		return "", badRequest("the PNG is not valid")
	}
	var enc bytes.Buffer
	if err := png.Encode(&enc, img); err != nil {
		return "", err
	}
	sum := sha256.Sum256(enc.Bytes())
	name := hex.EncodeToString(sum[:])[:16] + ".png"

	dir := s.avatarDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// a temporary file + rename, so a reader never sees half a file
	tmp, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(enc.Bytes())
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return "image:" + name, nil
}

// cleanAvatarDir deletes every file of the avatar folder except keep ("" = delete all).
func (s *Server) cleanAvatarDir(id int64, keep string) {
	dir := s.avatarDir(id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // no folder, nothing to clean
	}
	for _, e := range entries {
		if e.Name() == keep {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			log.Printf("cannot delete old avatar file %s: %v", e.Name(), err)
		}
	}
}

// deleteAvatar removes the avatar (the initial is shown again).
func (s *Server) deleteAvatar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	lock := s.avatarLock(id)
	lock.Lock()
	defer lock.Unlock()
	if err := s.st.SetProjectAvatar(id, ""); err != nil {
		fail(w, err)
		return
	}
	s.cleanAvatarDir(id, "")
	w.WriteHeader(http.StatusNoContent)
}

// getAvatar serves the project's current avatar image. The name is checked against the saved
// one before anything is opened, so the URL cannot reach any other file.
func (s *Server) getAvatar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	p, err := s.st.GetProject(id)
	if err != nil {
		fail(w, err)
		return
	}
	file := r.PathValue("file")
	if !avatarFileRe.MatchString(file) || p.Avatar != "image:"+file {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(s.avatarDir(id), file))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// the name is a hash of the content, so it can be cached for good
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(data)
}
