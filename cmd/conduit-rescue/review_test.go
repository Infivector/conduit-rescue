package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// handovers lists the handover folders under the home's cache.
func (h *home) handovers() []string {
	cache := filepath.Join(h.dir, ".cache")
	if runtime.GOOS == "darwin" {
		cache = filepath.Join(h.dir, "Library", "Caches")
	}
	found, _ := filepath.Glob(filepath.Join(rescue.HandoverRoot(cache), "handover-*"))
	return found
}

// TestANoAtTheQuestionLeavesNoHandover: through the binary, a no and Ctrl-C at the question
// delete the handover the run made, Ctrl-C gives the shell's code for it, and a run with no
// terminal keeps the handover its printed command needs.
func TestANoAtTheQuestionLeavesNoHandover(t *testing.T) {
	unixOnly(t)
	for name, input := range map[string]string{"no": "n\n", "Ctrl-C": ctrlC} {
		h := newHome(t)
		h.standard()
		h.stubs("claude", "codex")
		out, code := h.onTerminal(h.env(), input, "resume", "1", "--to", "claude-code")
		if got := h.handovers(); len(got) != 0 {
			t.Errorf("%s: %d handovers kept:\n%s", name, len(got), out)
		}
		if want := map[string]int{"no": 0, "Ctrl-C": 130}[name]; code != want {
			t.Errorf("%s: code %d, want %d:\n%s", name, code, want, out)
		}
		if h.stubRan("claude") != nil {
			t.Errorf("%s: the agent ran", name)
		}
	}
	h := newHome(t)
	h.standard()
	h.stubs("claude", "codex")
	if r := h.run(h.env(), "resume", "1", "--to", "claude-code"); r.code != 0 || len(h.handovers()) != 1 {
		t.Errorf("no terminal: code %d, %d handovers", r.code, len(h.handovers()))
	}
}

// TestAPickedUpSessionContinuesByItsKey: a session picked up again after its limit is hidden
// from the list, has no number, shows in list --all and continues by its key.
func TestAPickedUpSessionContinuesByItsKey(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	work := h.work(plantFolder + "-api")
	file := h.claude("11111111-2222-4333-8444-000000000001", work, 30*time.Hour, true)
	later := h.now.Add(-20 * time.Hour)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(obj{"type": "user", "uuid": "later-u", "sessionId": "11111111-2222-4333-8444-000000000001", "cwd": work,
		"timestamp": stamp(later), "message": obj{"role": "user", "content": "Continue"}})
	reply, _ := json.Marshal(obj{"type": "assistant", "uuid": "later-a", "sessionId": "11111111-2222-4333-8444-000000000001",
		"timestamp": stamp(later.Add(time.Minute)), "message": obj{"role": "assistant", "model": "claude-fable-5-2", "content": []obj{{"type": "text", "text": "Continuing."}}}})
	f.Write(append(append(append(line, '\n'), reply...), '\n'))
	f.Close()
	os.Chtimes(file, later, later)
	h.stubs("claude", "codex")
	if r := h.run(h.env(), "resume", "1"); r.code != 1 {
		t.Fatalf("by number: code %d, want no such session", r.code)
	}
	all := h.run(h.env(), "list", "--all").stdout
	var key string
	for _, l := range strings.Split(all, "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[0] == "1" && f[2] == "Claude" {
			key = f[1]
			break
		}
	}
	if key == "" {
		t.Fatalf("list --all shows no row:\n%s", all)
	}
	out, code := h.onTerminal(h.env(), "y\n", "resume", key)
	if code != 0 || !strings.Contains(strings.Join(strings.Fields(out), " "), "This session was picked up again after the limit.") {
		t.Fatalf("code %d:\n%s\nlist --all:\n%s", code, out, all)
	}
	if got := h.stubRan("claude"); len(got) < 3 || got[2] != "--resume" {
		t.Fatalf("claude got %q", got)
	}
}

// TestTheReadingLineShowsOnlyOnATerminal: on a terminal the line shows and is cleared; with
// --json or --share it does not show, and on a pipe standard error stays empty.
func TestTheReadingLineShowsOnlyOnATerminal(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.standard()
	notice := rescue.ReadingNotice()
	out, _ := h.onTerminal(h.env(), "")
	if !strings.Contains(out, notice+"\r"+strings.Repeat(" ", len(notice))+"\r") {
		t.Errorf("the line is not shown and cleared:\n%q", out)
	}
	for _, args := range [][]string{{"--json"}, {"--share"}} {
		if out, _ := h.onTerminal(h.env(), "", args...); strings.Contains(out, notice) {
			t.Errorf("%q shows the line", args)
		}
	}
	for _, args := range [][]string{{}, {"list"}} {
		if r := h.run(h.env(), args...); r.stderr != "" {
			t.Errorf("%q on a pipe: stderr %q", args, r.stderr)
		}
	}
}
