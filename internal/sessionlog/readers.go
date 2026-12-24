package sessionlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// SessionFile is one session file a listing found. It is read from the folder entry alone:
// listing opens no file.
type SessionFile struct {
	// Path is the file's path. It is never printed.
	Path string
	// ModTime is the file's modification time.
	ModTime time.Time
	// Size is the file's size in bytes.
	Size int64
}

// SnapshotCounts are the usage snapshots in one file that say a limit was reached. They are a
// cross-check figure only and never count as a limit.
type SnapshotCounts struct {
	// ReachedType counts snapshots whose limit reached type is set.
	ReachedType int `json:"reached_type"`
	// SpendControl counts snapshots whose spend control reached flag is true.
	SpendControl int `json:"spend_control"`
	// WindowsSpent counts the windows, across snapshots, at 100 percent used or more.
	WindowsSpent int `json:"windows_spent"`
}

// Add returns the sum of two counts.
func (c SnapshotCounts) Add(o SnapshotCounts) SnapshotCounts {
	return SnapshotCounts{c.ReachedType + o.ReachedType, c.SpendControl + o.SpendControl, c.WindowsSpent + o.WindowsSpent}
}

// FileReader is how one agent's session files are found and read when every session on the
// machine is wanted, not only those of one working folder. The rows are data: code that walks
// them names no agent.
type FileReader struct {
	// Agent is the agent id. Its limit wording comes from AgentRowByID.
	Agent string
	// ConfigDir resolves the agent's config folder from the environment and the home folder.
	ConfigDir func(getenv func(string) string, home func() (string, error)) (string, error)
	// List returns the agent's session files under configDir changed at or after since,
	// oldest first. It opens no file. A missing configDir is ErrConfigDirMissing.
	List func(configDir string, since time.Time) ([]SessionFile, error)
	// Markers are byte strings, matched without regard to ASCII case, of which at least one
	// appears in every file the reader can make an error entry from. A marker may match too
	// much and never too little. Empty means every file is read in the first pass.
	Markers [][]byte
	// Read reads one session file and hands its entries to the sink.
	Read func(row LimitRow, path string, s Sink) error
	// Started returns the time of the file's first entry, or the zero time when it cannot
	// tell. The zero time means the file may hold entries from any time before its last change.
	// A session Read would refuse as a subagent's gives ErrSidechainSession, so a scan that
	// does not parse the file still counts it as Read would.
	Started func(path string) (time.Time, error)
	// WorkDir reads the working folder a session file belongs to, or "" when it states none.
	WorkDir func(path string) (string, error)
	// SessionRef is the session id of a session file, or "".
	SessionRef func(path string) string
	// Snapshots counts the usage snapshots in one file that say a limit was reached, with
	// their own time in [since, now]. Nil when the agent writes none.
	Snapshots func(path string, since, now time.Time) (SnapshotCounts, error)
}

// ErrConfigDirMissing is what List returns when the config folder does not exist.
var ErrConfigDirMissing = errors.New("sessionlog: config folder missing")

// fileReaders are the agents whose logs are plain files, in declaration order.
//
// Each row's markers mirror the condition its reader checks before it makes an error entry:
//   - Claude Code makes one only from a line whose isApiErrorMessage is true, so the key is the
//     marker. Go's JSON decoder matches keys without regard to case, and so does the marker.
//   - Codex makes one from an event_msg whose payload type is "error", and from a turn end
//     event (task_complete, turn_complete or turn_aborted) whose payload has an "error" object.
//     The quoted word "error" is in both, as the type's value or as the key, so it is the
//     marker. It does not depend on the spacing around the colon.
//   - Gemini CLI makes one only from a message whose type is "error", in the indented 0.21.x
//     chat file and in the 0.65.x lines alike, so the quoted value is the marker.
//
// A key or value written with JSON escapes would be read by the decoder and missed by the
// marker. No agent writes its own keys that way.
var fileReaders = []FileReader{
	{
		Agent:     agentid.ClaudeCode,
		ConfigDir: ClaudeConfigDir,
		List:      ListClaudeSessions,
		Markers:   [][]byte{[]byte(`"isApiErrorMessage"`)},
		Read: func(row LimitRow, path string, s Sink) error {
			return EachClaudeEntry(row, path, nil, s)
		},
		Started:    firstLineTime,
		WorkDir:    ClaudeWorkDir,
		SessionRef: ClaudeSessionRef,
	},
	{
		Agent:      agentid.Codex,
		ConfigDir:  CodexHome,
		List:       ListCodexSessions,
		Markers:    [][]byte{[]byte(`"error"`)},
		Read:       func(_ LimitRow, path string, s Sink) error { return EachCodexEntry(path, s) },
		Started:    codexStarted,
		WorkDir:    CodexWorkDir,
		SessionRef: CodexSessionID,
		Snapshots:  CodexLimitSnapshots,
	},
	{
		Agent: agentid.Gemini,
		ConfigDir: func(_ func(string) string, home func() (string, error)) (string, error) {
			return GeminiHome(home)
		},
		List:       ListGeminiSessions,
		Markers:    [][]byte{[]byte(`"error"`)},
		Read:       func(_ LimitRow, path string, s Sink) error { return EachGeminiEntry(path, s) },
		Started:    func(string) (time.Time, error) { return time.Time{}, nil },
		WorkDir:    GeminiWorkDir,
		SessionRef: GeminiSessionID,
	},
}

