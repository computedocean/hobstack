// Package themes reads and checks theme packages (theme.json + assets).
// Go is the only validator: the browser trusts what comes out of here.
package themes

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Manifest is theme.json. Schema 1 files only have name, colorScheme and vars.
type Manifest struct {
	Schema      int               `json:"schema"`
	Name        string            `json:"name"`
	Version     string            `json:"version,omitempty"`
	Author      string            `json:"author,omitempty"`
	ColorScheme string            `json:"colorScheme,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
	Layout      Layout            `json:"layout,omitempty"`
	FX          []string          `json:"fx,omitempty"`
	Fonts       []Font            `json:"fonts,omitempty"`
	Background  *Background       `json:"background,omitempty"`
	CSS         string            `json:"css,omitempty"`
	Preview     string            `json:"preview,omitempty"`
}

// Layout picks one variant per zone; empty = the app's default.
type Layout struct {
	Nav      string `json:"nav,omitempty"`
	Board    string `json:"board,omitempty"`
	Chat     string `json:"chat,omitempty"`
	Card     string `json:"card,omitempty"`
	Density  string `json:"density,omitempty"`
	Projects string `json:"projects,omitempty"`
	Brand    string `json:"brand,omitempty"`
	Menu     string `json:"menu,omitempty"`
}

// Font is a font file shipped with the theme. Weight is "400" or a range "400 900".
type Font struct {
	Family string `json:"family"`
	File   string `json:"file"`
	Weight string `json:"weight,omitempty"`
	Use    string `json:"use"` // text | display | mono
}

// Background is an image drawn behind the app.
type Background struct {
	Image   string  `json:"image"`
	Opacity float64 `json:"opacity"`       // 0..1; 1 when theme.json leaves it out
	Blur    float64 `json:"blur"`          // 0..40 px
	Fit     string  `json:"fit,omitempty"` // cover | contain | tile
}

// Zones lists the allowed variants of each layout zone.
var Zones = map[string][]string{
	"nav":      {"top", "side", "rail"},
	"board":    {"columns", "list", "grid"},
	"chat":     {"drawer", "docked", "floating"},
	"card":     {"normal", "compact", "large"},
	"density":  {"normal", "compact", "airy"},
	"projects": {"table", "cards", "list"},
	"brand":    {"icon", "name"},
	"menu":     {"top", "side"},
}

// Effects lists the allowed fx names.
var Effects = []string{"glow", "stars", "petals", "scanlines", "grain"}

// Vars is every variable a theme may set (the palette of static/js/theme-logic.js plus the extras).
var Vars = []string{
	"--deep", "--bg", "--col", "--card", "--card-hi", "--line", "--line-2",
	"--text", "--soft", "--muted", "--dim",
	"--amber", "--amber-ink", "--amber-bg", "--amber-line",
	"--teal", "--teal-bg", "--teal-line",
	"--red", "--red-bg", "--green", "--blue", "--purple",
	"--me", "--them", "--radius",
	"--sans", "--display", "--mono", "--radius-sm", "--border-w", "--shadow", "--glow",
}

// ManifestError says which field of theme.json is wrong.
type ManifestError struct {
	Field string
	Msg   string
}

func (e *ManifestError) Error() string {
	if e.Field == "" {
		return e.Msg
	}
	return e.Field + ": " + e.Msg
}

func bad(field, format string, a ...any) error {
	return &ManifestError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

const maxName = 40

// The same color rules as theme-logic.js: plain hex or rgb()/rgba() with numbers only.
var (
	hexRe    = regexp.MustCompile(`(?i)^#(?:[0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})$`)
	rgbRe    = regexp.MustCompile(`(?i)^rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}\s*(?:,\s*(?:0|1|0?\.\d+)\s*)?\)$`)
	pxRe     = regexp.MustCompile(`^\d{1,2}px$`)
	weightRe = regexp.MustCompile(`^\d{3}(?: \d{3})?$`)
	familyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,39}$`)
	fileRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)?$`)
)

