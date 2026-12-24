package rescue

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The first screen is safe to post: it holds counts, agent names, model words and times, and
// no path, folder name, prompt text, session id or account.

// RenderCard renders the first screen.
func RenderCard(rep Report, o Render) []byte {
	rep = o.coveredOnly(rep)
	sessions := sessionsCutOff(rep)
	s := &screen{o: o}
	names := o.sourceNames(rep.Agents)
	s.raw(s.bold(fmt.Sprintf(textWindow, rep.Days)))
	s.blank()

	var counted []int
	for i, a := range rep.Agents {
		if a.Status == StatusCounted {
			counted = append(counted, i)
		}
	}
	rows := [][]string{{textHeadAgent, textHeadSessions, textHeadLimits, textHeadCutOff, textHeadLocked}}
	var byModel []string
	withModels := rows
	for _, i := range counted {
		a := rep.Agents[i]
		models := limitModels(a.Limits)
		cell := strconv.Itoa(len(a.Limits))
		modelCell := cell
		switch {
		case len(models) == 1:
			modelCell = fmt.Sprintf("%s (%s)", cell, models[0].name)
		case len(models) > 1:
			var parts []string
			for _, m := range models {
				parts = append(parts, fmt.Sprintf("%s %d", m.name, m.n))
			}
			byModel = append(byModel, fmt.Sprintf(textByModel, names[i], joinAnd(parts)))
		}
		row := []string{names[i], strconv.Itoa(sessionsRead(a)), cell, strconv.Itoa(sessions[i]), minutes(a.Lockout.Minutes)}
		rows = append(rows, row)
		withModels = append(withModels, append(append([]string{}, row[:2]...), modelCell, row[3], row[4]))
	}
	if len(counted) > 0 {
		// The model is named beside the limit when it fits, and on a line of its own when not.
		if tableWidth(withModels) <= o.width() {
			rows = withModels
		} else {
			byModel = nil
			for _, i := range counted {
				if models := limitModels(rep.Agents[i].Limits); len(models) > 0 {
					var parts []string
					for _, m := range models {
						parts = append(parts, fmt.Sprintf("%s %d", m.name, m.n))
					}
					byModel = append(byModel, fmt.Sprintf(textByModel, names[i], joinAnd(parts)))
				}
			}
		}
		for n, l := range table(rows) {
			if n == 0 {
				l = s.bold(l)
			}
			s.raw(l)
		}
		s.blank()
	}

	var notes []string
	notes = append(notes, byModel...)
	for _, i := range counted {
		if n := logsStartNote(rep, rep.Agents[i], names[i], o); n != "" {
			notes = append(notes, n)
		}
	}
	for _, i := range counted {
		if n := rep.Agents[i].Files.Skipped; n > 0 {
			notes = append(notes, fmt.Sprintf(textUnreadable, names[i], countOf(n, textFile, textFiles), map[bool]string{true: textItIs, false: textTheyAre}[n == 1]))
		}
	}
	if seen := alsoSeen(rep, counted); seen != "" {
		notes = append(notes, fmt.Sprintf(textAlsoSeen, seen))
	}
	if n := noReset(rep, counted); n > 0 {
		notes = append(notes, fmt.Sprintf(textNoReset, countOf(n, "usage limit", "usage limits"), map[bool]string{true: "it adds", false: "they add"}[n == 1]))
	}
	if still := stillLocked(rep, counted, names, o); len(still) > 0 {
		notes = append(notes, fmt.Sprintf(textStillLocked, joinAnd(still)))
	}
	for _, i := range counted {
		if limitOnlyInSnapshots(rep.Agents[i]) {
			notes = append(notes, fmt.Sprintf(textFiguresOnly, names[i], o.nameOf(rep.Agents[i].Agent)))
		}
	}
	if nc := notCounted(rep, names); len(nc) > 0 {
		notes = append(notes, fmt.Sprintf(textNotCounted, joinAnd(nc)))
	}
	if nr := notRead(o); len(nr) > 0 {
		notes = append(notes, fmt.Sprintf(textNotRead, joinAnd(nr)))
	}
	for _, n := range notes {
		s.say("  ", n)
	}
	if len(notes) > 0 {
		s.blank()
	}

	limits, cutOff, locked := 0, 0, 0
	var countedNames []string
	for _, i := range counted {
		a := rep.Agents[i]
		limits += len(a.Limits)
		cutOff += sessions[i]
		locked += a.Lockout.Minutes
		countedNames = append(countedNames, names[i])
	}
	switch {
	case len(counted) == 0:
	case limits == 0:
		s.say("", fmt.Sprintf(textNoLimits, rep.Days, joinAnd(countedNames)))
		s.blank()
	default:
		if cutOff > 0 {
			s.say("", fmt.Sprintf(textSummaryHits, times(limits), countOf(cutOff, textSessionWas, textSessionsWere)))
		} else {
			s.say("", fmt.Sprintf(textSummaryNone, times(limits)))
		}
		if locked > 0 {
			s.say("", fmt.Sprintf(textSummaryLock, minutes(locked)))
		}
		// A working time line would go here, from Lockout.MinutesSameDay or
		// Lockout.MinutesMessageDay. Which of the two is shown is not settled, so none is.
		s.blank()
	}
	if cutOff > 0 && !o.Share {
		s.say("", fmt.Sprintf(textSeeList, CommandName))
	}
	s.say("", textLocal)
	if !o.Share {
		s.blank()
		s.say("", textConduit)
	}
	return s.bytes()
}

