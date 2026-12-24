package rescue

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestACodexResetNoticeIsNotALimit: Codex's startup notice that a usage limit reset is
// available says a limit can be lifted, not that one was hit. A session that holds it, as a
// warning and as an error event, counts no usage limit, lists no cut-off session and adds no
// locked out time. No Codex writes the notice to a rollout today (see
// internal/sessionlog/codex_reset_notice_test.go), so the lines are the shapes one could take.
func TestACodexResetNoticeIsNotALimit(t *testing.T) {
	h := newCoverageHome(t)
	notice := "You have 1 usage limit reset available. Run /usage to use one."
	h.write(filepath.Join(".codex", "sessions", "2031", "01", "15", "rollout-2031-01-15T10-00-00-n1.jsonl"), tm(t, "2031-01-15T10:05:00Z"),
		`{"timestamp":"2031-01-15T10:00:00.000Z","type":"session_meta","payload":{"id":"n1000000-0000-0000-0000-000000000001","cwd":"/work/notice","originator":"codex_cli_rs"}}`,
		`{"timestamp":"2031-01-15T10:00:30.000Z","type":"event_msg","payload":{"type":"warning","message":"`+notice+`"}}`,
		`{"timestamp":"2031-01-15T10:01:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Add the endpoint"}]}}}`,
		`{"timestamp":"2031-01-15T10:02:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"On it."}]}}}`,
		`{"timestamp":"2031-01-15T10:05:00.000Z","type":"event_msg","payload":{"type":"error","message":"`+notice+`"}}`)
	rep := scanCoverage(t, h)
	a := rep.Agents[1]
	if a.Status != StatusCounted || sessionsRead(a) != 1 {
		t.Fatalf("the session was not read: %+v", a)
	}
	if a.LimitLines != 0 || len(a.Limits) != 0 || a.Episodes != 0 {
		t.Fatalf("the notice counts as a usage limit: %d lines, limits %+v", a.LimitLines, a.Limits)
	}
	if len(a.CutOffSessions) != 0 || a.CutOff.CutOff != 0 || len(ListRows(rep, func(string) bool { return true })) != 0 {
		t.Fatalf("the notice lists a cut-off session: %+v", a.CutOffSessions)
	}
	if a.Lockout.Minutes != 0 || a.Lockout.Spans != 0 {
		t.Fatalf("the notice adds locked out time: %+v", a.Lockout)
	}
	if card := string(RenderCard(rep, kolkata(t))); !strings.Contains(card, "No usage limits in the last 30 days") {
		t.Fatalf("the screen counts a limit:\n%s", card)
	}
}
