package rescueexec

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test uses POSIX signals and programs")
	}
}

// TestAnInterruptReachesTheAgent: the agent starts with the default action for an
// interrupt, so one ends it, and the exit code says so as a shell would: 128 plus SIGINT's 2.
func TestAnInterruptReachesTheAgent(t *testing.T) {
	unixOnly(t)
	code, err := Exec{}.Attach(t.TempDir(), []string{"/bin/sh", "-c", "kill -INT $$; exit 7"}, os.Environ())
	if err != nil || code != signalBase+2 {
		t.Fatalf("code = %d, %v; want %d, ended by the interrupt", code, err, signalBase+2)
	}
}

// TestThisCommandOutlivesAnInterrupt: an interrupt while the agent runs does not end this
// command, and the agent's own exit code comes back. Without the catch the test binary dies.
func TestThisCommandOutlivesAnInterrupt(t *testing.T) {
	unixOnly(t)
	code, err := Exec{}.Attach(t.TempDir(), []string{"/bin/sh", "-c", "kill -INT $PPID; sleep 1; exit 3"}, os.Environ())
	if err != nil || code != 3 {
		t.Fatalf("code = %d, %v; want 3", code, err)
	}
}

// TestTheProgramsPWDIsItsFolder: a program sees PWD as the folder it runs in, never the PWD
// of the folder this command was run from. awk is used because it reports PWD as given,
// where a shell would correct it.
func TestTheProgramsPWDIsItsFolder(t *testing.T) {
	unixOnly(t)
	dir := t.TempDir()
	env := append(os.Environ(), "PWD=/somewhere/else")
	out, err := Exec{}.Output(context.Background(), dir, []string{"awk", `BEGIN { printf "%s", ENVIRON["PWD"] }`}, env)
	if err != nil || string(out) != dir {
		t.Errorf("git's PWD = %q, %v; want %q", out, err, dir)
	}
	file := filepath.Join(t.TempDir(), "pwd")
	code, err := Exec{}.Attach(dir, []string{"awk", `BEGIN { printf "%s", ENVIRON["PWD"] > "` + file + `" }`}, env)
	got, _ := os.ReadFile(file)
	if err != nil || code != 0 || string(got) != dir {
		t.Errorf("the agent's PWD = %q, code %d, %v; want %q", got, code, err, dir)
	}
	if n := countPWD(withPWD(env, dir)); n != 1 {
		t.Errorf("the environment holds %d PWD entries", n)
	}
}

func countPWD(env []string) int {
	n := 0
	for _, kv := range env {
		if len(kv) >= 4 && kv[:4] == "PWD=" {
			n++
		}
	}
	return n
}
