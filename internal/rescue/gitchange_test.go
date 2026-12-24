package rescue

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/directhandover"
	"github.com/Infivector/conduit-rescue/internal/rescueexec"
)

// realGit runs ReadChange's reads with the real runner. A test that uses it makes its own
// repositories under a temporary home, so the person's git config is never read.
type realGit struct {
	t    *testing.T
	home string
}

func newRealGit(t *testing.T) realGit {
	t.Helper()
	if _, err := exec.LookPath(gitBinary); err != nil {
		t.Skip("git is not installed")
	}
	return realGit{t: t, home: t.TempDir()}
}

// lookup gives ReadChange this test's home and the test's PATH, nothing else.
func (g realGit) lookup(k string) (string, bool) {
	switch k {
	case "HOME":
		return g.home, true
	case "PATH":
		return os.LookupEnv("PATH")
	}
	return "", false
}

// git runs one setup command in dir and fails the test on an error.
func (g realGit) git(dir string, args ...string) {
	g.t.Helper()
	cmd := exec.Command(gitBinary, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + g.home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		g.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
}

// repo makes a repository with one commit of app.go and returns its folder.
func (g realGit) repo(name string) string {
	g.t.Helper()
	dir := filepath.Join(g.home, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		g.t.Fatal(err)
	}
	g.git(dir, "init", "-q")
	write(g.t, filepath.Join(dir, "app.go"), "package app\n")
	g.git(dir, "add", "app.go")
	g.git(dir, "commit", "-q", "-m", "first")
	return dir
}

func (g realGit) read(dir string) directhandover.DiffSummary {
	return ReadChange(rescueexec.Exec{}, dir, g.lookup)
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(d directhandover.DiffSummary, name string) bool {
	for _, f := range d.Files {
		if strings.Contains(f, name) {
			return true
		}
	}
	return strings.Contains(d.Stat, name)
}

// TestAnOtherFolderWorktreeIsNotRead: a config that sets core.worktree, in any case, stops
// the read after the config read, so status and diff never run.
func TestAnOtherFolderWorktreeIsNotRead(t *testing.T) {
	for _, key := range []string{"core.worktree", "Core.WorkTree"} {
		x := &stubExec{installed: allInstalled(), git: map[string][]byte{
			"config": []byte("core.bare\x00" + key + "\x00"), "status": []byte(" M elsewhere.go\x00"), "diff": []byte(" elsewhere.go | 1 +\n"),
		}}
		d := ReadChange(x, "/work", noEnv)
		if d.Unknown != reasonWorktree || len(x.gitCalls) != 1 || len(d.Files) != 0 || d.Stat != "" {
			t.Errorf("%s: %+v after %d calls", key, d, len(x.gitCalls))
		}
	}
}

// TestRealGitWithAnOtherFolderWorktreeNamesNoFileThere: with core.worktree set to a sibling
// folder, git itself would list that folder's files. The read stops and names none of them.
func TestRealGitWithAnOtherFolderWorktreeNamesNoFileThere(t *testing.T) {
	g := newRealGit(t)
	dir := g.repo("work")
	other := filepath.Join(g.home, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(other, "zz-outside-the-session.txt"), "x\n")
	g.git(dir, "config", "core.worktree", other)
	d := g.read(dir)
	if d.Unknown != reasonWorktree {
		t.Errorf("unknown = %q, want %q", d.Unknown, reasonWorktree)
	}
	if names(d, "zz-outside-the-session") {
		t.Errorf("the summary names a file of the other folder: %+v", d)
	}
}

// TestRealGitLinkedWorktreeIsRead: a linked worktree does not set core.worktree, so its
// change is read as usual.
func TestRealGitLinkedWorktreeIsRead(t *testing.T) {
	g := newRealGit(t)
	dir := g.repo("main")
	linked := filepath.Join(g.home, "linked")
	g.git(dir, "worktree", "add", "-q", linked)
	write(t, filepath.Join(linked, "app.go"), "package app\n\nvar x = 1\n")
	d := g.read(linked)
	if d.Unknown != "" || !reflect.DeepEqual(d.Files, []string{"app.go"}) || !strings.Contains(d.Stat, "app.go") {
		t.Errorf("linked worktree summary = %+v", d)
	}
}

// TestRealGitColourIsNotInTheStat: color.diff=always in the repository config makes git
// colour its stat even into a pipe. The stat in the summary holds no escape byte.
func TestRealGitColourIsNotInTheStat(t *testing.T) {
	g := newRealGit(t)
	dir := g.repo("work")
	g.git(dir, "config", "color.diff", "always")
	g.git(dir, "config", "color.ui", "always")
	write(t, filepath.Join(dir, "app.go"), "package app\n\nvar x = 1\n")
	d := g.read(dir)
	if d.Unknown != "" || !strings.Contains(d.Stat, "app.go") {
		t.Fatalf("summary = %+v", d)
	}
	if bytes.IndexByte([]byte(d.Stat), 0x1b) >= 0 {
		t.Errorf("the stat holds an escape byte: %q", d.Stat)
	}
	// The cleaner alone would leave the rest of each colour code, so git must not colour.
	if strings.Contains(d.Stat, "[m") || strings.Contains(d.Stat, "[32m") {
		t.Errorf("the stat holds what is left of a colour code: %q", d.Stat)
	}
}

// TestTheStatIsCleaned: a control character or a direction control in git's stat output is
// made a space; a line break stays.
func TestTheStatIsCleaned(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: map[string][]byte{
		"config": []byte("core.bare\x00"), "status": []byte(" M a.go\x00"),
		"diff": []byte(" \x1b[32ma.go\x1b[m | 1 +\u202e\n 1 file changed\x07\n"),
	}}
	d := ReadChange(x, "/work", noEnv)
	for _, bad := range []string{"\x1b", "\x07", "\u202e"} {
		if strings.Contains(d.Stat, bad) {
			t.Errorf("the stat holds %q: %q", bad, d.Stat)
		}
	}
	if !strings.Contains(d.Stat, "\n") {
		t.Errorf("the stat lost its line break: %q", d.Stat)
	}
}

// TestStatusPathsReadsARenameInEitherColumn: a rename or copy mark in the first or second
// status column is followed by the old path, which is not an entry of its own.
func TestStatusPathsReadsARenameInEitherColumn(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want []string
	}{
		{"R  new.go\x00old.go\x00 M a.go\x00", []string{"new.go", "a.go"}},
		{" R new.txt\x00old.txt\x00 M a.go\x00", []string{"new.txt", "a.go"}},
		{"C  copy.go\x00orig.go\x00", []string{"copy.go"}},
		{" C copy.go\x00orig.go\x00?? n.md\x00", []string{"copy.go", "n.md"}},
		{"RM new.go\x00old.go\x00", []string{"new.go"}},
		{" M a.go\x00?? b.go\x00", []string{"a.go", "b.go"}},
	} {
		if got := statusPaths([]byte(c.raw)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, want %q", c.raw, got, c.want)
		}
	}
}

// TestRealGitRenameInTheSecondColumn: after a move and git add -N, git marks the rename in
// the second column. The summary names the new path once and not the old one as its own.
func TestRealGitRenameInTheSecondColumn(t *testing.T) {
	g := newRealGit(t)
	dir := g.repo("work")
	write(t, filepath.Join(dir, "old.txt"), "one\ntwo\nthree\n")
	g.git(dir, "add", "old.txt")
	g.git(dir, "commit", "-q", "-m", "old")
	if err := os.Rename(filepath.Join(dir, "old.txt"), filepath.Join(dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	g.git(dir, "add", "-N", "new.txt")
	d := g.read(dir)
	if d.Unknown != "" {
		t.Fatalf("summary = %+v", d)
	}
	for _, f := range d.Files {
		if f != "new.txt" && f != "old.txt" {
			t.Errorf("a garbled entry: %q in %q", f, d.Files)
		}
	}
	count := 0
	for _, f := range d.Files {
		if f == "new.txt" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("files = %q, want new.txt once", d.Files)
	}
}
