package rescue

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// RenderConfirm is the screen shown before anything runs. It names the agent, the folder and
// the stop time, says what goes where, and gives the exact command to paste. It ends on the
// question only when the command may ask it.
func RenderConfirm(p ResumePlan, o Render) []byte {
	s := &screen{o: o}
	z := o.zone()
	head := textResumeOther
	if p.Same {
		head = textResumeSame
	}
	s.raw(s.bold(fmt.Sprintf(head, p.ToName)))
	s.blank()
	rows := [][]string{}
	if p.Same {
		rows = append(rows, []string{textResumeAgent, p.FromName})
	} else {
		rows = append(rows, []string{textResumeFrom, p.FromName})
	}
	rows = append(rows,
		[]string{textResumeFolder, gitread.DisplayPath(homeShown(p.Dir, p.Home))},
		[]string{textResumeStopped, stamp(p.Row.Stopped, z)})
	if !p.Same {
		rows = append(rows, []string{textResumeHandover, gitread.DisplayPath(homeShown(p.HandoverDir, p.Home))})
	}
	for _, l := range layout(rows, func(int) bool { return false }, "   ") {
		s.raw(l)
	}
	s.blank()
	if p.Row.PickedUp {
		s.say("", textResumePickedUp)
	}
	if p.Same {
		s.say("", fmt.Sprintf(textResumeOwn, p.ToName))
		if p.HeldUntil != nil {
			s.say("", fmt.Sprintf(textResumeStillHeld, stamp(*p.HeldUntil, z), p.ToName))
		}
	} else {
		s.say("", fmt.Sprintf(textResumeProvider, p.ToName, p.ToName))
		s.say("", textResumeSecrets)
		s.say("", fmt.Sprintf(textResumeKeep, int(HandoverKeep.Hours()/24)))
		if p.ChangeUnknown != "" {
			s.say("", fmt.Sprintf(textResumeUnknown, p.ChangeUnknown))
		}
		if p.EnvKept != "" {
			s.say("", fmt.Sprintf(textResumeEnvKept, p.EnvKept, p.ToName))
		}
	}
	s.blank()
	s.say("", textResumeCommand)
	s.blank()
	// The command is printed whole, never wrapped and never made ASCII: either would change
	// what a paste runs.
	out := append(s.bytes(), "  "+ShellLine(p.Dir, p.Argv, p.Env, p.Home)+"\n\n"...)
	if p.TypedLine != "" {
		t := &screen{o: o}
		t.say("", fmt.Sprintf(textResumeTypeIt, p.ToName))
		// The agent reads the line as it is, so it holds the full path: an agent may not
		// read ~ as the home folder.
		out = append(append(out, t.bytes()...), "\n  "+p.TypedLine+"\n\n"...)
	}
	return out
}

// Confirmed reports whether an answer is a yes. Anything else, an empty answer included, is a
// no.
func Confirmed(answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// Ask is how resume talks to the person.
type Ask struct {
	In  io.Reader
	Out io.Writer
	// Terminal says standard input is a terminal. Without one nothing is run.
	Terminal bool
	// PrintOnly shows the screen and runs nothing.
	PrintOnly bool
	// Interrupt, when set, ends the question as Ctrl-C would.
	Interrupt <-chan os.Signal
}

// ErrInterrupted is a question ended by Ctrl-C. Resume returns it with the code a shell gives
// a program ended by that signal.
var ErrInterrupted = errors.New("rescue: interrupted at the question")

// interruptCode is the exit code a shell gives a program ended by Ctrl-C: 128 and the
// signal's number.
const interruptCode = 128 + 2

// Resume shows the confirm screen and, when the person answers yes on a terminal, runs the
// agent in the session's folder with the person's own environment plus the plan's variables.
// It returns whether the agent ran and its exit code.
func Resume(p ResumePlan, x Exec, a Ask, o Render, environ []string) (bool, int, error) {
	if _, err := a.Out.Write(RenderConfirm(p, o)); err != nil {
		return false, 0, err
	}
	switch {
	case a.PrintOnly:
		return false, 0, nil
	case !a.Terminal:
		_, err := fmt.Fprintln(a.Out, textResumeNoTTY)
		return false, 0, err
	}
	if _, err := io.WriteString(a.Out, textResumeAsk); err != nil {
		return false, 0, err
	}
	answers := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(a.In).ReadString('\n')
		answers <- line
	}()
	var line string
	select {
	case line = <-answers:
	case <-a.Interrupt:
		discardHandover(p)
		_, _ = fmt.Fprintln(a.Out)
		_, _ = fmt.Fprintln(a.Out, textResumeNotRun)
		return false, interruptCode, ErrInterrupted
	}
	if !Confirmed(line) {
		discardHandover(p)
		_, err := fmt.Fprintln(a.Out, textResumeNotRun)
		return false, 0, err
	}
	code, err := x.Attach(p.Dir, p.Argv, runEnv(environ, p.Env))
	if err != nil {
		discardHandover(p)
	}
	return err == nil, code, err
}

// discardHandover deletes the handover folder this run made, once the person was asked and
// did not say yes or the agent could not start. It deletes only a folder with the command's
// own name, never a link, so a plan that names anything else is left alone.
func discardHandover(p ResumePlan) {
	if p.Same || p.HandoverDir == "" || !handoverName.MatchString(filepath.Base(p.HandoverDir)) {
		return
	}
	if fi, err := os.Lstat(p.HandoverDir); err != nil || !fi.IsDir() {
		return
	}
	_ = os.RemoveAll(p.HandoverDir)
}

// runEnv is the person's environment with the plan's variables added. A variable the person
// already set (sessionlog.EnvSet) is never replaced: the plan adds one only when it is unset,
// and an empty or blank value counts as unset and gives way, as the line to paste shows.
func runEnv(environ []string, add map[string]string) []string {
	out := append([]string(nil), environ...)
	for k, v := range add {
		set := false
		for _, kv := range environ {
			if val, ok := strings.CutPrefix(kv, k+"="); ok && sessionlog.EnvSet(val) {
				set = true
			}
		}
		if set {
			continue
		}
		kept := out[:0]
		for _, kv := range out {
			if !strings.HasPrefix(kv, k+"=") {
				kept = append(kept, kv)
			}
		}
		out = append(kept, k+"="+v)
	}
	return out
}

// Environ is the person's environment, for Resume.
func Environ() []string { return os.Environ() }
