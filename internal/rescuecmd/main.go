// Package rescuecmd is the free rescue command's command line: its flags, its wiring and its
// exit codes. cmd/conduit-rescue and the conduit rescue verb both call Main, so the two can
// never differ. Every rule the command follows lives in internal/rescue.
package rescuecmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/Infivector/conduit-rescue/internal/rescue"
	"github.com/Infivector/conduit-rescue/internal/rescueexec"
)

// System is everything the command takes from the machine, so a test can pass its own.
type System struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// StdinTerminal and StdoutTerminal say the stream is a terminal. Without a terminal on
	// standard input resume runs nothing, and without one on standard output nothing is bold.
	StdinTerminal, StdoutTerminal bool
	// StderrTerminal says standard error is a terminal: only then is a line shown there while
	// the logs are read.
	StderrTerminal bool
	// Width is the terminal's width, or 0 when standard output is not a terminal.
	Width     int
	Getenv    func(string) string
	LookupEnv func(string) (string, bool)
	Environ   func() []string
	Home      func() (string, error)
	CacheDir  func() (string, error)
	Now       func() time.Time
	Zone      *time.Location
	Exec      rescue.Exec
}

// OS is the machine the command runs on.
func OS() System {
	return System{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		StdinTerminal: isTerminal(os.Stdin), StdoutTerminal: isTerminal(os.Stdout), StderrTerminal: isTerminal(os.Stderr),
		Width:  termWidth(os.Stdout),
		Getenv: os.Getenv, LookupEnv: os.LookupEnv, Environ: os.Environ,
		Home: os.UserHomeDir, CacheDir: os.UserCacheDir,
		Now: time.Now, Zone: time.Local,
		Exec: rescueexec.Exec{},
	}
}

// The verbs.
const (
	verbCard   = ""
	verbList   = "list"
	verbResume = "resume"
)

// The options, each named once.
const (
	optDays    = "--days"
	optJSON    = "--json"
	optShare   = "--share"
	optAll     = "--all"
	optTitles  = "--titles"
	optTo      = "--to"
	optPrint   = "--print"
	optDryRun  = "--dry-run"
	optHelp    = "--help"
	optVersion = "--version"
)

// takesValue are the options that take a value.
var takesValue = map[string]bool{optDays: true, optTo: true}

// applies says which options each verb takes. --help and --version apply everywhere.
var applies = map[string]map[string]bool{
	verbCard:   {optDays: true, optJSON: true, optShare: true, optDryRun: true},
	verbList:   {optDays: true, optAll: true, optTitles: true, optDryRun: true},
	verbResume: {optDays: true, optTo: true, optPrint: true, optDryRun: true},
}

// verbName is how an error names a verb.
func verbName(verb string) string {
	if verb == verbCard {
		return rescue.CommandName + " without a command"
	}
	return rescue.CommandName + " " + verb
}

// line is a parsed command line.
type line struct {
	verb  string
	words []string
	// order are the options in the order given, and values their values.
	order  []string
	values map[string]string
}

func (l line) has(opt string) bool { _, ok := l.values[opt]; return ok }

// parse reads a command line. Options may come before or after the verb; "--" ends them.
func parse(args []string) (line, error) {
	l := line{values: map[string]string{}}
	var words []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			words = append(words, args[i+1:]...)
			break
		}
		if a == "-h" {
			a = optHelp
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			words = append(words, a)
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		if !anyVerbTakes(name) && name != optHelp && name != optVersion {
			return l, rescue.UnknownOption(rescue.TypedWord(name))
		}
		switch {
		case takesValue[name] && !hasValue:
			if i+1 >= len(args) {
				return l, rescue.OptionNeedsValue(name)
			}
			i++
			value = args[i]
		case !takesValue[name] && hasValue:
			return l, rescue.OptionTakesNoValue(name)
		}
		if _, seen := l.values[name]; !seen {
			l.order = append(l.order, name)
		}
		l.values[name] = value
	}
	if len(words) > 0 {
		l.verb, l.words = words[0], words[1:]
	}
	return l, nil
}

func anyVerbTakes(name string) bool {
	for _, opts := range applies {
		if opts[name] {
			return true
		}
	}
	return false
}

