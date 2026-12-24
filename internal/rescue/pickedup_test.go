package rescue

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// pickedUpRow is the corpus's session that was picked up again after its limit.
func pickedUpRow(t *testing.T, rows []ListRow) ListRow {
	t.Helper()
	for _, r := range ShownRows(rows, true, Render{}) {
		if r.PickedUp && !r.FolderGone {
			return r
		}
	}
	t.Fatal("the corpus has no picked-up session with its folder")
	return ListRow{}
}

// TestAPickedUpSessionContinuesFromItsLatestMessage: the confirm screen says so, for its own
// agent and another, and the handover holds the whole file, the part after the limit
// included.
func TestAPickedUpSessionContinuesFromItsLatestMessage(t *testing.T) {
	home, src, rep, rows := corpusList(t)
	row := pickedUpRow(t, rows)
	for _, to := range []string{"", agentid.Codex} {
		x := &stubExec{installed: allInstalled(), git: gitAnswers()}
		p, err := PrepareResume(ResumeInput{Row: row, Report: rep, Sources: src, To: to, Now: corpusOptions(t).Now,
			HandoverRoot: HandoverRoot(t.TempDir()), Home: home, Lookup: noEnv, Exec: x, NewID: func() string { return fixedID }})
		if err != nil {
			t.Fatalf("to %q: %v", to, err)
		}
		if !bytes.Contains([]byte(flat(RenderConfirm(p, Render{}))), []byte(textResumePickedUp)) {
			t.Errorf("to %q: the screen does not say the session was picked up", to)
		}
		if to != "" {
			for _, want := range []string{"Refactor the parser", "Continue", "Continuing."} {
				if !strings.Contains(p.Handover, want) {
					t.Errorf("the handover lacks %q, so it is not built from the whole file", want)
				}
			}
		}
	}
	_, _, _, rows = corpusList(t)
	for _, r := range ShownRows(rows, true, Render{}) {
		if !r.PickedUp && !r.FolderGone {
			p, err := PrepareResume(ResumeInput{Row: r, Report: rep, Sources: src, Now: corpusOptions(t).Now,
				HandoverRoot: HandoverRoot(t.TempDir()), Home: home, Lookup: noEnv, Exec: &stubExec{installed: allInstalled()}})
			if err == nil && strings.Contains(flat(RenderConfirm(p, Render{})), textResumePickedUp) {
				t.Errorf("a session never picked up says it was")
			}
			break
		}
	}
}
