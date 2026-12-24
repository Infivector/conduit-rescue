package rescue

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// TestNoOutputNamesAnAgentThatIsNotPublic: an agent Conduit does not name in public appears in
// no screen and not in --json, even when its sessions were read and cut off. The test makes
// its hidden agents up and hands them to the screens through Render.Agents, so it checks the
// same rule where the declared rows hold no hidden agent, as in the public copy.
func TestNoOutputNamesAnAgentThatIsNotPublic(t *testing.T) {
	var agents []sessionlog.AgentRow
	for _, r := range sessionlog.AgentRows() {
		if r.Public {
			agents = append(agents, r)
		}
	}
	claude, ok := sessionlog.AgentRowByID(agentid.ClaudeCode)
	if !ok {
		t.Fatal("no row for Claude Code")
	}
	hidden := []sessionlog.AgentRow{
		{ID: "made-up-hidden", Name: "Made Up Hidden", Binary: "made-up-bin", Rescue: true, LimitText: claude.LimitText, RefFormat: claude.RefFormat},
		{ID: "other-hidden", Name: "Other Hidden Agent", Binary: "other-bin", LimitText: claude.LimitText},
	}
	agents = append(agents, hidden...)
	var srcs []SourceEvents
	var plan []PlanRow
	srcs = append(srcs, withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "pub").src(agentid.ClaudeCode, "c"), 1))
	plan = append(plan, PlanRow{Agent: agentid.ClaudeCode, Status: StatusCounted, Files: 1})
	for _, r := range hidden {
		srcs = append(srcs, withFiles(newB(t).user(0, "2031-01-11T09:00:00Z").
			limit(0, "2031-01-11T10:00:00Z", "2031-01-11T13:00:00Z", r.ID).src(r.ID, r.ID), 3))
		plan = append(plan, PlanRow{Agent: r.ID, Status: StatusCounted, Files: 3})
	}
	rep := count(t, nil, srcs...)
	for i := range rep.Agents {
		rep.Agents[i].CutOffSessions[0].SessionRef = "s" + strconv.Itoa(i)
	}
	o := kolkata(t)
	o.Agents = agents
	o.Read = []string{agentid.ClaudeCode}
	for _, r := range hidden {
		o.Read = append(o.Read, r.ID)
	}
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	rows := ListRows(rep, func(string) bool { return true })
	outputs := map[string]string{
		"first screen": string(RenderCard(rep, o)), "shared text": string(RenderShare(rep, o)), "json": string(js),
		"list": string(RenderList(rows, rep, true, o)), "dry run": string(RenderDryRun(plan, 30, o)),
	}
	// With none of them read, they would be named as not read instead.
	o.Read = []string{agentid.ClaudeCode}
	js, err = RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	outputs["first screen, not read"] = string(RenderCard(rep, o))
	outputs["json, not read"] = string(js)
	for name, out := range outputs {
		if !strings.Contains(out, "Claude Code") && !strings.Contains(out, agentid.ClaudeCode) {
			t.Fatalf("%s does not name the public agent:\n%s", name, out)
		}
		for _, r := range hidden {
			if strings.Contains(out, r.Name) || strings.Contains(out, r.ID) || strings.Contains(out, r.Binary) {
				t.Errorf("%s names %s, which Conduit does not name in public", name, r.Name)
			}
		}
	}
}

// TestCutOffCountsSessions: a session cut off twice is one session in the first screen's
// column and sentence, in --json and in the list with every session, and two stops in --json.
func TestCutOffCountsSessions(t *testing.T) {
	x := newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").
		reply(0, "2031-01-10T13:10:00Z").
		limit(0, "2031-01-11T15:00:00Z", "2031-01-11T19:00:00Z", "b").
		user(1, "2031-01-12T09:00:00Z").limit(1, "2031-01-12T10:00:00Z", "2031-01-12T12:00:00Z", "c")
	rep := count(t, nil, withFiles(x.src(agentid.ClaudeCode, "a"), 2))
	rep.Agents[0].CutOffSessions[0].SessionRef = "one"
	rep.Agents[0].CutOffSessions[1].SessionRef = "one"
	rep.Agents[0].CutOffSessions[2].SessionRef = "two"
	if rep.Agents[0].CutOff.CutOff != 3 {
		t.Fatalf("stops = %d, want 3", rep.Agents[0].CutOff.CutOff)
	}
	o := kolkata(t)
	card := string(RenderCard(rep, o))
	if !strings.Contains(card, "  Claude Code          2      3 (Fable)                  2     ") {
		t.Errorf("the column does not count 2 sessions:\n%s", card)
	}
	if !strings.Contains(card, "Hit a usage limit 3 times. 2 sessions were cut off mid-task.") {
		t.Errorf("the sentence does not count 2 sessions:\n%s", card)
	}
	if n := len(ListRows(rep, func(string) bool { return true })); n != 2 {
		t.Errorf("the list with every session has %d rows, want 2", n)
	}
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	var got PublicReport
	if err := json.Unmarshal(js, &got); err != nil {
		t.Fatal(err)
	}
	if c := got.Agents[0].CutOff; c.Sessions != 2 || c.Stops != 3 {
		t.Errorf("json cut_off = %+v, want 2 sessions and 3 stops", c)
	}
}

// TestAMachineWithGeminiLogsNeverNamesGemini: the free command does not cover Gemini CLI. On
// a home holding Gemini CLI sessions that a limit cut
// off, the command's sources leave Gemini out and no mode names it.
func TestAMachineWithGeminiLogsNeverNamesGemini(t *testing.T) {
	home := corpusHome(t)
	var gemini sessionlog.FileReader
	for _, r := range sessionlog.FileReaders() {
		if r.Agent == agentid.Gemini {
			gemini = r
		}
	}
	if files, err := gemini.List(filepath.Join(home, ".gemini"), tm(t, "2030-12-01T00:00:00Z")); err != nil || len(files) == 0 {
		t.Fatalf("the corpus must hold Gemini CLI sessions: %d files, %v", len(files), err)
	}
	src := Sources(func(string) string { return "" }, func() (string, error) { return home, nil })
	for _, s := range src {
		if s.Reader.Agent == agentid.Gemini {
			t.Fatal("the command's sources read Gemini CLI")
		}
	}
	opt := corpusOptions(t)
	rep := Scan(src, opt)
	o := kolkata(t)
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	rows := ListRows(rep, func(string) bool { return true })
	AddTitles(rows, src)
	// A Gemini report made by hand is left out too, as is a dry run row.
	withGemini := Scan(corpusSources(t, home), opt)
	gjs, err := RenderJSON(withGemini, o)
	if err != nil {
		t.Fatal(err)
	}
	grows := ListRows(withGemini, func(string) bool { return true })
	outputs := map[string][]byte{
		"first screen": RenderCard(rep, o), "shared text": RenderShare(rep, o), "json": js,
		"list": RenderList(rows, rep, true, o), "dry run": RenderDryRun(Plan(src, opt), opt.Days, o),
		"first screen, Gemini read": RenderCard(withGemini, o), "json, Gemini read": gjs,
		"list, Gemini read":      RenderList(grows, withGemini, true, o),
		"dry run, Gemini listed": RenderDryRun(Plan(corpusSources(t, home), opt), opt.Days, o),
	}
	for name, out := range outputs {
		if !strings.Contains(string(out), "Claude Code") && !strings.Contains(string(out), agentid.ClaudeCode) {
			t.Fatalf("%s names no agent at all:\n%s", name, out)
		}
		if strings.Contains(strings.ToLower(string(out)), "gemini") {
			t.Errorf("%s names Gemini:\n%s", name, out)
		}
	}
}