// Main runs the command with args, the words after its name, and returns its exit code.
func Main(args []string, sys System) int {
	if len(args) > 0 && args[0] == rescue.HookVerb {
		return hook(args[1:], sys)
	}
	code, err := run(args, sys)
	if err != nil {
		fmt.Fprintf(sys.Stderr, "%s: %s\n", rescue.CommandName, rescue.ErrorText(err))
		if _, usage := err.(rescue.UsageError); usage {
			return rescue.ExitUsage
		}
		return rescue.ExitFail
	}
	return code
}

func run(args []string, sys System) (int, error) {
	l, err := parse(args)
	if err != nil {
		return 0, err
	}
	if l.has(optHelp) {
		fmt.Fprint(sys.Stdout, rescue.HelpText())
		return rescue.ExitDone, nil
	}
	if l.has(optVersion) {
		fmt.Fprintf(sys.Stdout, "%s %s\n", rescue.CommandName, rescue.Version)
		return rescue.ExitDone, nil
	}
	opts, ok := applies[l.verb]
	if !ok {
		return 0, rescue.UnknownVerb(rescue.TypedWord(l.verb))
	}
	for _, o := range l.order {
		if !opts[o] {
			return 0, rescue.OptionNotHere(o, verbName(l.verb))
		}
	}
	if err := oneOutput(l); err != nil {
		return 0, err
	}
	days := rescue.DefaultDays
	if l.has(optDays) {
		n, err := strconv.Atoi(l.values[optDays])
		if err != nil || n < 1 || n > rescue.MaxDays {
			return 0, rescue.BadDays()
		}
		days = n
	}
	switch {
	case l.verb == verbResume && len(l.words) == 0:
		return 0, rescue.ResumeNeedsSession()
	case l.verb == verbResume && len(l.words) > 1:
		return 0, rescue.ExtraWords(verbName(l.verb), rescue.TypedWord(strings.Join(l.words[1:], " ")))
	case l.verb != verbResume && len(l.words) > 0:
		return 0, rescue.ExtraWords(verbName(l.verb), rescue.TypedWord(strings.Join(l.words, " ")))
	}
	c := newCommand(sys, days)
	switch l.verb {
	case verbList:
		return c.list(l)
	case verbResume:
		return c.resume(l)
	}
	return c.card(l)
}

// oneOutput refuses two options that each choose what is printed.
func oneOutput(l line) error {
	var chosen []string
	for _, o := range l.order {
		if o == optJSON || o == optShare || o == optDryRun || o == optPrint {
			chosen = append(chosen, o)
		}
	}
	if len(chosen) > 1 {
		return rescue.OnlyOne(chosen)
	}
	return nil
}

// command is one run's wiring.
type command struct {
	sys     System
	render  rescue.Render
	opt     rescue.Options
	sources []rescue.Source
	homeErr error
	home    string
}

func newCommand(sys System, days int) *command {
	c := &command{sys: sys}
	c.home, c.homeErr = sys.Home()
	c.render = rescue.Render{Zone: sys.Zone, Width: width(sys), Style: style(sys)}
	c.opt = rescue.Options{Days: days, Now: sys.Now(), Location: sys.Zone}
	c.sources = rescue.Sources(sys.Getenv, sys.Home)
	return c
}

