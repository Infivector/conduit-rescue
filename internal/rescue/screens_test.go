package rescue

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// golden compares a screen with testdata/screens/<name>.txt. A change to a golden screen is
// made only with -update and read in the diff, because the first screen is what people post.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "screens", name+".txt")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update to write it)", name, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from %s:\n%s", name, path, got)
	}
}

// goldenEndingBlank compares a screen that ends with a blank line. Git's whitespace check
// refuses a blank line at the end of a file, so the file keeps the screen without its last
// line break and the test adds it back: the screen's own bytes are still pinned.
func goldenEndingBlank(t *testing.T, name string, got []byte) {
	t.Helper()
	if !bytes.HasSuffix(got, []byte("\n\n")) {
		t.Fatalf("%s no longer ends with a blank line: compare it with golden", name)
	}
	if *update {
		golden(t, name, got[:len(got)-1])
		return
	}
	want, err := os.ReadFile(filepath.Join("testdata", "screens", name+".txt"))
	if err != nil {
		t.Fatalf("%s: %v (run with -update to write it)", name, err)
	}
	if !bytes.Equal(got, append(want, '\n')) {
		t.Errorf("%s differs from its file:\n%s", name, got)
	}
}

func kolkata(t *testing.T) Render { return Render{Zone: zone(t, "Asia/Kolkata")} }

// withFiles sets how many session files a source listed.
func withFiles(s SourceEvents, n int) SourceEvents {
	s.Files.Listed = n
	return s
}

// TestScreensOnTheCorpus: the first screen, the shared text, --json, the list with and
// without the picked-up sessions, titles and the dry run, on the made-up corpus.
func TestScreensOnTheCorpus(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)
	rep := Scan(src, corpusOptions(t))
	o := kolkata(t)
	golden(t, "corpus-card", RenderCard(rep, o))
	golden(t, "corpus-share", RenderShare(rep, o))
	narrow := o
	narrow.Width = 60
	golden(t, "corpus-card-60", RenderCard(rep, narrow))
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "corpus-json", js)
	// A key hashes the config folder's path, which is fixed on a machine. The test's home is
	// a new folder each run, so the keys are made from the path inside it.
	for i := range rep.Agents {
		rel, err := filepath.Rel(home, rep.Agents[i].ConfigDir)
		if err != nil {
			t.Fatal(err)
		}
		rep.Agents[i].ConfigDir = rel
	}
	rows := ListRows(rep, func(d string) bool { return d != "/work/beta" })
	golden(t, "corpus-list", RenderList(rows, rep, false, o))
	golden(t, "corpus-list-all", RenderList(rows, rep, true, o))
	AddTitles(rows, src)
	golden(t, "corpus-list-titles", RenderList(rows, rep, false, o))
	golden(t, "corpus-dry-run", RenderDryRun(Plan(src, corpusOptions(t)), 30, o))
}

