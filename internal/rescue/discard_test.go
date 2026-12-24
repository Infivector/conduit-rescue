package rescue

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// attachFails is a stub whose agent cannot start.
type attachFails struct{ stubExec }

func (a *attachFails) Attach(string, []string, []string) (int, error) {
	return 0, errors.New("stub: cannot start")
}

// TestADeclinedRunDeletesTheHandoverItMade: a no, an empty answer, the end of input, Ctrl-C at
// the question and an agent that cannot start each delete the folder this run made and only
// that one. --print and no terminal keep it, because the printed command needs it.
func TestADeclinedRunDeletesTheHandoverItMade(t *testing.T) {
	type answer struct {
		name     string
		ask      func(*Ask)
		exec     func(*stubExec) Exec
		kept     bool
		wantErr  error
		wantCode int
	}
	cases := []answer{
		{name: "no", ask: func(a *Ask) { a.In = strings.NewReader("n\n") }},
		{name: "empty answer", ask: func(a *Ask) { a.In = strings.NewReader("\n") }},
		{name: "end of input", ask: func(a *Ask) { a.In = strings.NewReader("") }},
		{name: "Ctrl-C", ask: func(a *Ask) {
			r, _ := io.Pipe()
			a.In = r
			c := make(chan os.Signal, 1)
			c <- os.Interrupt
			a.Interrupt = c
		}, wantErr: ErrInterrupted, wantCode: interruptCode},
		{name: "cannot start", ask: func(a *Ask) { a.In = strings.NewReader("y\n") },
			exec: func(s *stubExec) Exec { return &attachFails{*s} }, wantErr: errors.New("any")},
		{name: "print", ask: func(a *Ask) { a.PrintOnly = true }, kept: true},
		{name: "no terminal", ask: func(a *Ask) { a.Terminal = false; a.In = strings.NewReader("y\n") }, kept: true},
	}
	for _, c := range cases {
		x := &stubExec{installed: allInstalled(), git: gitAnswers()}
		p, in := otherAgent(t, x, nil)
		other := filepath.Join(in.HandoverRoot, handoverPrefix+"20310101-000000-0a1b2c3d")
		if err := os.MkdirAll(other, 0o700); err != nil {
			t.Fatal(err)
		}
		a := Ask{Out: io.Discard, Terminal: true}
		c.ask(&a)
		var e Exec = x
		if c.exec != nil {
			e = c.exec(x)
		}
		ran, code, err := Resume(p, e, a, Render{}, nil)
		if ran {
			t.Errorf("%s: the agent ran", c.name)
		}
		switch {
		case c.wantErr == nil && err != nil, c.wantErr != nil && err == nil:
			t.Errorf("%s: err = %v", c.name, err)
		case c.wantErr == ErrInterrupted && (!errors.Is(err, ErrInterrupted) || code != c.wantCode):
			t.Errorf("%s: %d %v, want %d and the interrupt", c.name, code, err, c.wantCode)
		}
		_, statErr := os.Stat(p.HandoverDir)
		if kept := statErr == nil; kept != c.kept {
			t.Errorf("%s: the handover kept = %v, want %v", c.name, kept, c.kept)
		}
		if _, err := os.Stat(other); err != nil {
			t.Errorf("%s: another handover was deleted", c.name)
		}
	}
}

// TestDiscardLeavesAFolderWithAnotherName: a plan naming a folder that is not one of the
// command's handovers, or a link to one, deletes nothing.
func TestDiscardLeavesAFolderWithAnotherName(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "work")
	real := filepath.Join(dir, "real")
	link := filepath.Join(dir, handoverPrefix+"20310101-000000-0a1b2c3d")
	for _, d := range []string{plain, real} {
		os.MkdirAll(d, 0o700)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	for _, d := range []string{plain, link} {
		discardHandover(ResumePlan{HandoverDir: d})
	}
	for _, d := range []string{plain, real, link} {
		if _, err := os.Lstat(d); err != nil {
			t.Errorf("%s was deleted", d)
		}
	}
}
