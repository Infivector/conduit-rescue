package sessionlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// claudeGives reports whether the full decode makes an entry from one line.
func claudeGives(row LimitRow, line []byte) bool {
	var l claudeLogLine
	if json.Unmarshal(line, &l) != nil {
		return false
	}
	return len(claudeEntries(l, row)) > 0
}

// skimCases are lines the skim must read right. inert is what the skim says. gives, where
// set, is what the full decode does, to show why a doubt is needed.
var skimCases = []struct {
	name  string
	line  string
	inert bool
	gives *bool
}{
	{"a queue line", `{"type":"queue-operation","operation":"enqueue","timestamp":"2031-01-10T15:00:00Z"}`, true, nil},
	{"a request blob whose string holds a user line", `{"type":"api-request-blob","blob":"{\"type\":\"user\",\"message\":{\"content\":\"hi {[\"}}","timestamp":"2031-01-10T15:00:00Z"}`, true, nil},
	{"a request blob whose object holds a user line", `{"type":"api-request-blob","blob":{"messages":[{"type":"user","message":{"content":"x } ] \" \\"}}]},"uuid":"b1"}`, true, nil},
	{"a spaced queue line", `{ "type" : "queue-operation" , "n" : [ 1 , 2 ] }`, true, nil},
	{"a typed message", `{"type":"user","uuid":"u1","timestamp":"2031-01-10T15:00:00Z","message":{"role":"user","content":"Fix the build"}}`, false, ptr(true)},
	{"a meta message", `{"type":"user","isMeta":true,"timestamp":"2031-01-10T15:00:00Z","message":{"content":"Caveat"}}`, true, nil},
	{"meta as a string is a doubt", `{"type":"user","isMeta":"true","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Caveat"}}`, false, nil},
	{"a tool result", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"output"}]}]}}`, true, nil},
	{"a spaced tool result", `{"type": "user", "timestamp": "2031-01-10T15:00:00Z", "message": {"role": "user", "content": [ {"type": "tool_result", "content": "output"} ]}}`, true, nil},
	{"a tool result beside a text block", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":[{"type":"tool_result","content":"x"},{"type":"text","text":"and also"}]}}`, false, ptr(true)},
	{"a repeated message is merged by the decoder", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"},"message":{"role":"user"}}`, false, ptr(true)},
	{"a repeated message's last content wins", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"},"message":{"content":[{"type":"tool_result"}]}}`, true, ptr(false)},
	{"a repeated message that is null keeps the first", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"},"message":null}`, false, ptr(true)},
	{"a repeated message in other case", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":[{"type":"tool_result"}]},"MESSAGE":{"content":"Fix it"}}`, false, ptr(true)},
	{"the last type wins: user", `{"type":"queue-operation","timestamp":"2031-01-10T15:00:00Z","type":"user","message":{"content":"Fix it"}}`, false, ptr(true)},
	{"the last type wins: queue", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"},"type":"queue-operation"}`, true, nil},
	{"a key in other case", `{"TYPE":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"}}`, false, ptr(true)},
	{"an escaped key is a doubt", `{"typ\u0065":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"}}`, false, ptr(true)},
	{"an escaped value is a doubt", `{"type":"us\u0065r","timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"}}`, false, ptr(true)},
	{"a key outside ASCII is a doubt", `{"type":"user","iſMeta":true,"timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"}}`, false, nil},
	{"a block's last type wins", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":[{"type":"tool_result","type":"text","text":"Fix it"}]}}`, false, ptr(true)},
	{"a block that is not an object is a doubt", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":["Fix it"]}}`, false, nil},
	{"a block with no type is a doubt", `{"type":"user","timestamp":"2031-01-10T15:00:00Z","message":{"content":[{"text":"Fix it"}]}}`, false, nil},
	{"a sidechain line", `{"type":"user","isSidechain":true,"timestamp":"2031-01-10T15:00:00Z","message":{"content":"Fix it"}}`, true, nil},
	{"a reply", `{"type":"assistant","timestamp":"2031-01-10T15:00:00Z","message":{"model":"m","content":[{"type":"text","text":"Done"}]}}`, false, ptr(true)},
	{"a flagged error", `{"type":"assistant","isApiErrorMessage":true,"timestamp":"2031-01-10T15:00:00Z","message":{"model":"<synthetic>","content":[{"type":"text","text":"API Error"}]}}`, false, ptr(true)},
	{"no type at all", `{"uuid":"u1","timestamp":"2031-01-10T15:00:00Z"}`, true, nil},
	{"a type that is not a string is a doubt", `{"type":null,"timestamp":"2031-01-10T15:00:00Z"}`, false, nil},
	{"backslashes before a quote", `{"type":"queue-operation","content":"a\\\\\"b \\\\","more":"\\"}`, true, nil},
	{"text after the object is a doubt", `{"type":"queue-operation"} x`, false, nil},
	{"no message at all is a doubt", `{"type":"user","timestamp":"2031-01-10T15:00:00Z"}`, false, nil},
}

func ptr(b bool) *bool { return &b }

// TestClaudeSkimMirrorsTheParser: each line the skim calls inert gives no entry when decoded
// in full, and each doubt the table names is one where the decoder would give an entry.
func TestClaudeSkimMirrorsTheParser(t *testing.T) {
	row := rowFor(t, agentid.ClaudeCode)
	for _, c := range skimCases {
		t.Run(c.name, func(t *testing.T) {
			got := claudeLineInert([]byte(c.line))
			if got != c.inert {
				t.Fatalf("inert = %v, want %v", got, c.inert)
			}
			gives := claudeGives(row, []byte(c.line))
			if got && gives {
				t.Fatalf("the skim skips a line the decoder makes an entry from")
			}
			if c.gives != nil && gives != *c.gives {
				t.Fatalf("decoder gives = %v, want %v", gives, *c.gives)
			}
		})
	}
}

// FuzzClaudeSkimNeverSkipsAnEntry: no line the skim skips gives an entry when decoded in full.
func FuzzClaudeSkimNeverSkipsAnEntry(f *testing.F) {
	for _, c := range skimCases {
		f.Add([]byte(c.line))
	}
	a, _ := AgentRowByID(agentid.ClaudeCode)
	row := NewLimitRow(*a.LimitText)
	f.Fuzz(func(t *testing.T, line []byte) {
		if claudeLineInert(line) && claudeGives(row, line) {
			t.Fatalf("the skim skips a line that gives an entry: %q", line)
		}
	})
}

// TestSkimDoesNotCountABrokenLineItSkips pins the one loss the skim states: a line that is
// broken deep inside but whose top level reads as inert is skipped, so it is not counted as
// odd. The full decode counts it. Neither makes an entry from it.
func TestSkimDoesNotCountABrokenLineItSkips(t *testing.T) {
	row := rowFor(t, agentid.ClaudeCode)
	line := `{"type":"queue-operation","n":[1,2,]}`
	if !claudeLineInert([]byte(line)) || claudeGives(row, []byte(line)) {
		t.Fatal("the case no longer shows the loss")
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, skim := range []bool{false, true} {
		odd := 0
		if err := EachClaudeEntry(row, path, nil, Sink{Odd: func() { odd++ }, Skim: skim}); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{false: 1, true: 0}[skim]; odd != want {
			t.Fatalf("skim %v: odd = %d, want %d", skim, odd, want)
		}
	}
}

// TestSkimKeepsEveryEntryOfAFile: a file read with the skim gives the entries a read without
// it gives, in order.
func TestSkimKeepsEveryEntryOfAFile(t *testing.T) {
	row := rowFor(t, agentid.ClaudeCode)
	var b []byte
	for _, c := range skimCases {
		b = append(b, c.line+"\n"...)
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(skim bool) []ConversationEntry {
		var out []ConversationEntry
		if err := EachClaudeEntry(row, path, nil, Sink{Entry: func(e ConversationEntry) { out = append(out, e) }, IDs: true, Skim: skim}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	plain, skimmed := read(false), read(true)
	if len(plain) == 0 {
		t.Fatal("the file gives no entries")
	}
	a, _ := json.Marshal(plain)
	c, _ := json.Marshal(skimmed)
	if string(a) != string(c) {
		t.Fatalf("skimmed entries differ:\nplain %s\nskim  %s", a, c)
	}
}
