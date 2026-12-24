package sessionlog

import (
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// Codex tells a person at startup how many usage limit resets they may spend, as "You have 1
// usage limit reset available. Run /usage to use one." Its public source (openai/codex at
// 46819280, codex-rs/tui/src/chatwidget/usage.rs) builds the notice as a terminal history cell
// only, so no Codex writes it to a rollout file, and the rollout policy drops the warning and
// error events a later Codex might carry it on. The notice says a limit can be lifted. It is
// never a usage limit, so these tests hold it to that in every shape it could take.

var codexResetNotices = []string{
	"You have 1 usage limit reset available. Run /usage to use one.",
	"You have 3 usage limit resets available. Run /usage to use one.",
}

// TestCodexResetNoticeIsNotAUsageLimit: the classifier never reads the notice as a usage limit.
func TestCodexResetNoticeIsNotAUsageLimit(t *testing.T) {
	row := rowFor(t, agentid.Codex)
	now := time.Date(2031, 1, 10, 10, 0, 0, 0, time.UTC)
	for _, text := range codexResetNotices {
		if ev := ClassifyLimitText(row, text, now); ev.Class == QuotaExhausted {
			t.Errorf("%q is read as a usage limit: %+v", text, ev)
		}
		e := ConversationEntry{Role: RoleError, Kind: RoleError, At: now, Text: text}
		if f := ClassifyEntry(row, e, nil); f.Class == ClassUsageLimit || f.ResetsAt != 0 {
			t.Errorf("%q as an error entry is classed %+v", text, f)
		}
	}
}

// TestCodexResetNoticeInARolloutIsNotAUsageLimit: written to a rollout as a warning, as a
// background event or even as an error event, the notice gives no usage limit entry.
func TestCodexResetNoticeInARolloutIsNotAUsageLimit(t *testing.T) {
	for _, text := range codexResetNotices {
		lines := []string{
			codexUser("2031-01-10T09:01:00.000Z", "Start"),
			`{"timestamp":"2031-01-10T09:02:00.000Z","type":"event_msg","payload":{"type":"warning","message":"` + text + `"}}`,
			`{"timestamp":"2031-01-10T09:03:00.000Z","type":"event_msg","payload":{"type":"background_event","message":"` + text + `"}}`,
			codexErrorEvent("2031-01-10T09:04:00.000Z", `{"message":"`+text+`"}`),
		}
		got := codexErrors(t, lines...)
		if len(got) != 1 {
			t.Fatalf("%q: %d error entries, want only the error event's: %+v", text, len(got), got)
		}
		if got[0].Class == ClassUsageLimit || got[0].ResetsAt != 0 {
			t.Errorf("%q: classed %+v", text, got[0])
		}
	}
}
