package rescue

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// Source is one agent and config folder to read.
type Source struct {
	Reader sessionlog.FileReader
	// ConfigDir is the resolved config folder, or "" when ConfigErr is set.
	ConfigDir string
	ConfigErr error
}

// Options are what a scan needs from outside: the window and the clock and zone it is counted
// in.
type Options struct {
	Days     int
	Now      time.Time
	Location *time.Location
}

func (o Options) days() int {
	if o.Days <= 0 {
		return DefaultDays
	}
	return o.Days
}

// Sources resolves the config folder of each file reader the free command covers, with the
// lookups given. Pass os.Getenv and os.UserHomeDir. A reader of an agent the command does not
// cover is left out, so its files are never listed or read.
func Sources(getenv func(string) string, home func() (string, error)) []Source {
	var out []Source
	for _, r := range sessionlog.FileReaders() {
		if row, ok := sessionlog.AgentRowByID(r.Agent); !ok || !covered(row) {
			continue
		}
		dir, err := r.ConfigDir(getenv, home)
		out = append(out, Source{Reader: r, ConfigDir: dir, ConfigErr: err})
	}
	return out
}

// sourceState is one source while it is read.
type sourceState struct {
	src   Source
	row   sessionlog.LimitRow
	ev    SourceEvents
	files []sessionlog.SessionFile
	// starts holds, per file, the earliest time the file is known to hold: its first entry, or
	// its last change when that is not known. It is the zero time for a file that could not
	// be read, which never sets where the logs start.
	starts []time.Time
	// readSession says at least one file was read as a session. A source with none has no
	// logs start.
	readSession bool
	// zone is the scan's zone, the machine's, in which a reset clock time that names no zone
	// is read.
	zone *time.Location
}

// open lists a source's files, or sets the status that says why it cannot be counted.
func open(src Source, w window) *sourceState {
	st := &sourceState{src: src, zone: w.loc, ev: SourceEvents{Agent: src.Reader.Agent, ConfigDir: src.ConfigDir, Status: StatusCounted}}
	agent, ok := sessionlog.AgentRowByID(src.Reader.Agent)
	if !ok || agent.LimitText == nil {
		st.ev.Status = StatusNotCounted
		return st
	}
	st.row = sessionlog.NewLimitRow(*agent.LimitText)
	if src.ConfigErr != nil {
		st.ev.Status = StatusConfigUnreadable
		return st
	}
	files, err := src.Reader.List(src.ConfigDir, w.since)
	switch {
	case errors.Is(err, sessionlog.ErrConfigDirMissing):
		st.ev.Status = StatusConfigMissing
		return st
	case err != nil:
		st.ev.Status = StatusConfigUnreadable
		return st
	}
	st.files = files
	st.ev.Files.Listed = len(files)
	st.starts = make([]time.Time, len(files))
	if src.Reader.Snapshots != nil {
		st.ev.Snapshots = &sessionlog.SnapshotCounts{}
	}
	return st
}

// readOutcome is how a file's read ended.
type readOutcome int

const (
	readOK readOutcome = iota
	readSidechain
	readSkipped
)

// fileRead is one file's read: its events and what could not be read. It is made by one
// reader goroutine and added to its source by the merge, in file order.
type fileRead struct {
	outcome readOutcome
	events  []Event
	odd     int
	untimed int
}

// read reads file i of the source into events. It only reads the source state, so many reads
// of one source may run at once. A file that vanishes or is cut short while it is read is
// skipped, and a subagent's session is skipped. The merge counts both.
func (st *sourceState) read(i int, skim bool) fileRead {
	r := reducer{zone: st.zone}
	var out fileRead
	sink := sessionlog.Sink{
		Entry: func(e sessionlog.ConversationEntry) { r.add(st.row, i, e) },
		Odd:   func() { out.odd++ },
		IDs:   true,
		Skim:  skim,
	}
	err := st.src.Reader.Read(st.row, st.files[i].Path, sink)
	switch {
	case errors.Is(err, sessionlog.ErrSidechainSession):
		return fileRead{outcome: readSidechain}
	case err != nil:
		return fileRead{outcome: readSkipped}
	}
	out.events, out.untimed = r.finish(), r.untimed
	return out
}