// logsStartNote says when a source's logs start, when that is inside the window, so a short
// history is never read as the whole window. The days are whole days of 24 hours from the
// start to now, rounded down, as the window is counted, so it never claims more than the logs
// hold. It is "" when the logs reach back past the window start.
func logsStartNote(rep Report, a AgentReport, name string, o Render) string {
	if a.LogsStart == nil {
		return ""
	}
	start := day(*a.LogsStart, o.zone())
	n := int(rep.Now.Sub(*a.LogsStart) / (24 * time.Hour))
	if n < 1 {
		return fmt.Sprintf(textLogsToday, name, start)
	}
	return fmt.Sprintf(textLogsStart, name, start, countOf(n, textDay, textDays))
}

// sessionsRead are the session files a source read: those listed, less the ones skipped and
// the subagent sessions.
func sessionsRead(a AgentReport) int {
	return a.Files.Listed - a.Files.Skipped - a.Files.Sidechains
}

type modelCount struct {
	name string
	n    int
}

// limitModels counts a source's limits by the model their lines name, in the order first
// seen. A limit that names no model is left out.
func limitModels(limits []Limit) []modelCount {
	var out []modelCount
	for _, l := range limits {
		if l.Model == "" {
			continue
		}
		name := modelName(l.Model)
		i := slices.IndexFunc(out, func(m modelCount) bool { return m.name == name })
		if i < 0 {
			out = append(out, modelCount{name: name})
			i = len(out) - 1
		}
		out[i].n++
	}
	return out
}

// alsoSeen words the short rate limits and billing stops of the counted sources.
func alsoSeen(rep Report, counted []int) string {
	rate, billing := 0, 0
	for _, i := range counted {
		rate += rep.Agents[i].OtherErrors[sessionlog.ClassRateLimit]
		billing += rep.Agents[i].OtherErrors[sessionlog.ClassBilling]
	}
	var parts []string
	if rate > 0 {
		parts = append(parts, countOf(rate, "short rate limit", "short rate limits"))
	}
	if billing > 0 {
		parts = append(parts, countOf(billing, "billing stop", "billing stops"))
	}
	return joinAnd(parts)
}

// noReset counts the limits of the counted sources that gave no reset time.
func noReset(rep Report, counted []int) int {
	n := 0
	for _, i := range counted {
		for _, l := range rep.Agents[i].Limits {
			if l.Reset == nil {
				n++
			}
		}
	}
	return n
}

// limitOnlyInSnapshots reports whether a source's own usage figures say a limit was reached
// while its session files hold no usage limit line: any of the three snapshot counts above
// zero with no limit line. A version of the agent that does not record the limit in its
// session files would otherwise show as no limit at all.
func limitOnlyInSnapshots(a AgentReport) bool {
	s := a.Snapshots
	return s != nil && a.LimitLines == 0 && (s.ReachedType > 0 || s.SpendControl > 0 || s.WindowsSpent > 0)
}

// stillLocked names each counted source whose lockout is still running at now: a limit whose
// reset is later than now with no reply since it began.
func stillLocked(rep Report, counted []int, names []string, o Render) []string {
	var out []string
	for _, i := range counted {
		for _, l := range rep.Agents[i].Limits {
			if l.Reset != nil && l.Reset.After(rep.Now) && l.ReplyBeforeReset != nil && !*l.ReplyBeforeReset {
				out = append(out, names[i]+" until "+stamp(*l.Reset, o.zone()))
			}
		}
	}
	return out
}

// notCounted names each source that could not be counted, with the reason.
func notCounted(rep Report, names []string) []string {
	var out []string
	for i, a := range rep.Agents {
		var why string
		switch a.Status {
		case StatusCounted:
			continue
		case StatusConfigMissing:
			why = reasonMissing
		case StatusConfigUnreadable:
			why = reasonUnreadable
		default:
			why = reasonNoWording
		}
		out = append(out, fmt.Sprintf("%s (%s)", names[i], why))
	}
	return out
}

// notRead names the declared agents this version does not read, in declaration order.
func notRead(o Render) []string {
	read := o.read()
	var out []string
	for _, r := range o.agents() {
		if covered(r) && !slices.Contains(read, r.ID) {
			out = append(out, o.nameOf(r.ID))
		}
	}
	return out
}

// sessionsCutOff counts, per agent of the report, the sessions a limit cut off. It counts the
// rows ListRows gives, so the first screen and the list with every session agree.
func sessionsCutOff(rep Report) []int {
	out := make([]int, len(rep.Agents))
	for _, r := range ListRows(rep, func(string) bool { return true }) {
		out[r.Source]++
	}
	return out
}

// RenderShare renders the first screen to be posted: the same facts as plain text with no
// terminal codes, no hint to run a command and no line about the app.
func RenderShare(rep Report, o Render) []byte {
	o.Share, o.Style = true, false
	return []byte(strings.TrimRight(string(RenderCard(rep, o)), "\n") + "\n")
}
