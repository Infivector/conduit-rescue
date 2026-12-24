package rescueexec

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// hostile are folder names and arguments a shell would read as something else unquoted.
var hostile = []string{
	"with space", `qu'o"te`, "-lead", "new\nline", "$(touch pwned)", "`touch pwned2`",
	`back\slash`, "tab\tname", "*glob?", "!bang", "~tilde", "=eq", "semi;colon", "amp&er|pipe",
	"$HOME", "{a,b}", "#hash",
}

// TestThePrintedCommandPassesTheSameArguments: the line the confirm screen prints, pasted into
// sh and zsh, starts the agent in the same folder with exactly the same arguments and variable.
// The agent is a stub that records what it got.
func TestThePrintedCommandPassesTheSameArguments(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home dir")
	bin := filepath.Join(base, "bin")
	out := filepath.Join(base, "got")
	for _, d := range []string{home, bin} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stub := "#!/bin/sh\n{ printf '%s\\0' \"$(pwd -P)\"; printf '%s\\0' \"$@\"; printf '%s\\0' \"$RESCUE_STUB_VAR\"; } > '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "stubagent"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	shells := []string{"sh"}
	if _, err := exec.LookPath("zsh"); err == nil {
		shells = append(shells, "zsh")
	} else {
		t.Log("zsh is not installed: only sh is checked")
	}
	for _, name := range hostile {
		dir := filepath.Join(home, "code", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"--add-dir=" + filepath.Join(home, ".cache", name), name, "read " + filepath.Join(home, name) + "/handover.md"}
		env := map[string]string{"RESCUE_STUB_VAR": `{"p":"` + filepath.Join(home, name) + `/*"}`}
		line := rescue.ShellLine(dir, append([]string{"stubagent"}, args...), env, home)
		want := append(append([]string{real}, args...), env["RESCUE_STUB_VAR"])
		for _, sh := range shells {
			_ = os.Remove(out)
			cwd := t.TempDir()
			cmd := exec.Command(sh, "-c", line)
			cmd.Dir = cwd
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home}
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s %q: %v\n%s\n%s", sh, name, err, line, b)
				continue
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Errorf("%s %q: the stub did not run: %v", sh, name, err)
				continue
			}
			got := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %q:\nline %s\ngot  %q\nwant %q", sh, name, line, got, want)
			}
			if left, _ := os.ReadDir(cwd); len(left) != 0 {
				t.Errorf("%s %q: the line ran something: %v", sh, name, left)
			}
		}
		if bytes.Contains([]byte(line), []byte(home)) {
			t.Errorf("%q: the line shows the home path: %s", name, line)
		}
	}
	_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), "pwned") {
			t.Errorf("a pasted line ran a command: %s", p)
		}
		return nil
	})
}
