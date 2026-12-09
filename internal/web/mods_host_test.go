package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// hostMod installs a mod with the given permissions / network list / settings (JSON fragments).
func (e *env) hostMod(t *testing.T, perms, network, settings string) {
	t.Helper()
	if network == "" {
		network = "[]"
	}
	if settings == "" {
		settings = "[]"
	}
	e.installMod(t, map[string]string{"main.js": "x", "mod.json": `{"schema":1,"name":"Host","slug":"host","permissions":` + perms +
		`,"network":` + network + `,"settings":` + settings + `}`})
}

type execOut struct {
	Code     int    `json:"code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timedOut"`
}

func needsUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
}

func TestExecNeedsPermission(t *testing.T) {
	e := modsEnv(t)
	e.hostMod(t, `["data"]`, "", "")
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "echo", "args": []string{"hi"}})
	if code != http.StatusForbidden || !strings.Contains(string(raw), `This mod did not declare \"exec\".`) {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestExecCwdRefused(t *testing.T) {
	needsUnix(t)
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", "")
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "pwd", "cwd": "/etc"})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "The command must run in a project folder or the mod's data folder.") {
		t.Fatalf("%d %s", code, raw)
	}
	// a project's folder and the default (the mod's files folder) are fine
	dir := t.TempDir()
	e.createProject(t, dir)
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o755)
	for _, cwd := range []string{sub, ""} {
		code, raw = e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "pwd", "cwd": cwd})
		if code != http.StatusOK {
			t.Fatalf("cwd %q: %d %s", cwd, code, raw)
		}
	}
	var out execOut
	json.Unmarshal(raw, &out)
	if got, _ := filepath.EvalSymlinks(strings.TrimSpace(out.Stdout)); !strings.HasSuffix(got, filepath.Join("host", "files")) {
		t.Fatalf("default cwd %q", out.Stdout)
	}
	// a symlink inside the project that points outside is refused
	os.Symlink("/etc", filepath.Join(dir, "out"))
	if code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "pwd", "cwd": filepath.Join(dir, "out")}); code != http.StatusBadRequest {
		t.Fatalf("symlink out: %d %s", code, raw)
	}
}

func TestExecTimeoutKillsGroup(t *testing.T) {
	needsUnix(t)
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", "")
	start := time.Now()
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "sh", "args": []string{"-c", "sleep 30"}, "timeout": 1})
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	var out execOut
	json.Unmarshal(raw, &out)
	if !out.TimedOut || time.Since(start) > 3*time.Second {
		t.Fatalf("timedOut %v after %v", out.TimedOut, time.Since(start))
	}
}

func TestExecHugeTimeoutRuns(t *testing.T) {
	needsUnix(t)
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", "")
	// 1e12 s would overflow time.Duration if converted before the clamp (a negative timeout = instant).
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "echo", "args": []string{"hi"}, "timeout": 1e12})
	var out execOut
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.TimedOut || out.Code != 0 || out.Stdout != "hi\n" {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestExecTruncatedAndMissingCwd(t *testing.T) {
	needsUnix(t)
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", "")
	// 2 MB on stdout: cut at 1 MB, with truncated
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "head", "args": []string{"-c", "2097152", "/dev/zero"}})
	var out struct {
		Stdout    string `json:"stdout"`
		Truncated bool   `json:"truncated"`
	}
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || !out.Truncated || len(out.Stdout) != 1<<20 {
		t.Fatalf("%d truncated %v len %d", code, out.Truncated, len(out.Stdout))
	}
	code, raw = e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "echo"})
	if code != http.StatusOK || strings.Contains(string(raw), `"truncated":true`) {
		t.Fatalf("small output: %d %s", code, raw)
	}
	missing := filepath.Join(t.TempDir(), "nope")
	code, raw = e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "pwd", "cwd": missing})
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "The folder does not exist: "+missing) {
		t.Fatalf("missing cwd: %d %s", code, raw)
	}
}

func TestLocalAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": false, "1.1.1.1": false, "2606:4700::1111": false,
		"127.0.0.1": true, "10.1.2.3": true, "192.168.1.1": true, "172.16.0.1": true, "169.254.169.254": true,
		"100.64.0.1": true, "0.0.0.0": true, "0.1.2.3": true, "224.0.0.1": true,
		"::1": true, "::": true, "fe80::1": true, "fc00::1": true, "::ffff:127.0.0.1": true, "::ffff:8.8.8.8": false,
		"64:ff9b::808:808": true, "64:ff9b::7f00:1": true,
		"::127.0.0.1": true, "::10.0.0.1": true, "::8.8.8.8": false,
	} {
		if got := localAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

func TestExecSettingInEnv(t *testing.T) {
	needsUnix(t)
	e := modsEnv(t)
	e.hostMod(t, `["exec"]`, "", `[{"key":"token","label":"Token","type":"secret"}]`)
	if code, raw := e.do(t, "PUT", "/api/mods/host/settings", map[string]any{"values": map[string]any{"token": "s3cret"}}); code != http.StatusOK {
		t.Fatalf("settings: %d %s", code, raw)
	}
	code, raw := e.do(t, "POST", "/api/mods/host/exec", map[string]any{"cmd": "sh", "args": []string{"-c", `printf %s "$T"`},
		"env": map[string]string{"T": "${setting:token}"}})
	var out execOut
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.Stdout != "s3cret" || out.Code != 0 {
		t.Fatalf("%d %s", code, raw)
	}
	if _, raw := e.do(t, "GET", "/api/mods/host/settings", nil); strings.Contains(string(raw), "s3cret") {
		t.Fatalf("settings leak: %s", raw)
	}
}

func TestSubstituteSettings(t *testing.T) {
	vals := map[string]any{"a": "x", "n": 3.0, "b": true}
	got := substituteSettings("${setting:a}-${setting:n}-${setting:b}-${setting:none}-${other}", vals)
	if got != "x-3-true--${other}" {
		t.Fatalf("%q", got)
	}
}

type fetchOut struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	BodyBase64 bool              `json:"bodyBase64"`
}

func TestFetchHostNotDeclared(t *testing.T) {
	e := modsEnv(t)
	e.hostMod(t, `["network"]`, `["api.example.com"]`, "")
	if code, raw := e.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": "https://other.example.com/x"}); code != http.StatusForbidden ||
		!strings.Contains(string(raw), `did not declare the host`) {
		t.Fatalf("undeclared host: %d %s", code, raw)
	}
	if code, raw := e.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": "ftp://api.example.com/x"}); code != http.StatusBadRequest {
		t.Fatalf("ftp: %d %s", code, raw)
	}
	// without the permission
	e2 := modsEnv(t)
	e2.hostMod(t, `["data"]`, `["api.example.com"]`, "")
	if code, raw := e2.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": "https://api.example.com/"}); code != http.StatusForbidden {
		t.Fatalf("no permission: %d %s", code, raw)
	}
}

// fakeResolve maps every name to 127.0.0.1 (a public-looking name that points at this machine).
func fakeResolve(ctx context.Context, host string) ([]string, error) {
	return []string{"127.0.0.1"}, nil
}

func TestFetchRedirectToLoopbackRefused(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			_, port, _ := strings.Cut(r.Host, ":")
			http.Redirect(w, r, "http://evil.example:"+port+"/", http.StatusFound)
			return
		}
		w.Write([]byte("hello"))
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	e := modsEnv(t)
	e.srv.modLookup = fakeResolve
	e.hostMod(t, `["network"]`, `["127.0.0.1","evil.example"]`, "")
	// declared literally as an IP: allowed
	code, raw := e.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": up.URL + "/"})
	var out fetchOut
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || out.Status != 200 || out.Body != "hello" {
		t.Fatalf("literal: %d %s", code, raw)
	}
	// a declared name that resolves to loopback: refused, directly and through a redirect
	for _, target := range []string{"http://evil.example:" + u.Port() + "/", up.URL + "/redir"} {
		code, raw = e.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": target})
		if code != http.StatusForbidden || !strings.Contains(string(raw), "private") {
			t.Fatalf("%s: %d %s", target, code, raw)
		}
	}
}

