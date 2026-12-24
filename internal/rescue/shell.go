package rescue

import (
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Infivector/conduit-rescue/internal/gitread"
)

// The confirm screen prints the command so a person can paste it into sh or zsh and get the
// same arguments the command passes. Each argument is single quoted, which both shells take
// literally, a line break included. The home folder is written as "$HOME" outside the quotes,
// so the screen does not show the person's home path and a paste still expands to it.

// shellSafe are the bytes an argument may hold and still be printed bare.
const shellSafe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-"

// shellWord quotes one argument for sh and zsh, with home written as "$HOME". A piece made
// only of plain bytes is printed bare unless it starts the word with a byte a shell could
// expand there, such as zsh's "=".
func shellWord(arg, home string) string {
	if arg == "" {
		return "''"
	}
	var b strings.Builder
	for i, part := range splitHome(arg, home) {
		switch {
		case i%2 == 1:
			b.WriteString(`"$HOME"`)
		case part == "":
		case strings.Trim(part, shellSafe) == "" && (b.Len() > 0 || bareStart(part[0])):
			b.WriteString(part)
		default:
			b.WriteString("'" + strings.ReplaceAll(part, "'", `'\''`) + "'")
		}
	}
	return b.String()
}

// bareStart reports whether a word may start bare with c.
func bareStart(c byte) bool {
	return c == '/' || c == '.' || c == '-' || c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// splitHome cuts arg around each place it names the home folder as a whole path: the home
// itself or the home followed by a separator, where it does not continue a longer name. The
// pieces alternate between text and home, so the odd ones stand for home.
func splitHome(arg, home string) []string {
	home = strings.TrimRight(home, string(filepath.Separator))
	if home == "" || !filepath.IsAbs(home) {
		return []string{arg}
	}
	var out []string
	text, rest := "", arg
	for {
		i := strings.Index(rest, home)
		if i < 0 {
			return append(out, text+rest)
		}
		end := i + len(home)
		before := text + rest[:i]
		whole := (end == len(rest) || rest[end] == filepath.Separator) && (before == "" || !pathByte(before[len(before)-1]))
		if !whole {
			text, rest = before+home, rest[end:]
			continue
		}
		out = append(out, before, "")
		text, rest = "", rest[end:]
	}
}

// pathByte reports whether c can be part of a path name, so a home path just after it would
// be the tail of another path.
func pathByte(c byte) bool {
	return c == '/' || c == '.' || c == '_' || c == '-' || c == '~' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// ShellLine is the line a person pastes: change to the folder, then run the command with any
// added variables before it.
func ShellLine(dir string, argv []string, env map[string]string, home string) string {
	words := []string{"cd", "--", shellWord(dir, home), "&&"}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		words = append(words, k+"="+shellWord(env[k], home))
	}
	for _, a := range argv {
		words = append(words, shellWord(a, home))
	}
	return strings.Join(words, " ")
}

// homeShown is a path as the screen shows it, with the home folder written as ~.
func homeShown(path, home string) string {
	parts := splitHome(path, home)
	if len(parts) < 2 {
		return path
	}
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 1 {
			b.WriteString("~")
		} else {
			b.WriteString(p)
		}
	}
	return b.String()
}

// printable reports whether s can be printed on a screen as it is: it is valid UTF-8 and holds
// no control character but a line break or a tab. A byte that is not UTF-8 would range as
// U+FFFD here but reach the terminal raw, where 0x9b starts a control sequence.
func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// printablePath reports whether a path can be printed in a line a person pastes: printable,
// with no line break, no tab and no direction control. Conversation text keeps line breaks
// and tabs, so it uses printable.
func printablePath(s string) bool {
	if !printable(s) || strings.ContainsAny(s, "\n\t") {
		return false
	}
	for _, r := range s {
		if gitread.DirectionControl(r) {
			return false
		}
	}
	return true
}
