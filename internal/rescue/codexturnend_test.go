package rescue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// TestACodexTurnEndLimitIsCountedAndListed: a current Codex keeps a usage limit only on the
// turn end event. A made-up session cut off that way counts one usage limit and is listed as
// cut off.
func TestACodexTurnEndLimitIsCountedAndListed(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "sessions", "2031", "01", "15", "rollout-2031-01-15T10-00-00-t1.jsonl")
	body := `{"timestamp":"2031-01-15T10:00:00.000Z","type":"session_meta","payload":{"id":"e1000000-0000-0000-0000-000000000001","cwd":"/work/epsilon","originator":"codex_cli_rs"}}
{"timestamp":"2031-01-15T10:01:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Add the endpoint"}]}}}
{"timestamp":"2031-01-15T10:02:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"On it."}]}}}
{"timestamp":"2031-01-15T10:05:00.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","last_agent_message":null,"error":{"message":"You’ve hit your usage limit. Try again at 3:42 PM.","codex_error_info":"usage_limit_exceeded"},"started_at":1925805540,"completed_at":1925805600,"duration_ms":60000}}
`
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := tm(t, "2031-01-15T10:05:00Z")
	if err := os.Chtimes(path, stop, stop); err != nil {
		t.Fatal(err)
	}
	var codex sessionlog.FileReader
	for _, r := range sessionlog.FileReaders() {
		if r.Agent == agentid.Codex {
			codex = r
		}
	}
	rep := Scan([]Source{{Reader: codex, ConfigDir: filepath.Join(home, ".codex")}}, corpusOptions(t))
	a := rep.Agents[0]
	if a.LimitLines != 1 || len(a.Limits) != 1 || a.Limits[0].Reset == nil {
		t.Fatalf("limit lines %d, limits %+v", a.LimitLines, a.Limits)
	}
	// The scan's zone is Asia/Kolkata, so 3:42 PM there is 10:12 UTC, seven minutes after the
	// stop. Read in UTC it would be 15:42 and overstate the lockout.
	if want := tm(t, "2031-01-10T10:12:00Z").AddDate(0, 0, 5); !a.Limits[0].Reset.Equal(want) || a.Lockout.Minutes != 7 {
		t.Errorf("reset %v and %d minutes locked out, want %v and 7", a.Limits[0].Reset.UTC(), a.Lockout.Minutes, want)
	}
	rows := ListRows(rep, func(string) bool { return true })
	if len(rows) != 1 || rows[0].WorkDir != "/work/epsilon" {
		t.Fatalf("cut-off rows = %+v", rows)
	}
}

// TestTheCodexUsageLimitCodeAloneCountsNothing: Codex gives usage_limit_exceeded to a spent
// window, a workspace out of credits or at its spend cap, an API quota error and a plan without
// Codex. Only a message that holds "hit your usage limit" counts as a usage limit, so the
// command counts less, never more.
func TestTheCodexUsageLimitCodeAloneCountsNothing(t *testing.T) {
	var codex sessionlog.FileReader
	for _, r := range sessionlog.FileReaders() {
		if r.Agent == agentid.Codex {
			codex = r
		}
	}
	for _, c := range []struct {
		message       string
		limits, bills int
	}{
		{"Quota exceeded. Check your plan and billing details.", 0, -1},
		{"To use Codex with your ChatGPT plan, upgrade to Plus: https://chatgpt.com/explore/plus.", 0, -1},
		{"You’ve hit your usage limit. Upgrade to Pro (https://chatgpt.com/explore/pro), visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:00 PM.", 1, -1},
		{"You’ve hit your usage limit for GPT-5.3-Codex-Spark. Switch to another model now, or try again at 3:00 PM.", 1, -1},
		{"Your workspace is out of credits. Add credits to continue.", 0, 1},
		{"You hit your spend cap set in your workspace. Increase your spend cap to continue.", 0, -1},
	} {
		home := t.TempDir()
		path := filepath.Join(home, ".codex", "sessions", "2031", "01", "15", "rollout-2031-01-15T10-00-00-t3.jsonl")
		turnEnd, err := json.Marshal(map[string]any{"timestamp": "2031-01-15T10:05:00.000Z", "type": "event_msg",
			"payload": map[string]any{"type": "task_complete", "turn_id": "t1", "last_agent_message": nil,
				"error": map[string]string{"message": c.message, "codex_error_info": "usage_limit_exceeded"}}})
		if err != nil {
			t.Fatal(err)
		}
		body := `{"timestamp":"2031-01-15T10:00:00.000Z","type":"session_meta","payload":{"id":"e1000000-0000-0000-0000-000000000003","cwd":"/work/eta","originator":"codex_cli_rs"}}
{"timestamp":"2031-01-15T10:01:00.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Add the endpoint"}]}}}
` + string(turnEnd) + "\n"
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		stop := tm(t, "2031-01-15T10:05:00Z")
		if err := os.Chtimes(path, stop, stop); err != nil {
			t.Fatal(err)
		}
		a := Scan([]Source{{Reader: codex, ConfigDir: filepath.Join(home, ".codex")}}, corpusOptions(t)).Agents[0]
		if a.LimitLines != c.limits || len(a.Limits) != c.limits {
			t.Errorf("%q: limit lines %d, limits %d, want %d", c.message, a.LimitLines, len(a.Limits), c.limits)
		}
		if c.bills >= 0 && a.OtherErrors[sessionlog.ClassBilling] != c.bills {
			t.Errorf("%q: billing stops %d, want %d", c.message, a.OtherErrors[sessionlog.ClassBilling], c.bills)
		}
	}
}
