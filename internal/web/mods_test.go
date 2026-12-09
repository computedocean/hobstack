package web

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hobstack/internal/mods"
)

// modsEnv: the test server with a mods store in a temporary folder.
func modsEnv(t *testing.T) *env {
	t.Helper()
	e := setup(t)
	e.srv.SetMods(mods.New(filepath.Join(t.TempDir(), "mods"), "dev"))
	return e
}

func modZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, c)
	}
	zw.Close()
	return buf.Bytes()
}

// stageZip posts a zip to POST /api/mods and returns the staged view.
func (e *env) stageZip(t *testing.T, raw []byte) stagedView {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("zip", "mod.zip")
	fw.Write(raw)
	mw.Close()
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/mods", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-HobStack", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("stage: %d %s", res.StatusCode, out)
	}
	var v stagedView
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *env) installMod(t *testing.T, files map[string]string) modView {
	t.Helper()
	staged := e.stageZip(t, modZip(t, files))
	code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token})
	if code != http.StatusOK {
		t.Fatalf("install: %d %s", code, raw)
	}
	var v modView
	json.Unmarshal(raw, &v)
	return v
}

func (e *env) listMods(t *testing.T) modsList {
	t.Helper()
	code, raw := e.do(t, "GET", "/api/mods", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d %s", code, raw)
	}
	var l modsList
	json.Unmarshal(raw, &l)
	return l
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

const helloManifest = `{"schema":1,"name":"Hello","slug":"hello","version":"1.0.0"}`

func TestModInstallFlow(t *testing.T) {
	e := modsEnv(t)
	staged := e.stageZip(t, modZip(t, map[string]string{
		"hello/mod.json": helloManifest, "hello/main.js": "export function activate() {}", "hello/README.md": "# Hello",
	}))
	if staged.Token == "" || staged.Manifest == nil || staged.Manifest.Slug != "hello" {
		t.Fatalf("staged %+v", staged)
	}
	if staged.MainJS != "export function activate() {}" || staged.Readme != "# Hello" || len(staged.Files) != 3 {
		t.Fatalf("staged files: %+v", staged)
	}
	if staged.Replaces != nil {
		t.Fatal("a new mod replaces nothing")
	}
	// the install screen's viewer
	code, raw := e.do(t, "GET", "/api/mods/staged/"+staged.Token+"/file?path=main.js", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), "activate") {
		t.Fatalf("staged file: %d %s", code, raw)
	}

	code, raw = e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token})
	if code != http.StatusOK {
		t.Fatalf("install: %d %s", code, raw)
	}
	var v modView
	json.Unmarshal(raw, &v)
	if v.Slug != "hello" || !v.Enabled || v.Source != "zip" || v.Rev == "" || v.Version != "1.0.0" {
		t.Fatalf("installed %+v", v)
	}
	// the token is used up
	if code, _ := e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token}); code != http.StatusNotFound {
		t.Fatalf("second install: %d", code)
	}

	l := e.listMods(t)
	if !l.Load || len(l.Mods) != 1 || !l.Mods[0].Enabled || l.Mods[0].Name != "Hello" {
		t.Fatalf("list %+v", l)
	}
	res, body := get(t, e.ts.URL+"/mods/hello/"+v.Rev+"/main.js")
	if res.StatusCode != http.StatusOK || body != "export function activate() {}" {
		t.Fatalf("file: %d %q", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("content type %q", ct)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("headers %v", res.Header)
	}
	// a stale rev still serves the current file, without the long cache
	res, body = get(t, e.ts.URL+"/mods/hello/oldrev/main.js")
	if res.StatusCode != http.StatusOK || strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("stale rev: %d %v", res.StatusCode, res.Header)
	}

	// export, then remove
	res, body = get(t, e.ts.URL+"/api/mods/hello/export")
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/zip" || len(body) == 0 {
		t.Fatalf("export: %d", res.StatusCode)
	}
	if code, raw := e.do(t, "DELETE", "/api/mods/hello", nil); code != http.StatusOK {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if l := e.listMods(t); len(l.Mods) != 0 {
		t.Fatalf("after delete %+v", l)
	}
	if _, err := e.st.GetMod("hello"); err == nil {
		t.Fatal("the row stays after delete")
	}
}

