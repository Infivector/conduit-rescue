package rescue

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

func TestResolveTargetTakesTheIDTheNameOrTheProgram(t *testing.T) {
	x := &stubExec{installed: allInstalled()}
	row, _ := sessionlog.AgentRowByID(agentid.ClaudeCode)
	for _, name := range []string{agentid.ClaudeCode, "Claude Code", "claude code", row.Binary, strings.ToUpper(row.Binary)} {
		got, err := ResolveTarget(name, Render{}, x)
		if err != nil || got != agentid.ClaudeCode {
			t.Errorf("%q: %q, %v", name, got, err)
		}
	}
}

func TestAnUnknownTargetListsTheTargetsAndMarksThoseNotInstalled(t *testing.T) {
	row, _ := sessionlog.AgentRowByID(agentid.Codex)
	x := &stubExec{installed: map[string]bool{row.Binary: true}}
	_, err := ResolveTarget("nobody", Render{}, x)
	var u UsageError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v, want a usage error", err)
	}
	for _, tg := range Targets(Render{}, x) {
		want := fmt.Sprintf("%s (%s)", tg.Agent, tg.Name)
		if !tg.Installed {
			want = fmt.Sprintf("%s (%s, %s)", tg.Agent, tg.Name, textNotInstalled)
		}
		if !strings.Contains(u.Text, want) {
			t.Errorf("%q lacks %q", u.Text, want)
		}
	}
	if strings.Contains(u.Text, "codex (Codex, ") {
		t.Errorf("an installed agent is marked: %s", u.Text)
	}
	if _, err := ResolveTarget("a\nb", Render{}, x); err == nil || strings.Contains(err.Error(), "\n") {
		t.Errorf("a line break was printed back: %v", err)
	}
}

func TestScanFailedOnlyWhenNothingCouldBeRead(t *testing.T) {
	for _, c := range []struct {
		statuses []Status
		want     bool
	}{
		{nil, false},
		{[]Status{StatusConfigMissing, StatusConfigMissing}, false},
		{[]Status{StatusConfigUnreadable, StatusConfigMissing}, true},
		{[]Status{StatusConfigUnreadable, StatusCounted}, false},
	} {
		var rep Report
		for _, s := range c.statuses {
			rep.Agents = append(rep.Agents, AgentReport{Status: s})
		}
		if got := ScanFailed(rep); got != c.want {
			t.Errorf("%v: %v, want %v", c.statuses, got, c.want)
		}
	}
}

// TestErrorTextNeverPrintsAnUnknownError: an error the command does not know may hold a path,
// so its text is replaced. A refusal keeps its own words.
func TestErrorTextNeverPrintsAnUnknownError(t *testing.T) {
	private := errors.New("open /Users/someone/secret: permission denied")
	if got := ErrorText(fmt.Errorf("wrap: %w", private)); got != textErrOther {
		t.Errorf("an unknown error printed %q", got)
	}
	if got := ErrorText(fmt.Errorf("at /Users/someone: %w", ErrFolderGone)); strings.Contains(got, "someone") || !strings.HasSuffix(got, ".") {
		t.Errorf("a refusal printed %q", got)
	}
	if got := ErrorText(ErrScanFailed); got != textErrScanFailed {
		t.Errorf("a failure printed %q", got)
	}
}

