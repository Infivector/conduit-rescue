package sessionlog

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Infivector/conduit-rescue/internal/secretscan"
)

// Conversation entry roles and kinds.
const (
	ConversationUser      = "user"
	ConversationAssistant = "assistant"
	ConversationSummary   = "summary"
)

// ConversationEntry is one turn read back from an agent's own session log. It is
// the common shape for the snapshot handed to the next agent on a switch.
type ConversationEntry struct {
	Role  string    `json:"role"`
	Agent string    `json:"agent"`
	Model string    `json:"model,omitempty"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
	// Kind is user, assistant or summary.
	Kind string `json:"kind"`
	// Limit holds the limit facts an error entry's own log line states as data. It is
	// zero when the line states none. It is read in the same process that parsed the
	// log and is never serialised.
	Limit EntryLimit `json:"-"`
	// ID is the log line's own id, where the agent's log gives one. It is empty unless a
	// reader asked for ids fills it (Sink.IDs), so the engine's entries never carry it. It is
	// never serialised.
	ID string `json:"-"`
}

// EntryLimit is what a flagged log line states about a limit as data.
type EntryLimit struct {
	// Class is a quota class such as quota_exhausted, or QuotaNone.
	Class string
	// ResetsAt is the window reset as Unix seconds, or 0 when the line gives none.
	ResetsAt int64
	// Window names the limit window as the agent's log does, or "".
	Window string
}

// RoleError is the Role of a ConversationEntry that records an error the agent's
// own CLI flagged: an API failure or a limit message. Kind is ConversationSummary.
// UsageLimitSignals reads only these entries, never assistant text.
const RoleError = "error"

// ToolLinePrefix starts the Text of a one-line tool-call summary. The line names
// the tool and a short target and never carries the tool's output. The handover
// builder drops these lines when it condenses a long record.
const ToolLinePrefix = "[tool] "

// IsToolLine reports whether an entry is a one-line tool summary.
func IsToolLine(e ConversationEntry) bool {
	return e.Role == ConversationAssistant && strings.HasPrefix(e.Text, ToolLinePrefix)
}

// IsErrorEntry reports whether an entry records a CLI-flagged API error or limit.
func IsErrorEntry(e ConversationEntry) bool { return e.Role == RoleError }

// MaxSessionLogLine bounds one JSONL line. Claude Code writes whole system
// prompts as single lines; a line past this is skipped, never loaded. It is a
// variable so a test can lower it.
var MaxSessionLogLine = 32 << 20

const (
	// MaxToolTarget bounds the target shown in a tool line.
	MaxToolTarget = 100
	// maxErrorText bounds the text of an error entry.
	maxErrorText = 1000
)

// ReadJSONL calls fn for each non-empty line of a JSONL file. A malformed or
// oversized line is skipped, so one bad entry never hides the rest of the log.
func ReadJSONL(path string, fn func(line []byte)) error {
	return readJSONL(path, fn, nil)
}

// readJSONL is ReadJSONL that also calls over, when it is not nil, for each line past
// MaxSessionLogLine.
func readJSONL(path string, fn func(line []byte), over func()) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, dropped, err := readBoundedLineDropped(r)
		if dropped && over != nil {
			over()
		}
		if len(bytes.TrimSpace(line)) > 0 {
			fn(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// readBoundedLine reads one line, dropping its content when it exceeds the bound.
func readBoundedLine(r *bufio.Reader) ([]byte, error) {
	line, _, err := readBoundedLineDropped(r)
	return line, err
}

// readBoundedLineDropped is readBoundedLine that also reports whether the line was dropped.
func readBoundedLineDropped(r *bufio.Reader) ([]byte, bool, error) {
	var buf []byte
	over := false
	for {
		chunk, err := r.ReadSlice('\n')
		if !over {
			if len(buf)+len(chunk) > MaxSessionLogLine {
				over = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if over {
			return nil, true, err
		}
		return buf, false, err
	}
}

// ParseLogTime reads an RFC 3339 timestamp, or the zero time.
func ParseLogTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// SortEntries orders entries by time, keeping log order for equal or zero times.
func SortEntries(entries []ConversationEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].At, entries[j].At
		if a.IsZero() || b.IsZero() {
			return false
		}
		return a.Before(b)
	})
}

// Shorten cuts s to at most n runes on a rune boundary and marks the cut.
func Shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "..."
}

// firstLine returns the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// ToolLine builds the one-line summary of a tool call: the tool name and a short,
// redacted target. It never includes output.
func ToolLine(name, target string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	target = Shorten(secretscan.Redact(firstLine(target)), MaxToolTarget)
	if target == "" {
		return ToolLinePrefix + name
	}
	return ToolLinePrefix + name + " " + target
}

// ErrorEntry builds the entry for a CLI-flagged error.
func ErrorEntry(agent string, at time.Time, text string) ConversationEntry {
	return ConversationEntry{
		Role: RoleError, Agent: agent, At: at, Kind: ConversationSummary,
		Text: Shorten(strings.TrimSpace(text), maxErrorText),
	}
}

// PathVariants returns the worktree path as given and with symlinks resolved, so
// a log keyed by either spelling is found. macOS /tmp and /var are symlinks.
func PathVariants(p string) []string {
	clean := filepath.Clean(p)
	out := []string{clean}
	if real, err := filepath.EvalSymlinks(clean); err == nil && real != clean {
		out = append(out, real)
	}
	return out
}

// SamePath compares two paths, resolving symlinks and ignoring a trailing slash.
// Windows paths compare without regard to case.
func SamePath(a, b string) bool {
	return SamePathFold(a, b, runtime.GOOS == "windows")
}

// SamePathFold is SamePath with the case rule given: fold compares without regard to case.
func SamePathFold(a, b string, fold bool) bool {
	if a == "" || b == "" {
		return false
	}
	for _, x := range PathVariants(a) {
		for _, y := range PathVariants(b) {
			if x == y || (fold && strings.EqualFold(x, y)) {
				return true
			}
		}
	}
	return false
}
