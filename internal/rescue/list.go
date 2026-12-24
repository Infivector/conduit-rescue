package rescue

import (
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/secretscan"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The list is for the person at the keyboard. It names folders, which the first screen never
// does, and shows a request's first line only when asked.

// ListRow is one session a limit cut off: its latest stop.
type ListRow struct {
	// Number is the row's position in the list shown, from 1. It changes as new stops come;
	// Key does not.
	Number int
	// Key names the session across runs without showing its id.
	Key   string
	Agent string
	// Source is the row's index in the report's Agents.
	Source   int
	Stopped  time.Time
	Reset    *time.Time
	PickedUp bool
	// FolderGone says the session's working folder no longer exists or is not known.
	FolderGone bool
	// File, SessionRef and WorkDir are private. The list prints only the working folder's
	// base name, redacted.
	File       string
	SessionRef string
	WorkDir    string
	// Title is the first request, redacted and shortened, when the titles option filled it.
	Title string
}

// CanContinue says the session was not picked up again and its folder still exists.
func (r ListRow) CanContinue() bool { return !r.PickedUp && !r.FolderGone }

// ListRows gathers the sessions behind the cut-off counts, one row per session at its latest
// stop, newest first. exists reports whether a working folder still exists.
func ListRows(rep Report, exists func(dir string) bool) []ListRow {
	var rows []ListRow
	for si, a := range rep.Agents {
		if a.Status != StatusCounted {
			continue
		}
		at := map[string]int{}
		for _, c := range a.CutOffSessions {
			id := c.SessionRef
			switch {
			case id != "":
			case c.File != "":
				id = c.File
			default:
				id = fmt.Sprint(c.Session)
			}
			row := ListRow{
				Agent: a.Agent, Source: si, Stopped: c.At, PickedUp: c.PickedUp,
				File: c.File, SessionRef: c.SessionRef, WorkDir: c.WorkDir,
				Key: sessionKey(a.Agent, a.ConfigDir, id),
			}
			if c.Limit >= 0 && c.Limit < len(a.Limits) {
				row.Reset = a.Limits[c.Limit].Reset
			}
			row.FolderGone = c.WorkDir == "" || !exists(c.WorkDir)
			if i, ok := at[id]; ok {
				if !row.Stopped.Before(rows[i].Stopped) {
					rows[i] = row
				}
				continue
			}
			at[id] = len(rows)
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].Stopped.Equal(rows[j].Stopped) {
			return rows[i].Stopped.After(rows[j].Stopped)
		}
		return rows[i].Key < rows[j].Key
	})
	uniqueKeys(rows)
	return rows
}

// keyAlphabet is base32 in lower case with no padding, so a key is easy to type.
var keyAlphabet = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// sessionKey is the session's stable key: the first characters of the SHA-256 of the agent
// id, its config folder and the session's own id. The same session gives the same key on each
// run. The key is too short to tell the session id back, and the id never appears in it.
func sessionKey(agent, configDir, id string) string {
	sum := sha256.Sum256([]byte(agent + "\x00" + configDir + "\x00" + id))
	return keyAlphabet.EncodeToString(sum[:])
}

// uniqueKeys cuts each key to KeyLength characters, longer only where two rows would share
// one.
func uniqueKeys(rows []ListRow) {
	for n := KeyLength; ; n++ {
		seen := map[string]int{}
		for _, r := range rows {
			seen[r.Key[:min(n, len(r.Key))]]++
		}
		clash := false
		for _, c := range seen {
			clash = clash || c > 1
		}
		if !clash || n >= len(rows[0].Key) {
			for i := range rows {
				rows[i].Key = rows[i].Key[:min(n, len(rows[i].Key))]
			}
			return
		}
	}
}

// AddTitles fills each row's Title with the session's first request, read from its file now,
// redacted and shortened. The count keeps no text, so this is the only place a request is read.
func AddTitles(rows []ListRow, sources []Source) {
	for i := range rows {
		r := &rows[i]
		if r.Source >= len(sources) || r.File == "" {
			continue
		}
		src := sources[r.Source]
		agent, ok := sessionlog.AgentRowByID(src.Reader.Agent)
		if !ok || agent.LimitText == nil {
			continue
		}
		first := ""
		_ = src.Reader.Read(sessionlog.NewLimitRow(*agent.LimitText), r.File, sessionlog.Sink{
			Skim: true,
			Entry: func(e sessionlog.ConversationEntry) {
				if first == "" && e.Role == sessionlog.ConversationUser && e.Kind == sessionlog.ConversationUser {
					first = e.Text
				}
			},
		})
		r.Title = shownTitle(first)
	}
}