// TestTheResumeDryRunMatchesTheRealRun: the dry run makes the real run's checks, gives the
// same start line with placeholders for its random parts, lists the same git reads and
// writes, runs and deletes nothing.
func TestTheResumeDryRunMatchesTheRealRun(t *testing.T) {
	home, src, rep, rows := corpusList(t)
	root := HandoverRoot(filepath.Join(home, ".cache"))
	old := filepath.Join(root, handoverPrefix+"20200101-000000-0a1b2c3d")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	dryX := &stubExec{installed: allInstalled(), git: gitAnswers()}
	in := ResumeInput{Row: rowFor(t, rows, agentid.Codex), Report: rep, Sources: src, To: agentid.ClaudeCode,
		Now: corpusOptions(t).Now, HandoverRoot: root, Home: home, Lookup: noEnv, Exec: dryX}
	d, err := PlanResume(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(dryX.gitCalls) != 0 || len(dryX.attached) != 0 {
		t.Fatal("the dry run ran a program")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("the dry run deleted a folder")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatalf("the dry run wrote %d folders", len(entries)-1)
	}
	if !reflect.DeepEqual(d.Delete, []string{old}) || !reflect.DeepEqual(d.Read, []string{in.Row.File}) {
		t.Fatalf("delete %q, read %q", d.Delete, d.Read)
	}
	realX := &stubExec{installed: allInstalled(), git: gitAnswers()}
	in.Exec, in.NewID = realX, func() string { return sessionIDPlaceholder }
	p, err := PrepareResume(in)
	if err != nil {
		t.Fatal(err)
	}
	argv := strings.ReplaceAll(strings.Join(p.Argv, " "), filepath.Base(p.HandoverDir), filepath.Base(d.NewFolder))
	if argv != strings.Join(d.Plan.Argv, " ") {
		t.Errorf("the run starts\n  %s\nthe dry run says\n  %s", argv, strings.Join(d.Plan.Argv, " "))
	}
	for i, g := range realX.gitCalls {
		if !reflect.DeepEqual(dropFilterOverrides(g), d.Git[i]) {
			t.Errorf("git read %d: the run gives %q, the dry run %q", i, g, d.Git[i])
		}
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the real run kept the old handover the dry run names")
	}
	// A refusal the real run makes, the dry run makes too.
	in.Row.FolderGone = true
	if _, err := PlanResume(in); !errors.Is(err, ErrFolderGone) {
		t.Errorf("a gone folder: %v", err)
	}
}

// dropFilterOverrides removes the "-c filter.<name>.<kind>=" pairs a run adds for each filter
// it finds.
func dropFilterOverrides(argv []string) []string {
	var out []string
	for i := 0; i < len(argv); i++ {
		if argv[i] == "-c" && i+1 < len(argv) && strings.HasPrefix(argv[i+1], "filter.") {
			i++
			continue
		}
		out = append(out, argv[i])
	}
	return out
}

// TestTheResumeDryRunQuotesAPathWithAControlCharacter: a session file whose name holds an
// escape shows quoted, so the dry run never writes the raw byte to the terminal.
func TestTheResumeDryRunQuotesAPathWithAControlCharacter(t *testing.T) {
	file := "/home/u/.claude/projects/a\x1b[2Jb.jsonl"
	d := ResumeDryRun{Plan: ResumePlan{Home: "/home/u", ToName: "Claude Code", Dir: "/work"},
		Read: []string{file}, NewFolder: "/home/u/.cache/h/handover-x", Make: []string{"/home/u/.cache/h"}}
	out := string(RenderResumeDryRun(d, Render{}))
	if strings.Contains(out, "\x1b") {
		t.Fatalf("the dry run prints a raw escape:\n%q", out)
	}
	if want := gitread.DisplayPath("~/.claude/projects/a\x1b[2Jb.jsonl"); !strings.Contains(out, want) {
		t.Errorf("the dry run lacks %s:\n%s", want, out)
	}
}

// TestTypedWord: a typed word is printed as it is unless it holds a direction control, a control
// character, a line break, a tab or a byte that is not UTF-8, and then it is quoted.
func TestTypedWord(t *testing.T) {
	for _, w := range []string{"codex", "café", "日本語", `say"hi"`} {
		if got := TypedWord(w); got != w {
			t.Errorf("TypedWord(%q) = %q", w, got)
		}
	}
	for _, w := range []string{"codex\u202eabc", "a\u2066b", "a\u200fb", "a\x1bb", "a\nb", "a\tb", "a\x9bb", "a\u200bb", "a\u00a0b"} {
		if got := TypedWord(w); got != fmt.Sprintf("%q", w) {
			t.Errorf("TypedWord(%q) = %q", w, got)
		}
	}
	for w, want := range map[string]string{"a\u200bb": `"a\u200bb"`, "a\u00a0b": `"a\u00a0b"`} {
		if got := TypedWord(w); got != want {
			t.Errorf("TypedWord(%q) = %s, want %s", w, got, want)
		}
	}
}
