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
	clean, err := stripComments(text)
	if err != nil {
		return err
	}
	low := strings.ToLower(clean)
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
func badTarget(p string, has func(string) bool) string {
	switch {
	case p == "":
		return "empty file reference"
	case strings.ContainsAny(p, ":?#()"):
		return fmt.Sprintf("%q: only plain relative paths are allowed", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Sprintf("%q: absolute paths are not allowed", p)
	case strings.Contains(p, ".."):
		return fmt.Sprintf("%q: \"..\" is not allowed", p)
	case !has(p):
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

// stripComments blanks out /* */ comments but keeps newlines, so line numbers
// stay right. Strings are skipped: a "/*" inside one is not a comment, and
// treating it as one would hide real code from the scan.
func stripComments(s string) (string, error) {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '"' || b[i] == '\'':
			q := b[i]
			for i++; i < len(b) && b[i] != q && b[i] != '\n'; i++ {
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return "", &CSSError{Line: lineAt(s, i), Msg: "unterminated comment"}
			}
			stop := i + 2 + end + 2
			for j := i; j < stop; j++ {
				if b[j] != '\n' {
					b[j] = ' '
				}
			}
			i = stop - 1
		}
	}
	return string(b), nil
}

// lineAt is the 1-based line of byte offset i.
func lineAt(s string, i int) int {
	return strings.Count(s[:i], "\n") + 1
}
