package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestCtrlCDuringAScanLeavesNothingHalfWritten: an interrupt in the middle of a scan of a large
// tree ends the command, leaves the tree as it was and makes no cache or handover folder.
// Stopping resume while it writes a handover is not covered here: that write goes to a new
// folder of its own, which the next run's cleanup deletes after seven days.
func TestCtrlCDuringAScanLeavesNothingHalfWritten(t *testing.T) {
	unixOnly(t)
	h := newHome(t)
	h.manySessions(3000)
	before := treeHash(t, h.dir)
	for _, delay := range []time.Duration{20 * time.Millisecond, 80 * time.Millisecond, 200 * time.Millisecond} {
		cmd := exec.Command(binary, "list", "--titles")
		cmd.Env = h.env()
		cmd.Dir = filepath.Dir(h.dir)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(delay)
		cmd.Process.Signal(syscall.SIGINT)
		cmd.Wait()
		if s := noTrace(result{stdout: out.String()}); s != "" {
			t.Fatalf("after %s the output shows %q:\n%s", delay, s, out.String())
		}
	}
	if treeHash(t, h.dir) != before {
		t.Fatal("the tree changed")
	}
	for _, c := range []string{filepath.Join(h.dir, ".cache"), filepath.Join(h.dir, "Library")} {
		if _, err := os.Stat(c); !os.IsNotExist(err) {
			t.Fatalf("%s was made", c)
		}
	}
}
