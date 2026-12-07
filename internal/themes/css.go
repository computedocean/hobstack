package themes

import (
	"fmt"
	"strings"
)

// MaxCSSSize is the largest theme.css accepted.
const MaxCSSSize = 200 * 1024

// CSSError is a refused theme.css, with the line of the problem (0 = whole file).
type CSSError struct {
	Line int
	Msg  string
}

func (e *CSSError) Error() string {
	if e.Line == 0 {
		return "theme.css: " + e.Msg
	}
	return fmt.Sprintf("theme.css line %d: %s", e.Line, e.Msg)
}

// Forbidden tokens, matched case-insensitively anywhere in the text (also
// inside strings: when in doubt, refuse).
var forbiddenTokens = []string{"@import", "expression(", "-moz-binding", "behavior"}

// Legitimate properties that contain "behavior"; blanked before the scan.
var behaviorOK = []string{"scroll-behavior", "overscroll-behavior"}

// Functions whose arguments name a file. url( takes one target; the others
// take every quoted string inside them.
var fileFuncs = []string{"url(", "image-set(", "-webkit-image-set(", "src(", "image("}

// CheckCSS is the security gate for an imported theme.css: it must not load
// anything from outside the theme (no network, no other folders). has tells
// whether a relative path is a file of the theme.
func CheckCSS(css []byte, has func(path string) bool) error {
	if len(css) > MaxCSSSize {
		return &CSSError{Msg: "file is larger than 200 KB"}
	}
	text := string(css)
	if i := strings.IndexByte(text, '\\'); i >= 0 {
		return &CSSError{Line: lineAt(text, i), Msg: "backslashes are not allowed"}
	}
	// Comments are NOT stripped: an unquoted url( token has no comments in
	// CSS, so stripping could hide code from us that the browser sees. The
	// whole raw text is scanned (a url( inside a comment is refused too).
	if err := checkComments(text); err != nil {
		return err
	}
	clean := text
	low := asciiLower(clean)
	for _, ok := range behaviorOK {
		// Same length, so offsets (and line numbers) stay valid.
		low = strings.ReplaceAll(low, ok, strings.Repeat("_", len(ok)))
	}
	for _, tok := range forbiddenTokens {
		if i := strings.Index(low, tok); i >= 0 {
			return &CSSError{Line: lineAt(clean, i), Msg: fmt.Sprintf("%q is not allowed", tok)}
		}
	}
	for _, fn := range fileFuncs {
		from := 0
		for {
			i := strings.Index(low[from:], fn)
			if i < 0 {
				break
			}
			i += from
			from = i + len(fn)
			line := lineAt(clean, i)
			// Arguments run to the closing parenthesis, outside strings.
			args, ok := funcArgs(clean[from:])
			if !ok {
				return &CSSError{Line: line, Msg: fn + " is not closed"}
			}
			// A value taken from elsewhere could be a URL we never saw.
			la := asciiLower(args)
			for _, dyn := range []string{"var(", "attr(", "env("} {
				if strings.Contains(la, dyn) {
					return &CSSError{Line: line, Msg: dyn + " is not allowed inside " + fn}
				}
			}
			// Nested functions are checked on their own turn of the loop.
			var targets []string
			if fn == "url(" {
				targets = []string{urlTarget(args)}
			} else {
				targets = quotedStrings(args)
				if len(targets) == 0 && fn != "image-set(" && fn != "-webkit-image-set(" {
					return &CSSError{Line: line, Msg: fn + " needs a quoted path to a theme file"}
				}
			}
			for _, t := range targets {
				if msg := badTarget(t, has); msg != "" {
					return &CSSError{Line: line, Msg: msg}
				}
			}
		}
	}
	return nil
}

// badTarget returns why a path cannot be loaded, "" when it is a theme file.
// Only plain relative paths pass: letters, digits and . _ - /, no empty,
// "." or ".." segment (so no "//", no leading "/", no %2e tricks).
func badTarget(p string, has func(string) bool) string {
	if p == "" {
		return "empty file reference"
	}
	for _, c := range []byte(p) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '-' || c == '/'
		if !ok {
			return fmt.Sprintf("%q: only plain relative paths are allowed", p)
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Sprintf("%q: only plain relative paths are allowed", p)
		}
	}
	if !has(p) {
		return fmt.Sprintf("%q is not a file of the theme", p)
	}
	return ""
}

// funcArgs returns the text up to the matching ")" (nested parentheses and
// strings respected). ok is false when it is never closed.
func funcArgs(s string) (string, bool) {
	depth := 1
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			j := strings.IndexAny(s[i+1:], string(c)+"\n")
			if j < 0 {
				return "", false
			}
			i += j + 1
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[:i], true
			}
		}
	}
	return "", false
}

// urlTarget is the argument of url(): quoted or bare, whitespace trimmed.
// A malformed quoted string keeps a ")" so the path check refuses it.
func urlTarget(args string) string {
	a := strings.TrimSpace(args)
	if a != "" && (a[0] == '"' || a[0] == '\'') {
		if j := strings.IndexByte(a[1:], a[0]); j >= 0 && strings.TrimSpace(a[j+2:]) == "" {
			return a[1 : j+1]
		}
		return a[1:] + ")"
	}
	return a
}

// quotedStrings returns the contents of every string in s.
func quotedStrings(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\'' {
			j := strings.IndexByte(s[i+1:], s[i])
			if j < 0 {
				out = append(out, s[i+1:]+")")
				break
			}
			out = append(out, s[i+1:i+1+j])
			i += j + 1
		}
	}
	return out
}

// checkComments refuses a "/*" that is never closed.
func checkComments(s string) error {
	for i := 0; ; {
		j := strings.Index(s[i:], "/*")
		if j < 0 {
			return nil
		}
		j += i
		end := strings.Index(s[j+2:], "*/")
		if end < 0 {
			return &CSSError{Line: lineAt(s, j), Msg: "unterminated comment"}
		}
		i = j + 2 + end + 2
	}
}

// asciiLower lowercases A-Z only. strings.ToLower can change the byte length
// of non-ASCII text, which would break the offsets used for line numbers.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// lineAt is the 1-based line of byte offset i.
func lineAt(s string, i int) int {
	return strings.Count(s[:i], "\n") + 1
}
