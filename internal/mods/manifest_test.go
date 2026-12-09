package mods

import (
	"errors"
	"strings"
	"testing"
)

const validJSON = `{
  "schema": 1, "name": "Open PRs", "slug": "open-prs", "version": "1.2.0", "author": "someone",
  "description": "PRs", "minHobstack": "1.4.0",
  "permissions": ["exec", "network", "data"], "network": ["api.github.com", "*.example.com"],
  "places": ["project-tab", "command"],
  "settings": [
    {"key": "token", "label": "Token", "type": "secret"},
    {"key": "kind", "label": "Kind", "type": "select", "options": ["a", "b"], "default": "a"}
  ],
  "preview": "preview.png"
}`

func TestParseValid(t *testing.T) {
	m, err := Parse([]byte(validJSON), "1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if m.Slug != "open-prs" || m.Name != "Open PRs" || len(m.Settings) != 2 || m.Settings[1].Default != "a" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if !HasPermission(m, "exec") || HasPermission(m, "notify") {
		t.Fatal("HasPermission wrong")
	}
	if _, err := Parse([]byte(validJSON), "dev"); err != nil {
		t.Fatalf("dev: %v", err)
	}
}

func TestParseRefuses(t *testing.T) {
	rep := func(old, new string) string { return strings.Replace(validJSON, old, new, 1) }
	cases := []struct{ name, raw, app, want string }{
		{"schema", rep(`"schema": 1`, `"schema": 2`), "1.4.0", "schema"},
		{"bad slug", rep(`"open-prs"`, `"Bad Slug"`), "1.4.0", "slug"},
		{"long slug", rep(`"open-prs"`, `"`+strings.Repeat("a", 41)+`"`), "1.4.0", "slug"},
		{"reserved tasks", rep(`"open-prs"`, `"tasks"`), "1.4.0", "reserved"},
		{"reserved settings", rep(`"open-prs"`, `"settings"`), "1.4.0", "reserved"},
		{"reserved gallery", rep(`"open-prs"`, `"gallery"`), "1.4.0", "reserved"},
		{"reserved staged", rep(`"open-prs"`, `"staged"`), "1.4.0", "reserved"},
		{"reserved install", rep(`"open-prs"`, `"install"`), "1.4.0", "reserved"},
		{"reserved link", rep(`"open-prs"`, `"link"`), "1.4.0", "reserved"},
		{"unknown permission", rep(`"exec"`, `"root"`), "1.4.0", "permission"},
		{"network without hosts", rep(`"network": ["api.github.com", "*.example.com"]`, `"network": []`), "1.4.0", "network"},
		{"host with scheme", rep(`"api.github.com"`, `"https://x.com"`), "1.4.0", "host"},
		{"host with path", rep(`"api.github.com"`, `"x.com/path"`), "1.4.0", "host"},
		{"unknown place", rep(`"command"`, `"nowhere"`), "1.4.0", "place"},
		{"setting type", rep(`"secret"`, `"color"`), "1.4.0", "type"},
		{"select no options", rep(`"options": ["a", "b"], `, ``), "1.4.0", "options"},
		{"duplicate key", rep(`"key": "kind"`, `"key": "token"`), "1.4.0", "twice"},
		{"too new", rep(`"1.4.0"`, `"9.0.0"`), "1.4.0", "Needs HobStack 9.0.0 or newer."},
		{"empty name", rep(`"Open PRs"`, `""`), "1.4.0", "name"},
		{"long name", rep(`"Open PRs"`, `"`+strings.Repeat("n", 61)+`"`), "1.4.0", "name"},
		{"not json", `{`, "1.4.0", "mod.json"},
		{"wildcard on a TLD", rep(`"*.example.com"`, `"*.com"`), "1.4.0", "host"},
		{"empty label", rep(`"api.github.com"`, `"a..b.com"`), "1.4.0", "host"},
		{"minHobstack with junk", rep(`"1.4.0"`, `"1.4.0junk"`), "1.4.0", "minHobstack"},
		{"select default not an option", rep(`"default": "a"`, `"default": "c"`), "1.4.0", "default"},
		{"select default a number", rep(`"default": "a"`, `"default": 1`), "1.4.0", "default"},
		{"secret default not a string", rep(`"type": "secret"}`, `"type": "secret", "default": true}`), "1.4.0", "default"},
		{"bool default a string", rep(`"type": "secret"}`, `"type": "bool", "default": "yes"}`), "1.4.0", "default"},
		{"number default a string", rep(`"type": "secret"}`, `"type": "number", "default": "5"}`), "1.4.0", "default"},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.raw), c.app)
		var ie *ImportError
		if !errors.As(err, &ie) {
			t.Errorf("%s: want ImportError, got %v", c.name, err)
			continue
		}
		if !strings.Contains(ie.Msg, c.want) {
			t.Errorf("%s: message %q lacks %q", c.name, ie.Msg, c.want)
		}
	}
}

// Defaults of the right type pass.
func TestParseSettingDefaults(t *testing.T) {
	raw := strings.Replace(validJSON, `{"key": "token", "label": "Token", "type": "secret"}`,
		`{"key": "token", "label": "Token", "type": "secret", "default": ""},
    {"key": "on", "label": "On", "type": "bool", "default": false},
    {"key": "n", "label": "N", "type": "number", "default": 2.5},
    {"key": "t", "label": "T", "type": "text", "default": "hi"}`, 1)
	m, err := Parse([]byte(raw), "1.4.0")
	if err != nil || len(m.Settings) != 5 {
		t.Fatalf("%+v %v", m, err)
	}
	for _, h := range []string{"*.example.co.uk", "localhost", "a.b.com"} {
		if !validHost(h) {
			t.Errorf("validHost(%q) = false", h)
		}
	}
}

func TestHostAllowed(t *testing.T) {
	m := &Manifest{Network: []string{"api.example.com", "*.github.com"}}
	for host, want := range map[string]bool{
		"api.example.com":    true,
		"API.Example.com":    true,
		"api.github.com":     true,
		"github.com":         false,
		"github.com.evil.io": false,
		"evil.com":           false,
		"x.api.example.com":  false,
		"a.b.github.com":     true,
	} {
		if got := HostAllowed(m, host); got != want {
			t.Errorf("HostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}
