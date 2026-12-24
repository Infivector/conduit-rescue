package sessionlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// Codex writes one rollout file per session under
// <codex home>/sessions/YYYY/MM/DD/rollout-<time>-<id>.jsonl. The first line is a
// session_meta entry whose cwd names the directory the session ran in, so a
// worktree finds its sessions by that field, not by file name.

// codexMeta is the part of a session_meta payload the locator reads.
type codexMeta struct {
	ID     string          `json:"id"`
	CWD    string          `json:"cwd"`
	Source json.RawMessage `json:"source"`
}

// isSubagent reports whether the session was spawned by another Codex thread. Its
// work is a sidechain of the parent and stays out of the record.
func (m codexMeta) isSubagent() bool {
	s := strings.TrimSpace(string(m.Source))
	return strings.HasPrefix(s, "{") && strings.Contains(s, "subagent")
}

// readCodexMeta reads the session_meta entry from the first line of a rollout.
func readCodexMeta(path string) (codexMeta, bool) {
	f, err := os.Open(path)
	if err != nil {
		return codexMeta{}, false
	}
	defer f.Close()
	line, _ := readBoundedLine(bufio.NewReaderSize(f, 1<<16))
	var e struct {
		Type    string    `json:"type"`
		Payload codexMeta `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "session_meta" {
		return codexMeta{}, false
	}
	return e.Payload, true
}

// CodexSessionID returns the session id of a rollout file, or "".
func CodexSessionID(path string) string {
	m, ok := readCodexMeta(path)
	if !ok {
		return ""
	}
	return m.ID
}

// codexMetaCacheMax bounds the cached session_meta entries. A full cache is
// dropped whole, which costs one cold walk and keeps the memory fixed.
const codexMetaCacheMax = 4096

type codexMetaKey struct {
	path  string
	size  int64
	mtime int64
}

type codexMetaVal struct {
	meta codexMeta
	ok   bool
}

// CodexMetaReads counts the session_meta reads that missed the cache.
var CodexMetaReads atomic.Int64

var (
	codexMetaMu    sync.Mutex
	codexMetaCache = map[codexMetaKey]codexMetaVal{}
)

// readCodexMetaCached is readCodexMeta for the locator, which polls every few
// seconds. A rollout's first line never changes once written, so the answer is
// kept per path, size and modification time and a growing file is read again only
// when its size or time moves.
func readCodexMetaCached(path string, fi fs.FileInfo) (codexMeta, bool) {
	key := codexMetaKey{path: path, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	codexMetaMu.Lock()
	v, hit := codexMetaCache[key]
	codexMetaMu.Unlock()
	if hit {
		return v.meta, v.ok
	}
	CodexMetaReads.Add(1)
	m, ok := readCodexMeta(path)
	codexMetaMu.Lock()
	if len(codexMetaCache) >= codexMetaCacheMax {
		codexMetaCache = map[codexMetaKey]codexMetaVal{}
	}
	codexMetaCache[key] = codexMetaVal{meta: m, ok: ok}
	codexMetaMu.Unlock()
	return m, ok
}

// LocateCodexLogs returns the rollout files under codexHome whose session_meta.cwd
// is the worktree, oldest first. Subagent rollouts are left out.
func LocateCodexLogs(codexHome, worktree string) ([]string, error) {
	return LocateCodexLogsSince(codexHome, worktree, time.Time{})
}

// codexSinceSlack is how far before since a rollout may have last changed and
// still count. It covers clock and timezone differences.
const codexSinceSlack = 24 * time.Hour

// codexFolderSlack is how much older than since a date folder may be and still be
// walked. Folders are named in local time and the session clock may differ.
const codexFolderSlack = 48 * time.Hour

// codexDayFolder parses the date of a YYYY/MM/DD folder below the sessions root.
func codexDayFolder(root, p string) (time.Time, bool) {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return time.Time{}, false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006/01/02", strings.Join(parts, "/"))
	return t, err == nil
}

// folderHoldsRef reports, from file names only, whether the folder holds a rollout
// that carries one of refs.
func folderHoldsRef(dir string, refs []string) bool {
	hasRef := false
	for _, r := range refs {
		if r != "" {
			hasRef = true
		}
	}
	if !hasRef {
		return false
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && nameCarriesRef(e.Name(), refs) {
			return true
		}
	}
	return false
}

// LocateCodexLogsSince is LocateCodexLogs limited to rollouts that changed at or
// after since minus a day. Date folders that ended more than two days before since
// are skipped without being listed, unless the folder holds a rollout named for one
// of resumedRefs. A resumed rollout keeps living in the folder of the day it began
// and is appended to, so that ref is how its old folder is found. A rollout whose
// name carries one of resumedRefs (the vendor session a resume continues) is always
// read, whatever its time. A zero since reads everything.
func LocateCodexLogsSince(codexHome, worktree string, since time.Time, resumedRefs ...string) ([]string, error) {
	if strings.TrimSpace(worktree) == "" {
		return nil, fmt.Errorf("adapters: codex log locator needs a worktree path")
	}
	root := filepath.Join(codexHome, "sessions")
	var floor time.Time
	if !since.IsZero() {
		floor = since.Add(-codexSinceSlack)
	}
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return fs.SkipAll
			}
			return nil
		}
		if d.IsDir() {
			// A day folder that ended before since (less the slack) cannot hold a
			// rollout this session wrote. Only a resumed rollout lives in an older
			// folder, and its name carries the ref, so names alone decide.
			if !since.IsZero() {
				if day, ok := codexDayFolder(root, p); ok &&
					day.AddDate(0, 0, 1).Before(since.Add(-codexFolderSlack)) && !folderHoldsRef(p, resumedRefs) {
					return fs.SkipDir
				}
			}
			return nil
		}
		if !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if !floor.IsZero() && fi.ModTime().Before(floor) && !nameCarriesRef(d.Name(), resumedRefs) {
			return nil
		}
		m, ok := readCodexMetaCached(p, fi)
		if !ok || m.isSubagent() || !SamePath(m.CWD, worktree) {
			return nil
		}
		out = append(out, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// WalkDir visits in lexical order and the tree is YYYY/MM/DD/rollout-<time>-<id>,
	// so the result is already oldest first.
	return out, nil
}

func nameCarriesRef(name string, refs []string) bool {
	for _, r := range refs {
		if r != "" && strings.Contains(name, r) {
			return true
		}
	}
	return false
}

// CodexLine is one rollout entry.
type CodexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPayload struct {
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codex_error_info"`
	Content json.RawMessage `json:"content"`
	Item    *codexItem      `json:"item"`
	// Error is a turn end's terminal error, in an error event's own shape, or absent. It is
	// decoded only on a turn end, so another event whose "error" has another shape still reads.
	Error json.RawMessage `json:"error"`
}

type codexItem struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	Command json.RawMessage `json:"command"`
	Server  string          `json:"server"`
	Tool    string          `json:"tool"`
	Query   string          `json:"query"`
	Changes map[string]any  `json:"changes"`
}

type codexContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// codexContentText joins the text blocks of a content list.
func codexContentText(raw json.RawMessage) string {
	var blocks []codexContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text", "Text", "input_text", "output_text":
			if strings.TrimSpace(b.Text) != "" {
				parts = append(parts, b.Text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// codexInjectedPrefixes start user-role response items that Codex or the host
// adds itself. They are used only by the response_item fallback.
var codexInjectedPrefixes = []string{
	"<environment_context>", "<user_instructions>", "<permissions", "# AGENTS.md instructions",
	"<INSTRUCTIONS>", "<turn_aborted>", "<skill>", "<user_shell_command>", "<collaboration_mode>",
}

func codexIsInjected(text string) bool {
	t := strings.TrimSpace(text)
	for _, p := range codexInjectedPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// codexCommandText renders a command that is an argv list or a string. A shell
// wrapper such as ["bash","-lc","cmd"] shows only cmd.
func codexCommandText(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		if len(list) >= 3 && (list[1] == "-lc" || list[1] == "-c") {
			return list[len(list)-1]
		}
		return strings.Join(list, " ")
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// ParseCodexLogs reads Codex rollout files into entries, oldest first.
func ParseCodexLogs(paths []string) ([]ConversationEntry, error) {
	var out []ConversationEntry
	for _, p := range paths {
		if m, ok := readCodexMeta(p); ok && m.isSubagent() {
			continue
		}
		ents, err := parseCodexFile(p, nil)
		if err != nil {
			return nil, codexReadError(err)
		}
		out = append(out, ents...)
	}
	SortEntries(out)
	return out, nil
}

// ErrSidechainSession is what EachCodexEntry returns for a session another Codex thread
// spawned. Its work belongs to the parent session and is not read.
var ErrSidechainSession = errors.New("sessionlog: a subagent session")

// EachCodexEntry reads one Codex rollout file and hands each entry to the sink, oldest first.
// A subagent's rollout gives ErrSidechainSession and no entry. Codex lines carry no id of
// their own, so Sink.IDs fills nothing.
func EachCodexEntry(path string, s Sink) error {
	if m, ok := readCodexMeta(path); ok && m.isSubagent() {
		return ErrSidechainSession
	}
	ents, err := parseCodexFile(path, s.Odd)
	if err != nil {
		return codexReadError(err)
	}
	for _, e := range ents {
		s.entry(e)
	}
	return nil
}

// codexReadError wraps a rollout read error with the text the engine has always reported.
func codexReadError(err error) error {
	return fmt.Errorf("adapters: read codex session log: %w", err)
}

// parseCodexFile reads one rollout. odd, when it is not nil, is called for each line it
// could not read.
func parseCodexFile(path string, odd func()) ([]ConversationEntry, error) {
	bad := func() {
		if odd != nil {
			odd()
		}
	}
	var items, responses []ConversationEntry
	var extras []ConversationEntry // tools, errors and summaries
	model := ""
	// An older Codex writes the error event and then the turn end with the same error. The
	// turn end's error is skipped when it repeats the last error with no message since.
	lastErr, msgSince := "", false
	addErr := func(e ConversationEntry) {
		extras = append(extras, e)
		lastErr, msgSince = e.Text, false
	}
	err := readJSONL(path, func(line []byte) {
		var l CodexLine
		if json.Unmarshal(line, &l) != nil {
			bad()
			return
		}
		var p codexPayload
		if json.Unmarshal(l.Payload, &p) != nil {
			if len(l.Payload) > 0 {
				bad()
			}
			return
		}
		at := ParseLogTime(l.Timestamp)
		switch l.Type {
		case "turn_context":
			if p.Model != "" {
				model = p.Model
			}
		case "compacted":
			// The compaction summary, when the CLI stored one. An empty message
			// means the history was replaced without a summary text.
			if t := strings.TrimSpace(p.Message); t != "" {
				extras = append(extras, ConversationEntry{Role: ConversationAssistant, Agent: agentid.Codex, Model: model, Text: t, At: at, Kind: ConversationSummary})
			}
		case "event_msg":
			switch p.Type {
			case "error":
				addErr(codexErrorEntry(p, at))
			case "task_complete", "turn_complete", "turn_aborted":
				// The turn end events, turn_complete being task_complete's alias. A current
				// Codex writes no error event to the session file: it keeps the error that
				// ended the turn on its turn end event instead.
				// The error has an error event's own shape, so it decodes as a payload.
				var te codexPayload
				if json.Unmarshal(p.Error, &te) != nil || strings.TrimSpace(te.Message) == "" {
					return
				}
				e := codexErrorEntry(te, at)
				if e.Text != lastErr || msgSince {
					addErr(e)
				}
			case "item_completed":
				if p.Item == nil {
					return
				}
				it := p.Item
				switch it.Type {
				case "UserMessage":
					if t := codexContentText(it.Content); t != "" {
						items = append(items, ConversationEntry{Role: ConversationUser, Agent: agentid.Codex, Text: t, At: at, Kind: ConversationUser})
						msgSince = true
					}
				case "AgentMessage":
					if t := codexContentText(it.Content); t != "" {
						items = append(items, ConversationEntry{Role: ConversationAssistant, Agent: agentid.Codex, Model: model, Text: t, At: at, Kind: ConversationAssistant})
						msgSince = true
					}
				case "CommandExecution":
					extras = append(extras, codexToolEntry(model, at, "shell", codexCommandText(it.Command)))
				case "McpToolCall":
					extras = append(extras, codexToolEntry(model, at, "mcp:"+it.Server+"."+it.Tool, ""))
				case "FileChange":
					extras = append(extras, codexToolEntry(model, at, "edit", codexChangeTarget(it.Changes)))
				case "WebSearch":
					extras = append(extras, codexToolEntry(model, at, "web_search", it.Query))
				}
				// Reasoning, ImageView, ContextCompaction, Extension, CollabAgentToolCall
				// and every other item type are dropped.
			}
		case "response_item":
			if p.Type != "message" {
				return
			}
			t := codexContentText(p.Content)
			if t == "" {
				return
			}
			switch p.Role {
			case "user":
				if !codexIsInjected(t) {
					responses = append(responses, ConversationEntry{Role: ConversationUser, Agent: agentid.Codex, Text: t, At: at, Kind: ConversationUser})
					msgSince = true
				}
			case "assistant":
				responses = append(responses, ConversationEntry{Role: ConversationAssistant, Agent: agentid.Codex, Model: model, Text: t, At: at, Kind: ConversationAssistant})
				msgSince = true
			}
			// developer messages hold Codex's own instructions and are dropped.
		}
	}, odd)
	if err != nil {
		return nil, err
	}
	// Codex records each message twice: as an item and as a response item. Use the
	// items. A rollout with no message items falls back to the response items.
	msgs := items
	if len(msgs) == 0 {
		msgs = responses
	}
	out := append(msgs, extras...)
	SortEntries(out)
	return out, nil
}

func codexToolEntry(model string, at time.Time, name, target string) ConversationEntry {
	return ConversationEntry{
		Role: ConversationAssistant, Agent: agentid.Codex, Model: model, At: at, Kind: ConversationAssistant,
		Text: ToolLine(name, target),
	}
}

// codexChangeTarget names the first changed path and how many more there are.
func codexChangeTarget(changes map[string]any) string {
	if len(changes) == 0 {
		return ""
	}
	paths := make([]string, 0, len(changes))
	for p := range changes {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if len(paths) == 1 {
		return paths[0]
	}
	return fmt.Sprintf("%s (+%d more)", paths[0], len(paths)-1)
}

// codexErrorEntry builds the entry for an error event: its message and its error
// class, which is a plain string or a one-key object.
func codexErrorEntry(p codexPayload, at time.Time) ConversationEntry {
	text := strings.TrimSpace(p.Message)
	var class string
	if json.Unmarshal(p.Info, &class) != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal(p.Info, &obj) == nil {
			keys := make([]string, 0, len(obj))
			for k := range obj {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if len(keys) > 0 {
				class = keys[0]
			}
		}
	}
	if class != "" {
		text = strings.TrimSpace(text + " (error " + class + ")")
	}
	return ErrorEntry(agentid.Codex, at, text)
}