func TestModFileRouteRefuses(t *testing.T) {
	e := modsEnv(t)
	v := e.installMod(t, map[string]string{"mod.json": helloManifest, "main.js": "x", "data.bin": "?"})
	base := e.ts.URL + "/mods/hello/" + v.Rev + "/"
	for _, p := range []string{
		"/mods/hello/r/../../app.json",
		"/mods/hello/r/..%2F..%2Fapp.json",
		"/mods/hello/r/.git/config",
		base + "data.bin", // not an allowed type
		base + "missing.js",
		"/mods/nope/r/main.js",
	} {
		url := p
		if strings.HasPrefix(p, "/") {
			url = e.ts.URL + p
		}
		if res, _ := get(t, url); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	// disabled: not served
	if code, raw := e.do(t, "PUT", "/api/mods/hello", map[string]bool{"enabled": false}); code != http.StatusOK {
		t.Fatalf("disable: %d %s", code, raw)
	}
	if res, _ := get(t, base+"main.js"); res.StatusCode != http.StatusNotFound {
		t.Fatalf("disabled mod served: %d", res.StatusCode)
	}
	if l := e.listMods(t); l.Mods[0].Enabled {
		t.Fatal("the list says enabled")
	}
}

func TestModReplaceShowsDiff(t *testing.T) {
	e := modsEnv(t)
	e.installMod(t, map[string]string{"mod.json": helloManifest, "main.js": "one", "old.css": "a{}"})
	staged := e.stageZip(t, modZip(t, map[string]string{
		"mod.json": strings.Replace(helloManifest, "1.0.0", "1.1.0", 1), "main.js": "two", "new.css": "b{}",
	}))
	if staged.Replaces == nil || staged.Replaces.Slug != "hello" || staged.Replaces.Source != "zip" {
		t.Fatalf("replaces %+v", staged.Replaces)
	}
	got := map[string]diffEntry{}
	for _, d := range staged.Diff {
		got[d.Path] = d
	}
	if d := got["main.js"]; d.Status != "changed" || d.Before == nil || *d.Before != "one" || d.After == nil || *d.After != "two" {
		t.Fatalf("main.js %+v", d)
	}
	if got["new.css"].Status != "added" || got["old.css"].Status != "removed" || got["mod.json"].Status != "changed" {
		t.Fatalf("diff %+v", staged.Diff)
	}
	// the update keeps a disabled mod disabled
	e.do(t, "PUT", "/api/mods/hello", map[string]bool{"enabled": false})
	code, raw := e.do(t, "POST", "/api/mods/install", map[string]string{"token": staged.Token})
	var v modView
	json.Unmarshal(raw, &v)
	if code != http.StatusOK || v.Version != "1.1.0" || v.Enabled {
		t.Fatalf("update: %d %s", code, raw)
	}
}

func TestModSettingsSecretHidden(t *testing.T) {
	e := modsEnv(t)
	e.installMod(t, map[string]string{"main.js": "x", "mod.json": `{"schema":1,"name":"Hello","slug":"hello","settings":[
		{"key":"token","label":"Token","type":"secret"},{"key":"user","label":"User","type":"text"},
		{"key":"on","label":"On","type":"bool"},{"key":"color","label":"Color","type":"select","options":["red","blue"]}]}`})
	put := func(vals string) (int, string) {
		var m map[string]any
		json.Unmarshal([]byte(vals), &m)
		code, raw := e.do(t, "PUT", "/api/mods/hello/settings", map[string]any{"values": m})
		return code, string(raw)
	}
	read := func() string {
		code, raw := e.do(t, "GET", "/api/mods/hello/settings", nil)
		if code != http.StatusOK {
			t.Fatalf("get settings: %d %s", code, raw)
		}
		return string(raw)
	}
	if code, raw := put(`{"token":"s3cret","user":"me","on":true}`); code != http.StatusOK || strings.Contains(raw, "s3cret") {
		t.Fatalf("put: %d %s", code, raw)
	}
	got := read()
	if strings.Contains(got, "s3cret") || !strings.Contains(got, `"token":{"set":true}`) || !strings.Contains(got, `"user":"me"`) {
		t.Fatalf("settings %s", got)
	}
	// the list says which settings are saved, never the secret
	if code, raw := e.do(t, "GET", "/api/mods", nil); code != http.StatusOK || strings.Contains(string(raw), "s3cret") {
		t.Fatalf("list leaks: %s", raw)
	}
	// "" keeps the secret
	put(`{"token":"","user":"you"}`)
	if vals, _ := e.srv.mods.Settings("hello"); vals["token"] != "s3cret" || vals["user"] != "you" || vals["on"] != true {
		t.Fatalf("after keep: %v", vals)
	}
	// null clears it
	put(`{"token":null}`)
	if got := read(); !strings.Contains(got, `"token":{"set":false}`) {
		t.Fatalf("after clear %s", got)
	}
	// wrong types and unknown keys are refused
	for _, bad := range []string{`{"on":"yes"}`, `{"color":"green"}`, `{"nope":1}`, `{"user":5}`} {
		if code, raw := put(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, raw)
		}
	}
	if fi, err := os.Stat(filepath.Join(e.srv.mods.DataDir("hello"), "settings.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("settings file: %v %v", fi, err)
	}
}

func TestModErrorReport(t *testing.T) {
	e := modsEnv(t)
	v := e.installMod(t, map[string]string{"mod.json": helloManifest, "main.js": "x"})
	if code, raw := e.do(t, "POST", "/api/mods/hello/error", map[string]string{"rev": v.Rev, "message": "boom", "stack": "at main.js:1"}); code != http.StatusOK {
		t.Fatalf("error: %d %s", code, raw)
	}
	l := e.listMods(t)
	if le := l.Mods[0].LastError; le == nil || !strings.Contains(le.Message, "boom") || le.Rev != v.Rev || le.At.IsZero() {
		t.Fatalf("lastError %+v", le)
	}
	// the same rev activating fine (another page) does not clear it
	e.do(t, "POST", "/api/mods/hello/ok", map[string]string{"rev": v.Rev})
	if l := e.listMods(t); l.Mods[0].LastError == nil {
		t.Fatal("cleared by the same rev")
	}
	e.do(t, "POST", "/api/mods/hello/ok", map[string]string{"rev": "newer"})
	if l := e.listMods(t); l.Mods[0].LastError != nil {
		t.Fatalf("not cleared: %+v", l.Mods[0].LastError)
	}
	if code, _ := e.do(t, "POST", "/api/mods/nope/error", map[string]string{"rev": "r", "message": "m"}); code != http.StatusNotFound {
		t.Fatalf("unknown mod: %d", code)
	}
}

func TestModsLoadSwitch(t *testing.T) {
	e := modsEnv(t)
	// without Settings > App there is nowhere to save it
	if code, _ := e.do(t, "PUT", "/api/mods", map[string]bool{"load": false}); code != http.StatusServiceUnavailable {
		t.Fatalf("no prefs: %d", code)
	}
	root := t.TempDir()
	e.srv.SetApp(filepath.Join(root, "hobstack"), root, root, filepath.Join(root, "hobstack.log"), func() {})
	if !e.listMods(t).Load {
		t.Fatal("load is on by default")
	}
	if code, raw := e.do(t, "PUT", "/api/mods", map[string]bool{"load": false}); code != http.StatusOK {
		t.Fatalf("off: %d %s", code, raw)
	}
	if e.listMods(t).Load {
		t.Fatal("still on")
	}
	e.do(t, "PUT", "/api/mods", map[string]bool{"load": true})
	if !e.listMods(t).Load {
		t.Fatal("still off")
	}
}

func TestLinkedModReloadEvent(t *testing.T) {
	e := modsEnv(t)
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "mod.json"), []byte(helloManifest), 0o644)
	os.WriteFile(filepath.Join(folder, "main.js"), []byte("one"), 0o644)
	code, raw := e.do(t, "POST", "/api/mods/link", map[string]string{"path": folder})
	if code != http.StatusOK {
		t.Fatalf("link: %d %s", code, raw)
	}
	var v modView
	json.Unmarshal(raw, &v)
	if !v.Linked || v.Source != "link" || !v.Enabled {
		t.Fatalf("linked %+v", v)
	}
	res, _ := get(t, e.ts.URL+"/mods/hello/"+v.Rev+"/main.js")
	if res.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("linked cache %q", res.Header.Get("Cache-Control"))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.srv.WatchMods(ctx)

	stream, err := http.Get(e.ts.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	rd := bufio.NewReader(stream.Body)
	if line, err := rd.ReadString('\n'); err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("first line %q %v", line, err)
	}
	// a different size, so the change shows even where mtimes are coarse
	os.WriteFile(filepath.Join(folder, "main.js"), []byte("export default 2"), 0o644)

	found := make(chan string, 1)
	go func() {
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "data: ") && strings.Contains(line, `"type":"mods"`) {
				found <- line
				return
			}
		}
	}()
	select {
	case line := <-found:
		if !strings.Contains(line, `"slug":"hello"`) {
			t.Fatalf("event %s", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no mods event within 3 s")
	}
}
