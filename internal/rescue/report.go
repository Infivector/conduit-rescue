// Package rescue counts the time usage limits took from a person, from the agent logs already
// on the machine. It reads the logs through the file reader rows of internal/sessionlog and
// names no agent itself. The counting is pure: it opens no file and reads no clock,
// environment or zone, so now and the zone are arguments.
package rescue

import (
	"time"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// Status says whether one agent's logs could be counted.
type Status string

const (
	// StatusCounted is an agent whose logs were read and counted.
	StatusCounted Status = "counted"
	// StatusNotCounted is an agent whose row has no limit wording. It is never shown as zero
	// limits.
	StatusNotCounted Status = "not_counted"
	// StatusConfigMissing is an agent whose config folder does not exist.
	StatusConfigMissing Status = "config_folder_missing"
	// StatusConfigUnreadable is an agent whose config folder could not be read.
	StatusConfigUnreadable Status = "config_folder_unreadable"
)

// Report is what one count found, per agent and config folder. It holds numbers, classes,
// times and window and model names only: no log text, path, folder name or session id.
type Report struct {
	// Days is the window length.
	Days int `json:"days"`
	// Since and Now bound the window.
	Since time.Time `json:"since"`
	Now   time.Time `json:"now"`
	// Zone names the zone local days were counted in.
	Zone   string        `json:"zone"`
	Agents []AgentReport `json:"agents"`
}

// AgentReport is the count for one source: an agent and a config folder. Lockouts never
// merge across sources.
type AgentReport struct {
	Agent string `json:"agent"`
	// ConfigDir is the source's config folder. It is a private path and never serialised.
	ConfigDir string `json:"-"`
	Status    Status `json:"status"`
	Files     Files  `json:"files"`
	// OddLines counts lines the reader could not read. They are skipped, never fatal. Only
	// the files a pass parsed are counted, so a scan can give fewer than a full parse when a
	// file it did not parse holds one.
	OddLines int `json:"odd_lines"`
	// Untimed counts entries with no time of their own. They are dropped, as the reference
	// script drops them. Like OddLines, only the files a pass parsed are counted.
	Untimed int `json:"untimed"`
	// LimitLines counts usage limit lines in the window, and LimitLinesWithReset those of them
	// with a reset time.
	LimitLines          int `json:"limit_lines"`
	LimitLinesWithReset int `json:"limit_lines_with_reset"`
	// Limits are the usage limits, lines that share a reset counted once.
	Limits []Limit `json:"limits"`
	// Episodes counts runs of limit lines with no reply from the agent between them.
	Episodes int     `json:"episodes"`
	Lockout  Lockout `json:"lockout"`
	CutOff   CutOff  `json:"cut_off"`
	// CutOffSessions lists the sessions behind CutOff, one per cut-off limit, oldest first.
	CutOffSessions []CutOffSession `json:"cut_off_sessions"`
	// OtherErrors counts the flagged errors that are not usage limits, by class.
	OtherErrors map[sessionlog.EntryClass]int `json:"other_errors"`
	// Snapshots is the cross-check count of usage snapshots that say a limit was reached, for
	// an agent that writes them. It never counts as a limit.
	Snapshots *sessionlog.SnapshotCounts `json:"snapshots,omitempty"`
	// LogsStart is when the agent's logs on this machine start, when that is inside the window:
	// no session file is older than the window and none holds an entry from before it. Nil
	// when the logs reach back past the window start, and when there are none. A file whose
	// first entry time is not known counts from its last change, so the figure never claims
	// more days than the logs hold.
	LogsStart *time.Time `json:"logs_start,omitempty"`
}

// Files counts the session files of one agent and config folder.
type Files struct {
	// Listed are the files changed inside the window.
	Listed int `json:"listed"`
	// FirstPass are the files that held a marker and were parsed for limits.
	FirstPass int `json:"first_pass"`
	// SecondPass are the unmarked files parsed because their life overlaps a lockout or the
	// local day of one.
	SecondPass int `json:"second_pass"`
	// Sidechains are the subagent sessions skipped because their work belongs to a parent.
	Sidechains int `json:"sidechains"`
	// Skipped are the files that could not be read: they could not be opened, or vanished or
	// were cut short while they were read. A subagent's session is never among them.
	Skipped int `json:"skipped"`
}

// Limit is one usage limit.
type Limit struct {
	// Start is the time of its first line.
	Start time.Time `json:"start"`
	// Reset is its reset time, or nil when no line gave one.
	Reset *time.Time `json:"reset"`
	// Window and Model are the window name and the model words its lines give, or "".
	Window string `json:"window"`
	Model  string `json:"model"`
	// Lines counts the limit lines joined into it.
	Lines int `json:"lines"`
	// MinutesToReset is from Start to Reset, or nil with no reset.
	MinutesToReset *int `json:"minutes_to_reset"`
	// ReplyBeforeReset says whether a successful reply from the agent came before the reset,
	// or nil with no reset.
	ReplyBeforeReset *bool `json:"reply_before_reset"`
}

// Lockout is the time limits locked the agent out.
type Lockout struct {
	// Spans counts the spans from each limit line with a reset to that reset.
	Spans int `json:"spans"`
	// EndedEarly counts the spans a successful reply ended before the reset.
	EndedEarly int `json:"ended_early"`
	// AfterMerging counts the lockouts left once overlapping spans merge.
	AfterMerging int `json:"after_merging"`
	// Minutes is the sum of the merged spans, nights included.
	Minutes int `json:"minutes"`
	// MinutesSameDay is the second working time figure: the merged spans that end on the local
	// day they began.
	MinutesSameDay int `json:"minutes_same_day"`
	// MinutesMessageDay is the third: the part of each merged span between the person's first
	// and last message of each local day, in any agent read.
	MinutesMessageDay int `json:"minutes_message_day"`
}

// CutOff counts the limits that ended a turn with work in it.
type CutOff struct {
	CutOff int `json:"cut_off"`
	// PickedUp are those a later reply in the same session followed.
	PickedUp int `json:"picked_up"`
	// NeverPickedUp are the rest.
	NeverPickedUp int `json:"never_picked_up"`
}

// CutOffSession is one session a limit cut off. File, SessionRef and WorkDir are private and
// never serialised: a caller that shows them redacts them first.
type CutOffSession struct {
	// Session is the file's index within its source.
	Session    int    `json:"-"`
	File       string `json:"-"`
	SessionRef string `json:"-"`
	WorkDir    string `json:"-"`
	// At is the time of the limit line.
	At time.Time `json:"at"`
	// Limit is the index in the source's Limits of the limit the line belongs to.
	Limit int `json:"limit"`
	// PickedUp says whether a reply in the same session followed the limit.
	PickedUp bool `json:"picked_up"`
}

// EventKind is what one event records.
type EventKind uint8

const (
	// EventUser is a message the person typed. Only its time is kept.
	EventUser EventKind = iota + 1
	// EventReply is a successful reply from the agent.
	EventReply
	// EventError is a flagged error line. Facts holds its class.
	EventError
)

// Event is one entry reduced to what a count needs. The text is dropped as soon as the file is
// parsed.
type Event struct {
	At   time.Time
	Kind EventKind
	// Facts are the class, reset, window and model of an error event. Zero otherwise.
	Facts sessionlog.EntryFacts
	// Session is the index of the session file within its source.
	Session int
	// Work is set on an error event when a message or a reply came before it in the same
	// session, so the limit ended a turn with work in it.
	Work bool
	// ID is the log line's own id, or "" when the log gives none. A repeated line, as a resumed
	// session writes it again in its newer file, has the same id.
	ID string
}

// SourceEvents are the events of one agent and config folder, with what reading them found.
type SourceEvents struct {
	Agent     string
	ConfigDir string
	Status    Status
	Files     Files
	OddLines  int
	Untimed   int
	Events    []Event
	Snapshots *sessionlog.SnapshotCounts
	// LogsStart is AgentReport.LogsStart.
	LogsStart *time.Time
}
