package rescue

import (
	"encoding/json"
	"slices"
	"time"
)

// The --json output is a public contract. Its types are its own, so a rename inside the report
// cannot change it, and it follows the first screen's privacy rule: counts, agent ids and
// names, model words, window names and times only, never a path, folder name, prompt, session
// id or account.

// PublicReport is the --json output.
type PublicReport struct {
	// Version is JSONVersion.
	Version int       `json:"version"`
	Days    int       `json:"days"`
	Since   time.Time `json:"since"`
	Now     time.Time `json:"now"`
	// Zone names the zone local days were counted in.
	Zone   string        `json:"zone"`
	Agents []PublicAgent `json:"agents"`
	// NotRead are the ids of the agents Conduit knows that this version does not read.
	NotRead []string `json:"not_read"`
}

// PublicAgent is one agent and config folder.
type PublicAgent struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	// Source numbers the agent's config folders from 1, in the order they were read.
	Source int    `json:"source"`
	Status string `json:"status"`
	// Sessions are the session files read.
	Sessions int `json:"sessions"`
	// UnreadableFiles are the session files in the window that could not be read, so they are
	// left out of every figure. Subagent sessions are not among them.
	UnreadableFiles int `json:"unreadable_files"`
	// OddLines and Untimed count only the files the scan parsed, so they are a lower bound.
	OddLines            int              `json:"odd_lines"`
	Untimed             int              `json:"untimed"`
	LimitLines          int              `json:"limit_lines"`
	LimitLinesWithReset int              `json:"limit_lines_with_reset"`
	Limits              []PublicLimit    `json:"limits"`
	Episodes            int              `json:"episodes"`
	Lockout             PublicLockout    `json:"lockout"`
	CutOff              PublicCutOff     `json:"cut_off"`
	OtherErrors         map[string]int   `json:"other_errors"`
	Snapshots           *PublicSnapshots `json:"snapshots,omitempty"`
	// LimitOnlyInSnapshots says the agent's own usage figures show a limit was reached while
	// its session files hold no usage limit line, so limits may be missing. Left out when false.
	LimitOnlyInSnapshots bool `json:"limit_only_in_snapshots,omitempty"`
	// LogsStart is when the agent's logs on this machine start, when that is inside the
	// window, so its figures cover less than the window. It is null when the logs reach back
	// past the window start, and when the agent has none or could not be counted.
	LogsStart *time.Time `json:"logs_start"`
}

// PublicLimit is one usage limit.
type PublicLimit struct {
	Start            time.Time  `json:"start"`
	Reset            *time.Time `json:"reset"`
	Window           string     `json:"window"`
	Model            string     `json:"model"`
	Lines            int        `json:"lines"`
	MinutesToReset   *int       `json:"minutes_to_reset"`
	ReplyBeforeReset *bool      `json:"reply_before_reset"`
}

// PublicLockout is the time limits locked the agent out, with the three working time figures.
type PublicLockout struct {
	Spans             int `json:"spans"`
	EndedEarly        int `json:"ended_early"`
	AfterMerging      int `json:"after_merging"`
	Minutes           int `json:"minutes"`
	MinutesSameDay    int `json:"minutes_same_day"`
	MinutesMessageDay int `json:"minutes_message_day"`
}

// PublicCutOff counts work a limit cut off. Sessions counts each session once, as the first
// screen and the list do. Stops counts each limit line that ended a turn with work in it, so
// a session cut off twice is two stops; PickedUp and NeverPickedUp split the stops.
type PublicCutOff struct {
	Sessions      int `json:"sessions"`
	Stops         int `json:"stops"`
	PickedUp      int `json:"picked_up"`
	NeverPickedUp int `json:"never_picked_up"`
}

// PublicSnapshots is the cross-check count of usage snapshots that say a limit was reached.
type PublicSnapshots struct {
	ReachedType  int `json:"reached_type"`
	SpendControl int `json:"spend_control"`
	WindowsSpent int `json:"windows_spent"`
}

// Public turns a report into the --json output.
func Public(rep Report, o Render) PublicReport {
	rep = o.coveredOnly(rep)
	sessions := sessionsCutOff(rep)
	out := PublicReport{Version: JSONVersion, Days: rep.Days, Since: rep.Since, Now: rep.Now, Zone: rep.Zone, Agents: []PublicAgent{}, NotRead: []string{}}
	nums := sourceNumbers(rep.Agents)
	for i, a := range rep.Agents {
		p := PublicAgent{
			Agent: a.Agent, Name: o.nameOf(a.Agent), Source: nums[i], Status: string(a.Status),
			Sessions: sessionsRead(a), UnreadableFiles: a.Files.Skipped, OddLines: a.OddLines, Untimed: a.Untimed,
			LimitLines: a.LimitLines, LimitLinesWithReset: a.LimitLinesWithReset,
			Limits: []PublicLimit{}, Episodes: a.Episodes,
			Lockout: PublicLockout{Spans: a.Lockout.Spans, EndedEarly: a.Lockout.EndedEarly, AfterMerging: a.Lockout.AfterMerging,
				Minutes: a.Lockout.Minutes, MinutesSameDay: a.Lockout.MinutesSameDay, MinutesMessageDay: a.Lockout.MinutesMessageDay},
			CutOff:               PublicCutOff{Sessions: sessions[i], Stops: a.CutOff.CutOff, PickedUp: a.CutOff.PickedUp, NeverPickedUp: a.CutOff.NeverPickedUp},
			OtherErrors:          map[string]int{},
			LimitOnlyInSnapshots: a.Status == StatusCounted && limitOnlyInSnapshots(a),
			LogsStart:            a.LogsStart,
		}
		for _, l := range a.Limits {
			p.Limits = append(p.Limits, PublicLimit{Start: l.Start, Reset: l.Reset, Window: l.Window, Model: l.Model,
				Lines: l.Lines, MinutesToReset: l.MinutesToReset, ReplyBeforeReset: l.ReplyBeforeReset})
		}
		for class, n := range a.OtherErrors {
			p.OtherErrors[string(class)] = n
		}
		if s := a.Snapshots; s != nil {
			p.Snapshots = &PublicSnapshots{ReachedType: s.ReachedType, SpendControl: s.SpendControl, WindowsSpent: s.WindowsSpent}
		}
		out.Agents = append(out.Agents, p)
	}
	read := o.read()
	for _, r := range o.agents() {
		if covered(r) && !slices.Contains(read, r.ID) {
			out.NotRead = append(out.NotRead, r.ID)
		}
	}
	return out
}

// RenderJSON renders the --json output, indented, with a final new line.
func RenderJSON(rep Report, o Render) ([]byte, error) {
	b, err := json.MarshalIndent(Public(rep, o), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