// TestScreenCases: the first screen for each case the brief names.
func TestScreenCases(t *testing.T) {
	o := kolkata(t)
	one := func() SourceEvents {
		return withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
			limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").
			reply(0, "2031-01-10T13:30:00Z").src(agentid.ClaudeCode, "a"), 1)
	}
	cases := []struct {
		name string
		srcs func() []SourceEvents
	}{
		{"no-limits", func() []SourceEvents {
			c := withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").reply(0, "2031-01-10T09:01:00Z").src(agentid.ClaudeCode, "a"), 12)
			x := withFiles(newB(t).user(0, "2031-01-11T09:00:00Z").src(agentid.Codex, "b"), 3)
			return []SourceEvents{c, x}
		}},
		{"one-agent-missing", func() []SourceEvents {
			return []SourceEvents{one(), {Agent: agentid.Codex, Status: StatusConfigMissing}}
		}},
		{"not-counted", func() []SourceEvents {
			return []SourceEvents{one(), {Agent: agentid.Codex, Status: StatusConfigUnreadable}, {Agent: agentid.ClaudeCode, ConfigDir: "b", Status: StatusNotCounted}}
		}},
		{"no-reset", func() []SourceEvents {
			return []SourceEvents{withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "", "a").src(agentid.ClaudeCode, "a"), 4)}
		}},
		{"still-locked-out", func() []SourceEvents {
			return []SourceEvents{withFiles(newB(t).user(0, "2031-01-20T08:00:00Z").
				limit(0, "2031-01-20T09:00:00Z", "2031-01-20T15:00:00Z", "a").src(agentid.ClaudeCode, "a"), 2)}
		}},
		{"two-config-folders", func() []SourceEvents {
			second := withFiles(newB(t).user(0, "2031-01-12T09:00:00Z").
				limit(0, "2031-01-12T10:00:00Z", "2031-01-12T11:30:00Z", "b").src(agentid.ClaudeCode, "b"), 5)
			return []SourceEvents{one(), second}
		}},
		{"singular", func() []SourceEvents {
			s := one()
			s.Events = append(s.Events,
				Event{At: tm(t, "2031-01-11T09:00:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassRateLimit}},
				Event{At: tm(t, "2031-01-11T09:05:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassBilling}})
			return []SourceEvents{s}
		}},
		{"plural", func() []SourceEvents {
			x := newB(t)
			for i := 0; i < 3; i++ {
				day := string(rune('1' + i))
				x.user(i, "2031-01-1"+day+"T09:00:00Z").
					limit(i, "2031-01-1"+day+"T10:00:00Z", "2031-01-1"+day+"T12:00:00Z", "p"+day)
			}
			x.ev = append(x.ev,
				Event{At: tm(t, "2031-01-15T09:00:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassRateLimit}},
				Event{At: tm(t, "2031-01-15T09:01:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassRateLimit}},
				Event{At: tm(t, "2031-01-15T09:05:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassBilling}},
				Event{At: tm(t, "2031-01-15T09:06:00Z"), Kind: EventError, Facts: sessionlog.EntryFacts{Class: sessionlog.ClassBilling}})
			opus := x.src(agentid.ClaudeCode, "a")
			opus.Events[len(opus.Events)-5].Facts.Model = "opus"
			return []SourceEvents{withFiles(opus, 30)}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := count(t, nil, c.srcs()...)
			golden(t, "case-"+c.name, RenderCard(rep, o))
			if c.name == "still-locked-out" {
				golden(t, "case-"+c.name+"-list", RenderList(ListRows(rep, func(string) bool { return true }), rep, false, o))
			}
		})
	}
}

// TestCardHasNoTerminalCodeUnlessStyled: the first screen uses bold only when allowed, and the
// shared text never has a terminal code.
func TestCardHasNoTerminalCodeUnlessStyled(t *testing.T) {
	home := corpusHome(t)
	rep := Scan(corpusSources(t, home), corpusOptions(t))
	o := kolkata(t)
	if bytes.Contains(RenderCard(rep, o), []byte("\x1b")) {
		t.Fatal("an unstyled screen holds a terminal code")
	}
	o.Style = true
	if !bytes.Contains(RenderCard(rep, o), []byte("\x1b[1m")) {
		t.Fatal("a styled screen holds no bold")
	}
	if bytes.Contains(RenderShare(rep, o), []byte("\x1b")) {
		t.Fatal("the shared text holds a terminal code")
	}
}

// TestScreensFitTheWidth: no line of any screen is wider than 80 columns, and in ASCII mode
// every byte is ASCII.
func TestScreensFitTheWidth(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)
	rep := Scan(src, corpusOptions(t))
	o := kolkata(t)
	o.ASCII = true
	rows := ListRows(rep, func(string) bool { return true })
	rows[0].WorkDir = "/work/" + strings.Repeat("très-long-dossier-", 6)
	AddTitles(rows, src)
	for name, out := range map[string][]byte{
		"card": RenderCard(rep, o), "share": RenderShare(rep, o), "list": RenderList(rows, rep, true, o),
		"dry run": RenderDryRun(Plan(src, corpusOptions(t)), 30, o),
	} {
		for _, l := range strings.Split(string(out), "\n") {
			if textWidth(l) > DefaultWidth {
				t.Errorf("%s: a line is %d wide: %q", name, textWidth(l), l)
			}
		}
		for _, c := range out {
			if c > 0x7f {
				t.Fatalf("%s: a byte outside ASCII in ASCII mode", name)
			}
		}
	}
}
