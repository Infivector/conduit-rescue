package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// speedEnv runs the long speed test: RESCUE_SPEED_FILES=10000 go test -run TestSpeed.
const speedEnv = "RESCUE_SPEED_FILES"

// speedLimit is the longest the first scan of the long test may take.
const speedLimit = 10 * time.Second

// manySessions writes n Claude Code sessions, one in fifty cut off by a limit, and n/10 Codex
// sessions older than the window. It returns the number inside the window.
func (h *home) manySessions(n int) int {
	work := h.work(plantFolder + "-many")
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("11111111-2222-4333-8444-%012d", i)
		h.claude(id, work, time.Duration(i%(25*24))*time.Hour+time.Hour, i%50 == 0)
	}
	for i := 0; i < n/10; i++ {
		h.codex(fmt.Sprintf("019b0000-0000-7000-8000-%012d", i), work, 40*24*time.Hour+time.Duration(i)*time.Minute, true)
	}
	return n
}

// TestSpeedWorkDone: on a tree of 300 sessions the scan lists each session inside the window
// once, parses only the marked ones in its first pass and never opens a file outside the
// window. It checks the work done, not the time, so it cannot flake. Bytes read are not
// counted: the scan reads through the library's own readers, which keep no count.
func TestSpeedWorkDone(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	inside := h.manySessions(300)
	rep := rescue.Scan(rescue.Sources(func(k string) string {
		if k == "HOME" {
			return h.dir
		}
		return ""
	}, func() (string, error) { return h.dir, nil }), rescue.Options{Now: time.Now(), Location: time.UTC})
	var listed, first, second int
	for _, a := range rep.Agents {
		listed += a.Files.Listed
		first += a.Files.FirstPass
		second += a.Files.SecondPass
	}
	if listed != inside || first != inside/50 || second > inside-first {
		t.Fatalf("listed %d, first pass %d, second pass %d: want %d listed and %d in the first pass", listed, first, second, inside, inside/50)
	}
	marked := markOld(t, h.dir)
	if r := h.run(h.env()); r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.stderr)
	}
	opened := openedSince(t, h.dir, marked)
	if len(opened) == 0 {
		t.Skip("this file system does not keep access times")
	}
	for _, f := range opened {
		if strings.Contains(f, string(filepath.Separator)+".codex"+string(filepath.Separator)) {
			t.Fatalf("the scan opened %s, outside the window", f)
		}
	}
	if len(opened) != inside {
		t.Fatalf("the scan opened %d files, want each of the %d inside the window once", len(opened), inside)
	}
}

// TestSpeedLong: the first scan of a made-up tree of RESCUE_SPEED_FILES sessions takes under
// ten seconds through the built binary. It runs only when the variable is set.
func TestSpeedLong(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv(speedEnv))
	if n <= 0 {
		t.Skipf("set %s=10000 to run the long speed test", speedEnv)
	}
	h := newHome(t)
	h.manySessions(n)
	start := time.Now()
	r := h.run(h.env())
	took := time.Since(start)
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.stderr)
	}
	t.Logf("%d session files scanned in %.2f s", n+n/10, took.Seconds())
	if took > speedLimit {
		t.Fatalf("the first scan took %.2f s, over %s", took.Seconds(), speedLimit)
	}
}
