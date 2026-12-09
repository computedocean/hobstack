// Package mods reads and checks mods: folders of trusted JS (mod.json + main.js) that add features to the web UI.
// Go is the only validator: the browser trusts what comes out of here.
package mods

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"hobstack/internal/selfupdate"
)

// Setting is one field of the form shown in Settings > Mods > <mod>.
type Setting struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // text | secret | bool | select | number
	Options []string `json:"options,omitempty"`
	Default any      `json:"default,omitempty"`
}

// Manifest is mod.json.
type Manifest struct {
	Schema      int       `json:"schema"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Version     string    `json:"version,omitempty"`
	Author      string    `json:"author,omitempty"`
	Description string    `json:"description,omitempty"`
	MinHobstack string    `json:"minHobstack,omitempty"`
	Permissions []string  `json:"permissions,omitempty"`
	Network     []string  `json:"network,omitempty"`
	Places      []string  `json:"places,omitempty"`
	Settings    []Setting `json:"settings,omitempty"`
	Preview     string    `json:"preview,omitempty"`
}

// Permissions and Places are the values mod.json may use.
var (
	Permissions  = []string{"exec", "network", "data", "notify", "clipboard"}
	Places       = []string{"project-tab", "task-tab", "sidebar", "command", "key", "link", "needs", "page"}
	settingTypes = []string{"text", "secret", "bool", "select", "number"}
)

// reservedSlugs are core section ids and built-in names that a mod cannot take; "staged", "install" and "link"
// are fixed segments of the /api/mods/ routes (a mod by that name would collide with them).
var reservedSlugs = []string{"tasks", "team", "files", "memory", "map", "brainstorm", "stats", "settings", "library", "gallery", "mods",
	"staged", "install", "link"}

var (
	slugRe    = regexp.MustCompile(`^[a-z0-9-]+$`)
	hostRe    = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	versionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)
)

// ImportError is a refused mod, with a message fit for the user (HTTP 400).
type ImportError struct{ Msg string }

func (e *ImportError) Error() string { return e.Msg }

func refuse(format string, a ...any) error {
	return &ImportError{Msg: fmt.Sprintf(format, a...)}
}

// Parse reads and checks mod.json. appVersion "dev" (a local build) skips the minHobstack check.
func Parse(raw []byte, appVersion string) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, refuse("mod.json is not valid JSON: %v", err)
	}
	if m.Schema != 1 {
		return nil, refuse("mod.json: unsupported schema %d (expected 1).", m.Schema)
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" || utf8.RuneCountInString(m.Name) > 60 {
		return nil, refuse("mod.json: the name must be 1 to 60 characters.")
	}
	if len(m.Slug) == 0 || len(m.Slug) > 40 || !slugRe.MatchString(m.Slug) {
		return nil, refuse("mod.json: the slug must be 1 to 40 characters of a-z, 0-9 and -.")
	}
	if slices.Contains(reservedSlugs, m.Slug) {
		return nil, refuse("mod.json: the slug %q is reserved.", m.Slug)
	}
	if m.MinHobstack != "" {
		if !versionRe.MatchString(m.MinHobstack) {
			return nil, refuse("mod.json: minHobstack %q is not a version like 1.4.0.", m.MinHobstack)
		}
		// Newer(min, app): the mod needs a newer app than this one.
		if appVersion != "dev" && selfupdate.Newer(m.MinHobstack, appVersion) {
			return nil, refuse("Needs HobStack %s or newer.", strings.TrimPrefix(m.MinHobstack, "v"))
		}
	}
	for _, p := range m.Permissions {
		if !slices.Contains(Permissions, p) {
			return nil, refuse("mod.json: unknown permission %q.", p)
		}
	}
	if HasPermission(&m, "network") && len(m.Network) == 0 {
		return nil, refuse("mod.json: the network permission needs a network list of hosts.")
	}
	for _, h := range m.Network {
		if !validHost(strings.ToLower(h)) {
			return nil, refuse("mod.json: %q is not a host name (no scheme, no path; *.example.com is allowed).", h)
		}
	}
	for _, p := range m.Places {
		if !slices.Contains(Places, p) {
			return nil, refuse("mod.json: unknown place %q.", p)
		}
	}
	seen := map[string]bool{}
	for _, s := range m.Settings {
		if s.Key == "" || s.Label == "" {
			return nil, refuse("mod.json: every setting needs a key and a label.")
		}
		if seen[s.Key] {
			return nil, refuse("mod.json: the setting key %q is used twice.", s.Key)
		}
		seen[s.Key] = true
		if !slices.Contains(settingTypes, s.Type) {
			return nil, refuse("mod.json: setting %q has an unknown type %q.", s.Key, s.Type)
		}
		if s.Type == "select" && len(s.Options) == 0 {
			return nil, refuse("mod.json: the select setting %q needs options.", s.Key)
		}
		if !defaultFits(s) {
			return nil, refuse("mod.json: the default of setting %q does not fit its type %s.", s.Key, s.Type)
		}
	}
	return &m, nil
}

// validHost: a host name with no empty label ("a..b.com"); a "*." wildcard needs at least two labels after it,
// so "*.com" (every .com site) is refused.
func validHost(h string) bool {
	if !hostRe.MatchString(h) || strings.Contains(h, "..") {
		return false
	}
	if rest, ok := strings.CutPrefix(h, "*."); ok {
		return strings.Count(rest, ".") >= 1
	}
	return true
}

// defaultFits says whether a setting's default (as decoded from JSON) has the setting's type: bool for bool, a
// number for number, one of the options for select, a string for text / secret. No default always fits.
func defaultFits(s Setting) bool {
	if s.Default == nil {
		return true
	}
	switch s.Type {
	case "bool":
		_, ok := s.Default.(bool)
		return ok
	case "number":
		_, ok := s.Default.(float64)
		return ok
	case "select":
		v, ok := s.Default.(string)
		return ok && slices.Contains(s.Options, v)
	default: // text, secret
		_, ok := s.Default.(string)
		return ok
	}
}

// HasPermission says whether the mod declared permission p.
func HasPermission(m *Manifest, p string) bool {
	return slices.Contains(m.Permissions, p)
}

// HostAllowed says whether the mod may fetch from host: an exact name or a "*.suffix" entry
// (which matches subdomains only, not the bare suffix). Case-insensitive.
func HostAllowed(m *Manifest, host string) bool {
	host = strings.ToLower(host)
	for _, h := range m.Network {
		h = strings.ToLower(h)
		if suffix, ok := strings.CutPrefix(h, "*"); ok {
			if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
				return true
			}
		} else if host == h {
			return true
		}
	}
	return false
}