// shownTitle is a request as the list shows it: redacted, on one line with every control
// character and every direction control made a space, and shortened.
func shownTitle(text string) string {
	text = secretscan.Redact(text)
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || gitread.DirectionControl(r) {
			return ' '
		}
		return r
	}, text)
	return cut(strings.Join(strings.Fields(text), " "), TitleChars)
}

// shownFolder is a working folder as the list shows it: its base name, redacted and safe to
// print.
func shownFolder(dir string) string {
	if dir == "" {
		return textFolderNone
	}
	return gitread.DisplayPath(secretscan.Redact(filepath.Base(dir)))
}

// RenderList renders the list. It shows the sessions not picked up again, or every session
// when all is set, and numbers the rows shown.
func RenderList(rows []ListRow, rep Report, all bool, o Render) []byte {
	s := &screen{o: o}
	names := o.sourceNames(rep.Agents)
	s.raw(s.bold(fmt.Sprintf(textListHead, rep.Days)))
	s.blank()
	// The numbers are the positions ShownRows gives, which Pick resolves a number against.
	shown := ShownRows(rows, all, o)
	picked := 0
	for _, r := range ShownRows(rows, true, o) {
		if r.PickedUp {
			picked++
		}
	}
	if len(shown) == 0 {
		s.say("", textListNone)
	} else {
		head := []string{textListHeadNum, textListHeadKey, textHeadAgent, textListHeadFold, textListHeadStop, textListHeadRes}
		cells := [][]string{head}
		for i, r := range shown {
			folder := shownFolder(r.WorkDir)
			if r.FolderGone && r.WorkDir != "" {
				folder += " " + textListGone
			}
			res := resetCell(r.Reset, rep.Now, o.zone())
			if all && r.PickedUp {
				res += ", " + textPickedMark
			}
			cells = append(cells, []string{fmt.Sprint(i + 1), r.Key, names[r.Source], folder, stamp(r.Stopped, o.zone()), res})
		}
		// A title sits under the key, past the number column.
		under := strings.Repeat(" ", 2+textWidth(fmt.Sprint(len(shown)))+2)
		for n, l := range fitList(cells, o.width()) {
			if n == 0 {
				l = s.bold(l)
			}
			s.raw(l)
			if n > 0 && shown[n-1].Title != "" {
				s.raw(under + shown[n-1].Title)
			}
		}
	}
	s.blank()
	can, gone := 0, 0
	for _, r := range shown {
		switch {
		case r.CanContinue():
			can++
		case !r.PickedUp && r.FolderGone:
			gone++
		}
	}
	if can > 0 {
		s.say("", fmt.Sprintf(textListCanGo, countOf(can, "session", "sessions")))
	}
	if gone > 0 {
		s.say("", fmt.Sprintf(textListGoneNote, countOf(gone, "session", "sessions"), pick(gone, "has", "have")))
	}
	if picked > 0 {
		if all {
			s.say("", fmt.Sprintf(textListAll, countOf(picked, "session", "sessions"), pick(picked, "is", "are")))
		} else {
			s.say("", fmt.Sprintf(textListPicked, countOf(picked, "session", "sessions"), pick(picked, "is", "are"), pick(picked, "it", "them")))
		}
	}
	return s.bytes()
}

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// resetCell shows a reset: "not given", "passed", "17:30 today" or a date and time.
func resetCell(reset *time.Time, now time.Time, loc *time.Location) string {
	switch {
	case reset == nil:
		return textResetNone
	case !reset.After(now):
		return textResetPassed
	case sameDay(*reset, now, loc):
		return fmt.Sprintf(textResetToday, clock(*reset, loc))
	}
	return stamp(*reset, loc)
}

// fitList lays out the list, cutting the folder column when the table is wider than width.
func fitList(cells [][]string, width int) []string {
	const folder = 3
	lines := listTable(cells)
	over := 0
	for _, l := range lines {
		over = max(over, textWidth(l)-width)
	}
	if over <= 0 {
		return lines
	}
	widest := 0
	for _, r := range cells[1:] {
		widest = max(widest, textWidth(r[folder]))
	}
	n := max(MinFolderWidth, widest-over)
	for _, r := range cells[1:] {
		r[folder] = cut(r[folder], n)
	}
	return listTable(cells)
}

// listTable is the list's layout: the number right aligned, the rest left aligned.
func listTable(cells [][]string) []string {
	return layout(cells, func(col int) bool { return col == 0 }, "  ")
}