// FileReaders returns a copy of every file reader row, in declaration order.
func FileReaders() []FileReader { return append([]FileReader(nil), fileReaders...) }

// Sink receives what a reader finds in one session file.
type Sink struct {
	// Entry receives each entry. Nil drops them.
	Entry func(ConversationEntry)
	// Odd is called once for each line the reader could not read: one that is not JSON, has
	// another shape or is past MaxSessionLogLine. Nil ignores them.
	Odd func()
	// IDs fills ConversationEntry.ID from the line's own id, where the log has one.
	IDs bool
	// Skim skips, without a full decode, each line a reader can tell from its top level gives
	// no entry. The entries are the same. A broken line it skips is not counted as odd: see
	// skim.go for which ones.
	Skim bool
}

func (s Sink) entry(e ConversationEntry) {
	if s.Entry != nil {
		s.Entry(e)
	}
}

func (s Sink) odd() {
	if s.Odd != nil {
		s.Odd()
	}
}

// checkConfigDir returns ErrConfigDirMissing when dir does not exist and the error itself
// when it cannot be read.
func checkConfigDir(dir string) error {
	st, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrConfigDirMissing
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("sessionlog: config folder is not a folder")
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return f.Close()
}

// sessionFile stats path, following a link as the Locate functions do, and keeps a regular
// file changed at or after since.
func sessionFile(path string, since time.Time) (SessionFile, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.ModTime().Before(since) {
		return SessionFile{}, false
	}
	return SessionFile{Path: path, ModTime: st.ModTime(), Size: st.Size()}, true
}

// sortSessionFiles orders files oldest first, by path for equal times.
func sortSessionFiles(out []SessionFile) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].Path < out[j].Path
		}
		return out[i].ModTime.Before(out[j].ModTime)
	})
}

// isDir reports whether path is a folder, following a link.
func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// ListClaudeSessions lists Claude Code's session files: configDir/projects/<folder>/*.jsonl,
// the files LocateClaudeLogs finds for every folder at once. A subagent's transcript one level
// deeper is not listed.
func ListClaudeSessions(configDir string, since time.Time) ([]SessionFile, error) {
	if err := checkConfigDir(configDir); err != nil {
		return nil, err
	}
	root := filepath.Join(configDir, "projects")
	dirs, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []SessionFile
	for _, d := range dirs {
		dir := filepath.Join(root, d.Name())
		if !isDir(dir) {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			if sf, ok := sessionFile(filepath.Join(dir, f.Name()), since); ok {
				out = append(out, sf)
			}
		}
	}
	sortSessionFiles(out)
	return out, nil
}

