package web

// The host endpoints of mods: run a command, fetch a URL, keep data, send a system notification.
// Each one checks the permission the mod declared in mod.json. The slug in the URL says which
// manifest to check (the mods are trusted code; this keeps honest mods to what they declared).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"hobstack/internal/mods"
)

const (
	modExecTimeout    = 30 * time.Second  // the default timeout of a command
	modExecMaxTimeout = 600 * time.Second // the longest a mod may ask for
	modExecMaxOutput  = 1 << 20           // stdout and stderr are each cut at 1 MB
	modFetchTimeout   = 30 * time.Second
	modFetchMaxBody   = 10 << 20 // the response body (and the request body) at most 10 MB
	modFetchRedirects = 5
	modDataMaxKey     = 200
)

func (s *Server) modHostRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/mods/{slug}/exec", s.modExec)
	mux.HandleFunc("POST /api/mods/{slug}/fetch", s.modFetch)
	mux.HandleFunc("GET /api/mods/{slug}/data", s.modDataList)
	// (The slug "staged" is reserved, so no mod loses its data key "file" to the staged route.)
	// GET .../data/{key} would conflict in ServeMux with GET /api/mods/staged/{token}/file (both match
	// /api/mods/staged/data/file and neither is more specific), so the GET is registered on the wider
	// pattern, which the staged route beats, and modDataGet answers 404 unless {sub} is "data".
	mux.HandleFunc("GET /api/mods/{slug}/{sub}/{key}", s.modDataGet)
	mux.HandleFunc("PUT /api/mods/{slug}/data/{key}", s.modDataPut)
	mux.HandleFunc("DELETE /api/mods/{slug}/data/{key}", s.modDataDelete)
	mux.HandleFunc("POST /api/mods/{slug}/notify", s.modNotify)
}

// SetModNotifier sets how a mod's hs.notify reaches the system (cmd/hobstack: the same notifications as the
// notify loop; a click opens the project). nil = POST /api/mods/{slug}/notify answers 503.
func (s *Server) SetModNotifier(fn func(title, body string, projectID int64)) { s.modNotifier = fn }

// modAllowed returns the manifest of an installed, enabled mod that declared perm; otherwise it answers
// (404 / 403) and returns nil.
func (s *Server) modAllowed(w http.ResponseWriter, slug, perm string) *mods.Manifest {
	mf := s.modManifest(w, slug)
	if mf == nil {
		return nil
	}
	if row, err := s.modRow(slug); err != nil {
		fail(w, err)
		return nil
	} else if !row.Enabled {
		writeErr(w, http.StatusForbidden, "This mod is turned off.")
		return nil
	}
	if !mods.HasPermission(mf, perm) {
		writeErr(w, http.StatusForbidden, fmt.Sprintf("This mod did not declare %q.", perm))
		return nil
	}
	return mf
}

var settingRef = regexp.MustCompile(`\$\{setting:([^}]*)\}`)

// substituteSettings replaces each ${setting:key} with the saved value of that setting (an unknown key = "").
// This is how a secret reaches a command or a header without passing through the page.
func substituteSettings(s string, vals map[string]any) string {
	return settingRef.ReplaceAllStringFunc(s, func(ref string) string {
		key := settingRef.FindStringSubmatch(ref)[1]
		switch v := vals[key].(type) {
		case nil:
			return ""
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return fmt.Sprint(v)
		}
	})
}

// --- exec ---

// cappedBuffer keeps the first max bytes and drops the rest (it still says it wrote everything,
// so the command does not fail on a closed pipe).
type cappedBuffer struct {
	buf bytes.Buffer
	max int
	cut bool // something was dropped
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	room := max(c.max-c.buf.Len(), 0)
	if len(p) > room {
		c.cut = true
	}
	c.buf.Write(p[:min(room, len(p))])
	return len(p), nil
}

// within says whether p is root or inside it (both already cleaned and with the symlinks resolved).
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var errModCwd = badRequest("The command must run in a project folder or the mod's data folder.")

