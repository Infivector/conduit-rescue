package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

// onTerminal runs the binary on a pseudo-terminal, types input and returns what it printed and
// its exit code.
func (h *home) onTerminal(env []string, input string, args ...string) (string, int) {
	h.t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = env
	cmd.Dir = filepath.Dir(h.dir)
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 120})
	if err != nil {
		h.t.Fatalf("pty: %v", err)
	}
	defer tty.Close()
	out := &lockedBuffer{}
	done := make(chan struct{})
	go func() { io.Copy(out, tty); close(done) }()
	if input != "" {
		// Ctrl-C is typed only once the question is up: before it, the default ends the run.
		if strings.HasPrefix(input, ctrlC) {
			for end := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), askLine) && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if _, err := tty.Write([]byte(input)); err != nil {
			h.t.Fatal(err)
		}
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-waited:
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		h.t.Fatalf("%q did not end:\n%s", args, out.String())
	}
	tty.Close()
	<-done
	code := 0
	if x, ok := werr.(*exec.ExitError); ok {
		code = x.ExitCode()
	}
	return out.String(), code
}

const (
	eot   = "\x04"
	ctrlC = "\x03"
	// askLine is the end of the question resume asks.
	askLine = "[y/N]"
)

// lockedBuffer is a buffer one goroutine writes while another reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestAYesOnATerminalRunsTheSameAgent: the same agent's stub starts in the session's folder,
// with PWD set to it, with its own resume line, and its exit code comes back.
func TestAYesOnATerminalRunsTheSameAgent(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	_, codexWork := h.standard()
	h.stubs("claude", "codex")
	out, code := h.onTerminal(h.env("STUB_EXIT=7"), "y\n", "resume", "1")
	if code != 7 {
		t.Fatalf("code = %d, want the agent's 7:\n%s", code, out)
	}
	got := h.stubRan("codex")
	real, _ := filepath.EvalSymlinks(codexWork)
	want := []string{real, codexWork, "resume", "019b0000-0000-7000-8000-000000000002"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("codex got %q, want %q", got, want)
	}
	if h.stubRan("claude") != nil {
		t.Fatal("another agent ran")
	}
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestAYesOnATerminalRunsAnotherAgentWithAHandover: Claude Code's stub starts in the Codex
// session's folder with a fresh session id, the handover folder and the pointer to it.
func TestAYesOnATerminalRunsAnotherAgentWithAHandover(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	_, codexWork := h.standard()
	h.stubs("claude", "codex")
	out, code := h.onTerminal(h.env(), "y\n", "resume", "1", "--to", "claude-code")
	if code != 0 {
		t.Fatalf("code = %d:\n%s", code, out)
	}
	got := h.stubRan("claude")
	if len(got) != 6 {
		t.Fatalf("claude got %q", got)
	}
	real, _ := filepath.EvalSymlinks(codexWork)
	if got[0] != real || got[1] != codexWork || got[2] != "--session-id" || !uuidRe.MatchString(got[3]) || !strings.HasPrefix(got[4], "--add-dir=") {
		t.Fatalf("claude got %q", got)
	}
	handover := strings.TrimPrefix(got[4], "--add-dir=")
	if !strings.HasPrefix(handover, h.dir) || !strings.Contains(got[5], filepath.Join(handover, "handover.md")) {
		t.Fatalf("handover %s, pointer %q", handover, got[5])
	}
	if _, err := os.Stat(filepath.Join(handover, "handover.md")); err != nil {
		t.Fatal(err)
	}
	if h.stubRan("codex") != nil {
		t.Fatal("the session's own agent ran")
	}
}

// TestNoYesRunsNothing: a no, an empty answer and the end of input run no agent and exit 0.
func TestNoYesRunsNothing(t *testing.T) {
	unixOnly(t)
	for name, input := range map[string]string{"no": "n\n", "empty answer": "\n", "end of input": eot, "another word": "sure\n"} {
		h := newHome(t)
		h.standard()
		h.stubs("claude", "codex")
		for _, args := range [][]string{{"resume", "1"}, {"resume", "1", "--to", "claude-code"}} {
			out, code := h.onTerminal(h.env(), input, args...)
			if code != 0 || h.stubRan("claude") != nil || h.stubRan("codex") != nil {
				t.Errorf("%s %q: code %d, an agent ran:\n%s", name, args, code, out)
			}
			if !strings.Contains(out, "Nothing was started.") {
				t.Errorf("%s %q: the screen does not say nothing was started:\n%s", name, args, out)
			}
		}
	}
}

// TestNullInputIsNotATerminal: with the null device on standard input, resume asks nothing,
// says it is not a terminal and runs no agent, as it does with a pipe.
func TestNullInputIsNotATerminal(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	cmd := exec.Command(binary, "resume", "1", "--to", "claude-code")
	cmd.Stdin, cmd.Env, cmd.Dir = null, h.env(), filepath.Dir(h.dir)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), askLine) || !strings.Contains(out.String(), "Nothing was started: this is not a terminal.") {
		t.Fatalf("the null device is taken for a terminal:\n%s", out.String())
	}
	if h.stubRan("claude") != nil || h.stubRan("codex") != nil {
		t.Fatal("an agent ran")
	}
}

// TestPrintOnATerminalRunsNothing: --print shows the screen and asks nothing.
func TestPrintOnATerminalRunsNothing(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	out, code := h.onTerminal(h.env(), "y\n", "resume", "1", "--print")
	if code != 0 || h.stubRan("codex") != nil || strings.Contains(out, "[y/N]") {
		t.Fatalf("code %d, ran %v:\n%s", code, h.stubRan("codex") != nil, out)
	}
}

// TestBoldOnlyOnATerminalAndNeverWithNoColor: the first screen's head is bold on a terminal
// and plain with NO_COLOR or a dumb terminal.
func TestBoldOnlyOnATerminalAndNeverWithNoColor(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	out, _ := h.onTerminal(h.env("TERM=xterm"), "")
	if !strings.Contains(out, "\x1b[1m") {
		t.Fatalf("no bold on a terminal:\n%q", out)
	}
	for _, extra := range []string{"NO_COLOR=1", "TERM=dumb"} {
		out, _ := h.onTerminal(h.env("TERM=xterm", extra), "")
		if strings.Contains(out, "\x1b") {
			t.Errorf("%s: a terminal code:\n%q", extra, out)
		}
	}
}