func TestFetchSettingInHeader(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("X-Out", "1")
		w.Write([]byte{0xff, 0x00, 0x01})
	}))
	defer up.Close()
	e := modsEnv(t)
	e.hostMod(t, `["network"]`, `["127.0.0.1"]`, `[{"key":"token","label":"Token","type":"secret"}]`)
	e.do(t, "PUT", "/api/mods/host/settings", map[string]any{"values": map[string]any{"token": "s3cret"}})
	code, raw := e.do(t, "POST", "/api/mods/host/fetch", map[string]any{"url": up.URL + "/", "method": "POST", "body": "x",
		"headers": map[string]string{"Authorization": "Bearer ${setting:token}"}})
	var out fetchOut
	json.Unmarshal(raw, &out)
	if code != http.StatusOK || got != "Bearer s3cret" || !out.BodyBase64 || out.Body != "/wAB" || out.Headers["X-Out"] != "1" {
		t.Fatalf("%d %s (auth %q)", code, raw, got)
	}
}

func TestDataRoundTrip(t *testing.T) {
	e := modsEnv(t)
	e.hostMod(t, `["data"]`, "", "")
	if code, raw := e.do(t, "PUT", "/api/mods/host/data/k1", map[string]any{"value": map[string]int{"n": 1}}); code != http.StatusOK {
		t.Fatalf("put: %d %s", code, raw)
	}
	code, raw := e.do(t, "GET", "/api/mods/host/data/k1", nil)
	if code != http.StatusOK || string(raw) != `{"found":true,"value":{"n":1}}`+"\n" {
		t.Fatalf("get: %d %q", code, raw)
	}
	if code, raw := e.do(t, "GET", "/api/mods/host/data", nil); code != http.StatusOK || !strings.Contains(string(raw), `"k1":{"n":1}`) {
		t.Fatalf("list: %d %s", code, raw)
	}
	e.do(t, "DELETE", "/api/mods/host/data/k1", nil)
	if code, raw := e.do(t, "GET", "/api/mods/host/data/k1", nil); code != http.StatusOK || !strings.Contains(string(raw), `"found":false`) {
		t.Fatalf("after delete: %d %s", code, raw)
	}
	// without the permission
	e2 := modsEnv(t)
	e2.hostMod(t, `["exec"]`, "", "")
	if code, _ := e2.do(t, "GET", "/api/mods/host/data", nil); code != http.StatusForbidden {
		t.Fatalf("no permission: %d", code)
	}
}

func TestNotifyCallsNotifier(t *testing.T) {
	e := modsEnv(t)
	e.hostMod(t, `["notify"]`, "", "")
	// no notifier: 503
	if code, _ := e.do(t, "POST", "/api/mods/host/notify", map[string]any{"title": "Hi"}); code != http.StatusServiceUnavailable {
		t.Fatalf("no notifier: %d", code)
	}
	var mu sync.Mutex
	var calls []string
	e.srv.SetModNotifier(func(title, body string, pid int64) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, title+"|"+body+"|"+string(rune('0'+pid)))
	})
	p := e.createProject(t, t.TempDir())
	if code, raw := e.do(t, "POST", "/api/mods/host/notify", map[string]any{"title": "Hi", "body": "there", "projectId": p.ID}); code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || calls[0] != "Hi|there|"+string(rune('0'+p.ID)) {
		t.Fatalf("calls %v", calls)
	}
	// without the permission
	e2 := modsEnv(t)
	e2.hostMod(t, `["data"]`, "", "")
	e2.srv.SetModNotifier(func(string, string, int64) {})
	if code, _ := e2.do(t, "POST", "/api/mods/host/notify", map[string]any{"title": "Hi"}); code != http.StatusForbidden {
		t.Fatalf("no permission: %d", code)
	}
}
