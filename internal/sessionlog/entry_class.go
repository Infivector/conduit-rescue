package sessionlog

import (
	"strings"
	"time"
)

// EntryClass is what one entry is when a history of limits is counted.
type EntryClass string

const (
	// ClassNone is an entry that is not an error: a message, a reply or a tool line.
	ClassNone EntryClass = ""
	// ClassUsageLimit is a spent plan window.
	ClassUsageLimit EntryClass = "usage_limit"
	// ClassRateLimit is a short rate limit. It is counted and adds no time.
	ClassRateLimit EntryClass = "rate_limit"
	// ClassBilling is a billing or account stop. It is counted and adds no time.
	ClassBilling EntryClass = "billing"
	// ClassOverload is provider overload. It is dropped from every limit figure.
	ClassOverload EntryClass = "overload"
	// ClassOther is any other flagged error, a sign-in failure among them.
	ClassOther EntryClass = "other"
)

// EntryFacts are the facts of one entry a count needs, with no text.
type EntryFacts struct {
	Class EntryClass
	// ResetsAt is the usage limit's reset as Unix seconds, bounded to MaxQuotaWindow after the
	// entry, or 0.
	ResetsAt int64
	// Window names the limit window as the agent's log does, or "".
	Window string
	// Model is the model words the limit line itself gives, or "".
	Model string
}

// ClassifyEntry classes one entry by the agent's row, with the entry's own time as now, so a
// history reads the same whenever it is counted. The wall clock is never read. zone is the
// zone a reset clock time that names no zone is read in, such as Codex's "try again at 3:42
// PM", which Codex prints in the machine's zone. Nil reads it in UTC. Only that zone changes,
// never the instant: a text that names its own zone and a reset from the line's fields read
// the same in any zone.
func ClassifyEntry(row LimitRow, e ConversationEntry, zone *time.Location) EntryFacts {
	if !IsErrorEntry(e) {
		return EntryFacts{}
	}
	now := e.At
	if zone != nil {
		now = now.In(zone)
	}
	ev := ErrorEntryEvent(row, e, now)
	if ev.Overloaded {
		return EntryFacts{Class: ClassOverload}
	}
	switch ev.Class {
	case QuotaExhausted:
		return EntryFacts{Class: ClassUsageLimit, ResetsAt: ev.ResetsAt, Window: e.Limit.Window, Model: LimitModelWords(row, e.Text)}
	case QuotaRateLimited:
		return EntryFacts{Class: ClassRateLimit}
	case QuotaBillingBlocked:
		return EntryFacts{Class: ClassBilling}
	}
	return EntryFacts{Class: ClassOther}
}

// LimitModelWords returns the model words a usage limit's text gives through the row's
// declared pattern, as the text has them lowered, or "". The quota event's Scope is not used:
// it names only the families the engine switches on.
func LimitModelWords(row LimitRow, text string) string {
	if row.ExhaustedRe == nil {
		return ""
	}
	m := row.ExhaustedRe.FindStringSubmatch(strings.ToLower(text))
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}
