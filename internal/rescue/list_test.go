package rescue

import (
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// TestListShowsASessionCutOffTwiceAtItsLatestStop: two stops in one session are one row, at
// the later stop, with the later stop's reset.
func TestListShowsASessionCutOffTwiceAtItsLatestStop(t *testing.T) {
	x := newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").
		reply(0, "2031-01-10T13:10:00Z").
		limit(0, "2031-01-10T15:00:00Z", "2031-01-10T19:00:00Z", "b").
		user(1, "2031-01-11T09:00:00Z").limit(1, "2031-01-11T10:00:00Z", "2031-01-11T12:00:00Z", "c")
	rep := count(t, nil, x.src(agentid.ClaudeCode, "a"))
	if rep.Agents[0].CutOff.CutOff != 3 {
		t.Fatalf("cut off = %+v", rep.Agents[0].CutOff)
	}
	rows := ListRows(rep, func(string) bool { return true })
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want one per session", len(rows))
	}
	if got := rows[1]; !got.Stopped.Equal(tm(t, "2031-01-10T15:00:00Z")) || got.Reset == nil || !got.Reset.Equal(tm(t, "2031-01-10T19:00:00Z")) || got.PickedUp {
		t.Fatalf("the session cut off twice shows %+v", got)
	}
	if !rows[0].Stopped.After(rows[1].Stopped) {
		t.Fatal("the list is not newest first")
	}
}

// TestListMarksTheResumedSessionPickedUpInItsNewerFile: the corpus's resumed session is one
// row, in its newer file, picked up, and hidden unless all are shown.
func TestListMarksTheResumedSessionPickedUpInItsNewerFile(t *testing.T) {
	home := corpusHome(t)
	rep := Scan(corpusSources(t, home), corpusOptions(t))
	rows := ListRows(rep, func(string) bool { return true })
	var found []ListRow
	for _, r := range rows {
		if r.Stopped.Equal(tm(t, "2031-01-14T08:05:00Z")) {
			found = append(found, r)
		}
	}
	if len(found) != 1 || !found[0].PickedUp || !strings.HasSuffix(found[0].File, "000000000006.jsonl") {
		t.Fatalf("resumed session rows = %+v", found)
	}
	if strings.Contains(string(RenderList(rows, rep, false, kolkata(t))), found[0].Key) {
		t.Fatal("a picked up session is shown without the option")
	}
	if !strings.Contains(string(RenderList(rows, rep, true, kolkata(t))), found[0].Key) {
		t.Fatal("a picked up session is not shown with the option")
	}
}

// TestListMarksAGoneFolder: a session whose folder is gone stays in the list, marked, and
// cannot be continued.
func TestListMarksAGoneFolder(t *testing.T) {
	rep := count(t, nil, newB(t).user(0, "2031-01-10T09:00:00Z").
		limit(0, "2031-01-10T10:00:00Z", "2031-01-10T13:00:00Z", "a").src(agentid.ClaudeCode, "a"))
	rep.Agents[0].CutOffSessions[0].WorkDir = "/work/billing-api"
	rows := ListRows(rep, func(string) bool { return false })
	if len(rows) != 1 || !rows[0].FolderGone || rows[0].CanContinue() {
		t.Fatalf("rows = %+v", rows)
	}
	out := string(RenderList(rows, rep, false, kolkata(t)))
	if !strings.Contains(out, "billing-api "+textListGone) || !strings.Contains(out, "1 session has a folder that is gone or not known.") {
		t.Fatalf("list:\n%s", out)
	}
}

// TestSessionKeysAreStableAndHideTheID: a key is the same on each run, differs for another
// config folder or session, shows nothing of the session id and grows only on a clash.
func TestSessionKeysAreStableAndHideTheID(t *testing.T) {
	id := "a1b2c3d4-0000-0000-0000-000000000001"
	k := sessionKey(agentid.ClaudeCode, "/home/x/.claude", id)
	if k != sessionKey(agentid.ClaudeCode, "/home/x/.claude", id) {
		t.Fatal("a key changes between runs")
	}
	if k == sessionKey(agentid.ClaudeCode, "/home/x/.claude-work", id) || k == sessionKey(agentid.ClaudeCode, "/home/x/.claude", id+"2") {
		t.Fatal("two sessions share a full key")
	}
	if strings.Contains(k, "a1b2") || strings.Contains(id, k[:KeyLength]) {
		t.Fatal("a key shows the session id")
	}
	rows := []ListRow{{Key: "abcdefgh"}, {Key: "abcdefxy"}, {Key: "zzzzzzzz"}}
	uniqueKeys(rows)
	if rows[0].Key != "abcdefg" || rows[1].Key != "abcdefx" || rows[2].Key != "zzzzzzz" {
		t.Fatalf("keys = %v", rows)
	}
	rows = []ListRow{{Key: "abcdefgh"}, {Key: "zzzzzzzz"}}
	uniqueKeys(rows)
	if rows[0].Key != "abcdef" {
		t.Fatalf("a key without a clash is %q", rows[0].Key)
	}
}
