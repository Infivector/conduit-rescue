package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/rescue"
)

func TestTheFirstScreenCountsTheCutOffSessions(t *testing.T) {
	h := newHome(t)
	h.standard()
	r := h.run(h.env())
	if r.code != rescue.ExitDone || r.stderr != "" {
		t.Fatalf("code %d, stderr %q", r.code, r.stderr)
	}
	for _, want := range []string{"Claude Code", "Codex", "2 sessions were cut off mid-task", rescue.CommandName + " list"} {
		if !strings.Contains(strings.Join(strings.Fields(r.stdout), " "), want) {
			t.Errorf("the first screen lacks %q:\n%s", want, r.stdout)
		}
	}
}

// TestUsageErrors: each wrong command line is exit 2, one plain sentence on standard error and
// nothing on standard output. A flag that does not apply to a verb is refused, never ignored.
func TestUsageErrors(t *testing.T) {
	h := newHome(t)
	h.standard()
	cases := map[string][]string{
		"unknown verb":           {"bogus"},
		"unknown option":         {"--nope"},
		"single dash option":     {"-x"},
		"days too large":         {"--days", "400"},
		"days zero":              {"--days=0"},
		"days not a number":      {"--days", "week"},
		"days with no value":     {"--days"},
		"to with no value":       {"resume", "1", "--to"},
		"a value on a switch":    {"--json=yes"},
		"two outputs":            {"--json", "--share"},
		"dry run and json":       {"--dry-run", "--json"},
		"print and dry run":      {"resume", "1", "--print", "--dry-run"},
		"json on list":           {"list", "--json"},
		"share on list":          {"list", "--share"},
		"titles on the card":     {"--titles"},
		"all on resume":          {"resume", "1", "--all"},
		"to on list":             {"list", "--to", "codex"},
		"print on the card":      {"--print"},
		"resume with no session": {"resume"},
		"resume with two":        {"resume", "1", "2"},
		"a word after list":      {"list", "extra"},
		"an unknown agent":       {"resume", "1", "--to", "nobody"},
		"an agent it cannot use": {"resume", "1", "--to", "gemini"},
	}
	for name, args := range cases {
		r := h.run(h.env(), args...)
		if r.code != rescue.ExitUsage || r.stdout != "" {
			t.Errorf("%s %q: code %d, stdout %q", name, args, r.code, r.stdout)
		}
		if lines := strings.Split(strings.TrimSuffix(r.stderr, "\n"), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], rescue.CommandName+": ") || !strings.HasSuffix(lines[0], ".") {
			t.Errorf("%s %q: stderr %q is not one sentence", name, args, r.stderr)
		}
	}
}

// TestAnUnknownAgentListsTheAgentsItCanUse: the list marks those not installed and names no
// agent the free command does not cover.
func TestAnUnknownAgentListsTheAgentsItCanUse(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	r := h.run(h.env(), "resume", "1", "--to", "nobody")
	for _, want := range []string{"claude-code (Claude Code)", "codex (Codex)", "hermes (Hermes Agent, not installed)", "opencode (OpenCode, not installed)"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, r.stderr)
		}
	}
	if strings.Contains(strings.ToLower(r.stderr), "gemini") {
		t.Errorf("stderr names an agent the command does not cover: %s", r.stderr)
	}
}

func TestHelpAndVersion(t *testing.T) {
	h := newHome(t)
	for _, args := range [][]string{{"--help"}, {"-h"}, {"list", "--help"}, {"resume", "--help"}} {
		r := h.run(h.env(), args...)
		if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Exit codes:") {
			t.Errorf("%q: code %d stderr %q", args, r.code, r.stderr)
		}
		for _, want := range []string{"0  done, or you answered no", "1  could not do it", "2  wrong usage", "agent's own exit code"} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("the help lacks %q", want)
			}
		}
	}
	if r := h.run(h.env(), "--version"); r.code != 0 || r.stdout != rescue.CommandName+" "+rescue.Version+"\n" {
		t.Errorf("version: %d %q", r.code, r.stdout)
	}
}

var terminalCode = regexp.MustCompile("\x1b")

