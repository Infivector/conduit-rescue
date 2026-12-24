package sessionlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// Claude Code keeps one JSONL transcript per session under
// <config dir>/projects/<encoded cwd>/<session id>.jsonl, where the encoded cwd is
// the path with every character outside [A-Za-z0-9] turned into a dash (checked
// against every project directory on one real machine). A path longer than
// 200 characters is cut at 200 and gets a hash suffix, so a prefix match covers it.

const ClaudeProjectNameCap = 200

// ClaudeProjectDirName encodes a worktree path the way Claude Code names its
// project directory.
func ClaudeProjectDirName(p string) string {
	var b strings.Builder
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// LocateClaudeLogs returns every session transcript Claude Code wrote for the
// worktree under configDir, oldest first. A worktree with no transcript yields an
// empty list and no error. The engine uses it directly for an agent account whose
// config directory differs from the process environment.
func LocateClaudeLogs(configDir, worktree string) ([]string, error) {
	if strings.TrimSpace(worktree) == "" {
		return nil, fmt.Errorf("adapters: claude-code log locator needs a worktree path")
	}
	root := filepath.Join(configDir, "projects")
	seen := map[string]bool{}
	var out []string
	for _, v := range PathVariants(worktree) {
		name := ClaudeProjectDirName(v)
		var dirs []string
		if len(name) <= ClaudeProjectNameCap {
			dirs = []string{filepath.Join(root, name)}
		} else {
			matches, _ := filepath.Glob(filepath.Join(root, name[:ClaudeProjectNameCap]+"*"))
			dirs = matches
		}
		for _, d := range dirs {
			files, err := filepath.Glob(filepath.Join(d, "*.jsonl"))
			if err != nil {
				continue
			}
			for _, f := range files {
				if !seen[f] {
					seen[f] = true
					out = append(out, f)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, errA := os.Stat(out[i])
		b, errB := os.Stat(out[j])
		if errA != nil || errB != nil {
			return out[i] < out[j]
		}
		if a.ModTime().Equal(b.ModTime()) {
			return out[i] < out[j]
		}
		return a.ModTime().Before(b.ModTime())
	})
	return out, nil
}

// claudeLogLine is the part of one transcript entry the parser reads. Everything
// else is ignored: the parser works from an allowlist of entry shapes.
type claudeLogLine struct {
	Type              string          `json:"type"`
	UUID              string          `json:"uuid"`
	IsSidechain       bool            `json:"isSidechain"`
	IsMeta            bool            `json:"isMeta"`
	IsCompactSummary  bool            `json:"isCompactSummary"`
	IsAPIErrorMessage bool            `json:"isApiErrorMessage"`
	Error             json.RawMessage `json:"error"`
	APIErrorStatus    json.RawMessage `json:"apiErrorStatus"`
	// APIError and APIErrorParams name the limit that stopped a flagged line, when it was
	// one. They are raw so a shape change never drops the line.
	APIError       json.RawMessage `json:"apiError"`
	APIErrorParams json.RawMessage `json:"apiErrorParams"`
	Timestamp      string          `json:"timestamp"`
	Message        struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// claudeBlock is one content block of a message.
type claudeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

var (
	claudeSystemReminderRe = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
	claudeLocalCommandRe   = regexp.MustCompile(`(?s)<(local-command-caveat|local-command-stdout|local-command-stderr)>.*?</(local-command-caveat|local-command-stdout|local-command-stderr)>`)
	claudeCommandNameRe    = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>`)
	claudeCommandArgsRe    = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	claudeCommandMsgRe     = regexp.MustCompile(`(?s)<command-message>.*?</command-message>`)
	// A "!cmd" line the user ran shows as <bash-input>; its output arrives as a
	// separate entry in <bash-stdout> and <bash-stderr>, and a "#" note as
	// <user-memory-input>. The output and note bodies are dropped, the command kept.
	claudeBashInputRe    = regexp.MustCompile(`(?s)<bash-input>(.*?)</bash-input>`)
	claudeBashOutputRe   = regexp.MustCompile(`(?s)<(bash-stdout|bash-stderr|user-memory-input)(?:\s[^>]*)?>.*?</(bash-stdout|bash-stderr|user-memory-input)>`)
	claudeStrayBashTagRe = regexp.MustCompile(`</?(bash-input|bash-stdout|bash-stderr|user-memory-input)(?:\s[^>]*)?>`)
)

// ClaudeUserText reduces a user message to the text the person typed: injected
// reminders and local command output are removed, and a slash command is shown as
// the command and its arguments.
func ClaudeUserText(raw string) string {
	s := claudeSystemReminderRe.ReplaceAllString(raw, "")
	s = claudeLocalCommandRe.ReplaceAllString(s, "")
	if m := claudeCommandNameRe.FindStringSubmatch(s); m != nil {
		cmd := strings.TrimSpace(m[1])
		if a := claudeCommandArgsRe.FindStringSubmatch(s); a != nil && strings.TrimSpace(a[1]) != "" {
			cmd += " " + strings.TrimSpace(a[1])
		}
		return cmd
	}
	s = claudeCommandMsgRe.ReplaceAllString(s, "")
	var bash []string
	s = claudeBashInputRe.ReplaceAllStringFunc(s, func(m string) string {
		if c := strings.TrimSpace(claudeBashInputRe.FindStringSubmatch(m)[1]); c != "" {
			bash = append(bash, "! "+c)
		}
		return ""
	})
	s = claudeBashOutputRe.ReplaceAllString(s, "")
	// An unclosed or lone tag never reaches the record.
	s = claudeStrayBashTagRe.ReplaceAllString(s, "")
	if rest := strings.TrimSpace(s); rest != "" {
		bash = append(bash, rest)
	}
	return strings.Join(bash, "\n")
}

// claudeBlocks decodes a message content that is either a string or a block list.
func claudeBlocks(raw json.RawMessage) (text string, blocks []claudeBlock, isString bool) {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return "", nil, false
	}
	if raw[0] == '"' {
		_ = json.Unmarshal(raw, &text)
		return text, nil, true
	}
	_ = json.Unmarshal(raw, &blocks)
	return "", blocks, false
}

// claudeToolTarget picks the short target of a tool call from its input.
func claudeToolTarget(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"file_path", "path", "notebook_path", "command", "pattern", "url", "query", "description", "prompt"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ParseClaudeLogs reads Claude Code transcripts into entries, oldest first. row is Claude
// Code's limit wording, read for the limit facts of a flagged line.
func ParseClaudeLogs(row LimitRow, paths []string) ([]ConversationEntry, error) {
	var out []ConversationEntry
	seen := map[string]bool{}
	sink := Sink{Entry: func(e ConversationEntry) { out = append(out, e) }}
	for _, p := range paths {
		if err := EachClaudeEntry(row, p, seen, sink); err != nil {
			return nil, err
		}
	}
	SortEntries(out)
	return out, nil
}

// EachClaudeEntry reads one Claude Code transcript and hands each entry to the sink in log
// order. seen holds the uuids already read, across the files of one call of ParseClaudeLogs:
// a resumed session can repeat earlier entries, and the same entry can appear in two files,
// so each uuid counts once. A nil seen starts empty.
func EachClaudeEntry(row LimitRow, path string, seen map[string]bool, s Sink) error {
	if seen == nil {
		seen = map[string]bool{}
	}
	err := readJSONL(path, func(line []byte) {
		if s.Skim && claudeLineInert(line) {
			return
		}
		var l claudeLogLine
		if json.Unmarshal(line, &l) != nil {
			s.odd()
			return
		}
		if l.UUID != "" && seen[l.UUID] {
			return
		}
		ents := claudeEntries(l, row)
		if len(ents) > 0 && l.UUID != "" {
			seen[l.UUID] = true
		}
		for _, e := range ents {
			if s.IDs {
				e.ID = l.UUID
			}
			s.entry(e)
		}
	}, s.Odd)
	if err != nil {
		return fmt.Errorf("adapters: read claude-code session log: %w", err)
	}
	return nil
}

// claudeEntries applies the entry allowlist to one transcript line.
func claudeEntries(l claudeLogLine, row LimitRow) []ConversationEntry {
	if l.IsSidechain {
		return nil
	}
	at := ParseLogTime(l.Timestamp)
	switch l.Type {
	case "user":
		if l.IsMeta {
			return nil
		}
		str, blocks, isString := claudeBlocks(l.Message.Content)
		var texts []string
		if isString {
			texts = append(texts, str)
		}
		for _, b := range blocks {
			// tool_result, image and every other block type carry bodies or
			// binary data and are dropped; only typed text is kept.
			if b.Type == "text" {
				texts = append(texts, b.Text)
			}
		}
		text := ClaudeUserText(strings.Join(texts, "\n"))
		if text == "" {
			return nil
		}
		if l.IsCompactSummary {
			return []ConversationEntry{{Role: ConversationAssistant, Agent: agentid.ClaudeCode, Text: text, At: at, Kind: ConversationSummary}}
		}
		return []ConversationEntry{{Role: ConversationUser, Agent: agentid.ClaudeCode, Text: text, At: at, Kind: ConversationUser}}
	case "assistant":
		if l.IsAPIErrorMessage {
			return []ConversationEntry{claudeErrorEntry(l, at, row)}
		}
		model := l.Message.Model
		if model == "<synthetic>" {
			return nil
		}
		_, blocks, _ := claudeBlocks(l.Message.Content)
		var out []ConversationEntry
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if t := strings.TrimSpace(b.Text); t != "" {
					out = append(out, ConversationEntry{Role: ConversationAssistant, Agent: agentid.ClaudeCode, Model: model, Text: t, At: at, Kind: ConversationAssistant})
				}
			case "tool_use", "server_tool_use", "mcp_tool_use":
				out = append(out, ConversationEntry{
					Role: ConversationAssistant, Agent: agentid.ClaudeCode, Model: model, At: at, Kind: ConversationAssistant,
					Text: ToolLine(b.Name, claudeToolTarget(b.Input)),
				})
			}
			// thinking, redacted_thinking and every other block type are dropped.
		}
		return out
	}
	// api-request*, attachment, queue-operation, cost-state, last-prompt,
	// file-history-*, ai-title, system and every unknown type are dropped.
	return nil
}

// claudeErrorEntry builds the error entry for an assistant line the CLI flagged
// as an API error. The error code and HTTP status are appended so the quota
// classifier sees what the CLI recorded.
func claudeErrorEntry(l claudeLogLine, at time.Time, row LimitRow) ConversationEntry {
	_, blocks, _ := claudeBlocks(l.Message.Content)
	var text []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			text = append(text, strings.TrimSpace(b.Text))
		}
	}
	msg := strings.Join(text, " ")
	var code string
	_ = json.Unmarshal(l.Error, &code)
	var status int
	_ = json.Unmarshal(l.APIErrorStatus, &status)
	var meta []string
	if code != "" {
		meta = append(meta, "error "+code)
	}
	if status > 0 {
		meta = append(meta, fmt.Sprintf("status %d", status))
	}
	if len(meta) > 0 {
		msg = strings.TrimSpace(msg + " (" + strings.Join(meta, ", ") + ")")
	}
	e := ErrorEntry(agentid.ClaudeCode, at, msg)
	e.Limit = claudeEntryLimit(l, row)
	return e
}

// claudeRateLimitInfo is the limit a flagged line states in apiErrorParams.rate_limit_info.
type claudeRateLimitInfo struct {
	Status        string  `json:"status"`
	ResetsAt      float64 `json:"resetsAt"`
	RateLimitType string  `json:"rateLimitType"`
}

// claudeEntryLimit reads the limit facts of a flagged line. A field that is missing or
// has another shape gives no facts, and the text rules decide.
func claudeEntryLimit(l claudeLogLine, row LimitRow) EntryLimit {
	var code string
	if json.Unmarshal(l.APIError, &code) != nil || code == "" {
		return EntryLimit{}
	}
	var params struct {
		Info *claudeRateLimitInfo `json:"rate_limit_info"`
	}
	if json.Unmarshal(l.APIErrorParams, &params) != nil || params.Info == nil {
		return EntryLimit{}
	}
	return ErrorEntryLimit(row, code, params.Info.Status, int64(params.Info.ResetsAt), params.Info.RateLimitType)
}
