package front

import (
	"strings"
	"unicode"
)

// isHidden reports characters that show as nothing or that reorder the text
// around them: zero-width characters, bidi overrides and blank filler glyphs.
// A sender could use them to fake a name or disguise a file extension.
func isHidden(r rune) bool {
	switch r {
	case '\u2800', '\u3164', '\u115f', '\u1160', '\uffa0', '\u180e', '\u034f', '\u17b4', '\u17b5':
		return true // blank glyphs that aren't counted as spaces
	}
	return unicode.Is(unicode.Cf, r) // zero width, bidi marks and overrides, byte order mark
}

// CleanName turns a name chosen on another network into one plain line: no line
// breaks, control or hidden characters, and single spaces. It returns "" when
// nothing readable is left, so the caller can show a label instead.
func CleanName(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case isHidden(r) || unicode.IsControl(r) && !unicode.IsSpace(r):
		case unicode.IsSpace(r):
			space = true
		default:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
	}
	return b.String()
}
