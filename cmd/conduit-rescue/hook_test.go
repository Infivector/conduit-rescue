package main

import (
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// hookLimitEvent is a StopFailure event for a spent usage window, with planted private fields.
const hookLimitEvent = `{"session_id":"11111111-2222-4333-8444-000000000077","transcript_path":"/` + plantHome +
	`/` + plantFolder + `/t.jsonl","cwd":"/` + plantFolder + `","hook_event_name":"StopFailure","error":"rate_limit",` +
	`"error_details":"` + plantToken + `","last_assistant_message":"You've hit your limit · resets 3pm"}`

// TestHookVerbAlwaysExitsDone: the hook verb exits 0 and writes nothing on standard error for a
// usage limit, another error, unreadable input, an unknown agent, no agent and extra words. Only
// the usage limit prints, and it prints the fixed line alone.
func TestHookVerbAlwaysExitsDone(t *testing.T) {
	h := newHome(t)
	line := rescue.HookLine(agentid.ClaudeCode)
	for _, c := range []struct {
		name, input string
		args        []string
		prints      bool
	}{
		{"usage limit", hookLimitEvent, []string{rescue.HookVerb, agentid.ClaudeCode}, true},
		{"rate limit", `{"error":"rate_limit","last_assistant_message":"API Error: Rate limit reached"}`, []string{rescue.HookVerb, agentid.ClaudeCode}, false},
		{"not json", "not an event", []string{rescue.HookVerb, agentid.ClaudeCode}, false},
		{"no input", "", []string{rescue.HookVerb, agentid.ClaudeCode}, false},
		{"unknown agent", hookLimitEvent, []string{rescue.HookVerb, "nobody"}, false},
		{"no agent", hookLimitEvent, []string{rescue.HookVerb}, false},
		{"extra words", hookLimitEvent, []string{rescue.HookVerb, agentid.ClaudeCode, "more"}, false},
		{"an option", hookLimitEvent, []string{rescue.HookVerb, "--json"}, false},
	} {
		r := h.runIn(c.input, h.env(), c.args...)
		if r.code != rescue.ExitDone || r.stderr != "" {
			t.Errorf("%s: code %d, stderr %q", c.name, r.code, r.stderr)
		}
		if got := r.stdout != ""; got != c.prints {
			t.Errorf("%s: printed %q", c.name, r.stdout)
		}
		if c.prints && !strings.Contains(r.stdout, line) {
			t.Errorf("%s: printed %q, want the line %q", c.name, r.stdout, line)
		}
	}
}
