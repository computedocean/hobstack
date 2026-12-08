package appprefs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingIsWindow(t *testing.T) {
	if got := Load(t.TempDir()).OpenIn; got != OpenWindow {
		t.Fatalf("openIn = %q", got)
	}
}

func TestLoadCorruptIsDefault(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "app.json"), []byte(`{"openIn":`), 0o644)
	if got := Load(root).OpenIn; got != OpenWindow {
		t.Fatalf("openIn = %q", got)
	}
}

func TestLoadUnknownOpenIn(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "app.json"), []byte(`{"openIn":"tab"}`), 0o644)
	if got := Load(root).OpenIn; got != OpenWindow {
		t.Fatalf("openIn = %q", got)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	root := t.TempDir()
	in := Prefs{OpenIn: OpenBrowser, Frame: &Frame{10, 20, 1200, 800}, Zoom: 1.25}
	if err := Save(root, in); err != nil {
		t.Fatal(err)
	}
	got := Load(root)
	if got.OpenIn != OpenBrowser || got.Frame == nil || *got.Frame != *in.Frame || got.Zoom != 1.25 {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateKeepsOtherFields(t *testing.T) {
	root := t.TempDir()
	Save(root, Prefs{OpenIn: OpenWindow, Frame: &Frame{1, 2, 3, 4}})
	if err := Update(root, func(p *Prefs) { p.OpenIn = OpenBrowser }); err != nil {
		t.Fatal(err)
	}
	got := Load(root)
	if got.OpenIn != OpenBrowser || got.Frame == nil || *got.Frame != (Frame{1, 2, 3, 4}) {
		t.Fatalf("%+v", got)
	}
}

func TestNotifyDefaultsOn(t *testing.T) {
	if d, n := Load(t.TempDir()).Notify(); !d || !n {
		t.Fatalf("implicit: %v %v", d, n)
	}
	root := t.TempDir()
	off := false
	if err := Save(root, Prefs{NotifyNeeds: &off}); err != nil {
		t.Fatal(err)
	}
	if d, n := Load(root).Notify(); !d || n {
		t.Fatalf("needs oprit: %v %v", d, n)
	}
}

func TestFloatingPrefs(t *testing.T) {
	root := t.TempDir()
	p := Load(root)
	if p.FloatingOn() || p.FloatPos != nil {
		t.Fatalf("default: on=%v pos=%v", p.FloatingOn(), p.FloatPos)
	}
	on := true
	if err := Update(root, func(p *Prefs) { p.Floating = &on; p.FloatPos = &Point{X: 100, Y: 200} }); err != nil {
		t.Fatal(err)
	}
	p = Load(root)
	if !p.FloatingOn() || p.FloatPos == nil || *p.FloatPos != (Point{X: 100, Y: 200}) {
		t.Fatalf("after update: on=%v pos=%v", p.FloatingOn(), p.FloatPos)
	}
}

func TestAppearanceProjectsIsNotEmpty(t *testing.T) {
	if (Appearance{Projects: "cards"}).Empty() {
		t.Fatal("a projects override is not empty")
	}
}

func TestAppearanceBrandMenuIsNotEmpty(t *testing.T) {
	if (Appearance{Brand: "name"}).Empty() || (Appearance{Menu: "side"}).Empty() {
		t.Fatal("a brand or menu override is not empty")
	}
}

// An old app.json that still has appearance.fx loads; the fx map is ignored.
func TestLoadIgnoresOldFX(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "app.json"), []byte(`{"theme":"neon-night","appearance":{"nav":"side","fx":{"glow":true,"stars":false}}}`), 0o644)
	p := Load(root)
	if p.Theme != "neon-night" || p.Appearance == nil || p.Appearance.Nav != "side" {
		t.Fatalf("got %+v", p)
	}
}
