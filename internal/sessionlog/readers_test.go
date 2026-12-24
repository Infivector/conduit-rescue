package sessionlog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// The lines below are made up. Their shapes follow what each agent writes.

func readerFor(t *testing.T, id string) FileReader {
	t.Helper()
	for _, r := range FileReaders() {
		if r.Agent == id {
			return r
		}
	}
	t.Fatalf("no file reader for %s", id)
	return FileReader{}
}

func rowFor(t *testing.T, id string) LimitRow {
	t.Helper()
	a, ok := AgentRowByID(id)
	if !ok || a.LimitText == nil {
		t.Fatalf("no limit wording for %s", id)
	}
	return NewLimitRow(*a.LimitText)
}

func writeFile(t *testing.T, path, body string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHasMarkerFindsAMarkerThatStraddlesTwoReads(t *testing.T) {
	marker := []byte(`"isApiErrorMessage"`)
	for _, cut := range []int{1, 7, len(marker) - 1} {
		body := bytes.Repeat([]byte("x"), markerChunk-cut)
		body = append(body, marker...)
		body = append(body, bytes.Repeat([]byte("y"), 100)...)
		got, err := HasMarker(bytes.NewReader(body), [][]byte{marker})
		if err != nil || !got {
			t.Errorf("marker cut %d bytes before a read boundary: got %v, %v, want true", cut, got, err)
		}
	}
	got, err := HasMarker(iotest.OneByteReader(strings.NewReader(`{"a":1,"isApiErrorMessage":true}`)), [][]byte{marker})
	if err != nil || !got {
		t.Errorf("one byte reads: got %v, %v, want true", got, err)
	}
	got, err = HasMarker(strings.NewReader(`{"isApiError":true}`), [][]byte{marker})
	if err != nil || got {
		t.Errorf("no marker: got %v, %v, want false", got, err)
	}
	got, err = HasMarker(strings.NewReader(`{"ISAPIERRORMESSAGE": true}`), [][]byte{marker})
	if err != nil || !got {
		t.Errorf("marker in another case: got %v, %v, want true", got, err)
	}
	got, err = HasMarker(strings.NewReader(`anything`), nil)
	if err != nil || !got {
		t.Errorf("no markers means read every file: got %v, %v", got, err)
	}
}

func TestHasMarkerReportsAReadError(t *testing.T) {
	_, err := HasMarker(iotest.ErrReader(errors.New("cut short")), [][]byte{[]byte("x")})
	if err == nil {
		t.Fatal("a read error must be reported, so the file is skipped and counted")
	}
}

// markerCases are files each reader makes an error entry from, written compact and spaced.
var markerCases = []struct {
	agent, name, body string
}{
	{agentid.ClaudeCode, "c1.jsonl", `{"type":"assistant","uuid":"u1","timestamp":"2031-01-10T15:05:00Z","isApiErrorMessage":true,"message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error"}]}}` + "\n"},
	{agentid.ClaudeCode, "c2.jsonl", `{"type": "assistant", "uuid": "u2", "timestamp": "2031-01-10T15:05:00Z", "isApiErrorMessage": true, "message": {"role": "assistant", "content": [{"type": "text", "text": "API Error"}]}}` + "\n"},
	{agentid.Codex, "rollout-a.jsonl", `{"timestamp":"2031-01-10T15:05:00Z","type":"event_msg","payload":{"type":"error","message":"stream error"}}` + "\n"},
	{agentid.Codex, "rollout-b.jsonl", `{"timestamp": "2031-01-10T15:05:00Z", "type": "event_msg", "payload": {"type": "error", "message": "stream error"}}` + "\n"},
	{agentid.Codex, "rollout-c.jsonl", `{"timestamp":"2031-01-10T15:05:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1","error":{"message":"stream error"}}}` + "\n"},
	{agentid.Codex, "rollout-d.jsonl", `{"timestamp": "2031-01-10T15:05:00Z", "type": "event_msg", "payload": {"type": "turn_aborted", "error": {"message": "stream error"}}}` + "\n"},
	{agentid.Gemini, "session-a.jsonl", `{"id":"m1","timestamp":"2031-01-10T15:05:00Z","type":"error","content":"quota"}` + "\n"},
	{agentid.Gemini, "session-b.json", "{\n  \"sessionId\": \"s\",\n  \"messages\": [\n    {\n      \"id\": \"m1\",\n      \"timestamp\": \"2031-01-10T15:05:00Z\",\n      \"type\": \"error\",\n      \"content\": \"quota\"\n    }\n  ]\n}\n"},
}

// TestMarkersMirrorTheErrorCondition: every file a reader makes an error entry from holds one
// of its markers, however the file spaces its JSON.
func TestMarkersMirrorTheErrorCondition(t *testing.T) {
	dir := t.TempDir()
	for _, c := range markerCases {
		r := readerFor(t, c.agent)
		p := filepath.Join(dir, c.agent, c.name)
		writeFile(t, p, c.body, time.Time{})
		errs := 0
		if err := r.Read(rowFor(t, c.agent), p, Sink{Entry: func(e ConversationEntry) {
			if IsErrorEntry(e) {
				errs++
			}
		}}); err != nil {
			t.Fatalf("%s %s: %v", c.agent, c.name, err)
		}
		if errs != 1 {
			t.Fatalf("%s %s: the fixture must give one error entry, got %d", c.agent, c.name, errs)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := HasMarker(f, r.Markers)
		f.Close()
		if err != nil || !got {
			t.Errorf("%s %s: the reader makes an error entry but no marker matches", c.agent, c.name)
		}
	}
}

func TestListingFiltersByChangeTimeAndKeepsTheLocateRules(t *testing.T) {
	since := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	old, recent, newer := since.Add(-time.Hour), since.Add(time.Hour), since.Add(2*time.Hour)

	claude := t.TempDir()
	writeFile(t, filepath.Join(claude, "projects", "-w-a", "s1.jsonl"), "{}\n", recent)
	writeFile(t, filepath.Join(claude, "projects", "-w-a", "s0.jsonl"), "{}\n", old)
	writeFile(t, filepath.Join(claude, "projects", "-w-b", "s2.jsonl"), "{}\n", newer)
	writeFile(t, filepath.Join(claude, "projects", "-w-a", "s1", "subagents", "agent-1.jsonl"), "{}\n", newer)
	writeFile(t, filepath.Join(claude, "projects", "-w-a", "notes.txt"), "x", newer)
	got, err := ListClaudeSessions(claude, since)
	if err != nil {
		t.Fatal(err)
	}
	if names := baseNames(got); !reflect.DeepEqual(names, []string{"s1.jsonl", "s2.jsonl"}) {
		t.Errorf("claude listing = %v", names)
	}

	codex := t.TempDir()
	writeFile(t, filepath.Join(codex, "sessions", "2031", "01", "01", "rollout-1.jsonl"), "{}\n", recent)
	writeFile(t, filepath.Join(codex, "sessions", "2030", "12", "31", "rollout-0.jsonl"), "{}\n", old)
	writeFile(t, filepath.Join(codex, "sessions", "2031", "01", "01", "other.jsonl"), "{}\n", recent)
	got, err = ListCodexSessions(codex, since)
	if err != nil {
		t.Fatal(err)
	}
	if names := baseNames(got); !reflect.DeepEqual(names, []string{"rollout-1.jsonl"}) {
		t.Errorf("codex listing = %v", names)
	}

	gemini := t.TempDir()
	writeFile(t, filepath.Join(gemini, "tmp", "hash1", "chats", "session-1.json"), "{}", recent)
	writeFile(t, filepath.Join(gemini, "tmp", "slug1", "chats", "session-1.jsonl"), "{}\n", recent)
	writeFile(t, filepath.Join(gemini, "tmp", "slug1", "chats", "session-2.json"), "{}", newer)
	writeFile(t, filepath.Join(gemini, "tmp", "slug1", "chats", "session-3.json"), "{}", old)
	got, err = ListGeminiSessions(gemini, since)
	if err != nil {
		t.Fatal(err)
	}
	if names := baseNames(got); !reflect.DeepEqual(names, []string{"session-1.jsonl", "session-2.json"}) {
		t.Errorf("gemini listing = %v", names)
	}

	for _, r := range FileReaders() {
		if _, err := r.List(filepath.Join(t.TempDir(), "absent"), since); !errors.Is(err, ErrConfigDirMissing) {
			t.Errorf("%s: a missing config folder gives %v, want ErrConfigDirMissing", r.Agent, err)
		}
		if files, err := r.List(t.TempDir(), since); err != nil || len(files) != 0 {
			t.Errorf("%s: an empty config folder gives %v, %v", r.Agent, files, err)
		}
	}
}

func baseNames(files []SessionFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, filepath.Base(f.Path))
	}
	return out
}

