package rescue

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Infivector/conduit-rescue/internal/directhandover"
	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// Exec runs the programs resume needs. This package links no process runner, so the command
// passes internal/rescueexec, and a test passes a stub.
type Exec interface {
	// Output runs argv in dir with exactly env and no standard input, and returns its standard
	// output. It stops the program when ctx ends.
	Output(ctx context.Context, dir string, argv, env []string) ([]byte, error)
	// Attach runs argv in dir with env, attached to the person's terminal, and returns the
	// program's exit code.
	Attach(dir string, argv, env []string) (int, error)
	// LookPath finds a program on PATH.
	LookPath(name string) (string, error)
}

// ShownRows are the list's rows in the order the list numbers them: the agents the command
// covers, and the sessions picked up again later only when all is set.
func ShownRows(rows []ListRow, all bool, o Render) []ListRow {
	var out []ListRow
	for _, r := range rows {
		if !o.covered(r.Agent) || (r.PickedUp && !all) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// Pick finds the session a person named, by its number in the list as it is shown by default
// or by its key. rows are a fresh list, so a number names what the list shows now; the confirm
// screen shows the agent, the folder and the stop time, so a number that moved is noticed. A
// session picked up again later is not in the default list, so only its key, which list --all
// shows, names it. A session whose folder is gone is refused with the reason.
func Pick(rows []ListRow, sel string, o Render) (ListRow, error) {
	sel = strings.TrimSpace(sel)
	var found *ListRow
	if n, err := strconv.Atoi(sel); err == nil {
		shown := ShownRows(rows, false, o)
		if n >= 1 && n <= len(shown) {
			found = &shown[n-1]
		}
	} else if sel != "" {
		for _, r := range ShownRows(rows, true, o) {
			if r.Key == strings.ToLower(sel) {
				r := r
				found = &r
				break
			}
		}
	}
	switch {
	case found == nil:
		return ListRow{}, ErrNoSuchSession
	case found.FolderGone:
		return ListRow{}, ErrFolderGone
	}
	return *found, nil
}

// Target is an agent a session can be continued in.
type Target struct {
	Agent string
	Name  string
	// Installed says its program was found on PATH.
	Installed bool
}

// Targets are the agents the command covers that have a shared launch line, in declaration
// order, each marked installed or not. Agents join by a declaration change, not here.
func Targets(o Render, x Exec) []Target {
	var out []Target
	for _, r := range o.agents() {
		if _, ok := sessionlog.LaunchFor(r.ID); !ok || !covered(r) || r.Binary == "" {
			continue
		}
		_, err := x.LookPath(r.Binary)
		out = append(out, Target{Agent: r.ID, Name: o.nameOf(r.ID), Installed: err == nil})
	}
	return out
}

// ResumeInput is what PrepareResume needs.
type ResumeInput struct {
	// Row is the chosen session, from Pick.
	Row ListRow
	// Report and Sources are the ones the list was made from.
	Report  Report
	Sources []Source
	// To is the agent to continue in. Empty means the session's own agent.
	To string
	// Now is the time the confirm screen compares a reset with.
	Now time.Time
	// HandoverRoot is the command's own handover folder (HandoverRoot).
	HandoverRoot string
	// Home is the person's home folder, written as ~ or "$HOME" on screen and in handover.md.
	Home string
	// Lookup reads the environment. Pass os.LookupEnv.
	Lookup func(string) (string, bool)
	Exec   Exec
	// NewID returns a fresh session UUID for an agent that takes one. Nil uses NewSessionID.
	NewID func() string
	// Render is the screen options the list used, so the targets match it.
	Render Render
}

// ResumePlan is everything the confirm screen shows and the run does.
type ResumePlan struct {
	Row      ListRow
	From     string
	FromName string
	To       string
	ToName   string
	// Same says the session continues in its own agent, with no handover.
	Same bool
	// Dir is the working folder the agent runs in.
	Dir  string
	Argv []string
	// Env holds the variables the run adds to the person's own environment.
	Env map[string]string
	// EnvKept names a variable the person already set, which the run leaves alone.
	EnvKept string
	// TypedLine is the line to paste once an agent that takes no first message on its command
	// line is open.
	TypedLine string
	// HandoverDir holds the handover files, for another agent.
	HandoverDir string
	// Handover is the text of handover.md, for a test or a preview.
	Handover string
	// HeldUntil is the reset of a limit that still holds, for the same agent.
	HeldUntil *time.Time
	// ChangeUnknown says why the folder's change could not be read, or "".
	ChangeUnknown string
	// Home is the home folder the screen writes as ~.
	Home string
}

// HandoverRoot is the command's own handover folder under the person's cache folder.
func HandoverRoot(cacheDir string) string {
	return filepath.Join(cacheDir, CommandName, handoverFolder)
}

// NewSessionID returns a random version 4 UUID.
func NewSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("rescue: no random source: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// PrepareResume builds the plan for continuing a session: the same agent's own resume line,
// or a handover and another agent's start line. It writes the handover files and deletes
// handovers older than HandoverKeep, and starts nothing.
func PrepareResume(in ResumeInput) (ResumePlan, error) {
	p, launch, err := checkResume(in)
	if err != nil || p.Same {
		return p, err
	}
	row, to := in.Row, p.To

	if _, err := CleanHandovers(in.HandoverRoot, in.Now); err != nil {
		return ResumePlan{}, err
	}
	entries, err := readSession(in.Sources, row, in.Home)
	if err != nil {
		return ResumePlan{}, err
	}
	diff := ReadChange(in.Exec, row.WorkDir, in.Lookup)
	p.ChangeUnknown = diff.Unknown
	out := directhandover.Build(directhandover.Input{
		Sessions: []directhandover.Session{{ID: "cut-off", Adapter: row.Agent, Entries: entries}},
		Diff:     diff,
		Target:   to,
	})
	dir, err := newHandoverDir(in.HandoverRoot, in.Now)
	if err != nil {
		return ResumePlan{}, err
	}
	// The handover names the full record, so the record is written first.
	if err := directhandover.WriteFiles(dir, []directhandover.File{
		{Name: sessionlog.ConversationFullFileName, Body: []byte(out.Full)},
		{Name: sessionlog.HandoverFileName, Body: []byte(out.Handover)},
	}); err != nil {
		return ResumePlan{}, err
	}
	p.HandoverDir, p.Handover = dir, out.Handover
	if err := startLine(&p, launch, in, dir); err != nil {
		return ResumePlan{}, err
	}
	return p, nil
}

// checkResume checks that a session can be continued in the target and builds what needs no
// write: for the same agent, its whole plan. It reads no file and runs nothing.
func checkResume(in ResumeInput) (ResumePlan, sessionlog.Launch, error) {
	o := in.Render
	row := in.Row
	if row.FolderGone || row.WorkDir == "" {
		return ResumePlan{}, sessionlog.Launch{}, ErrFolderGone
	}
	// The confirm screen prints the folder in the line to paste.
	if !printablePath(row.WorkDir) {
		return ResumePlan{}, sessionlog.Launch{}, ErrUnsafeFolder
	}
	to := in.To
	if to == "" {
		to = row.Agent
	}
	var target *Target
	for _, t := range Targets(o, in.Exec) {
		if t.Agent == to {
			t := t
			target = &t
		}
	}
	if target == nil {
		return ResumePlan{}, sessionlog.Launch{}, ErrNotTarget
	}
	if !target.Installed {
		return ResumePlan{}, sessionlog.Launch{}, NotInstalledError{Name: target.Name}
	}
	launch, _ := sessionlog.LaunchFor(to)
	names := o.sourceNames(in.Report.Agents)
	p := ResumePlan{
		Row: row, From: row.Agent, To: to, ToName: target.Name, Same: to == row.Agent,
		Dir: row.WorkDir, Home: in.Home, Env: map[string]string{},
	}
	if row.Source < len(names) {
		p.FromName = names[row.Source]
	}
	if p.Same {
		if row.SessionRef == "" {
			return ResumePlan{}, sessionlog.Launch{}, ErrNoSessionRef
		}
		argv, err := launch.Resume(row.SessionRef, "")
		if err != nil {
			return ResumePlan{}, sessionlog.Launch{}, ErrBadSessionRef
		}
		p.Argv = argv
		if row.Reset != nil && row.Reset.After(in.Now) {
			p.HeldUntil = row.Reset
		}
		return p, launch, nil
	}
	// The screens print the handover folder, and the agent gets it in its first message. This
	// check comes before PrepareResume writes or deletes anything there.
	if !printablePath(in.HandoverRoot) {
		return ResumePlan{}, sessionlog.Launch{}, ErrUnsafeHandoverPath
	}
	return p, launch, nil
}

// startLine fills the other agent's command for a handover in dir: its start line, the line to
// paste for an agent that takes no first message, and OpenCode's variable unless the person
// set it.
func startLine(p *ResumePlan, launch sessionlog.Launch, in ResumeInput, dir string) error {
	id := ""
	if launch.NeedsSessionID {
		if in.NewID != nil {
			id = in.NewID()
		} else {
			id = NewSessionID()
		}
	}
	var err error
	if launch.TypedPrompt {
		p.Argv, err = launch.Start(id, "", "")
		p.TypedLine = sessionlog.SafeInputLine(sessionlog.StartPrompt("", dir, false))
	} else {
		p.Argv, err = launch.Start(id, "", dir)
	}
	if err != nil {
		return err
	}
	if launch.Env != nil {
		getenv := func(k string) string { v, _ := in.Lookup(k); return v }
		p.Env = launch.Env(dir, getenv)
		if p.Env == nil {
			p.Env = map[string]string{}
			if row, ok := sessionlog.AgentRowByID(p.To); ok && row.HandoverEnv != "" && sessionlog.EnvSet(getenv(row.HandoverEnv)) {
				p.EnvKept = row.HandoverEnv
			}
		}
	}
	return nil
}

// readSession parses the chosen session's file in full, with the home folder written as ~ and
// every control character but a line break or a tab made a space.
func readSession(sources []Source, row ListRow, home string) ([]sessionlog.ConversationEntry, error) {
	if row.Source >= len(sources) || row.File == "" {
		return nil, ErrNoSuchSession
	}
	src := sources[row.Source]
	agent, ok := sessionlog.AgentRowByID(src.Reader.Agent)
	if !ok || agent.LimitText == nil {
		return nil, ErrNotTarget
	}
	var entries []sessionlog.ConversationEntry
	err := src.Reader.Read(sessionlog.NewLimitRow(*agent.LimitText), row.File, sessionlog.Sink{
		Entry: func(e sessionlog.ConversationEntry) {
			e.Text = cleanText(e.Text, home)
			entries = append(entries, e)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("rescue: read the session: %w", err)
	}
	return entries, nil
}

// cleanText is conversation text as the handover keeps it: the home folder written as ~ and
// each control character but a line break or a tab made a space, so the record carries no
// terminal code and no home path.
func cleanText(s, home string) string {
	return strings.Map(controlSpace, homeShown(s, home))
}

// controlSpace makes each control character but a line break or a tab a space.
func controlSpace(r rune) rune {
	if r == '\n' || r == '\t' {
		return r
	}
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
		return ' '
	}
	return r
}

// cleanStat is git's stat text as the handover keeps it: each control character but a line
// break or a tab, and each direction control, made a space. --no-color already keeps colour
// out; this also holds for a git that colours anyway or a file name git prints raw.
func cleanStat(s string) string {
	return strings.Map(func(r rune) rune {
		if gitread.DirectionControl(r) {
			return ' '
		}
		return controlSpace(r)
	}, s)
}

// ReadChange reads the uncommitted change in dir with two read-only git commands under the
// engine's own guard: the -c overrides that turn off hooks and the fsmonitor, no optional
// locks, no external diff and no text converter, and the engine's small environment. A filter
// driver the config names would still run when git reads a changed file, so each one found
// is emptied with -c for both reads, and submodules are not entered. Any failure gives a
// summary that says the change is not known.
func ReadChange(x Exec, dir string, lookup func(string) (string, bool)) directhandover.DiffSummary {
	// A partial clone may fetch a missing object while git reads the change, and a fetch can
	// run a program the config names. These two variables stop any fetch and any transport.
	env := append(gitread.Env(lookup), noFetchEnv...)
	run := func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), GitTimeout)
		defer cancel()
		out, err := x.Output(ctx, dir, gitArgv(args...), env)
		if ctx.Err() != nil {
			return nil, errTimeout
		}
		return out, err
	}
	if _, err := x.LookPath(gitBinary); err != nil {
		return directhandover.DiffSummary{Unknown: reasonNoGit}
	}
	// Listing the config's names runs no filter, and it always succeeds in a repository.
	names, err := run(gitConfigRead...)
	if err != nil {
		return directhandover.DiffSummary{Unknown: unknownReason(err, reasonNoRepo)}
	}
	if fetches(names) {
		return directhandover.DiffSummary{Unknown: reasonPromisor}
	}
	// core.worktree makes git read the files of another folder, so status and diff would name
	// files outside the session's folder. A submodule's own git folder sets it too, so a
	// session started inside a submodule also gets this answer: its resume still works, with
	// no change summary. A linked worktree does not set it, so worktrees are read as usual.
	if otherWorktree(names) {
		return directhandover.DiffSummary{Unknown: reasonWorktree}
	}
	off, ok := filterOverrides(names)
	if !ok {
		return directhandover.DiffSummary{Unknown: reasonFilter}
	}
	guarded := func(args ...string) ([]byte, error) { return run(append(off, args...)...) }
	status, err := guarded(gitStatusRead...)
	if err != nil {
		return directhandover.DiffSummary{Unknown: unknownReason(err, reasonNoRepo)}
	}
	stat, err := guarded(gitDiffRead...)
	if err != nil {
		return directhandover.DiffSummary{Unknown: unknownReason(err, reasonNoCommit)}
	}
	var files []string
	for _, p := range statusPaths(status) {
		files = append(files, gitread.DisplayPath(p))
	}
	return directhandover.DiffSummary{Files: files, Stat: strings.TrimSpace(cleanStat(string(stat)))}
}

var errTimeout = errors.New("rescue: git took too long")

// The three git reads of a folder's change, after the guard gitArgv puts first. The status and
// diff reads also get the filter overrides the config read finds, before their subcommand.
var (
	gitConfigRead = []string{"config", "--null", "--list", "--name-only"}
	gitStatusRead = []string{"status", "--porcelain=v1", "-z", "--untracked-files=normal", noSubmodules}
	gitDiffRead   = []string{"diff", "--stat", "--no-color", noSubmodules, gitread.NoExtDiff, gitread.NoTextconv, "HEAD", "--"}
)

// gitArgv is a git command line under the engine's read guard: the -c overrides that turn off
// hooks and the fsmonitor, then no optional locks, then args.
func gitArgv(args ...string) []string {
	argv := append(append([]string{gitBinary}, gitread.ConfigArgs()...), gitread.NoOptionalLocks)
	return append(argv, args...)
}

// noFetchEnv stops git from fetching or using any transport during the reads.
// GIT_NO_LAZY_FETCH needs a newer git; GIT_ALLOW_PROTOCOL also holds on older ones and wins
// over any protocol setting in the config.
var noFetchEnv = []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none"}

// fetches reports whether the config makes the repository a partial clone, which can fetch
// a missing object during a read. Such a change is not read at all.
func fetches(names []byte) bool {
	for _, n := range bytes.Split(names, []byte{0}) {
		key := strings.ToLower(strings.TrimSpace(string(n)))
		if key == "extensions.partialclone" || strings.HasPrefix(key, "remote.") &&
			(strings.HasSuffix(key, ".promisor") || strings.HasSuffix(key, ".partialclonefilter")) {
			return true
		}
	}
	return false
}

// otherWorktree reports whether the config sets core.worktree, which points git at the files
// of another folder.
func otherWorktree(names []byte) bool {
	for _, n := range bytes.Split(names, []byte{0}) {
		if strings.EqualFold(strings.TrimSpace(string(n)), "core.worktree") {
			return true
		}
	}
	return false
}

// noSubmodules keeps both reads out of submodules, whose own config this read never lists.
const noSubmodules = "--ignore-submodules=all"

// filterKeys are the keys of a filter driver that name a program or make one required.
var filterKeys = []string{"clean", "smudge", "process"}

// filterOverrides reads `git config --null --list --name-only` and returns -c arguments that
// empty every filter driver it names and make none required. A driver name that a -c argument
// cannot carry safely, one that is empty or holds "=" or a control character, gives false,
// and the change is not read.
func filterOverrides(names []byte) ([]string, bool) {
	seen := map[string]bool{}
	var out []string
	for _, n := range bytes.Split(names, []byte{0}) {
		key := strings.TrimSpace(string(n))
		if !strings.HasPrefix(strings.ToLower(key), "filter.") {
			continue
		}
		dot := strings.LastIndexByte(key, '.')
		if dot < len("filter.") {
			// No subsection, such as filter.clean: not a driver.
			continue
		}
		// An empty name (filter..clean) is a driver too. It is refused rather than emptied,
		// since git versions differ on whether an attribute can select it.
		name := key[len("filter."):dot]
		if name == "" || strings.ContainsRune(name, '=') || !printable(name) || strings.ContainsAny(name, "\n\t") {
			return nil, false
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, k := range filterKeys {
			out = append(out, "-c", "filter."+name+"."+k+"=")
		}
		out = append(out, "-c", "filter."+name+".required=false")
	}
	return out, true
}

func unknownReason(err error, otherwise string) string {
	if errors.Is(err, errTimeout) {
		return reasonGitTimout
	}
	return otherwise
}

// statusPaths reads the paths of `git status --porcelain=v1 -z`. A rename or copy entry is
// followed by its old path, which is skipped. Its mark can sit in either column: in the
// second, a rename of a file added with intent to add (git add -N).
func statusPaths(out []byte) []string {
	var paths []string
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		paths = append(paths, string(f[3:]))
		if f[0] == 'R' || f[0] == 'C' || f[1] == 'R' || f[1] == 'C' {
			i++
		}
	}
	return paths
}

// handoverName is the shape of a handover folder this command made.
var handoverName = regexp.MustCompile(`^` + handoverPrefix + `([0-9]{8}-[0-9]{6})-[0-9a-f]{8}$`)

// newHandoverDir names a new handover folder under root, which it makes owner only. A root
// that is a link is refused.
func newHandoverDir(root string, now time.Time) (string, error) {
	if err := ownFolder(filepath.Dir(root)); err != nil {
		return "", err
	}
	if err := ownFolder(root); err != nil {
		return "", err
	}
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(root, handoverPrefix+now.UTC().Format(handoverStamp)+"-"+hex.EncodeToString(b[:])), nil
}

// ownFolder makes dir owner only, refusing a link. Lstat does not follow a link, so a link to
// a folder is not a folder here.
func ownFolder(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return ErrUnsafeHandover
	}
	return os.Chmod(dir, 0o700)
}

// CleanHandovers deletes the handover folders under root older than HandoverKeep and reports
// how many it deleted. It deletes only a folder whose whole name has this command's shape,
// reads the age from that name, never follows a link and leaves every other entry alone. A
// root that does not exist yet is not an error.
func CleanHandovers(root string, now time.Time) (int, error) {
	fi, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// Lstat does not follow a link, so a root that is a link is not a folder here.
	if !fi.IsDir() {
		return 0, ErrUnsafeHandover
	}
	old, err := oldHandovers(root, now)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, path := range old {
		if err := os.RemoveAll(path); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// oldHandovers lists the handover folders under root older than HandoverKeep: each a folder,
// not a link, whose whole name has this command's shape. It deletes nothing.
func oldHandovers(root string, now time.Time) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var old []string
	for _, e := range entries {
		m := handoverName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		made, err := time.Parse(handoverStamp, m[1])
		if err != nil || now.Sub(made) <= HandoverKeep {
			continue
		}
		path := filepath.Join(root, e.Name())
		if st, err := os.Lstat(path); err != nil || !st.IsDir() {
			continue
		}
		old = append(old, path)
	}
	return old, nil
}
