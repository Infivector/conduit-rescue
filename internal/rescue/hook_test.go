package rescue

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// hookNow is the clock every hook test reads.
var hookNow = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

// stopFailure is a StopFailure event as the agent writes it, with private fields filled in so a
// test can show none of them is printed back.
func stopFailure(errType, details, message string) string {
	b, _ := json.Marshal(map[string]string{
		"session_id":             "11111111-2222-4333-8444-555555555555",
		"transcript_path":        "/home/someone/secret-project/transcript.jsonl",
		"cwd":                    "/home/someone/secret-project",
		"hook_event_name":        "StopFailure",
		"error":                  errType,
		"error_details":          details,
		"last_assistant_message": message,
	})
	return string(b)
}

func runHook(agent, input string) string {
	var out bytes.Buffer
	Hook(agent, strings.NewReader(input), &out, hookNow)
	return out.String()
}

// TestHookPrintsTheLineOnAUsageLimit: a spent usage window prints exactly the one fixed line,
// as the terminal sequence field, and nothing from the event.
func TestHookPrintsTheLineOnAUsageLimit(t *testing.T) {
	line := "Claude Code hit its usage limit. Run conduit-rescue list in a terminal, then conduit-rescue resume to continue in another agent."
	want := `{"terminalSequence":"\u001b]9;` + line + `\u0007"}` + "\n"
	for _, message := range []string{
		"You've hit your limit · resets 3pm (Europe/London)",
		"You\u2019ve reached your Opus limit · resets 11pm",
		"Claude AI usage limit reached|1766570400",
	} {
		got := runHook(agentid.ClaudeCode, stopFailure("rate_limit", "", message))
		if got != want {
			t.Errorf("%q printed %q, want %q", message, got, want)
		}
	}
	// The limit wording may come in the details instead of the message.
	if got := runHook(agentid.ClaudeCode, stopFailure("rate_limit", "usage limit reached", "API Error")); got != want {
		t.Errorf("a limit in the details printed %q", got)
	}
}

// TestHookPrintsNothingForAnyOtherError: a short rate limit, a billing stop, an overload and
// every other error print nothing.
func TestHookPrintsNothingForAnyOtherError(t *testing.T) {
	for _, c := range []struct{ errType, details, message string }{
		{"rate_limit", "429 Too Many Requests", "API Error: Rate limit reached"},
		{"billing_error", "", "Credit balance is too low"},
		{"server_error", "529 overloaded", "API Error: Overloaded"},
		{"authentication_failed", "", "Invalid API key"},
		{"max_output_tokens", "", "Response exceeded the output token maximum"},
		{"unknown", "", ""},
	} {
		if got := runHook(agentid.ClaudeCode, stopFailure(c.errType, c.details, c.message)); got != "" {
			t.Errorf("%s %q printed %q", c.errType, c.message, got)
		}
	}
}

// TestHookPrintsNothingForInputItCannotRead: no input, text that is not an event, an event of
// the wrong shape and input past the size bound print nothing.
func TestHookPrintsNothingForInputItCannotRead(t *testing.T) {
	limit := stopFailure("rate_limit", "", "You've hit your limit · resets 3pm")
	// A whole event followed by blank space past the bound: cut at the bound it would still
	// read as an event, so only the bound stops it.
	huge := limit + strings.Repeat(" ", HookMaxInput)
	for name, input := range map[string]string{
		"empty":      "",
		"not json":   "You've hit your limit",
		"cut short":  limit[:len(limit)/2],
		"array":      `["You've hit your limit"]`,
		"wrong type": `{"last_assistant_message":["You've hit your limit"]}`,
		"too long":   huge,
	} {
		if got := runHook(agentid.ClaudeCode, input); got != "" {
			t.Errorf("%s printed %q", name, got)
		}
	}
}

// TestHookPrintsNothingForAnAgentItDoesNotCover: an unknown id and an agent the command does
// not cover print nothing, even on text each agent's own row reads as a usage limit.
func TestHookPrintsNothingForAnAgentItDoesNotCover(t *testing.T) {
	limit := stopFailure("rate_limit", "TerminalQuotaError: exhausted your daily quota", "You've hit your limit · resets 3pm")
	for _, agent := range []string{"", "nobody", agentid.Gemini} {
		if got := runHook(agent, limit); got != "" {
			t.Errorf("%q printed %q", agent, got)
		}
	}
}

// TestHookLineIsPlain: the line holds no control character and no semicolon and starts with no
// digit, so its notification cannot end early, split or read as another code (9;4 is a
// progress code in some terminals).
func TestHookLineIsPlain(t *testing.T) {
	for _, agent := range []string{agentid.ClaudeCode, agentid.Codex} {
		line := HookLine(agent)
		if line == "" {
			t.Fatalf("%s has no line", agent)
		}
		if line[0] >= '0' && line[0] <= '9' {
			t.Fatalf("%s line starts with a digit: %q", agent, line)
		}
		for _, r := range line {
			if r < 0x20 || r == 0x7f || r == ';' {
				t.Fatalf("%s line holds %q, which could end or split its notification", agent, r)
			}
		}
	}
}

// TestHookSequenceIsOneNotification: the printed sequence is one OSC 9 notification carrying
// the line, ended by BEL, and nothing else.
func TestHookSequenceIsOneNotification(t *testing.T) {
	line := HookLine(agentid.ClaudeCode)
	if got, want := HookSequence(line), "\x1b]9;"+line+"\x07"; got != want {
		t.Fatalf("sequence %q, want %q", got, want)
	}
	if n := strings.Count(HookSequence(line), "\x1b"); n != 1 {
		t.Fatalf("the sequence holds %d escapes, want one notification", n)
	}
}

// TestHookReadsTheErrorKind: limit wording under any other error kind prints nothing, the
// usage limit kind or no kind at all prints the line, and the plugin's matcher and the hook
// share the kind's one name.
func TestHookReadsTheErrorKind(t *testing.T) {
	message := "You've hit your limit · resets 3pm (Europe/London)"
	for _, kind := range []string{"billing_error", "server_error", "unknown", ""} {
		if got := runHook(agentid.ClaudeCode, stopFailure(kind, "", message)); got != "" {
			t.Errorf("kind %q printed %q", kind, got)
		}
	}
	if runHook(agentid.ClaudeCode, stopFailure(HookLimitError, "", message)) == "" {
		t.Error("the usage limit kind printed nothing")
	}
	if runHook(agentid.ClaudeCode, `{"last_assistant_message":"`+message+`"}`) == "" {
		t.Error("an event with no kind printed nothing")
	}
}