// Families a font variable may name without shipping a font file.
var systemFamilies = []string{"system-ui", "serif", "monospace", "rounded"}

var (
	imageExts = []string{".png", ".jpg", ".jpeg", ".webp", ".avif", ".gif", ".svg"}
	fontExts  = []string{".woff2"}
	cssExts   = []string{".css"}
)

func isColor(v string) bool { return hexRe.MatchString(v) || rgbRe.MatchString(v) }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkFile accepts "name.ext" or "dir/name.ext": no "..", no leading "/" or "\", an allowed extension.
func checkFile(field, ref string, exts []string) error {
	if !fileRe.MatchString(ref) || strings.Contains(ref, "..") {
		return bad(field, "%q is not a plain file name in the theme folder", ref)
	}
	dot := strings.LastIndex(ref, ".")
	if dot < 0 || !contains(exts, strings.ToLower(ref[dot:])) {
		return bad(field, "%q must be one of: %s", ref, strings.Join(exts, ", "))
	}
	return nil
}

func checkWeight(w string) bool {
	if !weightRe.MatchString(w) {
		return false
	}
	for _, p := range strings.Fields(w) {
		n, _ := strconv.Atoi(p)
		if n < 100 || n > 900 {
			return false
		}
	}
	return true
}

// Parse reads and checks a theme.json. The returned manifest has trimmed values.
func Parse(raw []byte) (*Manifest, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, bad("", "The theme file is not valid JSON.")
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, bad("", "The theme file has a field of the wrong type: %v", err)
	}
	if m.Schema != 1 && m.Schema != 2 {
		return nil, bad("schema", "This theme needs a newer HobStack (schema must be 1 or 2).")
	}
	if m.Schema == 1 {
		for _, k := range []string{"layout", "fx", "fonts", "background", "css", "preview"} {
			if _, has := top[k]; has {
				return nil, bad(k, "needs schema 2.")
			}
		}
	}

	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Author = strings.TrimSpace(m.Author)
	if m.Name == "" {
		return nil, bad("name", "The theme has no name.")
	}
	if len([]rune(m.Name)) > maxName {
		return nil, bad("name", "The theme name is longer than %d characters.", maxName)
	}
	if strings.EqualFold(m.Name, "default") {
		return nil, bad("name", `"Default" is the built-in theme; pick another name.`)
	}
	if m.ColorScheme == "" {
		m.ColorScheme = "dark"
	}
	if m.ColorScheme != "dark" && m.ColorScheme != "light" {
		return nil, bad("colorScheme", `must be "dark" or "light".`)
	}

	// Layout: a separate pass over the raw object so an unknown zone is named.
	if rawLayout, has := top["layout"]; has {
		var zones map[string]json.RawMessage
		if err := json.Unmarshal(rawLayout, &zones); err != nil {
			return nil, bad("layout", "must be an object.")
		}
		for k := range zones {
			if _, known := Zones[k]; !known {
				return nil, bad("layout", "unknown zone %q.", k)
			}
		}
		for zone, val := range map[string]string{
			"nav": m.Layout.Nav, "board": m.Layout.Board, "chat": m.Layout.Chat,
			"card": m.Layout.Card, "density": m.Layout.Density,
			"projects": m.Layout.Projects, "brand": m.Layout.Brand, "menu": m.Layout.Menu,
		} {
			if val != "" && !contains(Zones[zone], val) {
				return nil, bad("layout", "%s %q is not one of: %s.", zone, val, strings.Join(Zones[zone], ", "))
			}
		}
	}

	for _, e := range m.FX {
		if !contains(Effects, e) {
			return nil, bad("fx", "unknown effect %q (use: %s).", e, strings.Join(Effects, ", "))
		}
	}

	families := map[string]bool{}
	for i := range m.Fonts {
		f := &m.Fonts[i]
		f.Family = strings.TrimSpace(f.Family)
		f.File = strings.TrimSpace(f.File)
		f.Weight = strings.TrimSpace(f.Weight)
		if f.Use == "" {
			f.Use = "text"
		}
		if !familyRe.MatchString(f.Family) {
			return nil, bad("fonts", "%q is not a valid font family name.", f.Family)
		}
		if f.Use != "text" && f.Use != "display" && f.Use != "mono" {
			return nil, bad("fonts", `use must be "text", "display" or "mono".`)
		}
		if f.Weight != "" && !checkWeight(f.Weight) {
			return nil, bad("fonts", "weight %q must be one or two numbers from 100 to 900, like 400 or 400 900.", f.Weight)
		}
		if err := checkFile("fonts", f.File, fontExts); err != nil {
			return nil, err
		}
		families[f.Family] = true
	}

	if b := m.Background; b != nil {
		// A missing opacity would decode as 0 (an invisible picture): default it to 1.
		var keys map[string]json.RawMessage
		if json.Unmarshal(top["background"], &keys) == nil {
			if _, has := keys["opacity"]; !has {
				b.Opacity = 1
			}
		}
		b.Image = strings.TrimSpace(b.Image)
		if err := checkFile("background", b.Image, imageExts); err != nil {
			return nil, err
		}
		if b.Opacity < 0 || b.Opacity > 1 {
			return nil, bad("background", "opacity must be between 0 and 1.")
		}
		if b.Blur < 0 || b.Blur > 40 {
			return nil, bad("background", "blur must be between 0 and 40.")
		}
		if b.Fit != "" && b.Fit != "cover" && b.Fit != "contain" && b.Fit != "tile" {
			return nil, bad("background", `fit must be "cover", "contain" or "tile".`)
		}
	}
	if m.CSS != "" {
		if err := checkFile("css", m.CSS, cssExts); err != nil {
			return nil, err
		}
	}
	if m.Preview != "" {
		if err := checkFile("preview", m.Preview, imageExts); err != nil {
			return nil, err
		}
	}

	vars := map[string]string{}
	for k, v := range m.Vars {
		if !contains(Vars, k) {
			return nil, bad("vars", "unknown variable %s.", k)
		}
		v = strings.TrimSpace(v)
		if err := checkVar(k, v, families); err != nil {
			return nil, err
		}
		vars[k] = v
	}
	if m.Schema == 1 && len(vars) == 0 {
		return nil, bad("vars", "The theme sets no variables.")
	}
	if len(vars) == 0 {
		vars = nil
	}
	m.Vars = vars
	return &m, nil
}

