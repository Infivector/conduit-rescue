package rescue

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The rules the command follows that are not flags: which agent --to names, when a scan
// counts as failed and what a dry run of resume lists. cmd/conduit-rescue holds flags, wiring
// and exit codes only.

// The exit codes, as the help states them.
const (
	ExitDone  = 0
	ExitFail  = 1
	ExitUsage = 2
)

// MaxDays is the longest window --days takes.
const MaxDays = 365

// Version is the command's version, set at build time with
// -ldflags "-X github.com/Infivector/conduit-rescue/internal/rescue.Version=<version>".
var Version = "dev"

// HelpText is the command's help, with its exit codes.
func HelpText() string {
	return fmt.Sprintf(textHelp, CommandName, DefaultDays, MaxDays, ExitDone, ExitFail, ExitUsage)
}

// UsageError is a command line the command cannot take. Its text is one plain sentence.
type UsageError struct{ Text string }

func (e UsageError) Error() string { return e.Text }

// Usagef makes a UsageError.
func Usagef(format string, args ...any) error { return UsageError{fmt.Sprintf(format, args...)} }

// The command line errors, each one sentence.
func UnknownVerb(word string) error  { return Usagef(textUnknownVerb, word, CommandName) }
func UnknownOption(opt string) error { return Usagef(textUnknownFlag, opt, CommandName) }
func OptionNotHere(opt, where string) error {
	return Usagef(textFlagNotHere, opt, where)
}
func OptionNeedsValue(opt string) error   { return Usagef(textFlagNeedsArg, opt) }
func OptionTakesNoValue(opt string) error { return Usagef(textFlagNoArg, opt) }
func BadDays() error                      { return Usagef(textBadDays, MaxDays) }
func OnlyOne(opts []string) error         { return Usagef(textTwoOutputs, joinAnd(opts)) }
func ResumeNeedsSession() error           { return Usagef(textResumeNeeds, CommandName) }
func ExtraWords(where, words string) error {
	return Usagef(textExtraArgs, where, words)
}

// Failure is a run the command could not finish, with its own sentence.
type Failure struct{ text string }

func (f Failure) Error() string { return f.text }

// The failures the command reports.
var (
	ErrScanFailed = Failure{textErrScanFailed}
	ErrNoHome     = Failure{textErrNoHome}
	ErrStart      = Failure{textErrStart}
)

// ReadingNotice is the line shown on a terminal while the logs are read.
func ReadingNotice() string { return textReading }

// ResolveTarget finds the agent --to names, by its id, its name or its program, without regard
// to case. An unknown name gives a sentence that lists the agents it can continue in and marks
// those not installed.
func ResolveTarget(name string, o Render, x Exec) (string, error) {
	want := strings.ToLower(strings.TrimSpace(name))
	targets := Targets(o, x)
	for _, t := range targets {
		row, _ := sessionlog.AgentRowByID(t.Agent)
		for _, n := range []string{t.Agent, t.Name, row.Binary} {
			if n != "" && strings.ToLower(n) == want {
				return t.Agent, nil
			}
		}
	}
	var names []string
	for _, t := range targets {
		n := fmt.Sprintf("%s (%s)", t.Agent, t.Name)
		if !t.Installed {
			n = fmt.Sprintf("%s (%s, %s)", t.Agent, t.Name, textNotInstalled)
		}
		names = append(names, n)
	}
	return "", Usagef(textUnknownAgent, TypedWord(name), joinAnd(names))
}

// TypedWord is a word the person typed on the command line made safe to print back. It is the
// one rule for every message that repeats a typed word: a word with a control character, a line
// break, a tab, a direction control, a byte that is not UTF-8 or any other character Go does not
// count as printable, such as a zero-width or a no-break space, is quoted. Each then shows as an
// escape, so a word pasted with a hidden character shows why it was not understood. File and
// folder names keep the looser printablePath, since a joiner belongs inside some names.
func TypedWord(s string) string {
	if printablePath(s) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return s
	}
	return fmt.Sprintf("%q", s)
}

// ScanFailed reports whether no agent's logs could be counted because a folder could not be
// read. A machine where every folder is simply missing has nothing to count, which is not a
// failure.
func ScanFailed(rep Report) bool {
	unreadable := false
	for _, a := range rep.Agents {
		switch a.Status {
		case StatusCounted:
			return false
		case StatusConfigUnreadable:
			unreadable = true
		}
	}
	return unreadable
}

// ErrorText is the sentence the command prints for an error: a usage error as it is, a known
// refusal with what to do next, anything else with no detail that could name a private path.
func ErrorText(err error) string {
	var u UsageError
	var f Failure
	var ni NotInstalledError
	switch {
	case errors.As(err, &u):
		return u.Text
	case errors.As(err, &ni):
		return ni.Error()
	case errors.As(err, &f):
		return f.text
	case errors.Is(err, ErrNoSuchSession):
		return fmt.Sprintf(textErrNoSuch, CommandName)
	case errors.Is(err, ErrFolderGone), errors.Is(err, ErrNotTarget),
		errors.Is(err, ErrNotInstalled), errors.Is(err, ErrNoSessionRef), errors.Is(err, ErrBadSessionRef),
		errors.Is(err, ErrUnsafeFolder), errors.Is(err, ErrUnsafeHandover), errors.Is(err, ErrUnsafeHandoverPath):
		return sentence(errorRoot(err).Error())
	}
	return textErrOther
}