// width is the terminal's width, else COLUMNS, else the default.
func width(sys System) int {
	if sys.Width > 0 {
		return sys.Width
	}
	if n, err := strconv.Atoi(sys.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return rescue.DefaultWidth
}

// style allows bold text on a terminal, unless NO_COLOR is set or the terminal is dumb.
func style(sys System) bool {
	return sys.StdoutTerminal && sys.Getenv("NO_COLOR") == "" && sys.Getenv("TERM") != "dumb"
}

// scan counts the logs, or says why none could be read. On a terminal a line on standard
// error says the logs are being read, and is cleared before the result.
func (c *command) scan(notice bool) (rescue.Report, error) {
	if notice && c.sys.StderrTerminal {
		line := rescue.ReadingNotice()
		fmt.Fprint(c.sys.Stderr, line)
		defer fmt.Fprint(c.sys.Stderr, "\r"+strings.Repeat(" ", len(line))+"\r")
	}
	rep := rescue.Scan(c.sources, c.opt)
	if rescue.ScanFailed(rep) {
		if c.homeErr != nil {
			return rep, rescue.ErrNoHome
		}
		return rep, rescue.ErrScanFailed
	}
	return rep, nil
}

func (c *command) out(b []byte) { _, _ = c.sys.Stdout.Write(b) }

func (c *command) dryRun() (int, error) {
	c.out(rescue.RenderDryRun(rescue.Plan(c.sources, c.opt), c.opt.Days, c.render))
	return rescue.ExitDone, nil
}

func (c *command) card(l line) (int, error) {
	if l.has(optDryRun) {
		return c.dryRun()
	}
	rep, scanErr := c.scan(!l.has(optJSON) && !l.has(optShare))
	switch {
	case l.has(optJSON):
		js, err := rescue.RenderJSON(rep, c.render)
		if err != nil {
			return 0, err
		}
		c.out(js)
	case l.has(optShare):
		c.out(rescue.RenderShare(rep, c.render))
	default:
		c.out(rescue.RenderCard(rep, c.render))
	}
	return rescue.ExitDone, scanErr
}

func (c *command) list(l line) (int, error) {
	if l.has(optDryRun) {
		return c.dryRun()
	}
	rep, scanErr := c.scan(true)
	rows := rescue.ListRows(rep, folderExists)
	if l.has(optTitles) {
		rescue.AddTitles(rows, c.sources)
	}
	c.out(rescue.RenderList(rows, rep, l.has(optAll), c.render))
	return rescue.ExitDone, scanErr
}

// folderExists reports whether dir is a folder now.
func folderExists(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

func (c *command) resume(l line) (int, error) {
	// An agent --to cannot name is a usage error, found before anything is read.
	to := ""
	if l.has(optTo) {
		var err error
		if to, err = rescue.ResolveTarget(l.values[optTo], c.render, c.sys.Exec); err != nil {
			return 0, err
		}
	}
	rep, err := c.scan(!l.has(optDryRun))
	if err != nil {
		return 0, err
	}
	rows := rescue.ListRows(rep, folderExists)
	row, err := rescue.Pick(rows, l.words[0], c.render)
	if err != nil {
		return 0, err
	}
	cache, err := c.sys.CacheDir()
	if err != nil {
		return 0, err
	}
	in := rescue.ResumeInput{
		Row: row, Report: rep, Sources: c.sources, To: to, Now: c.opt.Now,
		HandoverRoot: rescue.HandoverRoot(cache), Home: c.home,
		Lookup: c.sys.LookupEnv, Exec: c.sys.Exec, Render: c.render,
	}
	if l.has(optDryRun) {
		d, err := rescue.PlanResume(in)
		if err != nil {
			return 0, err
		}
		c.out(rescue.RenderResumeDryRun(d, c.render))
		return rescue.ExitDone, nil
	}
	p, err := rescue.PrepareResume(in)
	if err != nil {
		return 0, err
	}
	// Ctrl-C at the question ends it like a no, so the handover this run made is deleted.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	ask := rescue.Ask{In: c.sys.Stdin, Out: c.sys.Stdout, Terminal: c.sys.StdinTerminal, PrintOnly: l.has(optPrint), Interrupt: interrupt}
	ran, code, err := rescue.Resume(p, c.sys.Exec, ask, c.render, c.sys.Environ())
	switch {
	case errors.Is(err, rescue.ErrInterrupted):
		return code, nil
	case err != nil:
		return 0, rescue.ErrStart
	case ran:
		return code, nil
	}
	return rescue.ExitDone, nil
}

// hook runs the verb an agent plugin's hook calls. It takes only the agent's id, reads only
// standard input and exits with ExitDone whatever it reads, so it never stops the agent's
// session. Any other words print nothing.
func hook(args []string, sys System) int {
	if len(args) == 1 {
		rescue.Hook(args[0], sys.Stdin, sys.Stdout, sys.Now())
	}
	return rescue.ExitDone
}