// checkVar validates one variable value by the kind of variable.
func checkVar(k, v string, families map[string]bool) error {
	switch k {
	case "--radius", "--radius-sm", "--border-w":
		if !pxRe.MatchString(v) {
			return bad("vars", "%s: %q must be a length in px, like 12px.", k, v)
		}
	case "--shadow":
		if v != "none" && v != "soft" && v != "deep" {
			return bad("vars", `--shadow: %q must be "none", "soft" or "deep".`, v)
		}
	case "--sans", "--display", "--mono":
		if !families[v] && !contains(systemFamilies, v) {
			return bad("vars", "%s: %q is not a font declared in fonts or one of %s.", k, v, strings.Join(systemFamilies, ", "))
		}
	default: // every other variable, and --glow, is a color
		if !isColor(v) {
			return bad("vars", "%s: %q is not a plain color (use #rrggbb or rgba(...)).", k, v)
		}
	}
	return nil
}

// Files lists every file the manifest refers to: fonts, background image, css, preview.
func (m *Manifest) Files() []string {
	var out []string
	for _, f := range m.Fonts {
		out = append(out, f.File)
	}
	if m.Background != nil {
		out = append(out, m.Background.Image)
	}
	if m.CSS != "" {
		out = append(out, m.CSS)
	}
	if m.Preview != "" {
		out = append(out, m.Preview)
	}
	return out
}

// Slug turns a theme name into a folder-safe id: [a-z0-9-], dashes collapsed, max 40.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	s := b.String()
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	return s
}
