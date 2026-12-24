package sessionlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// The Gemini CLI has recorded chats in two layouts, and both are read.
//
// 0.21.x (read at source, @google/gemini-cli-core 0.21.2 chatRecordingService):
// one JSON file, ~/.gemini/tmp/<sha256 of the project root>/chats/session-<time>-<id8>.json,
// holding {sessionId, projectHash, startTime, lastUpdated, messages[]}, rewritten
// whole on every message.
//
// 0.65.x (read at source, bundled chatRecordingService and Storage): the project
// directory is a slug, ~/.gemini/tmp/<slug>/chats/, and a new chat is a JSON Lines
// file, session-<time>-<id8>.jsonl, that is only appended to. The slug is the
// lowercased base name of the project root with each run of other characters
// turned into one dash ("-N" is added on a clash). ~/.gemini/projects.json maps the
// resolved root to the slug and tmp/<slug>/.project_root holds the root. The first
// start in a home copies (does not move) an old hash directory into the slug
// directory. Resuming an old .json chat writes session-...jsonl next to it with the
// whole history rewritten, so the .json stays as a stale copy. Line kinds:
//
//	{sessionId, projectHash, startTime, ...}  chat metadata, first line
//	{id, timestamp, type, content, ...}       a message; a repeated id replaces it in place
//	{"$set": {...}}                           metadata update; $set.messages replaces all messages
//	{"$patch": {id, content, toolCalls}}      edit one message (also {updates, removeIds, orderIds})
//	{"$rewindTo": "<id>"}                     drop that message and every one after it
//
// A message is {id, timestamp, type, content}: types user and gemini carry the
// conversation (gemini adds model, thoughts, tokens and toolCalls; user may add
// displayContent, the text as typed); info, warning and error are UI notices. A
// message content is a string or a list of parts.

// MaxGeminiChatBytes bounds one chat file read into memory. A variable so a test can lower it.
var MaxGeminiChatBytes int64 = 64 << 20

// maxGeminiHeadBytes bounds the start of a chat file read for its session id.
const maxGeminiHeadBytes = 64 << 10

// maxGeminiRegistryBytes bounds a projects.json or .project_root read.
const maxGeminiRegistryBytes = 1 << 20

// maxGeminiSlugProbe is how many "-N" suffixes are tried after the base slug.
const maxGeminiSlugProbe = 100

// MaxGeminiReplayRecords bounds the message slots one chat replay may hold, and
// MaxGeminiReplayWork bounds the steps its reorders may take, so a chat file the
// agent wrote cannot make the replay quadratic. Variables so a test can lower them.
var (
	MaxGeminiReplayRecords = 500_000
	MaxGeminiReplayWork    = 200_000_000
)

// GeminiProjectHash is the sha256 project directory name the 0.21.x CLI uses for a root.
func GeminiProjectHash(projectRoot string) string {
	sum := sha256.Sum256([]byte(projectRoot))
	return hex.EncodeToString(sum[:])
}

// geminiSlugRE is the shape of a project directory name the CLI creates. A name
// read from projects.json is used only when it has this shape, so a registry the
// agent edited cannot point the reader out of tmp/.
var geminiSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

var geminiNonAlnumRE = regexp.MustCompile(`[^a-z0-9]+`)

