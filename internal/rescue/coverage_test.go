package rescue

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The window of corpusOptions runs from 2030-12-21T12:00:00Z to 2031-01-20T12:00:00Z. Each
// case writes made-up session files to a temporary home and sets each file's change time to
// its last line, as the agent would have left it.

// coverageHome is a temporary home with a Claude Code and a Codex config folder.
type coverageHome struct {
	t    *testing.T
	home string
}

func newCoverageHome(t *testing.T) coverageHome {
	t.Helper()
	h := coverageHome{t: t, home: t.TempDir()}
	for _, d := range []string{".claude/projects", ".codex/sessions"} {
		if err := os.MkdirAll(filepath.Join(h.home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// write writes one file whose lines are the given JSON lines, changed at modified.
func (h coverageHome) write(rel string, modified time.Time, lines ...string) {
	h.t.Helper()
	p := filepath.Join(h.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chtimes(p, modified, modified); err != nil {
		h.t.Fatal(err)
	}
}

// claude writes a Claude Code session that runs from first to last.
func (h coverageHome) claude(name string, first, last time.Time) {
	h.t.Helper()
	h.write(filepath.Join(".claude", "projects", "-work-cover", name+".jsonl"), last,
		fmt.Sprintf(`{"type":"user","uuid":"%s-u","timestamp":%q,"cwd":"/work/cover","sessionId":"x","message":{"role":"user","content":"Hello"}}`, name, first.Format(time.RFC3339)),
		fmt.Sprintf(`{"type":"assistant","uuid":"%s-a","timestamp":%q,"message":{"role":"assistant","model":"claude-fable-5-2","content":[{"type":"text","text":"Hi."}]}}`, name, last.Format(time.RFC3339)))
}

// codex writes a Codex rollout that runs from first to last.
func (h coverageHome) codex(name string, first, last time.Time) {
	h.t.Helper()
	h.write(filepath.Join(".codex", "sessions", first.Format("2006/01/02"), "rollout-"+name+".jsonl"), last,
		fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"%s","cwd":"/work/cover","originator":"codex_cli_rs"}}`, first.Format(time.RFC3339), name),
		fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-x"}}`, last.Format(time.RFC3339)))
}

func (h coverageHome) sources() []Source {
	readers := map[string]sessionlog.FileReader{}
	for _, r := range sessionlog.FileReaders() {
		readers[r.Agent] = r
	}
	return []Source{
		{Reader: readers[agentid.ClaudeCode], ConfigDir: filepath.Join(h.home, ".claude")},
		{Reader: readers[agentid.Codex], ConfigDir: filepath.Join(h.home, ".codex")},
	}
}

// scanCoverage scans the home and checks the scan equals a full parse.
func scanCoverage(t *testing.T, h coverageHome) Report {
	t.Helper()
	scan := Scan(h.sources(), corpusOptions(t))
	full := FullParse(h.sources(), corpusOptions(t))
	for _, r := range []*Report{&scan, &full} {
		for i := range r.Agents {
			r.Agents[i].Files.FirstPass, r.Agents[i].Files.SecondPass = 0, 0
		}
	}
	if !reflect.DeepEqual(scan, full) {
		t.Fatalf("the scan differs from a full parse:\nscan %+v\nfull %+v", scan.Agents, full.Agents)
	}
	return scan
}

func wantLogsStart(t *testing.T, a AgentReport, want string) {
	t.Helper()
	switch {
	case want == "" && a.LogsStart != nil:
		t.Fatalf("%s: logs start %s, want none", a.Agent, a.LogsStart)
	case want == "":
	case a.LogsStart == nil:
		t.Fatalf("%s: no logs start, want %s", a.Agent, want)
	case !a.LogsStart.Equal(tm(t, want)):
		t.Fatalf("%s: logs start %s, want %s", a.Agent, a.LogsStart, want)
	}
}

// TestLogsStartInsideTheWindow: logs that start inside the window say so on the first screen,
// in the shared text and in --json, with the whole days from the start to now.
func TestLogsStartInsideTheWindow(t *testing.T) {
	h := newCoverageHome(t)
	h.claude("a1", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
	h.claude("a2", tm(t, "2031-01-15T09:00:00Z"), tm(t, "2031-01-15T10:00:00Z"))
	rep := scanCoverage(t, h)
	wantLogsStart(t, rep.Agents[0], "2031-01-11T09:00:00Z")
	line := "Claude Code logs here start on Sat 11 Jan, so its figures cover 9 days."
	o := kolkata(t)
	for name, out := range map[string][]byte{"card": RenderCard(rep, o), "share": RenderShare(rep, o)} {
		if !strings.Contains(string(out), line) {
			t.Fatalf("%s does not say when the logs start:\n%s", name, out)
		}
	}
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(js, &got); err != nil {
		t.Fatal(err)
	}
	if got.Agents[0]["logs_start"] != "2031-01-11T09:00:00Z" {
		t.Fatalf("--json logs_start = %v", got.Agents[0]["logs_start"])
	}
}

// TestLogsOlderThanTheWindow: a session file changed before the window starts proves the logs
// reach back past it, and so does a file in the window whose first entry is older than the
// window. Neither prints anything new.
func TestLogsOlderThanTheWindow(t *testing.T) {
	t.Run("older file", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("old", tm(t, "2030-12-01T09:00:00Z"), tm(t, "2030-12-01T10:00:00Z"))
		h.claude("new", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		rep := scanCoverage(t, h)
		wantLogsStart(t, rep.Agents[0], "")
		if strings.Contains(string(RenderCard(rep, kolkata(t))), "logs here start") {
			t.Fatal("the screen says the logs start inside the window")
		}
	})
	t.Run("long session", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("long", tm(t, "2030-12-20T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		rep := scanCoverage(t, h)
		wantLogsStart(t, rep.Agents[0], "")
	})
}

// TestLogsStartDiffersByAgent: each agent row is judged on its own logs.
func TestLogsStartDiffersByAgent(t *testing.T) {
	h := newCoverageHome(t)
	h.claude("old", tm(t, "2030-12-01T09:00:00Z"), tm(t, "2030-12-01T10:00:00Z"))
	h.claude("new", tm(t, "2031-01-18T09:00:00Z"), tm(t, "2031-01-18T10:00:00Z"))
	h.codex("c1", tm(t, "2031-01-14T09:00:00Z"), tm(t, "2031-01-14T09:30:00Z"))
	rep := scanCoverage(t, h)
	wantLogsStart(t, rep.Agents[0], "")
	wantLogsStart(t, rep.Agents[1], "2031-01-14T09:00:00Z")
	card := string(RenderCard(rep, kolkata(t)))
	if strings.Contains(card, "Claude Code logs here start") || !strings.Contains(card, "Codex logs here start on Tue 14 Jan, so its figures cover 6 days.") {
		t.Fatalf("the screen gets the agents' logs wrong:\n%s", card)
	}
	js, err := RenderJSON(rep, kolkata(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `"logs_start": null`) || !strings.Contains(string(js), `"logs_start": "2031-01-14T09:00:00Z"`) {
		t.Fatalf("--json gets the agents' logs wrong:\n%s", js)
	}
}

// TestLogsStartAtTheWindowStart: a file changed exactly at the window start is in the window,
// and logs that start exactly then cover the whole window. A second later they do not.
func TestLogsStartAtTheWindowStart(t *testing.T) {
	since := tm(t, "2030-12-21T12:00:00Z")
	t.Run("exactly at the start", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("edge", since, since)
		rep := scanCoverage(t, h)
		if rep.Agents[0].Files.Listed != 1 {
			t.Fatalf("the file at the window start was not listed: %+v", rep.Agents[0].Files)
		}
		wantLogsStart(t, rep.Agents[0], "")
	})
	t.Run("a second later", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("edge", since.Add(time.Second), since.Add(time.Second))
		rep := scanCoverage(t, h)
		wantLogsStart(t, rep.Agents[0], "2030-12-21T12:00:01Z")
		if card := string(RenderCard(rep, kolkata(t))); !strings.Contains(card, "so its figures cover 29 days.") {
			t.Fatalf("the screen does not round the days down:\n%s", card)
		}
	})
}

// TestLogsStartDayIsTheLocalDay: the day shown is the local day, as every time on the screen.
func TestLogsStartDayIsTheLocalDay(t *testing.T) {
	h := newCoverageHome(t)
	h.claude("late", tm(t, "2031-01-10T20:00:00Z"), tm(t, "2031-01-10T21:00:00Z"))
	rep := scanCoverage(t, h)
	if card := string(RenderCard(rep, kolkata(t))); !strings.Contains(card, "start on Sat 11 Jan,") {
		t.Fatalf("Kolkata, where it is past midnight, shows another day:\n%s", card)
	}
	if card := string(RenderCard(rep, Render{Zone: time.UTC})); !strings.Contains(card, "start on Fri 10 Jan,") {
		t.Fatalf("UTC shows another day:\n%s", card)
	}
}

// TestLogsStartTodayAndNoLogs: logs from under a day say so, and an agent with no logs, or
// no config folder, keeps today's screen.
func TestLogsStartTodayAndNoLogs(t *testing.T) {
	h := newCoverageHome(t)
	h.claude("today", tm(t, "2031-01-20T09:00:00Z"), tm(t, "2031-01-20T09:30:00Z"))
	rep := scanCoverage(t, h)
	wantLogsStart(t, rep.Agents[0], "2031-01-20T09:00:00Z")
	wantLogsStart(t, rep.Agents[1], "")
	card := string(RenderCard(rep, kolkata(t)))
	if !strings.Contains(card, "Claude Code logs here start on Mon 20 Jan, so its figures cover under a day.") || strings.Contains(card, "Codex logs") {
		t.Fatalf("screen:\n%s", card)
	}
	src := h.sources()
	src[1].ConfigDir = filepath.Join(h.home, "absent")
	missing := Scan(src, corpusOptions(t))
	if missing.Agents[1].Status != StatusConfigMissing {
		t.Fatalf("status = %s", missing.Agents[1].Status)
	}
	wantLogsStart(t, missing.Agents[1], "")
}

// TestLogsStartOnlyFromFilesRead: a file that could not be read never sets where the logs
// start, and a source that read no session has no logs start and no note. A Codex subagent
// rollout counts as a log only when the source read a session.
func TestLogsStartOnlyFromFilesRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	unreadable := func(t *testing.T, h coverageHome, rel string) {
		t.Helper()
		p := filepath.Join(h.home, rel)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	}
	subagent := func(h coverageHome, name string, first, last time.Time) {
		h.write(filepath.Join(".codex", "sessions", first.Format("2006/01/02"), "rollout-"+name+".jsonl"), last,
			fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"%s","cwd":"/work/cover","originator":"codex_cli_rs","source":{"subagent":"review"}}}`, first.Format(time.RFC3339), name),
			fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-x"}}`, last.Format(time.RFC3339)))
	}
	noNote := func(t *testing.T, rep Report) {
		t.Helper()
		if strings.Contains(string(RenderCard(rep, kolkata(t))), "logs here start") {
			t.Fatalf("the screen says when the logs start:\n%s", RenderCard(rep, kolkata(t)))
		}
		js, err := RenderJSON(rep, kolkata(t))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Agents []map[string]any `json:"agents"`
		}
		if err := json.Unmarshal(js, &got); err != nil {
			t.Fatal(err)
		}
		for _, a := range got.Agents {
			if v, ok := a["logs_start"]; !ok || v != nil {
				t.Fatalf("--json logs_start = %v, want null", v)
			}
		}
	}
	t.Run("only an unreadable file", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("gone", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		unreadable(t, h, filepath.Join(".claude", "projects", "-work-cover", "gone.jsonl"))
		rep := scanCoverage(t, h)
		wantLogsStart(t, rep.Agents[0], "")
		noNote(t, rep)
	})
	t.Run("only a subagent rollout", func(t *testing.T) {
		h := newCoverageHome(t)
		subagent(h, "sub", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		rep := scanCoverage(t, h)
		if rep.Agents[1].Agent != agentid.Codex || rep.Agents[1].Files.Sidechains != 1 {
			t.Fatalf("codex files = %+v", rep.Agents[1].Files)
		}
		wantLogsStart(t, rep.Agents[1], "")
		noNote(t, rep)
	})
	t.Run("a subagent rollout with a session", func(t *testing.T) {
		h := newCoverageHome(t)
		subagent(h, "sub", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		h.codex("main", tm(t, "2031-01-15T09:00:00Z"), tm(t, "2031-01-15T10:00:00Z"))
		wantLogsStart(t, scanCoverage(t, h).Agents[1], "2031-01-11T10:00:00Z")
	})
	t.Run("readable sessions and an older unreadable file", func(t *testing.T) {
		h := newCoverageHome(t)
		h.claude("old", tm(t, "2031-01-05T09:00:00Z"), tm(t, "2031-01-05T10:00:00Z"))
		unreadable(t, h, filepath.Join(".claude", "projects", "-work-cover", "old.jsonl"))
		h.claude("a1", tm(t, "2031-01-11T09:00:00Z"), tm(t, "2031-01-11T10:00:00Z"))
		h.claude("a2", tm(t, "2031-01-15T09:00:00Z"), tm(t, "2031-01-15T10:00:00Z"))
		rep := scanCoverage(t, h)
		if rep.Agents[0].Files.Skipped != 1 {
			t.Fatalf("claude files = %+v", rep.Agents[0].Files)
		}
		wantLogsStart(t, rep.Agents[0], "2031-01-11T09:00:00Z")
	})
}