// modCwd checks the folder a command asks for: inside a folder of any project or the mod's files folder
// ("" = the mod's files folder). The symlinks are resolved first, so a link cannot lead outside.
func (s *Server) modCwd(slug, cwd string) (string, error) {
	filesDir := s.mods.FilesDir(slug)
	if cwd == "" {
		return filesDir, nil
	}
	if !filepath.IsAbs(cwd) {
		return "", errModCwd
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	if errors.Is(err, fs.ErrNotExist) {
		return "", badRequest("The folder does not exist: " + cwd)
	}
	if err != nil {
		return "", errModCwd
	}
	roots := []string{filesDir}
	projects, err := s.st.ListProjects()
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		folders, err := s.st.ListFolders(p.ID)
		if err != nil {
			return "", err
		}
		for _, f := range folders {
			roots = append(roots, f.Path)
		}
	}
	for _, root := range roots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(r, resolved) {
			return resolved, nil
		}
	}
	return "", errModCwd
}

// modExec: POST /api/mods/{slug}/exec {cmd, args, cwd, timeout (seconds), env} -> {code, stdout, stderr, timedOut}.
// No shell: cmd and args go to the program as they are. The command has its own process group, killed on timeout.
func (s *Server) modExec(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "exec") == nil {
		return
	}
	var in struct {
		Cmd     string            `json:"cmd"`
		Args    []string          `json:"args"`
		Cwd     string            `json:"cwd"`
		Timeout float64           `json:"timeout"`
		Env     map[string]string `json:"env"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	if strings.TrimSpace(in.Cmd) == "" {
		writeErr(w, http.StatusBadRequest, "cmd is required")
		return
	}
	dir, err := s.modCwd(slug, in.Cwd)
	if err != nil {
		fail(w, err)
		return
	}
	// Clamp the seconds before converting: a huge float would overflow time.Duration.
	secs := in.Timeout
	if secs <= 0 {
		secs = modExecTimeout.Seconds()
	}
	timeout := time.Duration(min(secs, modExecMaxTimeout.Seconds()) * float64(time.Second))
	vals, err := s.mods.Settings(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	args := make([]string, len(in.Args))
	for i, a := range in.Args {
		args[i] = substituteSettings(a, vals)
	}
	// The HobStack process's environment (main already fixed PATH, as for the agents) plus the request's.
	env := os.Environ()
	for k, v := range in.Env {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid environment variable name %q", k))
			return
		}
		env = append(env, k+"="+substituteSettings(v, vals))
	}

	// The request's context too: a page that goes away stops the command.
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, in.Cmd, args...)
	cmd.Dir = dir
	cmd.Env = env
	modProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second // a child that keeps the pipes open does not hold the answer
	stdout := &cappedBuffer{max: modExecMaxOutput}
	stderr := &cappedBuffer{max: modExecMaxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	log.Printf("mod %s exec %s", slug, in.Cmd)
	if err := cmd.Start(); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Cannot run %s: %v", in.Cmd, err))
		return
	}
	err = cmd.Wait()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	code := cmd.ProcessState.ExitCode() // -1 when it was killed
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !timedOut && !errors.Is(err, exec.ErrWaitDelay) {
		log.Printf("mod %s exec %s: %v", slug, in.Cmd, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code": code, "stdout": stdout.buf.String(), "stderr": stderr.buf.String(), "timedOut": timedOut,
		"truncated": stdout.cut || stderr.cut,
	})
}

// --- fetch ---

// blockedAddrError: the name resolved to this machine or a private network, and the mod did not declare
// that address literally.
type blockedAddrError struct{ host string }

func (e *blockedAddrError) Error() string {
	return fmt.Sprintf("%s is on this machine or a private network (declare the IP or localhost in mod.json to allow it).", e.host)
}

// hostRefusedError: a redirect to a host the mod did not declare (or not http / https).
type hostRefusedError struct{ host string }

func (e *hostRefusedError) Error() string {
	return fmt.Sprintf("This mod did not declare the host %q.", e.host)
}

var (
	cgnat      = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT
	thisNet    = netip.MustParsePrefix("0.0.0.0/8")     // "this network": 0.x.x.x reaches the machine itself
	nat64      = netip.MustParsePrefix("64:ff9b::/96")  // NAT64: an IPv4 address behind an IPv6 one
	v4compat   = netip.MustParsePrefix("::/96")         // the old IPv4-compatible form ::a.b.c.d
	blockedNet = []netip.Prefix{cgnat, thisNet, nat64}
)

// localAddr: loopback, private, link-local, unspecified, multicast, carrier-grade NAT, 0.0.0.0/8, NAT64,
// or an IPv4-compatible ::a.b.c.d whose IPv4 is one of these.
func localAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, p := range blockedNet {
		if p.Contains(ip) {
			return true
		}
	}
	if ip.Is6() && v4compat.Contains(ip) {
		b := ip.As16()
		return localAddr(netip.AddrFrom4([4]byte(b[12:])))
	}
	return false
}

// declaredLiterally: the mod's network list holds exactly this IP or "localhost"; only then may the
// target be on this machine or a private network.
func declaredLiterally(m *mods.Manifest, host string) bool {
	host = strings.ToLower(host)
	if host != "localhost" && net.ParseIP(host) == nil {
		return false
	}
	return slices.ContainsFunc(m.Network, func(h string) bool { return strings.ToLower(h) == host })
}

// modDial resolves the name itself (s.modLookup, faked in tests) and checks every address in the
// dialer's Control, right before connecting: this covers each redirect and a name that changes its
// address between two lookups.
func (s *Server) modDial(m *mods.Manifest) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips := []string{host}
		if net.ParseIP(host) == nil {
			if ips, err = s.modLookup(ctx, host); err != nil {
				return nil, err
			}
		}
		allowLocal := declaredLiterally(m, host)
		d := net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			h, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(h)
			if err != nil {
				return err
			}
			if !allowLocal && localAddr(ip) {
				return &blockedAddrError{host: host}
			}
			return nil
		}}
		var first error
		for _, ip := range ips {
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip, port))
			if err == nil {
				return conn, nil
			}
			var blocked *blockedAddrError
			if errors.As(err, &blocked) {
				return nil, err
			}
			if first == nil {
				first = err
			}
		}
		if first == nil {
			first = fmt.Errorf("no address for %s", host)
		}
		return nil, first
	}
}

// checkModURL: http / https to a host the mod declared.
func checkModURL(m *mods.Manifest, u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return badRequest("Only http and https URLs can be fetched.")
	}
	if !mods.HostAllowed(m, u.Hostname()) {
		return &hostRefusedError{host: u.Hostname()}
	}
	return nil
}

// modFetch: POST /api/mods/{slug}/fetch {url, method, headers, body} -> {status, headers, body, bodyBase64}.
// The body comes back as text, or as base64 with bodyBase64 true when it is not UTF-8.
func (s *Server) modFetch(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	mf := s.modAllowed(w, slug, "network")
	if mf == nil {
		return
	}
	var in struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	}
	if err := decodeMax(r, &in, modFetchMaxBody+(1<<20)); err != nil {
		fail(w, err)
		return
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" {
		writeErr(w, http.StatusBadRequest, "invalid URL")
		return
	}
	if err := checkModURL(mf, u); err != nil {
		modFetchFail(w, err)
		return
	}
	if in.Method == "" {
		in.Method = http.MethodGet
	}
	vals, err := s.mods.Settings(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), modFetchTimeout)
	defer cancel()
	var body io.Reader
	if in.Body != "" {
		body = strings.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(in.Method), u.String(), body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	for k, v := range in.Headers {
		req.Header.Set(k, substituteSettings(v, vals))
	}
	// Proxy nil: the request goes straight out, so the address check sees the real target.
	tr := &http.Transport{Proxy: nil, DialContext: s.modDial(mf), TLSHandshakeTimeout: 10 * time.Second, ForceAttemptHTTP2: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= modFetchRedirects {
			return badRequest(fmt.Sprintf("Stopped after %d redirects.", modFetchRedirects))
		}
		return checkModURL(mf, next.URL)
	}}
	res, err := client.Do(req)
	if err != nil {
		modFetchFail(w, err)
		return
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, modFetchMaxBody+1))
	if err != nil {
		modFetchFail(w, err)
		return
	}
	if len(raw) > modFetchMaxBody {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("The response is larger than %d MB.", modFetchMaxBody>>20))
		return
	}
	headers := map[string]string{}
	for k, v := range res.Header {
		headers[k] = strings.Join(v, ", ")
	}
	out := map[string]any{"status": res.StatusCode, "headers": headers}
	if utf8.Valid(raw) {
		out["body"] = string(raw)
	} else {
		out["body"], out["bodyBase64"] = base64.StdEncoding.EncodeToString(raw), true
	}
	writeJSON(w, http.StatusOK, out)
}

// modFetchFail answers a failed fetch: 403 for a refused host or address, 400 for a bad request,
// 504 for a timeout, otherwise 502.
func modFetchFail(w http.ResponseWriter, err error) {
	var blocked *blockedAddrError
	var refused *hostRefusedError
	var br badRequest
	switch {
	case errors.As(err, &blocked):
		writeErr(w, http.StatusForbidden, blocked.Error())
	case errors.As(err, &refused):
		writeErr(w, http.StatusForbidden, refused.Error())
	case errors.As(err, &br):
		writeErr(w, http.StatusBadRequest, br.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, fmt.Sprintf("No answer within %d s.", int(modFetchTimeout/time.Second)))
	default:
		writeErr(w, http.StatusBadGateway, "The request failed: "+err.Error())
	}
}

// --- data ---

// modDataKey: the key from the URL (1 to 200 characters), or "" after answering 400.
func modDataKey(w http.ResponseWriter, r *http.Request) string {
	key := r.PathValue("key")
	if key == "" || utf8.RuneCountInString(key) > modDataMaxKey {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("The key must be 1 to %d characters.", modDataMaxKey))
		return ""
	}
	return key
}

// modDataList: GET /api/mods/{slug}/data -> {data: {key: value}}.
func (s *Server) modDataList(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "data") == nil {
		return
	}
	d, err := s.mods.Data(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": d})
}

// modDataGet: GET /api/mods/{slug}/data/{key} -> {found, value} (value null when not found).
func (s *Server) modDataGet(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("sub") != "data" {
		http.NotFound(w, r)
		return
	}
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "data") == nil {
		return
	}
	key := modDataKey(w, r)
	if key == "" {
		return
	}
	d, err := s.mods.Data(slug)
	if err != nil {
		modFail(w, err)
		return
	}
	v, ok := d[key]
	writeJSON(w, http.StatusOK, struct {
		Found bool            `json:"found"`
		Value json.RawMessage `json:"value"`
	}{ok, v})
}

// modDataPut: PUT /api/mods/{slug}/data/{key} {value}.
func (s *Server) modDataPut(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "data") == nil {
		return
	}
	key := modDataKey(w, r)
	if key == "" {
		return
	}
	var in struct {
		Value json.RawMessage `json:"value"`
	}
	if err := decodeMax(r, &in, mods.MaxDataSize+(1<<10)); err != nil {
		fail(w, err)
		return
	}
	if len(in.Value) == 0 {
		writeErr(w, http.StatusBadRequest, "value is required")
		return
	}
	if err := s.mods.SetData(slug, key, in.Value); err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// modDataDelete: DELETE /api/mods/{slug}/data/{key}.
func (s *Server) modDataDelete(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "data") == nil {
		return
	}
	key := modDataKey(w, r)
	if key == "" {
		return
	}
	if err := s.mods.DeleteData(slug, key); err != nil {
		modFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- notify ---

// modNotify: POST /api/mods/{slug}/notify {title, body, projectId?}: a system notification; with a project,
// a click opens it.
func (s *Server) modNotify(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if s.modAllowed(w, slug, "notify") == nil {
		return
	}
	var in struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		ProjectID int64  `json:"projectId"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	in.Title, in.Body = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if in.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}
	if err := errors.Join(maxLen("title", in.Title, 200), maxLen("body", in.Body, 1000)); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.ProjectID != 0 {
		if _, err := s.st.GetProject(in.ProjectID); err != nil {
			fail(w, err)
			return
		}
	}
	if s.modNotifier == nil {
		writeErr(w, http.StatusServiceUnavailable, "notifications are not available")
		return
	}
	log.Printf("mod %s notify: %s", slug, in.Title)
	s.modNotifier(in.Title, in.Body, in.ProjectID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
