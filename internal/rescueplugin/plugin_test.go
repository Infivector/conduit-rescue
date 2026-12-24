package rescueplugin

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/rescue"
)

var update = flag.Bool("update", false, "rewrite the generated plugin files")

// moduleRoot is the module root, two folders up from this package.
const moduleRoot = "../.."

func generated(t *testing.T) []File {
	t.Helper()
	files, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestGeneratedFilesMatch: the checked-in plugin files are exactly what Generate gives, and Home
// holds no other file. Run with -update to rewrite them.
func TestGeneratedFilesMatch(t *testing.T) {
	files := generated(t)
	home := filepath.Join(moduleRoot, filepath.FromSlash(Home))
	if *update {
		if err := os.RemoveAll(home); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			p := filepath.Join(moduleRoot, filepath.FromSlash(f.Path))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, f.Bytes, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := map[string]bool{}
	for _, f := range files {
		want[f.Path] = true
		got, err := os.ReadFile(filepath.Join(moduleRoot, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Errorf("%s: %v (run go test ./internal/rescueplugin -run TestGeneratedFilesMatch -update)", f.Path, err)
			continue
		}
		if !bytes.Equal(got, f.Bytes) {
			t.Errorf("%s differs from the generator (run go test ./internal/rescueplugin -run TestGeneratedFilesMatch -update)", f.Path)
		}
	}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(moduleRoot, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !want[rel] {
			t.Errorf("%s is not generated; remove it", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestGenerateIsStable: two runs give the same files, byte for byte.
func TestGenerateIsStable(t *testing.T) {
	a, b := generated(t), generated(t)
	if len(a) != len(b) {
		t.Fatalf("%d files then %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Path != b[i].Path || !bytes.Equal(a[i].Bytes, b[i].Bytes) {
			t.Fatalf("%s differs between two runs", a[i].Path)
		}
	}
}

// TestNoProgramInAPlugin: a plugin holds no bin folder and no program, and no file fetches
// anything or tells the agent to: no package install, no download tool and no address but the
// public repository's. The one exception is the fixed sentence the skill says to the person
// when the command is missing, which names the install command for the person to run; it is
// taken out once before the check, so the words anywhere else still fail.
func TestNoProgramInAPlugin(t *testing.T) {
	for _, agent := range Agents() {
		if cmd := HookCommand(agent); strings.Contains(cmd, "npm") || strings.Contains(cmd, "npx") {
			t.Errorf("%s hook command fetches: %q", agent, cmd)
		}
	}
	banned := []string{"curl ", "wget ", "npm install", "npm exec", "bunx", "pnpm dlx", "http://"}
	for _, f := range generated(t) {
		for _, part := range strings.Split(f.Path, "/") {
			if part == "bin" {
				t.Errorf("%s is in a bin folder", f.Path)
			}
		}
		if path.Ext(f.Path) != ".json" && path.Ext(f.Path) != ".md" {
			t.Errorf("%s is neither JSON nor Markdown", f.Path)
		}
		text := strings.Replace(string(f.Bytes), MissingLine(), "", 1)
		for _, b := range banned {
			if strings.Contains(text, b) {
				t.Errorf("%s holds %q", f.Path, b)
			}
		}
		for _, l := range strings.Split(text, "https://")[1:] {
			if !strings.HasPrefix(l, Repository) && !strings.HasPrefix(l, strings.TrimPrefix(agentPluginSchema, "https://")) {
				t.Errorf("%s links https://%s", f.Path, strings.Fields(l)[0])
			}
		}
	}
}

// TestJSONFilesParse: every JSON file is one valid JSON object.
func TestJSONFilesParse(t *testing.T) {
	for _, f := range generated(t) {
		if path.Ext(f.Path) != ".json" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal(f.Bytes, &v); err != nil {
			t.Errorf("%s: %v", f.Path, err)
		}
	}
}

// TestHookOnlyWhereTheTableSaysSo: a hooks file exists exactly for the agents whose row names a
// hook, and it runs HookCommand on the row's event and matcher alone.
func TestHookOnlyWhereTheTableSaysSo(t *testing.T) {
	files := generated(t)
	byPath := map[string][]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Bytes
	}
	for _, h := range hosts {
		b, ok := byPath[path.Join(PluginDir(h.Agent), "hooks", "hooks.json")]
		if ok != (h.Hook != nil) || ok != HasHook(h.Agent) {
			t.Fatalf("%s: hooks file %v, row hook %v", h.Agent, ok, h.Hook != nil)
		}
		if !ok {
			continue
		}
		var doc hooksDoc
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Hooks) != 1 || len(doc.Hooks[h.Hook.Event]) != 1 {
			t.Fatalf("%s: want one %s hook, got %+v", h.Agent, h.Hook.Event, doc.Hooks)
		}
		m := doc.Hooks[h.Hook.Event][0]
		if m.Matcher != h.Hook.Matcher || len(m.Hooks) != 1 || m.Hooks[0].Command != HookCommand(h.Agent) {
			t.Fatalf("%s: hook %+v", h.Agent, m)
		}
	}
	if !HasHook(agentid.ClaudeCode) || HasHook(agentid.Codex) {
		t.Fatal("only the Claude Code plugin ships a hook: the Codex directory takes no plugin with hooks")
	}
}

// TestHookCommandRunsOnlyTheInstalledCommand runs each hook command in the shell: with no
// conduit-rescue on the PATH it prints nothing and exits 0, and with one it runs the hook verb
// for its agent and still exits 0 when that fails.
func TestHookCommandRunsOnlyTheInstalledCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook command is a POSIX shell line")
	}
	for _, agent := range Agents() {
		if !HasHook(agent) {
			continue
		}
		empty := t.TempDir()
		out, err := runShell(HookCommand(agent), empty)
		if err != nil || out != "" {
			t.Errorf("%s without the command: %v %q", agent, err, out)
		}
		bin := t.TempDir()
		stub := "#!/bin/sh\necho \"ran $*\"\nexit 3\n"
		if err := os.WriteFile(filepath.Join(bin, rescue.CommandName), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err = runShell(HookCommand(agent), bin)
		if want := "ran " + rescue.HookVerb + " " + agent + "\n"; err != nil || out != want {
			t.Errorf("%s with the command: %v %q, want %q", agent, err, out, want)
		}
	}
}

func runShell(line, pathDir string) (string, error) {
	cmd := exec.Command("/bin/sh", "-c", line)
	cmd.Env = []string{"PATH=" + pathDir}
	cmd.Stdin = strings.NewReader("{}")
	out, err := cmd.Output()
	return string(out), err
}

// TestSkillsShareOneBody: every skill carries the same instructions and the line that says how
// to get the command when it is missing.
func TestSkillsShareOneBody(t *testing.T) {
	var first string
	for _, h := range hosts {
		body := string(h.skill())
		if !strings.Contains(body, MissingLine()) {
			t.Errorf("%s skill lacks the missing line", h.Agent)
		}
		if h.Arguments != "" {
			body = strings.Replace(body, fmt.Sprintf(textArguments, h.Arguments), "", 1)
		}
		_, body, _ = strings.Cut(body, "---\n\n")
		body = strings.Join(strings.Fields(body), " ")
		if first == "" {
			first = body
		} else if body != first {
			t.Errorf("%s skill body differs:\n%s\nfirst:\n%s", h.Agent, body, first)
		}
	}
}

// TestHouseStyle: no generated text uses an em or en dash.
func TestHouseStyle(t *testing.T) {
	for _, f := range generated(t) {
		if strings.ContainsAny(string(f.Bytes), "\u2014\u2013") {
			t.Errorf("%s holds an em or en dash", f.Path)
		}
	}
}

// TestMarketplacesListTheirPlugin: each marketplace lists its own plugin folder, and Roots puts
// each marketplace where its agent reads it.
func TestMarketplacesListTheirPlugin(t *testing.T) {
	files := generated(t)
	roots := Roots()
	if len(roots) != len(hosts) {
		t.Fatalf("%d roots for %d hosts", len(roots), len(hosts))
	}
	for i, h := range hosts {
		var market []byte
		for _, f := range files {
			if f.Path == roots[i].From {
				market = f.Bytes
			}
		}
		if market == nil {
			t.Fatalf("%s: no file %s", h.Agent, roots[i].From)
		}
		if !bytes.Contains(market, []byte(`"./`+PluginDir(h.Agent)+`"`)) {
			t.Errorf("%s marketplace does not list %s:\n%s", h.Agent, PluginDir(h.Agent), market)
		}
		if roots[i].To != h.Marketplace || strings.HasPrefix(roots[i].To, Home) {
			t.Errorf("%s marketplace goes to %s", h.Agent, roots[i].To)
		}
	}
}

// TestTheSkillNeverRunsResume: a skill shows the resume command for the person to paste and
// never runs it, since resume asks a question and writes a handover. The README says the same.
func TestTheSkillNeverRunsResume(t *testing.T) {
	for _, h := range hosts {
		body := string(h.skill())
		if strings.Contains(body, "run `"+rescue.CommandName+" resume") || strings.Contains(body, "--print") {
			t.Errorf("%s skill tells the agent to run resume:\n%s", h.Agent, body)
		}
		if !strings.Contains(body, "do not run `resume` yourself") ||
			!strings.Contains(body, "`"+rescue.CommandName+" resume <# or key>`") {
			t.Errorf("%s skill does not show resume to paste:\n%s", h.Agent, body)
		}
	}
}