// GeminiSlug is the CLI's slugify of a project root's base name.
func GeminiSlug(projectRoot string) string {
	base := strings.ToLower(filepath.Base(filepath.Clean(projectRoot)))
	slug := strings.Trim(geminiNonAlnumRE.ReplaceAllString(base, "-"), "-")
	if slug == "" {
		return "project"
	}
	return slug
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// geminiMarkerAllows reports whether tmp/<slug> may hold the worktree's chats: its
// .project_root marker names the worktree, or there is no marker (the CLI accepts
// that too). A marker that names another project refuses the directory.
func geminiMarkerAllows(tmp, slug, worktree string) bool {
	b, err := readBoundedFile(filepath.Join(tmp, slug, ".project_root"), maxGeminiRegistryBytes)
	if err != nil {
		return os.IsNotExist(err)
	}
	return SamePath(strings.TrimSpace(string(b)), worktree)
}

// geminiProjectDirs returns the tmp/ subdirectories that hold chats for the
// worktree: the old sha256 directory of 0.21.x, the slug the registry names, and a
// slug whose marker names the worktree. Only directories that exist are returned.
func geminiProjectDirs(geminiDir, worktree string) []string {
	tmp := filepath.Join(geminiDir, "tmp")
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		if st, err := os.Stat(filepath.Join(tmp, name)); err == nil && st.IsDir() {
			out = append(out, filepath.Join(tmp, name))
		}
	}
	for _, v := range PathVariants(worktree) {
		add(GeminiProjectHash(v))
	}
	var registry struct {
		Projects map[string]string `json:"projects"`
	}
	if b, err := readBoundedFile(filepath.Join(geminiDir, "projects.json"), maxGeminiRegistryBytes); err == nil && json.Unmarshal(b, &registry) == nil {
		var slugs []string
		for root, slug := range registry.Projects {
			if geminiSlugRE.MatchString(slug) && SamePath(root, worktree) && geminiMarkerAllows(tmp, slug, worktree) {
				slugs = append(slugs, slug)
			}
		}
		sort.Strings(slugs)
		for _, slug := range slugs {
			add(slug)
		}
	}
	// The CLI names the directory after the resolved root, so a symlinked
	// worktree is tried under both spellings.
	for _, v := range PathVariants(worktree) {
		base := GeminiSlug(v)
		for i := 0; i <= maxGeminiSlugProbe; i++ {
			slug := base
			if i > 0 {
				slug = fmt.Sprintf("%s-%d", base, i)
			}
			if b, err := readBoundedFile(filepath.Join(tmp, slug, ".project_root"), maxGeminiRegistryBytes); err == nil && SamePath(strings.TrimSpace(string(b)), worktree) {
				add(slug)
			}
		}
	}
	return out
}

// LocateGeminiLogs returns every chat file Gemini wrote for the worktree under
// geminiDir, oldest first: .json (0.21.x) and .jsonl (0.65.x) files in the
// worktree's slug and legacy hash project directories. A chat that shows up more
// than once (a copy in both directories, or a .json beside the .jsonl a resume
// made from it) is returned once, as the .jsonl or else the most recent file. A
// worktree with no chat yields an empty list.
func LocateGeminiLogs(geminiDir, worktree string) ([]string, error) {
	if strings.TrimSpace(worktree) == "" {
		return nil, fmt.Errorf("adapters: gemini log locator needs a worktree path")
	}
	best := map[string]string{}
	for _, dir := range geminiProjectDirs(geminiDir, worktree) {
		for _, ext := range []string{".json", ".jsonl"} {
			files, err := filepath.Glob(filepath.Join(dir, "chats", "session-*"+ext))
			if err != nil {
				continue
			}
			for _, f := range files {
				stem := strings.TrimSuffix(filepath.Base(f), ext)
				if cur, ok := best[stem]; !ok || geminiPreferred(f, cur) {
					best[stem] = f
				}
			}
		}
	}
	out := make([]string, 0, len(best))
	for _, f := range best {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		a, errA := os.Stat(out[i])
		b, errB := os.Stat(out[j])
		if errA != nil || errB != nil || a.ModTime().Equal(b.ModTime()) {
			return out[i] < out[j]
		}
		return a.ModTime().Before(b.ModTime())
	})
	return out, nil
}

// geminiPreferred reports whether chat file a replaces b as the copy of one chat.
func geminiPreferred(a, b string) bool {
	aj, bj := strings.HasSuffix(a, ".jsonl"), strings.HasSuffix(b, ".jsonl")
	if aj != bj {
		return aj
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return errA == nil
	}
	if sa.ModTime().Equal(sb.ModTime()) {
		return a < b
	}
	return sa.ModTime().After(sb.ModTime())
}

// GeminiSessionID reads the sessionId a chat file records. A .json chat writes it
// as the first key and a .jsonl chat on its first line (a later metadata line or
// $set can repeat it), so only the start of the file is read. A file name that is
// not a chat file yields "".
func GeminiSessionID(path string) string {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "session-") {
		return ""
	}
	switch {
	case strings.HasSuffix(base, ".jsonl"):
		return geminiJSONLSessionID(path)
	case strings.HasSuffix(base, ".json"):
		return geminiJSONSessionID(path)
	}
	return ""
}