// TestOutputToAPipeHasNoTerminalCodeAndRunsNothing: every screen, written to a pipe, holds no
// terminal code, and resume with no terminal on standard input runs nothing, even with a yes
// waiting on the pipe.
func TestOutputToAPipeHasNoTerminalCodeAndRunsNothing(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	for _, args := range [][]string{{}, {"--share"}, {"--json"}, {"--dry-run"}, {"list"}, {"list", "--all", "--titles"}, {"resume", "1"}, {"resume", "1", "--to", "claude-code"}, {"resume", "1", "--dry-run"}} {
		r := h.runIn("y\n", h.env(), args...)
		if r.code != 0 || terminalCode.MatchString(r.stdout+r.stderr) {
			t.Errorf("%q: code %d, output %q %q", args, r.code, r.stdout, r.stderr)
		}
	}
	if h.stubRan("claude") != nil || h.stubRan("codex") != nil {
		t.Fatal("an agent ran with no terminal")
	}
}

// TestANarrowTerminalWraps: with COLUMNS at 50, no prose line is wider, and the screen has more
// lines than at 200, so the width reached the command. Tables keep their own width, as the
// library lays them out, and the list cuts its folder column.
func TestANarrowTerminalWraps(t *testing.T) {
	// The two runs are compared, so the home holds nothing that moves with the clock.
	h := settled(t)
	for _, args := range [][]string{{}, {"--share"}, {"--dry-run"}, {"list"}} {
		narrow := h.run(h.env("COLUMNS=50"), args...)
		wide := h.run(h.env("COLUMNS=200"), args...)
		for _, l := range strings.Split(narrow.stdout, "\n") {
			if !strings.HasPrefix(l, "  ") && len([]rune(l)) > 50 {
				t.Errorf("%q: a prose line is %d wide: %q", args, len([]rune(l)), l)
			}
		}
		if len(args) == 0 && strings.Count(narrow.stdout, "\n") <= strings.Count(wide.stdout, "\n") {
			t.Errorf("%q: the narrow screen is not wrapped:\n%s", args, narrow.stdout)
		}
	}
}

// TestNoLogsAtAll: a machine with no agent folders says so and exits 0.
func TestNoLogsAtAll(t *testing.T) {
	h := newHome(t)
	r := h.run(h.env())
	if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "not found on this machine") {
		t.Fatalf("code %d stderr %q stdout:\n%s", r.code, r.stderr, r.stdout)
	}
	if r := h.run(h.env(), "list"); r.code != 0 || !strings.Contains(r.stdout, "No session is waiting") {
		t.Fatalf("list: code %d\n%s", r.code, r.stdout)
	}
}

// TestAnUnreadableFolder: one agent's folder that cannot be read is named on the screen and
// the other agent is still counted. When no folder can be read, a sentence says so and the
// exit code is 1. Neither prints a stack trace.
func TestAnUnreadableFolder(t *testing.T) {
	unixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder with no permission")
	}
	h := newHome(t)
	h.standard()
	codex := filepath.Join(h.dir, ".codex")
	if err := os.Chmod(codex, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(codex, 0o700) })
	r := h.run(h.env())
	if r.code != 0 || !strings.Contains(r.stdout, "its folder could not be read") || noTrace(r) != "" {
		t.Fatalf("one unreadable: code %d stderr %q\n%s", r.code, r.stderr, r.stdout)
	}
	claude := filepath.Join(h.dir, ".claude")
	if err := os.Chmod(claude, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(claude, 0o700) })
	for _, args := range [][]string{{}, {"list"}, {"resume", "1"}} {
		r = h.run(h.env(), args...)
		if r.code != rescue.ExitFail || !strings.Contains(r.stderr, "No agent's log folder could be read.") || noTrace(r) != "" {
			t.Errorf("%q, none readable: code %d stderr %q", args, r.code, r.stderr)
		}
	}
}

// TestAHomeThatCannotBeFoundOrRead: with no home folder known, or one that cannot be read, a
// sentence says so and the exit code is 1.
func TestAHomeThatCannotBeFoundOrRead(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	noHome := []string{"PATH=" + h.bin + ":/usr/bin:/bin", "TZ=UTC"}
	r := h.run(noHome)
	if r.code != rescue.ExitFail || !strings.Contains(r.stderr, "home folder could not be found") || noTrace(r) != "" {
		t.Errorf("no home: code %d stderr %q", r.code, r.stderr)
	}
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(h.dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(h.dir, 0o700) })
	r = h.run(h.env())
	if r.code != rescue.ExitFail || !strings.Contains(r.stderr, "No agent's log folder could be read.") || noTrace(r) != "" {
		t.Errorf("unreadable home: code %d stderr %q", r.code, r.stderr)
	}
}

