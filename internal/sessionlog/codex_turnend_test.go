package sessionlog

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// The lines below are made up in the shape of Codex's public source (codex-rs/protocol): a
// current Codex writes no error event to the session file and keeps a turn's terminal error
// on its turn end event instead.

const codexTurnMeta = `{"timestamp":"2031-01-10T09:00:00.000Z","type":"session_meta","payload":{"id":"t0","cwd":"/w"}}`

func codexUser(at, text string) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"` + text + `"}]}}}`
}

func codexTurnEnd(kind, at, errJSON string) string {
	e := ""
	if errJSON != "" {
		e = `,"error":` + errJSON
	}
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"` + kind + `","turn_id":"t1","last_agent_message":null` + e + `,"started_at":1925805540,"completed_at":1925805600,"duration_ms":60000}}`
}

func codexErrorEvent(at, errBody string) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"error",` + strings.TrimPrefix(strings.TrimSuffix(errBody, "}"), "{") + `}}`
}

func limitError(text string) string {
	return `{"message":"` + text + `","codex_error_info":"usage_limit_exceeded"}`
}

// codexErrors reads a made-up rollout and returns its error entries, classed.
func codexErrors(t *testing.T, lines ...string) []EntryFacts {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rollout-2031-01-10T09-00-00-t0.jsonl")
	writeFile(t, p, strings.Join(append([]string{codexTurnMeta}, lines...), "\n")+"\n", time.Time{})
	row := rowFor(t, agentid.Codex)
	var out []EntryFacts
	if err := EachCodexEntry(p, Sink{Entry: func(e ConversationEntry) {
		if IsErrorEntry(e) {
			out = append(out, ClassifyEntry(row, e, nil))
		}
	}}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCodexTurnEndErrorIsAnErrorEntry: a turn that ends on a usage limit gives one usage
// limit entry, with its reset read from the same day form and the long date form.
func TestCodexTurnEndErrorIsAnErrorEntry(t *testing.T) {
	at := time.Date(2031, 1, 10, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name, kind, text string
		reset            time.Time
	}{
		{"same day", "task_complete", "You’ve hit your usage limit. Upgrade to Pro (https://chatgpt.com/explore/pro), visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:42 PM.",
			time.Date(2031, 1, 10, 15, 42, 0, 0, time.UTC)},
		{"long date", "task_complete", "You’ve hit your usage limit. Try again at Jan 12th, 2031 3:42 PM.",
			time.Date(2031, 1, 12, 15, 42, 0, 0, time.UTC)},
		{"named limit", "task_complete", "You’ve hit your usage limit for GPT-5.5. Switch to another model now, or try again at 3:42 PM.",
			time.Date(2031, 1, 10, 15, 42, 0, 0, time.UTC)},
		{"alias", "turn_complete", "You’ve hit your usage limit. Try again later.", time.Time{}},
		{"aborted", "turn_aborted", "You’ve hit your usage limit. Try again at 3:42 PM.", time.Date(2031, 1, 10, 15, 42, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		got := codexErrors(t, codexUser("2031-01-10T09:59:00.000Z", "Add the endpoint"),
			codexTurnEnd(c.kind, at.Format(time.RFC3339Nano), limitError(c.text)))
		if len(got) != 1 || got[0].Class != ClassUsageLimit {
			t.Errorf("%s: %+v, want one usage limit", c.name, got)
			continue
		}
		if want := c.reset; (want.IsZero() && got[0].ResetsAt != 0) || (!want.IsZero() && got[0].ResetsAt != want.Unix()) {
			t.Errorf("%s: reset %v, want %v", c.name, time.Unix(got[0].ResetsAt, 0).UTC(), want)
		}
	}
}

// TestCodexTurnEndWithNoErrorGivesNoEntry: a turn end with no error key or a null error is
// not an error.
func TestCodexTurnEndWithNoErrorGivesNoEntry(t *testing.T) {
	for _, line := range []string{
		codexTurnEnd("task_complete", "2031-01-10T10:00:00Z", ""),
		codexTurnEnd("task_complete", "2031-01-10T10:00:00Z", "null"),
		codexTurnEnd("turn_aborted", "2031-01-10T10:00:00Z", `{"message":"  "}`),
		codexTurnEnd("task_complete", "2031-01-10T10:00:00Z", `"a string"`),
	} {
		if got := codexErrors(t, line); len(got) != 0 {
			t.Errorf("%s: %+v", line, got)
		}
	}
}

// TestCodexErrorEventAndTurnEndCountOnce: an older Codex that writes the error event and then
// the turn end with the same error gives one entry. A second limit after a new message is its
// own entry.
func TestCodexErrorEventAndTurnEndCountOnce(t *testing.T) {
	limit := limitError("You’ve hit your usage limit. Try again later.")
	got := codexErrors(t,
		codexUser("2031-01-10T09:59:00Z", "Add the endpoint"),
		codexErrorEvent("2031-01-10T10:00:00Z", limit),
		codexTurnEnd("task_complete", "2031-01-10T10:00:01Z", limit))
	if len(got) != 1 {
		t.Errorf("error event then turn end: %d entries, want 1", len(got))
	}
	got = codexErrors(t,
		codexUser("2031-01-10T09:59:00Z", "Add the endpoint"),
		codexErrorEvent("2031-01-10T10:00:00Z", limit),
		codexTurnEnd("task_complete", "2031-01-10T10:00:01Z", limit),
		codexUser("2031-01-10T14:00:00Z", "Again"),
		codexTurnEnd("task_complete", "2031-01-10T14:00:01Z", limit))
	if len(got) != 2 {
		t.Errorf("a second limit after a new message: %d entries, want 2", len(got))
	}
}

// TestCodexTurnEndErrorThatIsNotALimit: another error on the turn end is an error entry that
// is not a usage limit.
func TestCodexTurnEndErrorThatIsNotALimit(t *testing.T) {
	got := codexErrors(t, codexTurnEnd("task_complete", "2031-01-10T10:00:00Z",
		`{"message":"stream disconnected before completion","codex_error_info":{"response_stream_disconnected":{"http_status_code":null}}}`))
	if len(got) != 1 || got[0].Class == ClassUsageLimit {
		t.Errorf("%+v, want one entry that is not a usage limit", got)
	}
}

// TestCodexErrorStringOnAnotherEventStillReads: an event whose "error" is not an object, such
// as a tool call's end, is still read and is not an odd line.
func TestCodexErrorStringOnAnotherEventStillReads(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout-2031-01-10T09-00-00-t0.jsonl")
	writeFile(t, p, codexTurnMeta+"\n"+`{"timestamp":"2031-01-10T10:00:00Z","type":"event_msg","payload":{"type":"exec_command_end","error":"exit 1"}}`+"\n", time.Time{})
	odd := 0
	if err := EachCodexEntry(p, Sink{Odd: func() { odd++ }}); err != nil || odd != 0 {
		t.Errorf("err %v, %d odd lines", err, odd)
	}
}

// TestAZonelessResetIsReadInTheGivenZone: Codex prints a reset clock time in the machine's
// zone and names none. Read with that zone it is that zone's time; with nil it is UTC, as
// before. The instant of the line does not change.
func TestAZonelessResetIsReadInTheGivenZone(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	row := rowFor(t, agentid.Codex)
	at := time.Date(2031, 1, 10, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		text string
		zone *time.Location
		want time.Time
	}{
		{"You’ve hit your usage limit. Try again at 3:42 PM.", kolkata, time.Date(2031, 1, 10, 10, 12, 0, 0, time.UTC)},
		{"You’ve hit your usage limit. Try again at 3:42 PM.", nil, time.Date(2031, 1, 10, 15, 42, 0, 0, time.UTC)},
		{"You’ve hit your usage limit. Try again at Jan 12th, 2031 3:42 PM.", kolkata, time.Date(2031, 1, 12, 10, 12, 0, 0, time.UTC)},
		{"You’ve hit your usage limit. Try again at Jan 12th, 2031 3:42 PM.", nil, time.Date(2031, 1, 12, 15, 42, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		got := ClassifyEntry(row, ErrorEntry(agentid.Codex, at, c.text), c.zone)
		if got.Class != ClassUsageLimit || got.ResetsAt != c.want.Unix() {
			t.Errorf("%q in %v: reset %v, want %v", c.text, c.zone, time.Unix(got.ResetsAt, 0).UTC(), c.want)
		}
	}
}

// TestAResetWithItsOwnZoneOrFieldsIgnoresTheGivenZone: a text that names its zone and a line
// whose reset comes from its fields give the same instant in any zone.
func TestAResetWithItsOwnZoneOrFieldsIgnoresTheGivenZone(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	claude := rowFor(t, agentid.ClaudeCode)
	at := time.Date(2031, 1, 10, 12, 0, 0, 0, time.UTC)
	named := ErrorEntry(agentid.ClaudeCode, at, "You've hit your limit · resets 3pm (America/New_York)")
	fields := ErrorEntry(agentid.ClaudeCode, at, "You've reached your Fable limit. (error rate_limit, status 429)")
	fields.Limit = EntryLimit{Class: QuotaExhausted, ResetsAt: at.Add(3 * time.Hour).Unix(), Window: "seven_day"}
	for name, c := range map[string]struct {
		e    ConversationEntry
		want time.Time
	}{
		"named zone": {named, time.Date(2031, 1, 10, 20, 0, 0, 0, time.UTC)},
		"fields":     {fields, at.Add(3 * time.Hour)},
	} {
		for _, zone := range []*time.Location{kolkata, time.UTC, nil} {
			got := ClassifyEntry(claude, c.e, zone)
			if got.Class != ClassUsageLimit || got.ResetsAt != c.want.Unix() {
				t.Errorf("%s in %v: reset %v, want %v", name, zone, time.Unix(got.ResetsAt, 0).UTC(), c.want)
			}
		}
	}
}
