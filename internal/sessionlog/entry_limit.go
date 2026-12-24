package sessionlog

import (
	"time"
)

// ErrorEntryLimit returns the limit facts of a flagged log line: a usage limit when the
// agent's row names code as a spent window and the line's limit status is rejected, else the
// zero value. A zero row names no code.
func ErrorEntryLimit(row LimitRow, code, status string, resetsAt int64, window string) EntryLimit {
	if code == "" || status != LimitRejected {
		return EntryLimit{}
	}
	for _, c := range row.ExhaustedCodes {
		if c == code {
			if resetsAt < 0 {
				resetsAt = 0
			}
			return EntryLimit{Class: QuotaExhausted, ResetsAt: NormalizeEpoch(resetsAt), Window: window}
		}
	}
	return EntryLimit{}
}

// ClassifyErrorEntries reports whether any error entry reads as a usage or rate
// limit that another agent could work around. Assistant and user text is never
// read, only entries the CLI itself flagged as errors.
func ClassifyErrorEntries(row LimitRow, entries []ConversationEntry) bool {
	now := time.Now()
	for _, e := range entries {
		if !IsErrorEntry(e) {
			continue
		}
		if ev := ErrorEntryEvent(row, e, now); ev.Switchable() {
			return true
		}
	}
	return false
}

// MaxLimitWait is the furthest reset time a Direct hold trusts. A later time, or one
// that is not after now, counts as no reset time.
const MaxLimitWait = 24 * time.Hour

// BoundLimitReset returns t when it is after now and at most MaxLimitWait away, else
// the zero time.
func BoundLimitReset(t, now time.Time) time.Time {
	if t.IsZero() || !t.After(now) || t.Sub(now) > MaxLimitWait {
		return time.Time{}
	}
	return t
}

// LimitResetFromEntries returns the reset time stated by the last error entry that
// reads as a limit by the agent's row, bounded by BoundLimitReset. extra is optional and
// parses an error entry the classifier does not recognise but the adapter knows is a
// limit by another signal. Assistant and user text is never read.
func LimitResetFromEntries(row LimitRow, entries []ConversationEntry, now time.Time, extra func(text string, now time.Time) int64) time.Time {
	var at int64
	for _, e := range entries {
		if !IsErrorEntry(e) {
			continue
		}
		if ev := ErrorEntryEvent(row, e, now); ev.Switchable() {
			at = ev.ResetsAt
		} else if extra != nil {
			if v := extra(e.Text, now); v != 0 {
				at = v
			}
		}
	}
	if at <= 0 {
		return time.Time{}
	}
	return BoundLimitReset(time.Unix(at, 0), now)
}

// ErrorEntryEvent classes one error entry. The limit facts the entry's own log line
// states come first and the text rules are the fallback. A billing stop in the text still
// wins, as it does in the text rules, because waiting never fixes it. A line reset the
// facts do not give is read from the text. A zero row reads no text as a limit.
func ErrorEntryEvent(row LimitRow, e ConversationEntry, now time.Time) QuotaEvent {
	ev := ClassifyLimitText(row, e.Text, now)
	if e.Limit.Class == QuotaNone || ev.Class == QuotaBillingBlocked {
		return ev
	}
	out := QuotaEvent{Class: e.Limit.Class, Scope: ev.Scope, Source: ev.Source}
	if e.Limit.ResetsAt > 0 {
		out.ResetsAt = BoundedReset(time.Unix(e.Limit.ResetsAt, 0), now)
	} else if ev.Class == e.Limit.Class {
		out.ResetsAt = ev.ResetsAt
	}
	if out.Source == "" {
		out.Source = row.Source()
	}
	return out.Normalized()
}
