package themes

import (
	"errors"
	"strings"
	"testing"
)

func hasFiles(p string) bool {
	return p == "bg.webp" || p == "img/a.png" || p == "f.woff2"
}

func TestCheckCSSAccepts(t *testing.T) {
	for _, css := range []string{
		`.board{gap:4px}`,
		`.a{background:url(bg.webp)}`,
		`.a{background:url("img/a.png")}`,
		`.a{background:url( 'bg.webp' )}`,
		`@font-face{src:url(f.woff2) format("woff2")}`,
		`.a::after{content:"a"}`,
		`html{scroll-behavior:smooth;overscroll-behavior:none}`,
		`.a{background:image-set(url(bg.webp) 1x)}`,
		`/* url(http://x) in a comment */ .a{gap:1px}`,
	} {
		if err := CheckCSS([]byte(css), hasFiles); err != nil {
			t.Errorf("%q refused: %v", css, err)
		}
	}
}

func TestCheckCSSRefuses(t *testing.T) {
	for _, css := range []string{
		`@import "x.css";`,
		`@IMPORT url(x);`,
		`@import"x.css";`,
		`.a{background:u\rl(http://x)}`,
		`.a{background:url(http://x/a.png)}`,
		`.a{background:URL(HTTP://x/a.png)}`,
		`.a{background:url(//x/a.png)}`,
		`.a{background:url(/etc/a.png)}`,
		`.a{background:url(../a.png)}`,
		`.a{background:url(missing.png)}`,
		`.a{background:url(bg.webp?x=1)}`,
		`.a{background:url(bg.webp#x)}`,
		`.a{background:url(data:image/png;base64,AAA)}`,
		`.a{background:image-set("https://x/a.png" 1x)}`,
		`.a{background:-webkit-image-set(url(https://x) 1x)}`,
		`.a{background:src("https://x")}`,
		`.a{background:image("https://x")}`,
		`.a{width: expression(1)}`,
		`.a{width: EXPRESSION(1)}`,
		`.a{behavior: url(x.htc)}`,
		`.a{-moz-binding: url(x)}`,
		`/* open`,
		".a{content:\"/*\";background:url(http://x);content:\"*/\"}",
		".a{background:url(\n  http://x\n)}",
	} {
		err := CheckCSS([]byte(css), hasFiles)
		var ce *CSSError
		if !errors.As(err, &ce) {
			t.Errorf("%q not refused (err=%v)", css, err)
		}
	}
}

func TestCheckCSSLineNumber(t *testing.T) {
	css := "/* a\nb */\n.a{gap:1px}\n\n.b{background:url(http://x)}"
	var ce *CSSError
	if err := CheckCSS([]byte(css), hasFiles); !errors.As(err, &ce) || ce.Line != 5 {
		t.Fatalf("want line 5, got %v", err)
	}
}

func TestCheckCSSSize(t *testing.T) {
	ok := []byte(strings.Repeat("a", MaxCSSSize))
	if err := CheckCSS(ok, hasFiles); err != nil {
		t.Errorf("exact limit refused: %v", err)
	}
	if err := CheckCSS(append(ok, ' '), hasFiles); err == nil {
		t.Error("over the limit accepted")
	}
}
