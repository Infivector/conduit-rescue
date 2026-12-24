package rescue

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// Render is what a screen needs besides the report. Rendering is pure: it opens no file and
// reads no clock or environment.
type Render struct {
	// Width is the terminal width. Zero uses DefaultWidth.
	Width int
	// Zone is the zone times are shown in. Nil uses UTC.
	Zone *time.Location
	// ASCII replaces every character outside ASCII, for a terminal that cannot show more.
	ASCII bool
	// Style allows bold text, for a terminal. Nothing needs it to be understood.
	Style bool
	// Share prints the first screen to be posted: no terminal codes and no hint to run a
	// command.
	Share bool
	// Agents are the declared agents, for their names and for the ones this version does not
	// read. Nil uses sessionlog.AgentRows.
	Agents []sessionlog.AgentRow
	// Read are the ids of the agents this version reads. Nil uses sessionlog.FileReaders.
	Read []string
}

func (o Render) width() int {
	switch {
	case o.Width <= 0:
		return DefaultWidth
	case o.Width < MinWidth:
		return MinWidth
	}
	return o.Width
}

func (o Render) zone() *time.Location {
	if o.Zone == nil {
		return time.UTC
	}
	return o.Zone
}

func (o Render) agents() []sessionlog.AgentRow {
	if o.Agents == nil {
		return sessionlog.AgentRows()
	}
	return o.Agents
}

func (o Render) read() []string {
	if o.Read != nil {
		return o.Read
	}
	var ids []string
	for _, r := range sessionlog.FileReaders() {
		ids = append(ids, r.Agent)
	}
	return ids
}

// nameOf is an agent's product name from its declaration, or its id when it has none.
// covered reports whether the free command covers an agent: Conduit names it in public and
// the declarations put it in the command. Every screen and the --json output leave out any
// other agent.
func covered(r sessionlog.AgentRow) bool { return r.Public && r.Rescue }

func (o Render) covered(id string) bool {
	for _, r := range o.agents() {
		if r.ID == id {
			return covered(r)
		}
	}
	return false
}

// coveredOnly returns the report with only the agents the command covers.
func (o Render) coveredOnly(rep Report) Report {
	var agents []AgentReport
	for _, a := range rep.Agents {
		if o.covered(a.Agent) {
			agents = append(agents, a)
		}
	}
	rep.Agents = agents
	return rep
}

func (o Render) nameOf(id string) string {
	for _, r := range o.agents() {
		if r.ID == id && r.Name != "" {
			return r.Name
		}
	}
	return id
}

// sourceNames names each source of the report. Two config folders of one agent are numbered
// in report order, never named by their path.
func (o Render) sourceNames(agents []AgentReport) []string {
	total := map[string]int{}
	for _, a := range agents {
		total[a.Agent]++
	}
	seen := map[string]int{}
	out := make([]string, len(agents))
	for i, a := range agents {
		seen[a.Agent]++
		out[i] = o.nameOf(a.Agent)
		if total[a.Agent] > 1 {
			out[i] = fmt.Sprintf("%s %d", out[i], seen[a.Agent])
		}
	}
	return out
}

// sourceNumbers gives each source its number among the agent's config folders, from 1.
func sourceNumbers(agents []AgentReport) []int {
	seen := map[string]int{}
	out := make([]int, len(agents))
	for i, a := range agents {
		seen[a.Agent]++
		out[i] = seen[a.Agent]
	}
	return out
}

// countOf says a number of things: "1 session", "2 sessions".
func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// times is "once", "2 times".
func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

// minutes shows a duration in whole minutes: "6 h 57 m", "45 m", "0".
func minutes(m int) string {
	switch {
	case m <= 0:
		return "0"
	case m < 60:
		return fmt.Sprintf("%d m", m)
	}
	return fmt.Sprintf("%d h %02d m", m/60, m%60)
}

// joinAnd joins words as "A", "A and B", "A, B and C".
func joinAnd(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// modelName shows the model words a limit line gave, first letter raised: "fable" is "Fable".
func modelName(words string) string {
	r, n := utf8.DecodeRuneInString(words)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + words[n:]
}

// stamp shows a time as "Mon 26 Jan 17:30" in the zone.
func stamp(t time.Time, loc *time.Location) string { return t.In(loc).Format("Mon 2 Jan 15:04") }

// day shows the local day of a time, as "Thu 12 Dec".
func day(t time.Time, loc *time.Location) string { return t.In(loc).Format(dayLayout) }

// clock shows a time as "17:30" in the zone.
func clock(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04") }

// sameDay reports whether two times fall on one local day.
func sameDay(a, b time.Time, loc *time.Location) bool {
	ya, ma, da := a.In(loc).Date()
	yb, mb, db := b.In(loc).Date()
	return ya == yb && ma == mb && da == db
}

// asciiOnly replaces each character outside ASCII with "?".
func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > unicode.MaxASCII {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// textWidth is how many columns a string takes, one per character.
func textWidth(s string) int { return utf8.RuneCountInString(s) }

// cut shortens s to n characters, ending in "..." when it was cut.
func cut(s string, n int) string {
	if textWidth(s) <= n {
		return s
	}
	if n <= 3 {
		return string([]rune(s)[:n])
	}
	return string([]rune(s)[:n-3]) + "..."
}

// wrap breaks text into lines no wider than width, each starting with indent.
func wrap(text string, width int, indent string) []string {
	var lines []string
	line := indent
	for _, w := range strings.Fields(text) {
		switch {
		case line == indent:
			line += w
		case textWidth(line)+1+textWidth(w) > width:
			lines = append(lines, line)
			line = indent + w
		default:
			line += " " + w
		}
	}
	if line != indent {
		lines = append(lines, line)
	}
	return lines
}

// screen collects a screen's lines.
type screen struct {
	o     Render
	lines []string
}

func (s *screen) blank() { s.lines = append(s.lines, "") }

// say adds wrapped prose with an indent.
func (s *screen) say(indent, text string) {
	s.lines = append(s.lines, wrap(text, s.o.width(), indent)...)
}

// raw adds one line as it is.
func (s *screen) raw(line string) { s.lines = append(s.lines, line) }

// bold marks a line bold when the screen may use terminal codes.
func (s *screen) bold(line string) string {
	if !s.o.Style {
		return line
	}
	return "\x1b[1m" + line + "\x1b[0m"
}

func (s *screen) bytes() []byte {
	out := strings.Join(s.lines, "\n") + "\n"
	if s.o.ASCII {
		out = asciiOnly(out)
	}
	return []byte(out)
}

// layout lays out rows of cells with an indent of two. right says which columns are right
// aligned and gap is put between columns.
func layout(rows [][]string, right func(col int) bool, gap string) []string {
	if len(rows) == 0 {
		return nil
	}
	widths := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], textWidth(c))
		}
	}
	var out []string
	for _, r := range rows {
		var b strings.Builder
		b.WriteString("  ")
		for i, c := range r {
			if i > 0 {
				b.WriteString(gap)
			}
			pad := strings.Repeat(" ", widths[i]-textWidth(c))
			if right(i) {
				b.WriteString(pad + c)
			} else {
				b.WriteString(c + pad)
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

// table is the first screen's layout: the agent left aligned, the numbers right aligned.
func table(rows [][]string) []string {
	return layout(rows, func(col int) bool { return col > 0 }, "   ")
}

// tableWidth is the width table gives rows.
func tableWidth(rows [][]string) int {
	w := 0
	for _, l := range table(rows) {
		w = max(w, textWidth(l))
	}
	return w
}