func geminiJSONSessionID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// The agent can write this file and the engine reads it unconfined, so the
	// read is bounded; sessionId is the first key.
	dec := json.NewDecoder(io.LimitReader(f, maxGeminiHeadBytes))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return ""
	}
	for i := 0; i < 4 && dec.More(); i++ {
		kt, err := dec.Token()
		if err != nil {
			return ""
		}
		key, _ := kt.(string)
		if key == "sessionId" {
			var id string
			if dec.Decode(&id) != nil {
				return ""
			}
			return id
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return ""
		}
	}
	return ""
}

func geminiJSONLSessionID(path string) string {
	head, err := readBoundedFile(path, maxGeminiHeadBytes)
	if err != nil {
		return ""
	}
	// A head cut at the bound ends in a partial line, which does not parse.
	for i := 0; i < 4 && len(head) > 0; i++ {
		var line []byte
		if nl := bytes.IndexByte(head, '\n'); nl >= 0 {
			line, head = head[:nl], head[nl+1:]
		} else {
			line, head = head, nil
		}
		var rec struct {
			SessionID string `json:"sessionId"`
			Set       *struct {
				SessionID string `json:"sessionId"`
			} `json:"$set"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.SessionID != "" {
			return rec.SessionID
		}
		if rec.Set != nil && rec.Set.SessionID != "" {
			return rec.Set.SessionID
		}
	}
	return ""
}

type geminiToolCall struct {
	Name      string          `json:"name"`
	Args      json.RawMessage `json:"args"`
	Timestamp string          `json:"timestamp"`
}

type geminiMsg struct {
	ID             string           `json:"id"`
	Timestamp      string           `json:"timestamp"`
	Type           string           `json:"type"`
	Content        json.RawMessage  `json:"content"`
	DisplayContent json.RawMessage  `json:"displayContent"`
	Model          string           `json:"model"`
	ToolCalls      []geminiToolCall `json:"toolCalls"`
}

// geminiChat is the 0.21.x single-file shape.
type geminiChat struct {
	SessionID string      `json:"sessionId"`
	Messages  []geminiMsg `json:"messages"`
}

// geminiLine is one 0.65.x JSON Lines record. The CLI tells the kinds apart in
// this order: $rewindTo, $patch, a message (a string id), $set, chat metadata.
type geminiLine struct {
	geminiMsg
	Rewind      *string      `json:"$rewindTo"`
	Patch       *geminiPatch `json:"$patch"`
	Set         *geminiSet   `json:"$set"`
	SessionID   string       `json:"sessionId"`
	ProjectHash string       `json:"projectHash"`
	Messages    []geminiMsg  `json:"messages"`
}

type geminiPatch struct {
	ID        string            `json:"id"`
	Content   json.RawMessage   `json:"content"`
	Updates   []json.RawMessage `json:"updates"`
	RemoveIDs []json.RawMessage `json:"removeIds"`
	OrderIDs  []json.RawMessage `json:"orderIds"`
}

type geminiSet struct {
	Messages []geminiMsg
	// rawMessages is the messages value as written; a $set replaces the messages
	// only when it holds a list.
	rawMessages json.RawMessage
}

func (s *geminiSet) UnmarshalJSON(b []byte) error {
	var aux struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	s.rawMessages = aux.Messages
	if len(aux.Messages) > 0 && aux.Messages[0] == '[' {
		return json.Unmarshal(aux.Messages, &s.Messages)
	}
	return nil
}

func (s *geminiSet) replacesMessages() bool {
	return len(s.rawMessages) > 0 && s.rawMessages[0] == '['
}

type geminiSlot struct {
	msg *geminiMsg
	idx int
}

// geminiReplay rebuilds a conversation from JSON Lines records the way the CLI's
// loader does. order only grows (a removed message leaves a stale entry that no
// slot points at), so a rewind pops the tail and every other step is constant time.
type geminiReplay struct {
	order []string
	live  map[string]*geminiSlot
	work  int
	err   error
}

func newGeminiReplay() *geminiReplay {
	return &geminiReplay{live: map[string]*geminiSlot{}}
}

func (r *geminiReplay) clear() {
	r.order = r.order[:0]
	r.live = map[string]*geminiSlot{}
}

func (r *geminiReplay) set(m geminiMsg) {
	if m.ID == "" {
		return
	}
	if s, ok := r.live[m.ID]; ok {
		s.msg = &m
		return
	}
	if len(r.order) >= MaxGeminiReplayRecords {
		r.err = fmt.Errorf("adapters: gemini chat holds more than %d records", MaxGeminiReplayRecords)
		return
	}
	r.order = append(r.order, m.ID)
	r.live[m.ID] = &geminiSlot{msg: &m, idx: len(r.order) - 1}
}

func (r *geminiReplay) rewind(id string) {
	s, ok := r.live[id]
	if !ok {
		r.clear()
		return
	}
	for len(r.order) > s.idx {
		last := len(r.order) - 1
		if sl, ok := r.live[r.order[last]]; ok && sl.idx == last {
			delete(r.live, r.order[last])
		}
		r.order = r.order[:last]
	}
}

func (r *geminiReplay) reorder(ids []string) {
	r.work += len(r.order) + len(ids)
	if r.work > MaxGeminiReplayWork {
		r.err = fmt.Errorf("adapters: gemini chat reorders more than the %d step bound", MaxGeminiReplayWork)
		return
	}
	named := map[string]bool{}
	var ordered []string
	for _, id := range ids {
		if _, ok := r.live[id]; ok && !named[id] {
			named[id] = true
			ordered = append(ordered, id)
		}
	}
	next := make([]string, 0, len(r.order))
	for i, id := range r.order {
		if sl, ok := r.live[id]; ok && sl.idx == i && !named[id] {
			next = append(next, id)
		}
	}
	next = append(next, ordered...)
	r.order = next
	for i, id := range r.order {
		r.live[id].idx = i
	}
}

func (r *geminiReplay) patch(id string, content json.RawMessage) {
	if s, ok := r.live[id]; ok && content != nil {
		s.msg.Content = content
	}
}

func (r *geminiReplay) apply(l geminiLine) {
	switch {
	case l.Rewind != nil:
		r.rewind(*l.Rewind)
	case l.Patch != nil:
		p := l.Patch
		if p.ID != "" {
			r.patch(p.ID, p.Content)
		}
		for _, raw := range p.Updates {
			var u struct {
				ID      string          `json:"id"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(raw, &u) == nil && u.ID != "" {
				r.patch(u.ID, u.Content)
			}
		}
		for _, raw := range p.RemoveIDs {
			var id string
			if json.Unmarshal(raw, &id) == nil {
				delete(r.live, id)
			}
		}
		if p.OrderIDs != nil {
			var ids []string
			for _, raw := range p.OrderIDs {
				var id string
				if json.Unmarshal(raw, &id) == nil {
					ids = append(ids, id)
				}
			}
			r.reorder(ids)
		}
	case l.ID != "":
		r.set(l.geminiMsg)
	case l.Set != nil:
		if l.Set.replacesMessages() {
			r.clear()
			for _, m := range l.Set.Messages {
				r.set(m)
			}
		}
	case l.SessionID != "" && l.ProjectHash != "":
		for _, m := range l.Messages {
			r.set(m)
		}
	}
}