func TestOddLinesAreCountedAndNeverEndTheRead(t *testing.T) {
	saved := MaxSessionLogLine
	MaxSessionLogLine = 1 << 10
	defer func() { MaxSessionLogLine = saved }()
	deep := strings.Repeat("[", 20000) + strings.Repeat("]", 20000)
	lines := []string{
		`{"type":"user","uuid":"a","timestamp":"2031-01-10T15:00:00Z","message":{"role":"user","content":"hello"}}`,
		`{"type":"user","uuid":`,                                                       // cut short
		`{"type":"user","uuid":"b","x":` + deep + `}`,                                  // too deep
		`{"type":"user","uuid":"c","timestamp":"2031-01-10T15:00:00Z","resetsAt":NaN}`, // not a finite number
		`{"type":5,"uuid":"d"}`,                                                        // another shape
		`{"type":"user","uuid":"e","pad":"` + strings.Repeat("z", 2000) + `"}`,         // past the line bound
		`{"type":"assistant","uuid":"f","timestamp":"2031-01-10T15:01:00Z","message":{"role":"assistant","model":"m","content":[{"type":"text","text":"done"}]}}`,
	}
	p := filepath.Join(t.TempDir(), "s.jsonl")
	writeFile(t, p, strings.Join(lines, "\n")+"\n", time.Time{})
	odd, n := 0, 0
	err := EachClaudeEntry(rowFor(t, agentid.ClaudeCode), p, nil, Sink{Odd: func() { odd++ }, Entry: func(ConversationEntry) { n++ }})
	if err != nil {
		t.Fatal(err)
	}
	if odd != 5 || n != 2 {
		t.Fatalf("got %d odd lines and %d entries, want 5 and 2", odd, n)
	}
}

