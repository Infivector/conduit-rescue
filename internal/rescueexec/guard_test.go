package rescueexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// plantedRepo makes a repository whose own config names a hooks path, an fsmonitor program,
// an external diff driver, a text converter and a required filter with a clean and a process
// program. Each planted program writes a file named for
// it into marks. The working tree is left with a change and stale index times, so a git read
// without the guard would refresh and write the index.
func plantedRepo(t *testing.T) (repo, marks string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	repo, marks = filepath.Join(base, "repo"), filepath.Join(base, "marks")
	hooks := filepath.Join(base, "hooks")
	for _, d := range []string{repo, marks, hooks} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := func(path, mark string) {
		body := "#!/bin/sh\ntouch '" + filepath.Join(marks, mark) + "'\n"
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []string{"post-index-change", "pre-commit", "post-checkout", "reference-transaction", "pre-auto-gc"} {
		script(filepath.Join(hooks, h), "hook-"+h)
	}
	for _, p := range []string{"fsmonitor", "extdiff", "textconv", "clean", "process"} {
		script(filepath.Join(base, p+".sh"), p)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("* diff=conv filter=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.bin"), []byte("\x00\x01bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	git("config", "core.hooksPath", hooks)
	git("config", "core.fsmonitor", filepath.Join(base, "fsmonitor.sh"))
	git("config", "diff.external", filepath.Join(base, "extdiff.sh"))
	git("config", "diff.conv.textconv", filepath.Join(base, "textconv.sh"))
	git("config", "filter.x.clean", filepath.Join(base, "clean.sh"))
	git("config", "filter.x.process", filepath.Join(base, "process.sh"))
	git("config", "filter.x.required", "true")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.bin"), []byte("\x00\x02bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	for _, f := range []string{".gitattributes", "a.txt", "b.bin"} {
		if err := os.Chtimes(filepath.Join(repo, f), later, later); err != nil {
			t.Fatal(err)
		}
	}
	return repo, marks
}

// TestTheChangeReadRunsNoPlantedProgram: the free command's read of a folder's change runs no
// program the repository's own config names, and still reads the change.
func TestTheChangeReadRunsNoPlantedProgram(t *testing.T) {
	repo, marks := plantedRepo(t)
	diff := rescue.ReadChange(Exec{}, repo, os.LookupEnv)
	if diff.Unknown != "" {
		t.Fatalf("the change was not read: %s", diff.Unknown)
	}
	if strings.Join(diff.Files, ",") != "a.txt,b.bin" || !strings.Contains(diff.Stat, "a.txt") {
		t.Fatalf("diff = %+v", diff)
	}
	entries, err := os.ReadDir(marks)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("the read ran the planted %s", e.Name())
	}
}

func TestAFolderWithNoRepositoryOrNoCommitSaysTheChangeIsNotKnown(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	plain := t.TempDir()
	if d := rescue.ReadChange(Exec{}, plain, os.LookupEnv); d.Unknown == "" {
		t.Errorf("a folder with no repository: %+v", d)
	}
	empty := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = empty
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if d := rescue.ReadChange(Exec{}, empty, os.LookupEnv); d.Unknown == "" {
		t.Errorf("a repository with no commit: %+v", d)
	}
}

// TestAPartialCloneRunsNoPlantedFetch: a repository set up as a partial clone, whose remote
// names a planted upload-pack program, is not read, and the program never runs.
func TestAPartialCloneRunsNoPlantedFetch(t *testing.T) {
	repo, marks := plantedRepo(t)
	pack := filepath.Join(filepath.Dir(repo), "uploadpack.sh")
	if err := os.WriteFile(pack, []byte("#!/bin/sh\ntouch '"+filepath.Join(marks, "uploadpack")+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"}, {"extensions.partialclone", "origin"},
		{"remote.origin.url", "file://" + filepath.Dir(repo)}, {"remote.origin.promisor", "true"},
		{"remote.origin.uploadpack", pack},
	} {
		cmd := exec.Command("git", "config", kv[0], kv[1])
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if d := rescue.ReadChange(Exec{}, repo, os.LookupEnv); d.Unknown == "" {
		t.Fatalf("a partial clone was read: %+v", d)
	}
	entries, _ := os.ReadDir(marks)
	for _, e := range entries {
		t.Errorf("the read ran the planted %s", e.Name())
	}
}