func (r *geminiReplay) messages() []geminiMsg {
	out := make([]geminiMsg, 0, len(r.live))
	for i, id := range r.order {
		if s, ok := r.live[id]; ok && s.idx == i {
			out = append(out, *s.msg)
		}
	}
	return out
}

// parseGeminiChatLines replays a 0.65.x chat. A line that is not JSON (a torn last
// line, or a partial append) is skipped, as the CLI's loader skips it.
func parseGeminiChatLines(b []byte, odd func()) ([]geminiMsg, error) {
	r := newGeminiReplay()
	for len(b) > 0 && r.err == nil {
		var line []byte
		if nl := bytes.IndexByte(b, '\n'); nl >= 0 {
			line, b = b[:nl], b[nl+1:]
		} else {
			line, b = b, nil
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var l geminiLine
		if json.Unmarshal(line, &l) != nil {
			if odd != nil {
				odd()
			}
			continue
		}
		r.apply(l)
	}
	if r.err != nil {
		return nil, r.err
	}
	return r.messages(), nil
}

// geminiContentText reduces a message content to its text. Content is a string or
// a list of parts; only typed text is kept, and inline data and function parts
// are dropped.
func geminiContentText(raw json.RawMessage) string {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return strings.TrimSpace(s)
	case '[':
		var parts []json.RawMessage
		if json.Unmarshal(raw, &parts) != nil {
			return ""
		}
		var texts []string
		for _, p := range parts {
			if t := geminiContentText(p); t != "" {
				texts = append(texts, t)
			}
		}
		return strings.Join(texts, "\n")
	case '{':
		var o struct {
			Text    string `json:"text"`
			Thought bool   `json:"thought"`
		}
		if json.Unmarshal(raw, &o) != nil || o.Thought {
			return ""
		}
		return strings.TrimSpace(o.Text)
	}
	return ""
}

