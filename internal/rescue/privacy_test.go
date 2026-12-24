package rescue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The planted words, one per kind of private fact. Each is unlike any word a screen prints.
const (
	plantHome   = "plnthome"
	plantFolder = "plntfolder"
	plantID     = "plntsid"
	plantPrompt = "plntprompt"
)

func writeLines(t *testing.T, path string, at time.Time, lines ...any) {
	t.Helper()
	var b []byte
	for _, l := range lines {
		j, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		b = append(append(b, j...), '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// plantedSources writes a home whose path, folder names, prompts and session ids hold the
// planted words, with one Claude Code limit and one Codex limit that cut work off.
func plantedSources(t *testing.T) []Source {
	t.Helper()
	home := filepath.Join(t.TempDir(), plantHome+"-user")
	work := filepath.Join(home, "code", plantFolder+"-api")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	cid := plantID + "1-0000-0000-0000-000000000001"
	type m = map[string]any
	writeLines(t, filepath.Join(home, ".claude", "projects", "-code-"+plantFolder+"-api", cid+".jsonl"), tm(t, "2031-01-10T15:06:00Z"),
		m{"type": "user", "uuid": "p-u1", "sessionId": cid, "cwd": work, "timestamp": "2031-01-10T15:00:00Z",
			"message": m{"role": "user", "content": plantPrompt + " add the page"}},
		m{"type": "assistant", "uuid": "p-a1", "sessionId": cid, "timestamp": "2031-01-10T15:01:00Z",
			"message": m{"role": "assistant", "model": "claude-fable-5-2", "content": []m{{"type": "text", "text": "On it."}}}},
		m{"type": "assistant", "uuid": "p-l1", "sessionId": cid, "timestamp": "2031-01-10T15:05:00Z", "isApiErrorMessage": true,
			"error": "rate_limit", "apiErrorStatus": 429, "apiError": "model_requires_usage_credits",
			"apiErrorParams": m{"rate_limit_info": m{"status": "rejected", "resetsAt": tm(t, "2031-01-10T18:00:00Z").Unix(), "rateLimitType": "seven_day"}},
			"message": m{"role": "assistant", "model": "<synthetic>", "content": []m{{"type": "text",
				"text": "You've reached your Fable limit. Your request " + plantPrompt + " was not sent."}}}},
	)
	xid := plantID + "2-0000-0000-0000-000000000002"
	writeLines(t, filepath.Join(home, ".codex", "sessions", "2031", "01", "15", "rollout-2031-01-15T10-00-00-"+xid+".jsonl"), tm(t, "2031-01-15T10:05:00Z"),
		m{"timestamp": "2031-01-15T10:00:00Z", "type": "session_meta", "payload": m{"id": xid, "cwd": work}},
		m{"timestamp": "2031-01-15T10:01:00Z", "type": "event_msg", "payload": m{"type": "item_completed",
			"item": m{"type": "UserMessage", "content": []m{{"type": "text", "text": plantPrompt + " add the endpoint"}}}}},
		m{"timestamp": "2031-01-15T10:02:00Z", "type": "event_msg", "payload": m{"type": "item_completed",
			"item": m{"type": "AgentMessage", "content": []m{{"type": "text", "text": "On it."}}}}},
		m{"timestamp": "2031-01-15T10:05:00Z", "type": "event_msg", "payload": m{"type": "error",
			"message": "You've hit your usage limit for " + plantPrompt + ". Try again in 3 hours."}},
	)
	readers := map[string]sessionlog.FileReader{}
	for _, r := range sessionlog.FileReaders() {
		readers[r.Agent] = r
	}
	return []Source{
		{Reader: readers[agentid.ClaudeCode], ConfigDir: filepath.Join(home, ".claude")},
		{Reader: readers[agentid.Codex], ConfigDir: filepath.Join(home, ".codex")},
	}
}

// TestNothingPrivateReachesTheSafeScreens: no planted word appears in the first screen, the
// shared text, --json or the dry run. The list, which is for the person at the keyboard, shows
// the folder, and its titles the request, so the planted words do reach the session data.
func TestNothingPrivateReachesTheSafeScreens(t *testing.T) {
	src := plantedSources(t)
	opt := corpusOptions(t)
	rep := Scan(src, opt)
	o := kolkata(t)
	if rep.Agents[0].CutOff.CutOff != 1 || rep.Agents[1].CutOff.CutOff != 1 {
		t.Fatalf("the planted home must cut off one session per agent: %+v / %+v", rep.Agents[0].CutOff, rep.Agents[1].CutOff)
	}
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	safe := map[string][]byte{
		"first screen": RenderCard(rep, o), "shared text": RenderShare(rep, o), "json": js,
		"dry run": RenderDryRun(Plan(src, opt), opt.Days, o),
	}
	for name, out := range safe {
		low := strings.ToLower(string(out))
		for _, w := range []string{plantHome, plantFolder, plantID, plantPrompt} {
			if strings.Contains(low, w) {
				t.Errorf("%s holds the planted %q", name, w)
			}
		}
	}
	rows := ListRows(rep, func(string) bool { return true })
	list := string(RenderList(rows, rep, false, o))
	if !strings.Contains(list, plantFolder) || strings.Contains(list, plantPrompt) || strings.Contains(list, plantID) || strings.Contains(list, plantHome) {
		t.Fatalf("the list must show the folder's base name only:\n%s", list)
	}
	AddTitles(rows, src)
	if titled := string(RenderList(rows, rep, false, o)); !strings.Contains(titled, plantPrompt) {
		t.Fatalf("the titles option must show the request:\n%s", titled)
	}
}

// TestAFolderNameWithTerminalCodesPrintsHarmlessly: a working folder whose name holds escape
// codes and a line break is printed quoted on one line, with no escape byte in the list.
func TestAFolderNameWithTerminalCodesPrintsHarmlessly(t *testing.T) {
	rep := count(t, nil, withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").src(agentid.ClaudeCode, "a"), 1))
	rep.Agents[0].CutOffSessions[0].WorkDir = "/work/\x1b[31mred\x1b]0;title\x07\nsecond"
	rep.Agents[0].CutOffSessions[0].SessionRef = "s1"
	out := RenderList(ListRows(rep, func(string) bool { return true }), rep, false, kolkata(t))
	if strings.ContainsAny(string(out), "\x1b\x07") {
		t.Fatalf("the list holds a terminal code: %q", out)
	}
	if !strings.Contains(string(out), `"\x1b[31mred\x1b]0;`) {
		t.Fatalf("the folder is not shown quoted: %s", out)
	}
}

// TestShownTitleIsRedactedAndShort: a request shown by the titles option is redacted, on one
// line and cut to TitleChars.
func TestShownTitleIsRedactedAndShort(t *testing.T) {
	got := shownTitle("Use key sk-ant-api03-" + strings.Repeat("A", 40) + "\nthen\x1b[2J " + strings.Repeat("go on ", 20))
	if strings.Contains(got, "sk-ant") || strings.ContainsAny(got, "\n\x1b") || textWidth(got) > TitleChars {
		t.Fatalf("title = %q", got)
	}
}

// TestAFolderNameIsRedacted: a folder named with a credential shape is printed redacted.
func TestAFolderNameIsRedacted(t *testing.T) {
	rep := count(t, nil, withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").src(agentid.ClaudeCode, "a"), 1))
	key := "sk-ant-api03-" + strings.Repeat("Q", 40)
	rep.Agents[0].CutOffSessions[0].WorkDir = "/work/" + key
	out := string(RenderList(ListRows(rep, func(string) bool { return true }), rep, false, kolkata(t)))
	if strings.Contains(out, key[:20]) || !strings.Contains(out, "[redacted]") {
		t.Fatalf("list:\n%s", out)
	}
}

// TestDryRunOpensNoFile: a dry run lists files and calls no reader on any of them.
func TestDryRunOpensNoFile(t *testing.T) {
	r := sessionlog.FileReader{
		Agent: agentid.ClaudeCode,
		List: func(dir string, since time.Time) ([]sessionlog.SessionFile, error) {
			return []sessionlog.SessionFile{{Path: filepath.Join(dir, "absent-1.jsonl")}, {Path: filepath.Join(dir, "absent-2.jsonl")}}, nil
		},
		Read: func(sessionlog.LimitRow, string, sessionlog.Sink) error {
			t.Fatal("a dry run read a file")
			return nil
		},
		Started: func(string) (time.Time, error) {
			t.Fatal("a dry run read a file's first entry")
			return time.Time{}, nil
		},
		Snapshots: func(string, time.Time, time.Time) (sessionlog.SnapshotCounts, error) {
			t.Fatal("a dry run read a file's snapshots")
			return sessionlog.SnapshotCounts{}, nil
		},
	}
	rows := Plan([]Source{{Reader: r, ConfigDir: t.TempDir()}}, corpusOptions(t))
	if len(rows) != 1 || rows[0].Files != 2 || rows[0].Status != StatusCounted {
		t.Fatalf("plan = %+v", rows)
	}
	if !strings.Contains(string(RenderDryRun(rows, 30, kolkata(t))), "2 session files") {
		t.Fatal("the dry run does not say how many files it would read")
	}
}

// TestShownTitleMakesADirectionControlASpace: a title cannot reorder the list line it is in.
func TestShownTitleMakesADirectionControlASpace(t *testing.T) {
	if got := shownTitle("fix \u202ethe\u2066 bug\u200f"); got != "fix the bug" {
		t.Errorf("shownTitle = %q", got)
	}
}
