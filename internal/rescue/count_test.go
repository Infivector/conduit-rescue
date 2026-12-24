package rescue

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

func tm(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.UTC()
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// b builds the events of one source in a readable way.
type b struct {
	t  *testing.T
	ev []Event
}

func (x *b) user(sess int, at string) *b {
	x.ev = append(x.ev, Event{At: tm(x.t, at), Kind: EventUser, Session: sess})
	return x
}

func (x *b) reply(sess int, at string) *b {
	x.ev = append(x.ev, Event{At: tm(x.t, at), Kind: EventReply, Session: sess})
	return x
}

// limit adds a usage limit line. reset may be "" for none. Work is set when the session has a
// message or a reply before the line, as Reduce sets it.
func (x *b) limit(sess int, at, reset, id string) *b {
	f := sessionlog.EntryFacts{Class: sessionlog.ClassUsageLimit, Window: "seven_day", Model: "fable"}
	if reset != "" {
		f.ResetsAt = tm(x.t, reset).Unix()
	}
	e := Event{At: tm(x.t, at), Kind: EventError, Facts: f, Session: sess, ID: id}
	for _, p := range x.ev {
		if p.Session == sess && (p.Kind == EventUser || p.Kind == EventReply) && !p.At.After(e.At) {
			e.Work = true
		}
	}
	x.ev = append(x.ev, e)
	return x
}

func (x *b) src(agent, dir string) SourceEvents {
	return SourceEvents{Agent: agent, ConfigDir: dir, Status: StatusCounted, Events: x.ev}
}

func newB(t *testing.T) *b { return &b{t: t} }

const countNow = "2031-01-20T12:00:00Z"

func count(t *testing.T, loc *time.Location, srcs ...SourceEvents) Report {
	t.Helper()
	if loc == nil {
		loc = zone(t, "Asia/Kolkata")
	}
	return Count(srcs, tm(t, countNow), 30, loc)
}

type want struct {
	lines, limits, spans, early, merged, minutes, sameDay, msgDay, cut, picked, episodes int
}

func check(t *testing.T, name string, got AgentReport, w want) {
	t.Helper()
	g := want{
		got.LimitLines, len(got.Limits), got.Lockout.Spans, got.Lockout.EndedEarly, got.Lockout.AfterMerging,
		got.Lockout.Minutes, got.Lockout.MinutesSameDay, got.Lockout.MinutesMessageDay,
		got.CutOff.CutOff, got.CutOff.PickedUp, got.Episodes,
	}
	if g != w {
		t.Errorf("%s:\n got %+v\nwant %+v", name, g, w)
	}
	if got.CutOff.NeverPickedUp != got.CutOff.CutOff-got.CutOff.PickedUp || len(got.CutOffSessions) != got.CutOff.CutOff {
		t.Errorf("%s: cut-off list and counts disagree: %+v", name, got.CutOff)
	}
}

func TestCountTable(t *testing.T) {
	cases := []struct {
		name string
		srcs func() []SourceEvents
		loc  *time.Location
		now  string
		want want
	}{
		{"ten sessions stopped by one limit", func() []SourceEvents {
			x := newB(t)
			for i := 0; i < 10; i++ {
				x.user(i, "2031-01-10T09:00:00Z")
				x.limit(i, "2031-01-10T10:0"+string(rune('0'+i))+":00Z", "2031-01-10T13:00:00Z", "")
			}
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 10, limits: 1, spans: 10, merged: 1, minutes: 180, sameDay: 180, cut: 10, episodes: 1}},

		{"two limits whose spans overlap", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "").
				user(1, "2031-01-10T10:30:00Z").
				limit(1, "2031-01-10T11:00:00Z", "2031-01-10T15:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 2, limits: 2, spans: 2, merged: 1, minutes: 300, sameDay: 300, msgDay: 30, cut: 2, episodes: 1}},

		{"an early end from the same session", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T10:00:00Z").
				limit(0, "2031-01-10T10:05:00Z", "2031-01-10T13:00:00Z", "").
				reply(0, "2031-01-10T11:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, early: 1, merged: 1, minutes: 55, sameDay: 55, cut: 1, picked: 1, episodes: 1}},

		{"an early end from another session with no marker", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T10:00:00Z").
				limit(0, "2031-01-10T10:05:00Z", "2031-01-10T13:00:00Z", "").
				reply(1, "2031-01-10T11:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, early: 1, merged: 1, minutes: 55, sameDay: 55, cut: 1, episodes: 1}},

		{"an early end on another model", func() []SourceEvents {
			// The limit names one model and the reply came on another: replies carry no
			// model, so any successful reply ends the span.
			x := newB(t).user(0, "2031-01-10T10:00:00Z").
				limit(0, "2031-01-10T10:05:00Z", "2031-01-10T13:00:00Z", "").
				reply(0, "2031-01-10T10:35:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, early: 1, merged: 1, minutes: 30, sameDay: 30, cut: 1, picked: 1, episodes: 1}},

		{"a reply from another agent does not end the span", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T10:00:00Z").limit(0, "2031-01-10T10:05:00Z", "2031-01-10T13:00:00Z", "")
			y := newB(t).reply(0, "2031-01-10T11:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a"), y.src(agentid.Codex, "b")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 175, sameDay: 175, cut: 1, episodes: 1}},

		{"a reply from another config folder does not end the span", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T10:00:00Z").limit(0, "2031-01-10T10:05:00Z", "2031-01-10T13:00:00Z", "")
			y := newB(t).reply(0, "2031-01-10T11:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a"), y.src(agentid.ClaudeCode, "b")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 175, sameDay: 175, cut: 1, episodes: 1}},

		{"a line with no reset joins the limit before it", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "").
				limit(0, "2031-01-10T10:10:00Z", "", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 2, limits: 1, spans: 1, merged: 1, minutes: 180, sameDay: 180, cut: 1, episodes: 1}},

		{"a line with no reset after a reply starts a new limit", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "").
				reply(1, "2031-01-10T10:05:00Z").
				user(2, "2031-01-10T10:06:00Z").
				limit(2, "2031-01-10T10:10:00Z", "", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 2, limits: 2, spans: 1, early: 1, merged: 1, minutes: 5, sameDay: 5, msgDay: 5, cut: 2, episodes: 2}},

		{"a limit line just outside the window whose span reaches into it", func() []SourceEvents {
			// The script counts lines by their own time, so the line and its span are both
			// left out.
			x := newB(t).user(0, "2030-12-21T09:00:00Z").
				limit(0, "2030-12-21T10:00:00Z", "2030-12-21T15:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{}},

		{"a span across midnight: early end the same evening", func() []SourceEvents {
			// 22:30 IST to a reset at 02:00 IST, a reply at 23:30 IST. The script's second
			// figure takes the merged span's end, which is the same evening, so it counts
			// 60 minutes. A rule on the reset's day would count none.
			x := newB(t).user(0, "2031-01-12T04:00:00Z").user(0, "2031-01-12T16:50:00Z").
				limit(0, "2031-01-12T17:00:00Z", "2031-01-12T20:30:00Z", "").
				reply(1, "2031-01-12T18:00:00Z").user(1, "2031-01-12T18:20:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, early: 1, merged: 1, minutes: 60, sameDay: 60, msgDay: 60, cut: 1, episodes: 1}},

		{"a span across midnight: no early end", func() []SourceEvents {
			// 22:30 IST to 02:00 IST. Nothing on the same day. The third figure counts from
			// the line to the last message of that day, 23:50 IST.
			x := newB(t).user(0, "2031-01-12T04:00:00Z").user(0, "2031-01-12T16:50:00Z").
				limit(0, "2031-01-12T17:00:00Z", "2031-01-12T20:30:00Z", "").
				user(1, "2031-01-12T18:20:00Z").user(1, "2031-01-13T03:30:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 210, sameDay: 0, msgDay: 80, cut: 1, episodes: 1}},

		{"a span across the spring daylight saving change", func() []SourceEvents {
			// 00:30 EST to 06:30 EDT is five hours of absolute time.
			x := newB(t).user(0, "2031-03-09T05:10:00Z").
				limit(0, "2031-03-09T05:30:00Z", "2031-03-09T10:30:00Z", "").
				user(0, "2031-03-09T14:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, zone(t, "America/New_York"), "2031-03-20T12:00:00Z", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 300, sameDay: 300, msgDay: 300, cut: 1, episodes: 1}},

		{"a span across the autumn daylight saving change", func() []SourceEvents {
			// 00:30 EDT to 05:30 EST is six hours of absolute time.
			x := newB(t).user(0, "2031-11-02T04:10:00Z").
				limit(0, "2031-11-02T04:30:00Z", "2031-11-02T10:30:00Z", "").
				user(0, "2031-11-02T14:00:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, zone(t, "America/New_York"), "2031-11-10T12:00:00Z", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 360, sameDay: 360, msgDay: 360, cut: 1, episodes: 1}},

		{"a weekly limit is clipped at now", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-19T11:00:00Z").
				limit(0, "2031-01-19T12:00:00Z", "2031-01-26T12:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 1440, sameDay: 0, msgDay: 0, cut: 1, episodes: 1}},

		{"the same stop met again counts once", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "").
				limit(0, "2031-01-10T10:02:00Z", "2031-01-10T13:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 2, limits: 1, spans: 2, merged: 1, minutes: 180, sameDay: 180, cut: 1, episodes: 1}},

		{"a limit with no work before it is not cut off", func() []SourceEvents {
			x := newB(t).limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 180, sameDay: 180, episodes: 1}},

		{"two lines at the same second with their own ids are two lines", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").user(1, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "id-a").
				limit(1, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "id-b")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 2, limits: 1, spans: 2, merged: 1, minutes: 180, sameDay: 180, cut: 2, episodes: 1}},

		{"a log with no ids drops a repeat by its time and facts", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").user(1, "2031-01-10T09:00:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "").
				limit(1, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 180, sameDay: 180, cut: 1, episodes: 1}},

		{"a line a resumed session repeats is one limit and is picked up", func() []SourceEvents {
			x := newB(t).user(0, "2031-01-10T09:00:00Z").reply(0, "2031-01-10T09:01:00Z").
				limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "u5").
				user(1, "2031-01-10T09:00:00Z").reply(1, "2031-01-10T09:01:00Z").
				limit(1, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "u5").
				reply(1, "2031-01-10T13:10:00Z")
			return []SourceEvents{x.src(agentid.ClaudeCode, "a")}
		}, nil, "", want{lines: 1, limits: 1, spans: 1, merged: 1, minutes: 180, sameDay: 180, cut: 1, picked: 1, episodes: 1}},
	}
	for _, c := range cases {
		now := c.now
		if now == "" {
			now = countNow
		}
		loc := c.loc
		if loc == nil {
			loc = zone(t, "Asia/Kolkata")
		}
		rep := Count(c.srcs(), tm(t, now), 30, loc)
		check(t, c.name, rep.Agents[0], c.want)
	}
}

func TestCountOtherClassesAddNoTime(t *testing.T) {
	x := newB(t).user(0, "2031-01-10T09:00:00Z")
	for i, cl := range []sessionlog.EntryClass{sessionlog.ClassRateLimit, sessionlog.ClassBilling, sessionlog.ClassOverload, sessionlog.ClassOther, sessionlog.ClassOther} {
		x.ev = append(x.ev, Event{At: tm(t, "2031-01-10T10:00:00Z").Add(time.Duration(i) * time.Minute), Kind: EventError, Facts: sessionlog.EntryFacts{Class: cl}, Session: 0})
	}
	got := count(t, nil, x.src(agentid.ClaudeCode, "a")).Agents[0]
	check(t, "other classes", got, want{})
	w := map[sessionlog.EntryClass]int{sessionlog.ClassRateLimit: 1, sessionlog.ClassBilling: 1, sessionlog.ClassOverload: 1, sessionlog.ClassOther: 2}
	if len(got.OtherErrors) != len(w) {
		t.Fatalf("other errors = %v, want %v", got.OtherErrors, w)
	}
	for k, v := range w {
		if got.OtherErrors[k] != v {
			t.Errorf("other errors = %v, want %v", got.OtherErrors, w)
		}
	}
}

func TestCountReportsAnAgentItCannotCount(t *testing.T) {
	for _, st := range []Status{StatusNotCounted, StatusConfigMissing, StatusConfigUnreadable} {
		x := newB(t).user(0, "2031-01-10T09:00:00Z").limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "")
		src := x.src(agentid.ClaudeCode, "a")
		src.Status = st
		got := count(t, nil, src).Agents[0]
		if got.Status != st || got.LimitLines != 0 || len(got.Limits) != 0 {
			t.Errorf("%s: got %+v", st, got)
		}
	}
}

func TestReduceDropsUntimedEntriesAndBoundsResets(t *testing.T) {
	a, _ := sessionlog.AgentRowByID(agentid.ClaudeCode)
	row := sessionlog.NewLimitRow(*a.LimitText)
	at := tm(t, "2031-01-10T10:00:00Z")
	limitAt := func(reset time.Time) sessionlog.ConversationEntry {
		e := sessionlog.ErrorEntry(agentid.ClaudeCode, at, "You've reached your Fable limit")
		e.Limit = sessionlog.EntryLimit{Class: sessionlog.QuotaExhausted, ResetsAt: reset.Unix(), Window: "seven_day"}
		return e
	}
	entries := []sessionlog.ConversationEntry{
		{Role: sessionlog.ConversationUser, Kind: sessionlog.ConversationUser, Text: "hi", At: at.Add(-time.Minute)},
		{Role: sessionlog.ConversationUser, Kind: sessionlog.ConversationUser, Text: "no time"},
		{Role: sessionlog.ConversationAssistant, Kind: sessionlog.ConversationSummary, Text: "summary", At: at.Add(-30 * time.Second)},
		limitAt(at.Add(7 * 24 * time.Hour)),
		limitAt(at.Add(8*24*time.Hour + time.Minute)),
		limitAt(at.Add(-time.Minute)),
	}
	events, untimed := Reduce(row, 3, entries, nil)
	if untimed != 1 {
		t.Fatalf("untimed = %d, want 1", untimed)
	}
	if len(events) != 4 {
		t.Fatalf("a summary is neither a message nor a reply: got %d events, want 4", len(events))
	}
	if events[0].Kind != EventUser || events[0].Session != 3 {
		t.Fatalf("first event = %+v", events[0])
	}
	resets := []int64{events[1].Facts.ResetsAt, events[2].Facts.ResetsAt, events[3].Facts.ResetsAt}
	if resets[0] != at.Add(7*24*time.Hour).Unix() || resets[1] != 0 || resets[2] != 0 {
		t.Fatalf("a 7 day reset counts, one past 8 days and one before its line do not: got %v", resets)
	}
	for _, e := range events[1:] {
		if !e.Work || e.Facts.Class != sessionlog.ClassUsageLimit {
			t.Fatalf("limit event = %+v", e)
		}
	}
}