// ListCodexSessions lists Codex's rollout files: configDir/sessions/YYYY/MM/DD/rollout-*.jsonl.
// A subagent's rollout is listed and skipped when it is read.
func ListCodexSessions(configDir string, since time.Time) ([]SessionFile, error) {
	if err := checkConfigDir(configDir); err != nil {
		return nil, err
	}
	root := filepath.Join(configDir, "sessions")
	// The sessions folder itself, followed when it is a link: missing or a link to nothing means
	// no sessions, and anything else that is not a readable folder means Codex's logs cannot be
	// read, as for Claude Code's projects folder.
	st, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("sessionlog: the sessions folder is not a folder")
	}
	// WalkDir does not follow a root that is a link. With a separator after it the root resolves
	// through the link, and every path listed still starts with the name the person knows. A
	// link below the sessions folder is not followed, and a folder below it that cannot be read
	// is passed over.
	walkRoot := root + string(filepath.Separator)
	var out []SessionFile
	err = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == walkRoot {
				return err
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl") {
			if sf, ok := sessionFile(p, since); ok {
				out = append(out, sf)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sortSessionFiles(out)
	return out, nil
}

// ListGeminiSessions lists Gemini CLI's chat files: configDir/tmp/<project>/chats/session-*,
// .json and .jsonl. A chat that shows up more than once is listed once, as LocateGeminiLogs
// chooses it.
func ListGeminiSessions(configDir string, since time.Time) ([]SessionFile, error) {
	if err := checkConfigDir(configDir); err != nil {
		return nil, err
	}
	tmp := filepath.Join(configDir, "tmp")
	projects, err := os.ReadDir(tmp)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	best := map[string]string{}
	for _, p := range projects {
		chats := filepath.Join(tmp, p.Name(), "chats")
		files, err := os.ReadDir(chats)
		if err != nil {
			continue
		}
		for _, f := range files {
			name := f.Name()
			if !strings.HasPrefix(name, "session-") {
				continue
			}
			var stem string
			switch {
			case strings.HasSuffix(name, ".jsonl"):
				stem = strings.TrimSuffix(name, ".jsonl")
			case strings.HasSuffix(name, ".json"):
				stem = strings.TrimSuffix(name, ".json")
			default:
				continue
			}
			full := filepath.Join(chats, name)
			if cur, ok := best[stem]; !ok || geminiPreferred(full, cur) {
				best[stem] = full
			}
		}
	}
	var out []SessionFile
	for _, p := range best {
		if sf, ok := sessionFile(p, since); ok {
			out = append(out, sf)
		}
	}
	sortSessionFiles(out)
	return out, nil
}

// maxStartLines bounds how many lines firstLineTime reads before it gives up.
const maxStartLines = 64

// firstLineTime returns the timestamp of the first of the file's first lines that states one,
// or the zero time.
func firstLineTime(path string) (time.Time, error) {
	var at time.Time
	err := eachHeadLine(path, maxStartLines, func(line []byte) bool {
		var l struct {
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal(line, &l) == nil {
			at = ParseLogTime(l.Timestamp)
		}
		return !at.IsZero()
	})
	return at, err
}

// codexStarted is firstLineTime for a Codex rollout, or ErrSidechainSession for a subagent's,
// read from its first line as EachCodexEntry reads it.
func codexStarted(path string) (time.Time, error) {
	if m, ok := readCodexMeta(path); ok && m.isSubagent() {
		return time.Time{}, ErrSidechainSession
	}
	return firstLineTime(path)
}

// eachHeadLine calls fn for each of the file's first n lines until fn returns true. A line
// past MaxSessionLogLine counts and is not handed over.
func eachHeadLine(path string, n int, fn func(line []byte) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<16)
	for i := 0; i < n; i++ {
		line, err := readBoundedLine(r)
		if len(line) > 0 && fn(line) {
			return nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
	return nil
}

// ClaudeWorkDir reads the cwd of the first line that states one, or "".
func ClaudeWorkDir(path string) (string, error) {
	var cwd string
	err := ReadJSONL(path, func(line []byte) {
		if cwd != "" || !strings.Contains(string(line), `"cwd"`) {
			return
		}
		var l struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal(line, &l) == nil {
			cwd = l.CWD
		}
	})
	return cwd, err
}

// ClaudeSessionRef is a transcript's session id: its file name without the extension.
func ClaudeSessionRef(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

// CodexWorkDir reads session_meta.cwd from the first line, or "".
func CodexWorkDir(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	m, _ := readCodexMeta(path)
	return m.CWD, nil
}

// GeminiWorkDir reads the project folder of a chat: the .project_root marker of its project
// folder, else the registry entry that names that folder, else "" when only the hash is known.
func GeminiWorkDir(path string) (string, error) {
	project := filepath.Dir(filepath.Dir(path))
	if b, err := readBoundedFile(filepath.Join(project, ".project_root"), maxGeminiRegistryBytes); err == nil {
		return strings.TrimSpace(string(b)), nil
	}
	geminiDir := filepath.Dir(filepath.Dir(project))
	var registry struct {
		Projects map[string]string `json:"projects"`
	}
	b, err := readBoundedFile(filepath.Join(geminiDir, "projects.json"), maxGeminiRegistryBytes)
	if err != nil || json.Unmarshal(b, &registry) != nil {
		return "", nil
	}
	name := filepath.Base(project)
	var roots []string
	for root, slug := range registry.Projects {
		if slug == name {
			roots = append(roots, root)
		}
	}
	if len(roots) != 1 {
		return "", nil
	}
	return roots[0], nil
}

// codexSnapshotLine is the part of a token_count event the cross-check reads.
type codexSnapshotLine struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type       string `json:"type"`
		RateLimits struct {
			ReachedType  json.RawMessage      `json:"rate_limit_reached_type"`
			SpendControl json.RawMessage      `json:"spend_control_reached"`
			Primary      *codexSnapshotWindow `json:"primary"`
			Secondary    *codexSnapshotWindow `json:"secondary"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

type codexSnapshotWindow struct {
	UsedPercent json.RawMessage `json:"used_percent"`
}

// spent reports whether the window's used percent is a number of 100 or more.
func (w *codexSnapshotWindow) spent() bool {
	if w == nil {
		return false
	}
	var v float64
	return json.Unmarshal(w.UsedPercent, &v) == nil && v >= 100
}

// CodexLimitSnapshots counts the token count snapshots that say a limit was reached, with
// their own time in [since, now]. A subagent's rollout counts nothing.
func CodexLimitSnapshots(path string, since, now time.Time) (SnapshotCounts, error) {
	var c SnapshotCounts
	if m, ok := readCodexMeta(path); ok && m.isSubagent() {
		return c, nil
	}
	err := ReadJSONL(path, func(line []byte) {
		if !strings.Contains(string(line), `token_count`) {
			return
		}
		var l codexSnapshotLine
		if json.Unmarshal(line, &l) != nil || l.Type != "event_msg" || l.Payload.Type != "token_count" {
			return
		}
		at := ParseLogTime(l.Timestamp)
		if at.IsZero() || at.Before(since) || at.After(now) {
			return
		}
		rl := l.Payload.RateLimits
		if len(rl.ReachedType) > 0 && string(rl.ReachedType) != "null" {
			c.ReachedType++
		}
		if string(rl.SpendControl) == "true" {
			c.SpendControl++
		}
		for _, w := range []*codexSnapshotWindow{rl.Primary, rl.Secondary} {
			if w.spent() {
				c.WindowsSpent++
			}
		}
	})
	return c, err
}

// markerChunk is how much of a file HasMarker reads at a time.
const markerChunk = 1 << 20

// HasMarker reports whether r holds any of the markers, without regard to ASCII case. It reads
// r in bounded pieces and keeps the tail of each piece, so a marker that straddles two reads
// is still found and a file of any size or line length is never held whole. No markers means
// every file is read, so the answer is true.
func HasMarker(r io.Reader, markers [][]byte) (bool, error) {
	if len(markers) == 0 {
		return true, nil
	}
	longest := 0
	low := make([][]byte, len(markers))
	for i, m := range markers {
		low[i] = asciiLower(append([]byte(nil), m...))
		if len(m) > longest {
			longest = len(m)
		}
	}
	buf := make([]byte, 0, markerChunk+longest)
	chunk := make([]byte, markerChunk)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf = append(buf, asciiLower(chunk[:n])...)
			for _, m := range low {
				if len(m) > 0 && bytes.Contains(buf, m) {
					return true, nil
				}
			}
			if keep := longest - 1; len(buf) > keep {
				buf = append(buf[:0], buf[len(buf)-keep:]...)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return false, nil
			}
			return false, err
		}
	}
}

// asciiLower lowers ASCII letters in place and keeps every other byte, so lengths never change.
func asciiLower(b []byte) []byte {
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return b
}
