// Package rescueexec runs the programs the free rescue command needs: git, to read a folder's
// change, and the agent the person chose. It is the one place the command links a process
// runner. internal/rescue stays inside the session log import gate, which bans os/exec, and
// takes this package's Exec through its own interface. This package reaches no network
// package: a test pins it.
package rescueexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// waitDelay bounds how long a program that was told to stop may keep its output open.
const waitDelay = 2 * time.Second

// Exec runs programs with exactly the arguments and environment given, never through a shell.
type Exec struct{}

// Output runs argv in dir with env and no standard input and returns its standard output. The
// program is stopped when ctx ends.
func (Exec) Output(ctx context.Context, dir string, argv, env []string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, errors.New("rescueexec: no program")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = withPWD(env, dir)
	cmd.WaitDelay = waitDelay
	return cmd.Output()
}

// Attach runs argv in dir with env, attached to this terminal, and returns the program's exit
// code, or 128 plus the signal number when a signal ended it, as a shell reports it.
//
// While it runs, this command catches an interrupt and drops it, so Ctrl-C does not end this
// command before the agent. The agent still gets the interrupt from the terminal, and starts
// with the default action for it: a signal a parent catches goes back to its default in the
// child, while one a parent ignores would stay ignored there.
func (Exec) Attach(dir string, argv, env []string) (int, error) {
	if len(argv) == 0 {
		return 0, errors.New("rescueexec: no program")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = withPWD(env, dir)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The runtime never blocks sending to this channel: a signal that finds it full is
	// dropped, which is what this command wants.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, os.Interrupt)
	defer signal.Stop(caught)
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitCode(exit), nil
	}
	if err != nil {
		return 0, err
	}
	return 0, nil
}

// signaled is what a wait status reports about a signal on every platform.
type signaled interface {
	Signaled() bool
	Signal() syscall.Signal
}

// exitCode is a program's exit code, or 128 plus the signal number when a signal ended it.
// ExitCode gives -1 for that case.
func exitCode(exit *exec.ExitError) int {
	if ws, ok := exit.Sys().(signaled); ok && ws.Signaled() {
		return signalBase + int(ws.Signal())
	}
	return exit.ExitCode()
}

// signalBase is what a shell adds to the number of the signal that ended a program.
const signalBase = 128

// withPWD is env with PWD naming dir, in place of any PWD it holds. Go adds PWD only when it
// builds the environment itself, so an environment passed in would keep the PWD of the folder
// this command was run from, and a program that trusts PWD would work in the wrong folder.
func withPWD(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PWD=") {
			out = append(out, kv)
		}
	}
	return append(out, "PWD="+dir)
}

// LookPath finds a program on PATH.
func (Exec) LookPath(name string) (string, error) { return exec.LookPath(name) }