// geminiUserText is the text a user message shows: displayContent, the prompt as
// typed, when the CLI kept one apart from the content it sent to the model, else
// the content. The CLI's own context notes are not the user's words.
func geminiUserText(m geminiMsg) string {
	t := geminiContentText(m.DisplayContent)
	if t == "" {
		t = geminiContentText(m.Content)
	}
	if strings.HasPrefix(t, "<session_context>") || strings.HasPrefix(t, "<hook_context>") {
		return ""
	}
	return t
}

// geminiToolTarget picks the short target of a tool call from its arguments:
// absolute_path (read_file), file_path (write_file, replace), dir_path
// (list_directory), command (run_shell_command), pattern (glob, search_file_content),
// path, url, query or prompt (web_fetch, google_web_search).
func geminiToolTarget(args json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	for _, k := range []string{"absolute_path", "file_path", "dir_path", "path", "command", "pattern", "url", "query", "prompt"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// readGeminiChat opens the file once and reads at most the cap plus one byte, so a
// file that grows while it is read cannot get past the bound. A file over the cap
// is an error, which the engine reports as an unreadable log.
func readGeminiChat(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("adapters: read gemini chat: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxGeminiChatBytes+1))
	if err != nil {
		return nil, fmt.Errorf("adapters: read gemini chat: %w", err)
	}
	if int64(len(b)) > MaxGeminiChatBytes {
		return nil, fmt.Errorf("adapters: gemini chat is larger than %d bytes", MaxGeminiChatBytes)
	}
	return b, nil
}

// ParseGeminiLogs reads Gemini CLI chat files, in either layout, into entries, oldest first.
func ParseGeminiLogs(paths []string) ([]ConversationEntry, error) {
	var out []ConversationEntry
	sink := Sink{Entry: func(e ConversationEntry) { out = append(out, e) }}
	for _, p := range paths {
		if err := EachGeminiEntry(p, sink); err != nil {
			return nil, err
		}
	}
	SortEntries(out)
	return out, nil
}

// EachGeminiEntry reads one Gemini CLI chat file, in either layout, and hands each entry to
// the sink in file order. A 0.21.x file that is not JSON (a read that landed mid-write) gives
// no entry and one odd line.
func EachGeminiEntry(p string, s Sink) error {
	b, err := readGeminiChat(p)
	if err != nil {
		return err
	}
	var msgs []geminiMsg
	if strings.HasSuffix(p, ".jsonl") {
		if msgs, err = parseGeminiChatLines(b, s.Odd); err != nil {
			return err
		}
	} else {
		var chat geminiChat
		if json.Unmarshal(b, &chat) != nil {
			// A 0.21.x CLI rewrites the file in place, so a read can land mid-write.
			s.odd()
			return nil
		}
		msgs = chat.Messages
	}
	for _, m := range msgs {
		at := ParseLogTime(m.Timestamp)
		id := ""
		if s.IDs {
			id = m.ID
		}
		switch m.Type {
		case "user":
			if t := geminiUserText(m); t != "" {
				s.entry(ConversationEntry{Role: ConversationUser, Agent: agentid.Gemini, Text: t, At: at, Kind: ConversationUser, ID: id})
			}
		case "gemini":
			if t := geminiContentText(m.Content); t != "" {
				s.entry(ConversationEntry{Role: ConversationAssistant, Agent: agentid.Gemini, Model: m.Model, Text: t, At: at, Kind: ConversationAssistant, ID: id})
			}
			for _, tc := range m.ToolCalls {
				tat := ParseLogTime(tc.Timestamp)
				if tat.IsZero() {
					tat = at
				}
				s.entry(ConversationEntry{
					Role: ConversationAssistant, Agent: agentid.Gemini, Model: m.Model, At: tat, Kind: ConversationAssistant,
					Text: ToolLine(tc.Name, geminiToolTarget(tc.Args)), ID: id,
				})
			}
		case "error":
			if t := geminiContentText(m.Content); t != "" {
				e := ErrorEntry(agentid.Gemini, at, t)
				e.ID = id
				s.entry(e)
			}
		}
		// info and warning are UI notices, and thoughts and tokens are dropped.
	}
	return nil
}