// started records when file i starts, from what Started gave: its first entry, or its last
// change when Started could not tell or found a subagent's session. Call it only for a file
// that was read.
func (st *sourceState) started(i int, first time.Time, err error) {
	at := st.files[i].ModTime
	if err == nil && !first.IsZero() && first.Before(at) {
		at = first
	}
	st.starts[i] = at
}

// logsStart is the time the source's logs start when that is inside the window, or nil when
// they reach back past its start, none is in the window or no session was read. A file that
// could not be read is not counted. A file in the window that starts at
// or before the window start settles it. Only when none does are the files listed again from
// the start of time, to see whether a file older than the window exists: that listing opens no
// file, and it is needed only when the logs look short. When it fails the logs are taken to
// start inside the window, so the figures never claim more days than they can show.
func (st *sourceState) logsStart(w window) *time.Time {
	if !st.readSession {
		return nil
	}
	var first time.Time
	for _, at := range st.starts {
		if !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	if first.IsZero() {
		return nil
	}
	if !first.After(w.since) {
		return nil
	}
	if all, err := st.src.Reader.List(st.src.ConfigDir, time.Time{}); err == nil {
		for _, f := range all {
			if f.ModTime.Before(w.since) {
				return nil
			}
		}
	}
	first = first.UTC()
	return &first
}

// add merges one file's read into the source and reports whether it was read.
func (st *sourceState) add(r fileRead) bool {
	switch r.outcome {
	case readSidechain:
		st.ev.Files.Sidechains++
		return false
	case readSkipped:
		st.ev.Files.Skipped++
		return false
	}
	st.ev.Events = append(st.ev.Events, r.events...)
	st.ev.OddLines += r.odd
	st.ev.Untimed += r.untimed
	return true
}

// firstLook is what the first pass learns about one file.
type firstLook struct {
	snap     sessionlog.SnapshotCounts
	snapOK   bool
	readable bool
	marked   bool
	parsed   fileRead
	first    time.Time
	started  bool
	// firstErr is what Started gave, for the coverage of the window.
	firstErr error
	// sidechain says Started found a subagent's session, which a parse would also refuse.
	sidechain bool
}

// look takes the first pass's look at file i: its snapshots, its marker, then either its read
// or its first entry time. A marked file's first entry time is read too: it may be when the
// source's logs start.
func (st *sourceState) look(i int, w window) firstLook {
	var l firstLook
	if st.src.Reader.Snapshots != nil {
		if c, err := st.src.Reader.Snapshots(st.files[i].Path, w.since, w.now); err == nil {
			l.snap, l.snapOK = c, true
		}
	}
	l.marked, l.readable = st.marked(i)
	if !l.readable {
		l.firstErr = errUnreadable
		return l
	}
	first, err := st.src.Reader.Started(st.files[i].Path)
	l.first, l.started, l.firstErr = first, err == nil, err
	l.sidechain = errors.Is(err, sessionlog.ErrSidechainSession)
	if l.marked {
		l.parsed = st.read(i, true)
	}
	return l
}

// marked reports whether file i holds a marker, and whether the file could be read at all.
func (st *sourceState) marked(i int) (bool, bool) {
	f, err := os.Open(st.files[i].Path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	ok, err := sessionlog.HasMarker(f, st.src.Reader.Markers)
	if err != nil {
		return false, false
	}
	return ok, true
}

// errUnreadable stands for Started on a file the first pass could not open, which would fail
// the same way.
var errUnreadable = errors.New("rescue: the file could not be read")

// fileJob names one file of one source.
type fileJob struct{ source, file int }

func jobsOf(states []*sourceState) []fileJob {
	var jobs []fileJob
	for si, st := range states {
		for i := range st.files {
			jobs = append(jobs, fileJob{si, i})
		}
	}
	return jobs
}

// readers is how many files are read at once: the CPU count, capped at MaxReaders and at the
// number of files.
func readers(n int) int {
	return max(1, min(runtime.NumCPU(), MaxReaders, n))
}

// eachFile runs fn for 0..n-1 on a bounded pool. Each call writes only its own result slot, so
// the results never depend on the order the files finish in.
func eachFile(n int, fn func(i int)) {
	workers := readers(n)
	if workers == 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}

// Scan reads the sources in two passes and counts them. The first pass parses the files that
// hold a marker and finds the limits. The second parses the unmarked files whose life overlaps
// the stretches Reach returns, because an early end and the third working time figure need
// replies and messages from sessions with no error. Files are read in parallel and merged in
// file order, so the report is the one a read of one file at a time gives. A file that
// vanishes or is cut short is skipped and counted. Nothing ends the run.
func Scan(sources []Source, opt Options) Report {
	w := newWindow(opt.Now, opt.days(), opt.Location)
	states := make([]*sourceState, len(sources))
	for si, src := range sources {
		states[si] = open(src, w)
	}
	jobs := jobsOf(states)
	looks := make([]firstLook, len(jobs))
	eachFile(len(jobs), func(j int) { looks[j] = states[jobs[j].source].look(jobs[j].file, w) })
	var lives []FileLife
	for j, l := range looks {
		st, i := states[jobs[j].source], jobs[j].file
		if l.snapOK {
			*st.ev.Snapshots = st.ev.Snapshots.Add(l.snap)
		}
		switch {
		case !l.readable:
			st.ev.Files.Skipped++
		case l.marked:
			if l.parsed.outcome != readSkipped {
				st.started(i, l.first, l.firstErr)
			}
			if st.add(l.parsed) {
				st.ev.Files.FirstPass++
				st.readSession = true
			}
		case l.sidechain:
			st.started(i, l.first, l.firstErr)
			st.ev.Files.Sidechains++
		case !l.started:
			st.ev.Files.Skipped++
		default:
			st.started(i, l.first, l.firstErr)
			st.readSession = true
			lives = append(lives, FileLife{Source: jobs[j].source, File: i, First: l.first, Modified: st.files[i].ModTime})
		}
	}
	firstPass := make([]SourceEvents, len(states))
	for i, st := range states {
		firstPass[i] = st.ev
	}
	second := SecondPass(Reach(firstPass, w.now, opt.days(), w.loc), lives)
	reads := make([]fileRead, len(second))
	eachFile(len(second), func(j int) { reads[j] = states[second[j].Source].read(second[j].File, true) })
	for j, f := range second {
		if states[f.Source].add(reads[j]) {
			states[f.Source].ev.Files.SecondPass++
		}
	}
	return finish(states, w, opt)
}

// FullParse reads every listed file of every source, one at a time and with no line skipped,
// and counts them. It is the reference for Scan. Every count a screen shows is equal in both.
// How many files each pass parsed differs by design. OddLines and Untimed are counted only in
// the files a pass parsed, so a scan gives fewer when a file it did not parse holds one. No
// screen shows them; --json does, as a lower bound.
func FullParse(sources []Source, opt Options) Report {
	w := newWindow(opt.Now, opt.days(), opt.Location)
	states := make([]*sourceState, len(sources))
	for si, src := range sources {
		st := open(src, w)
		states[si] = st
		for i := range st.files {
			if st.ev.Snapshots != nil {
				if c, err := st.src.Reader.Snapshots(st.files[i].Path, w.since, w.now); err == nil {
					*st.ev.Snapshots = st.ev.Snapshots.Add(c)
				}
			}
			first, err := st.src.Reader.Started(st.files[i].Path)
			r := st.read(i, false)
			if r.outcome != readSkipped {
				st.started(i, first, err)
			}
			if st.add(r) {
				st.ev.Files.FirstPass++
				st.readSession = true
			}
		}
	}
	return finish(states, w, opt)
}

// finish counts the events and fills in the private facts of each cut-off session.
func finish(states []*sourceState, w window, opt Options) Report {
	evs := make([]SourceEvents, len(states))
	for i, st := range states {
		evs[i] = st.ev
		evs[i].LogsStart = st.logsStart(w)
	}
	rep := Count(evs, w.now, opt.days(), w.loc)
	for i := range rep.Agents {
		st := states[i]
		for j := range rep.Agents[i].CutOffSessions {
			c := &rep.Agents[i].CutOffSessions[j]
			path := st.files[c.Session].Path
			c.File = path
			c.SessionRef = st.src.Reader.SessionRef(path)
			c.WorkDir, _ = st.src.Reader.WorkDir(path)
		}
	}
	return rep
}