func TestClassifyEntryGivesEveryClass(t *testing.T) {
	at := time.Date(2031, 1, 10, 15, 0, 0, 0, time.UTC)
	claude := rowFor(t, agentid.ClaudeCode)
	codex := rowFor(t, agentid.Codex)
	gemini := rowFor(t, agentid.Gemini)
	fields := ErrorEntry(agentid.ClaudeCode, at, "You've reached your Fable limit. (error rate_limit, status 429)")
	fields.Limit = EntryLimit{Class: QuotaExhausted, ResetsAt: at.Add(3 * time.Hour).Unix(), Window: "seven_day"}
	cases := []struct {
		name string
		row  LimitRow
		e    ConversationEntry
		want EntryFacts
	}{
		{"usage limit from the line's fields", claude, fields,
			EntryFacts{Class: ClassUsageLimit, ResetsAt: at.Add(3 * time.Hour).Unix(), Window: "seven_day", Model: "fable"}},
		{"usage limit from the text", claude, ErrorEntry(agentid.ClaudeCode, at, "You've hit your Opus limit · resets 6pm (UTC)"),
			EntryFacts{Class: ClassUsageLimit, ResetsAt: at.Add(3 * time.Hour).Unix(), Model: "opus"}},
		{"short rate limit", claude, ErrorEntry(agentid.ClaudeCode, at, "Too many requests (error rate_limit, status 429)"),
			EntryFacts{Class: ClassRateLimit}},
		{"billing stop", claude, ErrorEntry(agentid.ClaudeCode, at, "Credit balance is too low"),
			EntryFacts{Class: ClassBilling}},
		{"overload", claude, ErrorEntry(agentid.ClaudeCode, at, "Overloaded (error overloaded_error, status 529)"),
			EntryFacts{Class: ClassOverload}},
		{"sign-in line that says reached its time limit", claude,
			ErrorEntry(agentid.ClaudeCode, at, "Your sign-in session reached its time limit. Please run /login. (error authentication_error, status 401)"),
			EntryFacts{Class: ClassOther}},
		{"model not found", claude, ErrorEntry(agentid.ClaudeCode, at, "model not found (error not_found_error, status 404)"),
			EntryFacts{Class: ClassOther}},
		{"codex usage limit", codex, ErrorEntry(agentid.Codex, at, "You've hit your usage limit. Try again in 2 hours."),
			EntryFacts{Class: ClassUsageLimit, ResetsAt: at.Add(2 * time.Hour).Unix()}},
		{"gemini daily quota", gemini, ErrorEntry(agentid.Gemini, at, "You have exhausted your daily quota"),
			EntryFacts{Class: ClassUsageLimit}},
		{"not an error", claude, ConversationEntry{Role: ConversationAssistant, Kind: ConversationAssistant, Text: "You've hit your limit", At: at},
			EntryFacts{}},
		{"a reset earlier than its own line", claude, func() ConversationEntry {
			e := fields
			e.Limit.ResetsAt = at.Add(-time.Minute).Unix()
			return e
		}(), EntryFacts{Class: ClassUsageLimit, Window: "seven_day", Model: "fable"}},
	}
	for _, c := range cases {
		if got := ClassifyEntry(c.row, c.e, nil); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestClassifyEntryReadsAZoneNamedReset(t *testing.T) {
	claude := rowFor(t, agentid.ClaudeCode)
	cases := []struct {
		name string
		at   time.Time
		text string
		want time.Time
	}{
		{"zone with no daylight saving", time.Date(2031, 1, 10, 6, 0, 0, 0, time.UTC),
			"You've hit your limit · resets 3pm (Asia/Kolkata)", time.Date(2031, 1, 10, 9, 30, 0, 0, time.UTC)},
		{"daylight saving zone in winter", time.Date(2031, 1, 10, 12, 0, 0, 0, time.UTC),
			"You've hit your limit · resets 3pm (America/New_York)", time.Date(2031, 1, 10, 20, 0, 0, 0, time.UTC)},
		{"daylight saving zone in summer", time.Date(2031, 7, 10, 12, 0, 0, 0, time.UTC),
			"You've hit your limit · resets 3pm (America/New_York)", time.Date(2031, 7, 10, 19, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		got := ClassifyEntry(claude, ErrorEntry(agentid.ClaudeCode, c.at, c.text), nil)
		if got.Class != ClassUsageLimit || got.ResetsAt != c.want.Unix() {
			t.Errorf("%s: got %+v, want reset %v", c.name, got, c.want)
		}
	}
}

func TestCodexLimitSnapshotsCountTheCrossCheck(t *testing.T) {
	since := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	now := since.Add(30 * 24 * time.Hour)
	body := strings.Join([]string{
		`{"timestamp":"2031-01-10T15:00:00Z","type":"session_meta","payload":{"id":"x","cwd":"/w"}}`,
		`{"timestamp":"2031-01-10T15:01:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100.0},"secondary":{"used_percent":40},"rate_limit_reached_type":"primary","spend_control_reached":true}}}`,
		`{"timestamp": "2031-01-10T15:02:00Z", "type": "event_msg", "payload": {"type": "token_count", "rate_limits": {"primary": {"used_percent": 101}, "secondary": {"used_percent": 100}, "rate_limit_reached_type": null}}}`,
		`{"timestamp":"2030-12-30T15:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100},"rate_limit_reached_type":"primary"}}}`,
	}, "\n") + "\n"
	p := filepath.Join(t.TempDir(), "rollout-1.jsonl")
	writeFile(t, p, body, time.Time{})
	got, err := CodexLimitSnapshots(p, since, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := (SnapshotCounts{ReachedType: 1, SpendControl: 1, WindowsSpent: 3}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	sub := filepath.Join(t.TempDir(), "rollout-2.jsonl")
	writeFile(t, sub, strings.Replace(body, `"cwd":"/w"`, `"cwd":"/w","source":{"subagent":"review"}`, 1), time.Time{})
	if got, err := CodexLimitSnapshots(sub, since, now); err != nil || got != (SnapshotCounts{}) {
		t.Fatalf("a subagent rollout counts nothing: got %+v, %v", got, err)
	}
	if err := EachCodexEntry(sub, Sink{}); !errors.Is(err, ErrSidechainSession) {
		t.Fatalf("a subagent rollout is skipped when read: got %v", err)
	}
}

func TestWorkDirAndSessionRef(t *testing.T) {
	dir := t.TempDir()
	claude := filepath.Join(dir, "projects", "-w-a", "abc.jsonl")
	writeFile(t, claude, `{"type":"summary"}`+"\n"+`{"type":"user","cwd":"/w/a","timestamp":"2031-01-10T15:00:00Z"}`+"\n", time.Time{})
	if got, err := ClaudeWorkDir(claude); err != nil || got != "/w/a" {
		t.Errorf("claude work folder = %q, %v", got, err)
	}
	if got := ClaudeSessionRef(claude); got != "abc" {
		t.Errorf("claude session ref = %q", got)
	}
	if got, err := firstLineTime(claude); err != nil || !got.Equal(time.Date(2031, 1, 10, 15, 0, 0, 0, time.UTC)) {
		t.Errorf("first entry time = %v, %v", got, err)
	}
	codex := filepath.Join(dir, "rollout-1.jsonl")
	writeFile(t, codex, `{"timestamp":"2031-01-10T15:00:00Z","type":"session_meta","payload":{"id":"cid","cwd":"/w/b"}}`+"\n", time.Time{})
	if got, err := CodexWorkDir(codex); err != nil || got != "/w/b" {
		t.Errorf("codex work folder = %q, %v", got, err)
	}
	gem := filepath.Join(dir, "gemini")
	chat := filepath.Join(gem, "tmp", "slug1", "chats", "session-1.jsonl")
	writeFile(t, chat, `{"sessionId":"gid"}`+"\n", time.Time{})
	writeFile(t, filepath.Join(gem, "projects.json"), `{"projects":{"/w/c":"slug1"}}`, time.Time{})
	if got, err := GeminiWorkDir(chat); err != nil || got != "/w/c" {
		t.Errorf("gemini work folder from the registry = %q, %v", got, err)
	}
	writeFile(t, filepath.Join(gem, "tmp", "slug1", ".project_root"), "/w/d\n", time.Time{})
	if got, err := GeminiWorkDir(chat); err != nil || got != "/w/d" {
		t.Errorf("gemini work folder from the marker = %q, %v", got, err)
	}
}

// TestAnUnreadableCodexSessionsFolderIsAnError: a sessions folder that exists but cannot be read
// is an error, as Claude Code's projects folder is, so Codex shows as unreadable rather than as
// having no sessions. A missing sessions folder still lists none.
func TestAnUnreadableCodexSessionsFolderIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder whatever its mode")
	}
	dir := t.TempDir()
	if files, err := ListCodexSessions(dir, time.Time{}); err != nil || len(files) != 0 {
		t.Fatalf("no sessions folder: %v %v", files, err)
	}
	for _, sub := range []string{"sessions", "projects"} {
		p := filepath.Join(dir, sub)
		if err := os.Mkdir(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o700) })
	}
	if _, err := ListCodexSessions(dir, time.Time{}); err == nil {
		t.Error("Codex: an unreadable sessions folder lists no sessions and no error")
	}
	if _, err := ListClaudeSessions(dir, time.Time{}); err == nil {
		t.Error("Claude Code: an unreadable projects folder lists no sessions and no error")
	}
}

// TestALinkedCodexSessionsFolder: the sessions folder may be a link. A link to a readable
// folder lists its rollouts under the sessions path the person knows, a link to nothing lists
// none, and a regular file or a link to a folder that cannot be read is an error.
func TestALinkedCodexSessionsFolder(t *testing.T) {
	rollout := func(t *testing.T, dir string) {
		t.Helper()
		day := filepath.Join(dir, "2031", "01", "15")
		if err := os.MkdirAll(day, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(day, "rollout-a.jsonl"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("a link to a readable folder", func(t *testing.T) {
		home, target := t.TempDir(), t.TempDir()
		rollout(t, target)
		if err := os.Symlink(target, filepath.Join(home, "sessions")); err != nil {
			t.Fatal(err)
		}
		files, err := ListCodexSessions(home, time.Time{})
		want := filepath.Join(home, "sessions", "2031", "01", "15", "rollout-a.jsonl")
		if err != nil || len(files) != 1 || files[0].Path != want {
			t.Fatalf("files %+v, err %v, want %s", files, err, want)
		}
	})
	t.Run("a link below the sessions folder is not followed", func(t *testing.T) {
		home, target := t.TempDir(), t.TempDir()
		rollout(t, target)
		if err := os.Mkdir(filepath.Join(home, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(home, "sessions", "2031")); err != nil {
			t.Fatal(err)
		}
		if files, err := ListCodexSessions(home, time.Time{}); err != nil || len(files) != 0 {
			t.Fatalf("files %+v, err %v", files, err)
		}
	})
	t.Run("a link to nothing", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Symlink(filepath.Join(home, "gone"), filepath.Join(home, "sessions")); err != nil {
			t.Fatal(err)
		}
		if files, err := ListCodexSessions(home, time.Time{}); err != nil || len(files) != 0 {
			t.Fatalf("files %+v, err %v", files, err)
		}
	})
	t.Run("a regular file", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "sessions"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ListCodexSessions(home, time.Time{}); err == nil {
			t.Fatal("a sessions file lists no sessions and no error")
		}
	})
	t.Run("a link to a folder that cannot be read", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a folder whatever its mode")
		}
		home, target := t.TempDir(), t.TempDir()
		rollout(t, target)
		if err := os.Chmod(target, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(target, 0o700) })
		if err := os.Symlink(target, filepath.Join(home, "sessions")); err != nil {
			t.Fatal(err)
		}
		if _, err := ListCodexSessions(home, time.Time{}); err == nil {
			t.Fatal("an unreadable linked folder lists no sessions and no error")
		}
	})
}
