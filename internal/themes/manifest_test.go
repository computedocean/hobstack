package themes

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseSchema1(t *testing.T) {
	m, err := Parse([]byte(`{"schema":1,"name":"  Old one ","vars":{"--bg":" #101010 ","--radius":"8px"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != 1 || m.Name != "Old one" || m.ColorScheme != "dark" {
		t.Fatalf("got %+v", m)
	}
	if m.Vars["--bg"] != "#101010" || m.Vars["--radius"] != "8px" {
		t.Fatalf("vars %+v", m.Vars)
	}
	if m.Layout != (Layout{}) || m.Fonts != nil || m.Background != nil || len(m.Files()) != 0 {
		t.Fatalf("schema 1 should have nothing else: %+v", m)
	}
}

// The removed "fx" field is still accepted (old exported themes import) and ignored, whatever it holds.
func TestParseIgnoresFX(t *testing.T) {
	for _, raw := range []string{
		`{"schema":2,"name":"A","fx":["glow","stars"]}`,
		`{"schema":2,"name":"A","fx":["fire"]}`,
		`{"schema":2,"name":"A","fx":"glow"}`,
		`{"schema":1,"name":"A","vars":{"--bg":"#101010"},"fx":["petals"]}`,
	} {
		if m, err := Parse([]byte(raw)); err != nil || m.Name != "A" {
			t.Fatalf("%s: %v %+v", raw, err, m)
		}
	}
}

func TestParseSchema2Full(t *testing.T) {
	raw := `{"schema":2,"name":"Neon","version":"1.2.0","author":"Me","colorScheme":"light",
	"vars":{"--bg":"rgba(1, 2, 3, .5)","--sans":"Inter","--mono":"monospace","--display":"rounded","--shadow":"deep","--glow":"#ff00aa","--border-w":"2px","--radius-sm":"4px"},
	"layout":{"nav":"side","board":"grid","chat":"docked","card":"compact","density":"airy","projects":"cards","brand":"name","menu":"side"},
	"fx":["glow","stars"],
	"fonts":[{"family":"Inter","file":"fonts/inter.woff2","weight":"400 900","use":"text"}],
	"background":{"image":"bg.svg","opacity":0.5,"blur":12,"fit":"cover"},
	"css":"theme.css","preview":"preview.png"}`
	m, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if m.Layout.Nav != "side" || m.Layout.Density != "airy" || m.Layout.Projects != "cards" || m.Layout.Brand != "name" || m.Layout.Menu != "side" {
		t.Fatalf("got %+v", m)
	}
	if m.Background == nil || m.Background.Blur != 12 || m.Fonts[0].Weight != "400 900" || m.ColorScheme != "light" {
		t.Fatalf("got %+v", m)
	}
	want := []string{"fonts/inter.woff2", "bg.svg", "theme.css", "preview.png"}
	if !reflect.DeepEqual(m.Files(), want) {
		t.Fatalf("files %v", m.Files())
	}
}

// A background without "opacity" is fully visible (1), not 0; an explicit 0 stays 0.
func TestParseBackgroundOpacityDefault(t *testing.T) {
	for raw, want := range map[string]float64{
		`{"schema":2,"name":"A","background":{"image":"bg.svg"}}`:               1,
		`{"schema":2,"name":"A","background":{"image":"bg.svg","opacity":0}}`:   0,
		`{"schema":2,"name":"A","background":{"image":"bg.svg","opacity":0.3}}`: 0.3,
	} {
		m, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if m.Background.Opacity != want {
			t.Errorf("%s: opacity %v, want %v", raw, m.Background.Opacity, want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	ok := func(extra string) string {
		return `{"schema":2,"name":"X",` + extra + `}`
	}
	long := strings.Repeat("a", 41)
	cases := []struct{ name, raw, field string }{
		{"bad json", `{nope`, ""},
		{"schema 3", `{"schema":3,"name":"X"}`, "schema"},
		{"empty name", `{"schema":2,"name":"  "}`, "name"},
		{"long name", `{"schema":2,"name":"` + long + `"}`, "name"},
		{"default name", `{"schema":2,"name":"Default"}`, "name"},
		{"bad scheme", ok(`"colorScheme":"blue"`), "colorScheme"},
		{"unknown var", ok(`"vars":{"--foo":"#fff"}`), "vars"},
		{"color red", ok(`"vars":{"--bg":"red"}`), "vars"},
		{"color url", ok(`"vars":{"--bg":"url(x)"}`), "vars"},
		{"radius em", ok(`"vars":{"--radius":"1em"}`), "vars"},
		{"shadow", ok(`"vars":{"--shadow":"huge"}`), "vars"},
		{"font family undeclared", ok(`"vars":{"--sans":"Comic"}`), "vars"},
		{"nav bottom", ok(`"layout":{"nav":"bottom"}`), "layout"},
		{"projects tiles", ok(`"layout":{"projects":"tiles"}`), "layout"},
		{"brand logo", ok(`"layout":{"brand":"logo"}`), "layout"},
		{"menu bottom", ok(`"layout":{"menu":"bottom"}`), "layout"},
		{"unknown zone", ok(`"layout":{"footer":"top"}`), "layout"},
		{"font use", ok(`"fonts":[{"family":"A","file":"a.woff2","use":"body"}]`), "fonts"},
		{"font slash", ok(`"fonts":[{"family":"A","file":"a/b/c.woff2","use":"text"}]`), "fonts"},
		{"font dotdot", ok(`"fonts":[{"family":"A","file":"../a.woff2","use":"text"}]`), "fonts"},
		{"font ext", ok(`"fonts":[{"family":"A","file":"a.ttf","use":"text"}]`), "fonts"},
		{"font weight", ok(`"fonts":[{"family":"A","file":"a.woff2","weight":"bold","use":"text"}]`), "fonts"},
		{"bg opacity", ok(`"background":{"image":"a.png","opacity":2}`), "background"},
		{"bg blur", ok(`"background":{"image":"a.png","blur":41}`), "background"},
		{"bg fit", ok(`"background":{"image":"a.png","fit":"stretch"}`), "background"},
		{"css dotdot", ok(`"css":"../x.css"`), "css"},
		{"schema 1 layout", `{"schema":1,"name":"X","vars":{"--bg":"#fff"},"layout":{"nav":"top"}}`, "layout"},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.raw))
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		var me *ManifestError
		if c.field != "" && (!errors.As(err, &me) || me.Field != c.field) {
			t.Errorf("%s: got %v, want field %q", c.name, err, c.field)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Neon night":                   "neon-night",
		"  ##":                         "",
		"A--b__c":                      "a-b-c",
		strings.Repeat("a", 50):        strings.Repeat("a", 40),
		strings.Repeat("a", 39) + "-b": strings.Repeat("a", 39),
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