// noTrace returns any sign of a Go panic or stack trace in a run's output.
func noTrace(r result) string {
	for _, bad := range []string{"panic:", "goroutine ", ".go:"} {
		if strings.Contains(r.stdout+r.stderr, bad) {
			return bad
		}
	}
	return ""
}

// TestTheFormsOfACommandLine: options before or after the verb, with = or a space, and "--"
// before the words all work.
func TestTheFormsOfACommandLine(t *testing.T) {
	// The runs are compared, so the home holds nothing that moves with the clock.
	h := settled(t)
	want := h.run(h.env(), "list", "--days", "5").stdout
	for _, args := range [][]string{{"--days=5", "list"}, {"--days", "5", "list"}, {"list", "--days=5"}, {"--days", "5", "--", "list"}} {
		if r := h.run(h.env(), args...); r.code != 0 || r.stdout != want {
			t.Errorf("%q: code %d, stdout differs:\n%s", args, r.code, r.stdout)
		}
	}
}

// TestALinkedCodexSessionsFolderCounts: with the Codex sessions folder moved away and a link
// left in its place, every screen and every dry run is the same as before, so the sessions are
// counted and each path shown stays under the sessions folder the person knows.
func TestALinkedCodexSessionsFolderCounts(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	runs := [][]string{{"--json"}, {"--dry-run"}, {"list"},
		{"resume", "1", "--to", agentid.ClaudeCode, "--dry-run"}, {"resume", "2", "--to", agentid.ClaudeCode, "--dry-run"}}
	before := map[string]string{}
	for _, args := range runs {
		r := h.run(h.env(), args...)
		if r.code != 0 {
			t.Fatalf("%q: code %d %s", args, r.code, r.stderr)
		}
		before[strings.Join(args, " ")] = stripNow(r.stdout)
	}
	if !strings.Contains(before["resume 1 --to "+agentid.ClaudeCode+" --dry-run"]+before["resume 2 --to "+agentid.ClaudeCode+" --dry-run"], "~/.codex/sessions/") {
		t.Fatal("no dry run names a Codex session file, so the paths were not compared")
	}
	sessions := filepath.Join(h.dir, ".codex", "sessions")
	moved := filepath.Join(filepath.Dir(h.dir), "codex-sessions-elsewhere")
	if err := os.Rename(sessions, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, sessions); err != nil {
		t.Fatal(err)
	}
	for _, args := range runs {
		r := h.run(h.env(), args...)
		if got := stripNow(r.stdout); r.code != 0 || got != before[strings.Join(args, " ")] {
			t.Errorf("%q with the folder linked: code %d %s\n%s\nbefore:\n%s", args, r.code, r.stderr, got, before[strings.Join(args, " ")])
		}
	}
}

// TestATypedWordIsPrintedBackQuoted: every message that repeats a word the person typed quotes
// a word that holds a direction control or a control character, so neither reaches the
// terminal raw: the agent for --to, an unknown command, an unknown option and the words after a
// command.
func TestATypedWordIsPrintedBackQuoted(t *testing.T) {
	h := newHome(t)
	h.standard()
	for _, bad := range []string{"\u202e", "\u2066", "\x1b[2J"} {
		for name, args := range map[string][]string{
			"--to":           {"resume", "1", "--to", "codex" + bad + "abc"},
			"unknown verb":   {"lis" + bad + "t"},
			"unknown option": {"--da" + bad + "ys"},
			"extra words":    {"list", "x" + bad + "y"},
			"resume extra":   {"resume", "1", "x" + bad + "y"},
		} {
			r := h.run(h.env(), args...)
			if r.code != rescue.ExitUsage {
				t.Errorf("%s %q: code %d %s", name, bad, r.code, r.stderr)
			}
			if strings.Contains(r.stderr, bad) || !strings.Contains(r.stderr, strings.Trim(fmt.Sprintf("%q", bad), `"`)) {
				t.Errorf("%s %q: the word is not quoted: %q", name, bad, r.stderr)
			}
		}
	}
	// A zero-width space, pasted from a page, shows as its escape in an unknown command.
	if r := h.run(h.env(), "lis\u200bt"); strings.Contains(r.stderr, "\u200b") || !strings.Contains(r.stderr, `"lis\u200bt"`) {
		t.Errorf("a zero-width space is not quoted: %q", r.stderr)
	}
	// A plain word is printed as it is.
	if r := h.run(h.env(), "resume", "1", "--to", "nobody"); !strings.Contains(r.stderr, "called nobody.") {
		t.Errorf("a plain word: %q", r.stderr)
	}
}
