package rescue

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// TestPrintablePath: a path printed as a line to paste holds no line break, no tab and no
// direction control, on top of what printable refuses. Letters of any script are kept.
func TestPrintablePath(t *testing.T) {
	for _, p := range []string{"/work/a\nb", "/work/a\tb", "/work/a\u202eb", "/work/a\u2066b", "/work/a\u061cb", "/work/a\u200fb", "/work/a\x1bb", "/work/a\x9bb", "/work/a\xffb"} {
		if printablePath(p) {
			t.Errorf("%q is accepted", p)
		}
	}
	for _, p := range []string{"/work/my project", "/work/it's", "/work/café-résumé", "/work/日本語のフォルダ"} {
		if !printablePath(p) {
			t.Errorf("%q is refused", p)
		}
	}
}

// TestAFolderThatCannotBePastedIsRefused: the confirm screen prints the folder in the line to
// paste, so a folder with a line break, a tab or a direction control is refused.
func TestAFolderThatCannotBePastedIsRefused(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	row := rowFor(t, rows, agentid.Codex)
	for _, dir := range []string{"/work/a\nb", "/work/a\tb", "/work/a\u202eb", "/work/a\u2066b"} {
		for _, to := range []string{"", agentid.ClaudeCode} {
			i := ResumeInput{Report: rep, Sources: src, HandoverRoot: t.TempDir(), Lookup: noEnv, To: to,
				Exec: &stubExec{installed: allInstalled(), git: gitAnswers()}}
			i.Row = row
			i.Row.WorkDir = dir
			if _, err := PrepareResume(i); !errors.Is(err, ErrUnsafeFolder) {
				t.Errorf("%q to %q: err = %v", dir, to, err)
			}
			if _, err := PlanResume(i); !errors.Is(err, ErrUnsafeFolder) {
				t.Errorf("dry run %q to %q: err = %v", dir, to, err)
			}
		}
	}
}

// TestAHandoverFolderThatCannotBeShownIsRefused: a handover folder whose path holds a line
// break or a direction control is refused before anything is written or deleted, and the dry
// run refuses it too.
func TestAHandoverFolderThatCannotBeShownIsRefused(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	row := rowFor(t, rows, agentid.Codex)
	for _, name := range []string{"a\nb", "a\u202eb", "a\u2066b"} {
		cache := filepath.Join(t.TempDir(), name)
		root := HandoverRoot(cache)
		x := &stubExec{installed: allInstalled(), git: gitAnswers()}
		i := ResumeInput{Row: row, Report: rep, Sources: src, HandoverRoot: root, Lookup: noEnv, To: agentid.ClaudeCode, Exec: x}
		if _, err := PrepareResume(i); !errors.Is(err, ErrUnsafeHandoverPath) {
			t.Errorf("%q: err = %v", name, err)
		}
		if _, err := os.Lstat(cache); !errors.Is(err, os.ErrNotExist) || len(x.gitCalls) != 0 {
			t.Errorf("%q: something was made or run: %v, %d git calls", name, err, len(x.gitCalls))
		}
		if _, err := PlanResume(i); !errors.Is(err, ErrUnsafeHandoverPath) {
			t.Errorf("dry run %q: err = %v", name, err)
		}
	}
}

// TestTheHandoverPathRefusalIsPrinted: the command prints the refusal's own sentence.
func TestTheHandoverPathRefusalIsPrinted(t *testing.T) {
	if got := ErrorText(ErrUnsafeHandoverPath); got != sentence(ErrUnsafeHandoverPath.Error()) {
		t.Errorf("ErrorText = %q", got)
	}
}

// TestPrintableRefusesInvalidUTF8: a string that is not valid UTF-8 is not printable, so a raw
// 0x9b byte, which a terminal reads as the start of a control sequence, never reaches a screen.
func TestPrintableRefusesInvalidUTF8(t *testing.T) {
	for _, s := range []string{"a\x9bb", "\xff", "caf\xe9"} {
		if printable(s) {
			t.Errorf("%q is printable", s)
		}
	}
	if !printable("café\tnew\nline") {
		t.Error("valid UTF-8 with a tab and a line break is refused")
	}
}
