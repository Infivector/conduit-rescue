package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// Every test here runs the built binary, never a function of it, so what is checked is what a
// person runs. No test starts a real agent: the agents and git are stubs on PATH.

// binary is the command built once for the package's tests.
var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rescue-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary = filepath.Join(dir, "conduit-rescue")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// The planted words, one per kind of private fact. Each is unlike any word a screen prints.
const (
	plantHome   = "plnthome"
	plantFolder = "plntfolder"
	plantPrompt = "plntprompt"
	plantToken  = "ghp_0123456789abcdefghijklmnopqrstuvwx"
)

// home is a made-up machine: a home folder with agent logs, work folders and stub programs.
type home struct {
	t    *testing.T
	dir  string
	bin  string
	logs string
	now  time.Time
}

// newHome makes an empty home whose path holds the planted home word.
func newHome(t *testing.T) *home {
	t.Helper()
	base := t.TempDir()
	h := &home{t: t, dir: filepath.Join(base, plantHome+"-user"), bin: filepath.Join(base, "bin"), logs: filepath.Join(base, "stub-logs"), now: time.Now().UTC()}
	for _, d := range []string{h.dir, h.bin, h.logs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// work makes a work folder under the home and returns its path.
func (h *home) work(name string) string {
	h.t.Helper()
	d := filepath.Join(h.dir, "code", name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		h.t.Fatal(err)
	}
	return d
}

func (h *home) writeLines(path string, at time.Time, lines ...any) {
	h.t.Helper()
	var b []byte
	for _, l := range lines {
		j, err := json.Marshal(l)
		if err != nil {
			h.t.Fatal(err)
		}
		b = append(append(b, j...), '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		h.t.Fatal(err)
	}
}

type obj = map[string]any

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// claude writes a Claude Code session in work that started ago before now, with a request and
// a reply, and when limit is set a usage limit that cut it off with a reset three hours on.
func (h *home) claude(id, work string, ago time.Duration, limit bool) string {
	h.t.Helper()
	start := h.now.Add(-ago)
	lines := []any{
		obj{"type": "user", "uuid": id + "-u1", "sessionId": id, "cwd": work, "timestamp": stamp(start),
			"message": obj{"role": "user", "content": plantPrompt + " add the page with " + plantToken + " from " + h.dir}},
		obj{"type": "assistant", "uuid": id + "-a1", "sessionId": id, "timestamp": stamp(start.Add(time.Minute)),
			"message": obj{"role": "assistant", "model": "claude-fable-5-2", "content": []obj{{"type": "text", "text": "On it."}}}},
	}
	last := start.Add(time.Minute)
	if limit {
		last = start.Add(5 * time.Minute)
		lines = append(lines, obj{"type": "assistant", "uuid": id + "-l1", "sessionId": id, "timestamp": stamp(last), "isApiErrorMessage": true,
			"error": "rate_limit", "apiErrorStatus": 429, "apiError": "model_requires_usage_credits",
			"apiErrorParams": obj{"rate_limit_info": obj{"status": "rejected", "resetsAt": last.Add(3 * time.Hour).Unix(), "rateLimitType": "seven_day"}},
			"message": obj{"role": "assistant", "model": "<synthetic>", "content": []obj{{"type": "text",
				"text": "You've reached your Fable limit. Your request " + plantPrompt + " was not sent."}}}})
	}
	path := filepath.Join(h.dir, ".claude", "projects", "-code-"+filepath.Base(work), id+".jsonl")
	h.writeLines(path, last, lines...)
	return path
}

// codex writes a Codex session in work, as claude does.
func (h *home) codex(id, work string, ago time.Duration, limit bool) string {
	h.t.Helper()
	start := h.now.Add(-ago)
	lines := []any{
		obj{"timestamp": stamp(start), "type": "session_meta", "payload": obj{"id": id, "cwd": work}},
		obj{"timestamp": stamp(start.Add(time.Minute)), "type": "event_msg", "payload": obj{"type": "item_completed",
			"item": obj{"type": "UserMessage", "content": []obj{{"type": "text", "text": plantPrompt + " add the endpoint " + plantToken}}}}},
		obj{"timestamp": stamp(start.Add(2 * time.Minute)), "type": "event_msg", "payload": obj{"type": "item_completed",
			"item": obj{"type": "AgentMessage", "content": []obj{{"type": "text", "text": "On it."}}}}},
	}
	last := start.Add(2 * time.Minute)
	if limit {
		last = start.Add(5 * time.Minute)
		lines = append(lines, obj{"timestamp": stamp(last), "type": "event_msg", "payload": obj{"type": "error",
			"message": "You've hit your usage limit for " + plantPrompt + ". Try again in 3 hours."}})
	}
	day := start.UTC()
	path := filepath.Join(h.dir, ".codex", "sessions", day.Format("2006"), day.Format("01"), day.Format("02"),
		"rollout-"+day.Format("2006-01-02T15-04-05")+"-"+id+".jsonl")
	h.writeLines(path, last, lines...)
	return path
}

// standard writes one Claude Code and one Codex session that a limit cut off, each in its own
// work folder whose name holds the planted folder word. It returns the two folders.
func (h *home) standard() (claudeWork, codexWork string) {
	claudeWork, codexWork = h.work(plantFolder+"-api"), h.work(plantFolder+"-web")
	h.claude("11111111-2222-4333-8444-000000000001", claudeWork, 26*time.Hour, true)
	h.codex("019b0000-0000-7000-8000-000000000002", codexWork, 2*time.Hour, true)
	return claudeWork, codexWork
}

// stubs puts stub programs on the home's PATH: each covered agent's program and git. An agent
// stub records its folder, PWD and arguments and exits with the code in STUB_EXIT. The git stub
// records its arguments and answers each read. Paths are written into the scripts, because
// git runs with a small environment.
func (h *home) stubs(agents ...string) {
	h.t.Helper()
	for _, a := range agents {
		log := filepath.Join(h.logs, a)
		script := "#!/bin/sh\n{ printf '%s\\0' \"$(pwd -P)\" \"$PWD\"; printf '%s\\0' \"$@\"; } > '" + log + "'\nexit ${STUB_EXIT:-0}\n"
		h.script(a, script)
	}
	git := filepath.Join(h.logs, "git")
	h.script("git", `#!/bin/sh
printf '%s\0' "$@" >> '`+git+`'; printf '\n' >> '`+git+`'
for a in "$@"; do
  case "$a" in
    config) printf 'core.bare\0'; exit 0;;
    status) printf ' M app.go\0'; exit 0;;
    diff) printf ' app.go | 2 +-\n 1 file changed\n'; exit 0;;
  esac
done
exit 1
`)
}

func (h *home) script(name, body string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.bin, name), []byte(body), 0o700); err != nil {
		h.t.Fatal(err)
	}
}

// stubRan returns the arguments an agent stub got, with its folder and PWD first, or nil when
// it did not run.
func (h *home) stubRan(agent string) []string {
	b, err := os.ReadFile(filepath.Join(h.logs, agent))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

// gitRan returns each git command the stub got.
func (h *home) gitRan() [][]string {
	b, _ := os.ReadFile(filepath.Join(h.logs, "git"))
	var out [][]string
	for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if l != "" {
			out = append(out, strings.Split(strings.TrimSuffix(l, "\x00"), "\x00"))
		}
	}
	return out
}

// env is a clean environment for the binary: this home, its stubs first on PATH, UTC.
func (h *home) env(extra ...string) []string {
	return append([]string{
		"HOME=" + h.dir,
		"PATH=" + h.bin + string(os.PathListSeparator) + "/usr/bin" + string(os.PathListSeparator) + "/bin",
		"XDG_CACHE_HOME=" + filepath.Join(h.dir, ".cache"),
		"TZ=UTC",
	}, extra...)
}

// result is one run of the binary.
type result struct {
	stdout, stderr string
	code           int
}

// run runs the binary with this home and no terminal.
func (h *home) run(env []string, args ...string) result {
	h.t.Helper()
	return h.runIn("", env, args...)
}

// runIn runs the binary with input on standard input through a pipe.
func (h *home) runIn(input string, env []string, args ...string) result {
	h.t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = env
	// The run starts beside the home, so a home made unreadable does not stop it starting.
	cmd.Dir = filepath.Dir(h.dir)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		h.t.Fatalf("run %v: %v", args, err)
	}
	return result{out.String(), errb.String(), code}
}

// treeHash hashes every entry under root: its path, mode, change time and content.
func treeHash(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		line := fmt.Sprintf("%s %v %d", rel, fi.Mode(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			line += " " + hex.EncodeToString(sum[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test uses POSIX shell stubs")
	}
}