// NotInstalledError is ErrNotInstalled for one agent, named from its row.
type NotInstalledError struct{ Name string }

func (e NotInstalledError) Error() string { return fmt.Sprintf(textErrNotInstall, e.Name) }

// Is makes the error ErrNotInstalled to errors.Is.
func (e NotInstalledError) Is(target error) bool { return target == ErrNotInstalled }

// errorRoot is the first of the package's own errors that err wraps.
func errorRoot(err error) error {
	for _, e := range []error{ErrFolderGone, ErrNotTarget, ErrNotInstalled, ErrNoSessionRef, ErrBadSessionRef, ErrUnsafeFolder, ErrUnsafeHandover, ErrUnsafeHandoverPath} {
		if errors.Is(err, e) {
			return e
		}
	}
	return err
}

// sentence starts text with a capital and ends it with a full stop.
func sentence(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// ResumeDryRun is what resume would read, write, delete and run, found without doing any of
// it.
type ResumeDryRun struct {
	Plan ResumePlan
	// Read are the files read beyond the scan: the chosen session's file, for a handover.
	Read []string
	// Make are the folders made when missing, and NewFolder the handover folder, named with a
	// placeholder for its random part.
	Make      []string
	NewFolder string
	// Delete are the old handover folders the run would delete.
	Delete []string
	// Git are the git commands in the session's folder. Status and diff also get an override
	// for each filter the config read finds.
	Git [][]string
}

// PlanResume works out a resume without reading the session, running git or writing a file.
// It makes the same checks as PrepareResume.
func PlanResume(in ResumeInput) (ResumeDryRun, error) {
	p, launch, err := checkResume(in)
	if err != nil {
		return ResumeDryRun{}, err
	}
	d := ResumeDryRun{Plan: p}
	if p.Same {
		return d, nil
	}
	d.Read = []string{in.Row.File}
	d.Make = []string{filepath.Dir(in.HandoverRoot), in.HandoverRoot}
	d.NewFolder = filepath.Join(in.HandoverRoot, handoverPrefix+handoverStampPlaceholder+"-"+handoverPlaceholder)
	if d.Delete, err = oldHandovers(in.HandoverRoot, in.Now); err != nil {
		return ResumeDryRun{}, err
	}
	d.Git = [][]string{gitArgv(gitConfigRead...), gitArgv(gitStatusRead...), gitArgv(gitDiffRead...)}
	// The run makes a new session id at random, so the dry run names it with a placeholder.
	in.NewID = func() string { return sessionIDPlaceholder }
	if err := startLine(&d.Plan, launch, in, d.NewFolder); err != nil {
		return ResumeDryRun{}, err
	}
	d.Plan.HandoverDir = d.NewFolder
	return d, nil
}

// handoverStampPlaceholder stands for the time in a new handover folder's name, which the run
// reads from the clock when it starts, handoverPlaceholder for its random part and
// sessionIDPlaceholder for a new session's random id. A dry run names none of them, because
// the run that follows never uses the ones the dry run would see.
const (
	handoverStampPlaceholder = "YYYYMMDD-HHMMSS"
	handoverPlaceholder      = "XXXXXXXX"
	sessionIDPlaceholder     = "XXXXXXXX-XXXX-4XXX-XXXX-XXXXXXXXXXXX"
)

// RenderResumeDryRun lists what resume would do, then says nothing was done.
func RenderResumeDryRun(d ResumeDryRun, o Render) []byte {
	p := d.Plan
	s := &screen{o: o}
	// Every path is printed through DisplayPath, so a name with a control character shows
	// quoted rather than reaching the terminal raw.
	shown := func(path string) string { return gitread.DisplayPath(homeShown(path, p.Home)) }
	s.raw(s.bold(fmt.Sprintf(textDryResumeHead, p.ToName)))
	s.blank()
	s.say("", fmt.Sprintf(textDryResumeScan, CommandName))
	if len(d.Read) > 0 {
		s.blank()
		s.say("", textDryResumeRead)
		for _, f := range d.Read {
			s.raw("  " + shown(f))
		}
	}
	if d.NewFolder != "" {
		s.blank()
		s.say("", textDryResumeWrite)
		for _, f := range d.Make {
			s.raw("  " + shown(f) + " " + textDryIfMissing)
		}
		s.raw("  " + shown(d.NewFolder))
		s.blank()
		if len(d.Delete) == 0 {
			s.say("", textDryResumeNoDelete)
		} else {
			s.say("", fmt.Sprintf(textDryResumeDelete, int(HandoverKeep.Hours()/24)))
			for _, f := range d.Delete {
				s.raw("  " + shown(f))
			}
		}
		s.blank()
		s.say("", fmt.Sprintf(textDryResumeGit, shown(p.Dir)))
		for _, g := range d.Git {
			s.raw("  " + strings.Join(g, " "))
		}
	}
	s.blank()
	s.say("", textDryResumeAgent)
	out := append(s.bytes(), "  "+ShellLine(p.Dir, p.Argv, p.Env, p.Home)+"\n"...)
	t := &screen{o: o}
	t.blank()
	t.say("", textDryResumeTail)
	return append(out, t.bytes()...)
}
