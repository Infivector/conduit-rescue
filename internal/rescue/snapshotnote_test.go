package rescue

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// snapshotSources are a Claude Code source with one limit and a Codex source whose usage
// figures say a limit was reached while its session files hold no limit line. snap sets them.
func snapshotSources(t *testing.T, snap sessionlog.SnapshotCounts) []SourceEvents {
	c := withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").
		reply(0, "2031-01-10T13:30:00Z").src(agentid.ClaudeCode, "a"), 4)
	x := withFiles(newB(t).user(0, "2031-01-11T09:00:00Z").reply(0, "2031-01-11T09:01:00Z").src(agentid.Codex, "b"), 3)
	x.Snapshots = &snap
	return []SourceEvents{c, x}
}

func codexOf(t *testing.T, p PublicReport) PublicAgent {
	t.Helper()
	for _, a := range p.Agents {
		if a.Agent == agentid.Codex {
			return a
		}
	}
	t.Fatal("no Codex agent in the JSON")
	return PublicAgent{}
}

// TestCodexFiguresWithNoLimitLineGetANote: when an agent's own usage figures say a limit was
// reached and its session files hold no limit line, the first screen and the shared text say
// limits may be missing, naming the agent from its row.
func TestCodexFiguresWithNoLimitLineGetANote(t *testing.T) {
	o := kolkata(t)
	rep := count(t, nil, snapshotSources(t, sessionlog.SnapshotCounts{ReachedType: 2, WindowsSpent: 1})...)
	golden(t, "case-snapshots-no-limit-line", RenderCard(rep, o))
	name := o.nameOf(agentid.Codex)
	want := name + "'s own usage figures show a limit was reached"
	for label, out := range map[string][]byte{"card": RenderCard(rep, o), "share": RenderShare(rep, o)} {
		if !strings.Contains(string(out), want) {
			t.Errorf("%s has no note:\n%s", label, out)
		}
	}
	for _, snap := range []sessionlog.SnapshotCounts{{ReachedType: 1}, {SpendControl: 1}, {WindowsSpent: 1}} {
		rep := count(t, nil, snapshotSources(t, snap)...)
		if !strings.Contains(string(RenderCard(rep, o)), want) {
			t.Errorf("%+v: no note", snap)
		}
	}
	// No note with no figure, or with a limit line in the logs.
	quiet := count(t, nil, snapshotSources(t, sessionlog.SnapshotCounts{})...)
	if strings.Contains(string(RenderCard(quiet, o)), want) {
		t.Error("a note with no figure set")
	}
	home := corpusHome(t)
	corpus := Scan(corpusSources(t, home), corpusOptions(t))
	if strings.Contains(string(RenderCard(corpus, o)), "own usage figures") {
		t.Error("a note for an agent whose session files hold a limit line")
	}
}

// TestCodexFiguresWithNoLimitLineInJSON: --json marks the agent, and leaves the field out
// when it is false.
func TestCodexFiguresWithNoLimitLineInJSON(t *testing.T) {
	o := kolkata(t)
	rep := count(t, nil, snapshotSources(t, sessionlog.SnapshotCounts{SpendControl: 1})...)
	if !codexOf(t, Public(rep, o)).LimitOnlyInSnapshots {
		t.Error("the Codex agent is not marked")
	}
	b, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), `"limit_only_in_snapshots": true`) != 1 {
		t.Errorf("the JSON does not mark one agent:\n%s", b)
	}
	quiet := count(t, nil, snapshotSources(t, sessionlog.SnapshotCounts{})...)
	b, _ = RenderJSON(quiet, o)
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil || strings.Contains(string(b), "limit_only_in_snapshots") {
		t.Errorf("the field is not left out when false: %v\n%s", err, b)
	}
}
