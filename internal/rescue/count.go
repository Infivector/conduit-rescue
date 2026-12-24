package rescue

import (
	"math"
	"sort"
	"time"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The rules are ported from an earlier counts-only reference script, not derived again. Where
// a rule reads oddly it is kept and named here.

// Span is a stretch of absolute time.
type Span struct {
	Start, End time.Time
}

// FileLife is when one session file was in use: from its first entry to its last change.
type FileLife struct {
	// Source and File index the file among the sources and within its source.
	Source, File int
	// First is the time of its first entry, or zero when that is not known.
	First    time.Time
	Modified time.Time
}

// Reduce turns one session file's entries into events with the agent's row and drops the text.
// session is the file's index within its source. An entry with no time of its own is dropped
// and counted in untimed. zone is the zone a reset clock time that names none is read in.
//
// A message the person typed is a user event. An assistant entry that is not a summary, text or
// a tool line, is a successful reply. A summary is neither. A flagged error is an error event
// with its class. Each error event gets Work when a message or a reply came before it in the
// file, in time order with log order kept for equal times.
func Reduce(row sessionlog.LimitRow, session int, entries []sessionlog.ConversationEntry, zone *time.Location) (events []Event, untimed int) {
	r := reducer{zone: zone}
	for _, e := range entries {
		r.add(row, session, e)
	}
	return r.finish(), r.untimed
}

// reducer is Reduce one entry at a time, so a read keeps events and never a file's entries.
type reducer struct {
	events  []Event
	untimed int
	// zone is the zone a reset clock time that names none is read in: the machine's, where
	// the agent printed it. Nil reads it in UTC.
	zone *time.Location
}

func (r *reducer) add(row sessionlog.LimitRow, session int, e sessionlog.ConversationEntry) {
	if e.At.IsZero() {
		r.untimed++
		return
	}
	ev := Event{At: e.At.UTC(), Session: session, ID: e.ID}
	switch {
	case sessionlog.IsErrorEntry(e):
		ev.Kind = EventError
		ev.Facts = sessionlog.ClassifyEntry(row, e, r.zone)
	case e.Role == sessionlog.ConversationUser && e.Kind == sessionlog.ConversationUser:
		ev.Kind = EventUser
	case e.Role == sessionlog.ConversationAssistant && e.Kind == sessionlog.ConversationAssistant:
		ev.Kind = EventReply
	default:
		return
	}
	r.events = append(r.events, ev)
}

// finish puts the events in time order, log order kept for equal times, and marks Work.
func (r *reducer) finish() []Event {
	events := r.events
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	work := false
	for i := range events {
		switch events[i].Kind {
		case EventUser, EventReply:
			work = true
		case EventError:
			events[i].Work = work
		}
	}
	return events
}

// window is the count's time bounds and zone.
type window struct {
	since, now time.Time
	loc        *time.Location
}

func newWindow(now time.Time, days int, loc *time.Location) window {
	if loc == nil {
		loc = time.UTC
	}
	return window{since: now.Add(-time.Duration(days) * 24 * time.Hour), now: now, loc: loc}
}

func (w window) in(t time.Time) bool { return !t.Before(w.since) && !t.After(w.now) }

// lineKey names one log line: its own id where the log gives one, else its time and facts.
type lineKey struct {
	id    string
	at    time.Time
	facts sessionlog.EntryFacts
}

func keyOf(e Event) lineKey {
	if e.ID != "" {
		return lineKey{id: e.ID}
	}
	return lineKey{at: e.At, facts: e.Facts}
}

// line is one counted error line with every place it occurs, a repeat included.
type line struct {
	at    time.Time
	facts sessionlog.EntryFacts
	occ   []Event
	// limit is the index of the limit limitRows joined the line to.
	limit int
}

// sourceLines are the error lines of one source inside the window, each counted once.
func sourceLines(events []Event, w window) (limits []*line, other map[sessionlog.EntryClass]int) {
	other = map[sessionlog.EntryClass]int{}
	byKey := map[lineKey]*line{}
	for _, e := range events {
		if e.Kind != EventError || !w.in(e.At) {
			continue
		}
		k := keyOf(e)
		if l, ok := byKey[k]; ok {
			l.occ = append(l.occ, e)
			continue
		}
		l := &line{at: e.At, facts: e.Facts, occ: []Event{e}}
		byKey[k] = l
		if e.Facts.Class == sessionlog.ClassUsageLimit {
			limits = append(limits, l)
		} else {
			other[e.Facts.Class]++
		}
	}
	sort.SliceStable(limits, func(i, j int) bool { return limits[i].at.Before(limits[j].at) })
	return limits, other
}

// replyTimes are the times of every successful reply of a source, at any time, sorted.
func replyTimes(events []Event) []time.Time {
	var out []time.Time
	for _, e := range events {
		if e.Kind == EventReply {
			out = append(out, e.At)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// after returns the first time in sorted times strictly after t.
func after(times []time.Time, t time.Time) (time.Time, bool) {
	i := sort.Search(len(times), func(i int) bool { return times[i].After(t) })
	if i == len(times) {
		return time.Time{}, false
	}
	return times[i], true
}

func resetOf(f sessionlog.EntryFacts) (time.Time, bool) {
	if f.ResetsAt <= 0 {
		return time.Time{}, false
	}
	return time.Unix(f.ResetsAt, 0).UTC(), true
}

// roundMinutes rounds a duration to whole minutes half to even, as the script's round does.
func roundMinutes(d time.Duration) int { return int(math.RoundToEven(d.Minutes())) }

// limitRows joins lines into limits. A line with a reset joins any limit whose reset lies within
// SameReset of its own. A line with no reset joins the limit before it unless a reply lies after
// the previous line and before it. Each line's limit index is set.
func limitRows(lines []*line, replies []time.Time) []Limit {
	type acc struct {
		start         time.Time
		reset         time.Time
		hasReset      bool
		window, model string
		lines         int
	}
	var out []*acc
	var prev time.Time
	for _, l := range lines {
		reset, has := resetOf(l.facts)
		at := -1
		if has {
			for i, x := range out {
				if x.hasReset && absDur(x.reset.Sub(reset)) <= SameReset {
					at = i
					break
				}
			}
		} else if len(out) > 0 {
			if r, ok := after(replies, prev); !ok || !r.Before(l.at) {
				at = len(out) - 1
			}
		}
		if at < 0 {
			out = append(out, &acc{start: l.at, reset: reset, hasReset: has, window: l.facts.Window})
			at = len(out) - 1
		}
		lim := out[at]
		l.limit = at
		lim.lines++
		if lim.window == "" && l.facts.Window != "" {
			lim.window = l.facts.Window
		}
		if lim.model == "" && l.facts.Model != "" {
			lim.model = l.facts.Model
		}
		prev = l.at
	}
	rows := make([]Limit, 0, len(out))
	for _, x := range out {
		row := Limit{Start: x.start, Window: x.window, Model: x.model, Lines: x.lines}
		if x.hasReset {
			reset := x.reset
			row.Reset = &reset
			m := roundMinutes(x.reset.Sub(x.start))
			row.MinutesToReset = &m
			r, ok := after(replies, x.start)
			before := ok && r.Before(x.reset)
			row.ReplyBeforeReset = &before
		}
		rows = append(rows, row)
	}
	return rows
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// episodes counts runs of limit lines with no reply between them.
func episodes(lines []*line, replies []time.Time) int {
	n := 0
	var prev time.Time
	for i, l := range lines {
		if i == 0 {
			n++
		} else if r, ok := after(replies, prev); ok && r.Before(l.at) {
			n++
		}
		prev = l.at
	}
	return n
}

// lockout returns the spans from each limit line with a reset to that reset, each ended early
// at the next reply after the line and clipped at now, then merged.
func lockout(lines []*line, replies []time.Time, now time.Time) (spans, early int, merged []Span) {
	var all []Span
	for _, l := range lines {
		end, ok := resetOf(l.facts)
		if !ok {
			continue
		}
		if r, ok := after(replies, l.at); ok && r.Before(end) {
			end = r
			early++
		}
		if end.After(now) {
			end = now
		}
		all = append(all, Span{l.at, end})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Start.Equal(all[j].Start) {
			return all[i].End.Before(all[j].End)
		}
		return all[i].Start.Before(all[j].Start)
	})
	for _, s := range all {
		if n := len(merged); n > 0 && !s.Start.After(merged[n-1].End) {
			if s.End.After(merged[n-1].End) {
				merged[n-1].End = s.End
			}
			continue
		}
		merged = append(merged, s)
	}
	return len(all), early, merged
}

// dayStart is local midnight of the day t falls on.
func dayStart(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

// nextDay is local midnight of the day after day, a real local midnight across a daylight
// saving change. The script steps in the fixed offset of the span's start instead, which
// differs only for a span that crosses a change.
func nextDay(day time.Time, loc *time.Location) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, loc)
}

// messageDays holds the first and last typed message of each local day, in every source.
type messageDays map[time.Time]Span

func (m messageDays) add(t time.Time, loc *time.Location) {
	d := dayStart(t, loc)
	s, ok := m[d]
	if !ok {
		m[d] = Span{t, t}
		return
	}
	if t.Before(s.Start) {
		s.Start = t
	}
	if t.After(s.End) {
		s.End = t
	}
	m[d] = s
}

// workingMinutes gives the second and third working time figures. The second sums the merged
// spans that end on the local day they began. The third sums the part of each merged span
// between the first and last message of each local day it touches.
func workingMinutes(merged []Span, days messageDays, loc *time.Location) (sameDay, messageDay int) {
	var c2, c3 time.Duration
	for _, s := range merged {
		if dayStart(s.Start, loc).Equal(dayStart(s.End, loc)) {
			c2 += s.End.Sub(s.Start)
		}
		for d := dayStart(s.Start, loc); d.Before(s.End); d = nextDay(d, loc) {
			m, ok := days[d]
			if !ok {
				continue
			}
			lo := latest(s.Start, m.Start, d)
			hi := earliest(s.End, m.End, nextDay(d, loc))
			if hi.After(lo) {
				c3 += hi.Sub(lo)
			}
		}
	}
	return roundMinutes(c2), roundMinutes(c3)
}

func latest(ts ...time.Time) time.Time {
	out := ts[0]
	for _, t := range ts[1:] {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func earliest(ts ...time.Time) time.Time {
	out := ts[0]
	for _, t := range ts[1:] {
		if t.Before(out) {
			out = t
		}
	}
	return out
}

// cutOff applies the script's rule per session: a limit counts as cut off when it ended a turn
// with work in it, whatever follows. A limit met again with no reply between counts once, at
// its last line. It is picked up when a reply follows it in the same session before the next
// limit. A line repeated in a resumed session's newer file is one limit: it is cut off when any
// of its places qualifies and picked up when a reply follows it in any of them.
func cutOff(events []Event, lines []*line, w window) []CutOffSession {
	counted := map[lineKey]*line{}
	for _, l := range lines {
		counted[keyOf(l.occ[0])] = l
	}
	bySession := map[int][]Event{}
	var order []int
	for _, e := range events {
		if e.Kind == EventError && !(e.Facts.Class == sessionlog.ClassUsageLimit && w.in(e.At)) {
			continue
		}
		if _, ok := bySession[e.Session]; !ok {
			order = append(order, e.Session)
		}
		bySession[e.Session] = append(bySession[e.Session], e)
	}
	type verdict struct {
		at       time.Time
		session  int
		pickedUp bool
		cut      bool
	}
	got := map[lineKey]*verdict{}
	var keys []lineKey
	sort.Ints(order)
	for _, sess := range order {
		ev := bySession[sess]
		sort.SliceStable(ev, func(i, j int) bool { return ev[i].At.Before(ev[j].At) })
		var idx []int
		for i, e := range ev {
			if e.Kind == EventError {
				idx = append(idx, i)
			}
		}
		for n, i := range idx {
			next := len(ev)
			if n+1 < len(idx) {
				next = idx[n+1]
			}
			reply := false
			for _, e := range ev[i+1 : next] {
				if e.Kind == EventReply {
					reply = true
					break
				}
			}
			if !reply && n+1 < len(idx) {
				continue // the same stop met again
			}
			if !ev[i].Work {
				continue
			}
			k := keyOf(ev[i])
			if counted[k] == nil {
				continue
			}
			v, ok := got[k]
			if !ok {
				v = &verdict{at: ev[i].At, session: sess}
				got[k] = v
				keys = append(keys, k)
			}
			if !v.cut || (reply && !v.pickedUp) {
				v.session = sess
			}
			v.cut = true
			v.pickedUp = v.pickedUp || reply
		}
	}
	out := make([]CutOffSession, 0, len(keys))
	for _, k := range keys {
		v := got[k]
		out = append(out, CutOffSession{Session: v.session, At: v.at, Limit: counted[k].limit, PickedUp: v.pickedUp})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Count builds the report from the events of every source. Limit lines and typed messages
// count inside [now-days, now]. Replies count at any time, as in the script, because an early
// end may come from any session. loc is the zone local days are counted in.
func Count(sources []SourceEvents, now time.Time, days int, loc *time.Location) Report {
	w := newWindow(now, days, loc)
	rep := Report{Days: days, Since: w.since, Now: now, Zone: w.loc.String()}
	msgs := messageDays{}
	for _, src := range sources {
		if src.Status != StatusCounted {
			continue
		}
		for _, e := range src.Events {
			if e.Kind == EventUser && w.in(e.At) {
				msgs.add(e.At, w.loc)
			}
		}
	}
	for _, src := range sources {
		ar := AgentReport{
			Agent: src.Agent, ConfigDir: src.ConfigDir, Status: src.Status, Files: src.Files,
			OddLines: src.OddLines, Untimed: src.Untimed, Snapshots: src.Snapshots,
			Limits: []Limit{}, CutOffSessions: []CutOffSession{}, OtherErrors: map[sessionlog.EntryClass]int{},
		}
		if src.Status == StatusCounted {
			ar.LogsStart = src.LogsStart
			lines, other := sourceLines(src.Events, w)
			replies := replyTimes(src.Events)
			ar.OtherErrors = other
			ar.LimitLines = len(lines)
			for _, l := range lines {
				if _, ok := resetOf(l.facts); ok {
					ar.LimitLinesWithReset++
				}
			}
			ar.Limits = limitRows(lines, replies)
			ar.Episodes = episodes(lines, replies)
			spans, early, merged := lockout(lines, replies, now)
			var total time.Duration
			for _, s := range merged {
				total += s.End.Sub(s.Start)
			}
			same, msgDay := workingMinutes(merged, msgs, w.loc)
			ar.Lockout = Lockout{
				Spans: spans, EndedEarly: early, AfterMerging: len(merged), Minutes: roundMinutes(total),
				MinutesSameDay: same, MinutesMessageDay: msgDay,
			}
			ar.CutOffSessions = cutOff(src.Events, lines, w)
			for _, c := range ar.CutOffSessions {
				ar.CutOff.CutOff++
				if c.PickedUp {
					ar.CutOff.PickedUp++
				}
			}
			ar.CutOff.NeverPickedUp = ar.CutOff.CutOff - ar.CutOff.PickedUp
		}
		rep.Agents = append(rep.Agents, ar)
	}
	return rep
}

// Reach returns the stretches of time a second pass must cover, from the first pass's events,
// merged and oldest first. Each limit line with a reset adds every local day from the day of
// the line to the day of its reset, which holds its span, its early end and the messages the
// third working time figure reads. A pair of consecutive limit lines with no reply between them
// in the first pass adds the stretch between them, because joining a line with no reset and
// counting episodes ask whether a reply lies there.
func Reach(firstPass []SourceEvents, now time.Time, days int, loc *time.Location) []Span {
	w := newWindow(now, days, loc)
	var out []Span
	for _, src := range firstPass {
		if src.Status != StatusCounted {
			continue
		}
		lines, _ := sourceLines(src.Events, w)
		replies := replyTimes(src.Events)
		for i, l := range lines {
			if reset, ok := resetOf(l.facts); ok {
				out = append(out, Span{dayStart(l.at, w.loc), nextDay(dayStart(reset, w.loc), w.loc)})
			}
			if i > 0 {
				prev := lines[i-1].at
				if r, ok := after(replies, prev); !ok || !r.Before(l.at) {
					out = append(out, Span{prev, l.at})
				}
			}
		}
	}
	return mergeSpans(out)
}

func mergeSpans(in []Span) []Span {
	sort.Slice(in, func(i, j int) bool { return in[i].Start.Before(in[j].Start) })
	var out []Span
	for _, s := range in {
		if n := len(out); n > 0 && !s.Start.After(out[n-1].End) {
			if s.End.After(out[n-1].End) {
				out[n-1].End = s.End
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// SecondPass returns the files whose life overlaps any stretch in reach. A file whose first
// entry time is not known is taken to start at any time before its last change.
func SecondPass(reach []Span, lives []FileLife) []FileLife {
	var out []FileLife
	for _, f := range lives {
		for _, s := range reach {
			if f.Modified.Before(s.Start) {
				continue
			}
			if !f.First.IsZero() && f.First.After(s.End) {
				continue
			}
			out = append(out, f)
			break
		}
	}
	return out
}
