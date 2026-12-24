package gitread

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DisplayPath returns a repo path in a form that is safe to print into text a person or an
// agent reads. A path that is valid UTF-8, holds no control or line separator character
// (below 0x20, 0x7f, U+0085, U+2028, U+2029), holds no direction control (DirectionControl)
// and has no leading or trailing white space is returned unchanged. Any other path is returned quoted with strconv.Quote, so a line break
// shows as \n inside quotes and the result is always one line. Printable non-ASCII letters
// stay readable.
//
// Git without -z quotes such names itself; with -z a path is raw bytes, so every place that
// prints a changed path must call this. Code that uses a path as data (hashing, scoping,
// comparing) keeps the raw path.
func DisplayPath(p string) string {
	if displayClean(p) {
		return p
	}
	return strconv.Quote(p)
}

func displayClean(p string) bool {
	if !utf8.ValidString(p) || strings.TrimSpace(p) != p {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 || unicode.IsControl(r) || DirectionControl(r) {
			return false
		}
	}
	return true
}

// DirectionControl reports whether r is a Unicode direction control, which can make a line on
// screen read in another order than its bytes: U+061C, U+200E, U+200F, U+202A to U+202E and
// U+2066 to U+2069.
func DirectionControl(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}
