package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/rescue"
)

// The five proofs of plan section 4.6, each run on the built binary. A proof that cannot run
// on a platform skips with its reason, or fails with it when CONDUIT_RESCUE_PROOFS is
// required, as when a release is cut.

const (
	// proofsEnv names the variable that makes every proof run.
	proofsEnv = "CONDUIT_RESCUE_PROOFS"
	// proofsRequired is the value that turns a skipped proof into a failure.
	proofsRequired = "required"
)

// skipProof skips a proof that cannot run here, with the reason. When proofsEnv is
// proofsRequired it fails the proof with the reason instead, so a release host cannot pass a
// proof by skipping it.
func skipProof(t testing.TB, format string, args ...any) {
	t.Helper()
	if os.Getenv(proofsEnv) == proofsRequired {
		t.Fatalf("this proof cannot run here and %s=%s: "+format, append([]any{proofsEnv, proofsRequired}, args...)...)
		return
	}
	t.Skipf(format, args...)
}

// proofUnixOnly is unixOnly for a proof.
func proofUnixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		skipProof(t, "the proof uses POSIX shell stubs")
	}
}

// allowedModulePackages are the Conduit packages the command may link: the free command's own
// and the leaves they read logs and write handovers with.
var allowedModulePackages = map[string]bool{
	"github.com/Infivector/conduit-rescue/cmd/conduit-rescue":      true,
	"github.com/Infivector/conduit-rescue/internal/rescuecmd":      true,
	"github.com/Infivector/conduit-rescue/internal/rescue":         true,
	"github.com/Infivector/conduit-rescue/internal/rescueexec":     true,
	"github.com/Infivector/conduit-rescue/internal/sessionlog":     true,
	"github.com/Infivector/conduit-rescue/internal/directhandover": true,
	"github.com/Infivector/conduit-rescue/internal/gitread":        true,
	"github.com/Infivector/conduit-rescue/internal/secretscan":     true,
	"github.com/Infivector/conduit-rescue/internal/agentid":        true,
	"github.com/Infivector/conduit-rescue/internal/fsatomic":       true,
	"github.com/Infivector/conduit-rescue/internal/platformfs":     true,
}

// allowedOutside are the packages from outside this module and the standard library the
// command may link.
var allowedOutside = map[string]bool{"golang.org/x/sys/unix": true}

// networkPackage reports whether path is one of Go's network packages: net, every package under
// net/, crypto/tls and every package under golang.org/x/net. A package of this module that is
// not on the allowlist, such as the agent declarations, fails the proof too.
func networkPackage(path string) bool {
	for _, root := range []string{"net", "crypto/tls", "golang.org/x/net"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

// TestProof1NoNetworkCode: the command links no network package and no package of this module
// or from outside it beyond the allowlists, for darwin, linux and windows.
func TestProof1NoNetworkCode(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GOOS=%s go list: %v\n%s", goos, err, out)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			path, standard, _ := strings.Cut(line, " ")
			switch {
			case networkPackage(path):
				t.Errorf("GOOS=%s: the command links %s", goos, path)
			case standard == "true":
			case strings.HasPrefix(path, "github.com/Infivector/conduit-rescue/"):
				if !allowedModulePackages[path] {
					t.Errorf("GOOS=%s: the command links %s, which is not on the allowlist", goos, path)
				}
			case !allowedOutside[path]:
				t.Errorf("GOOS=%s: the command links %s from outside the module", goos, path)
			}
		}
	}
}

// settled is a home whose limits have all reset and whose sessions are far from every edge of
// the window, so two runs a moment apart print the same: no reset still to come, no lockout
// still counting, no "today" and no session near the 30-day edge. Tests that compare two runs
// of the binary use it.
func settled(t *testing.T) *home {
	h := newHome(t)
	claudeWork, codexWork := h.work(plantFolder+"-api"), h.work(plantFolder+"-web")
	h.claude("11111111-2222-4333-8444-000000000001", claudeWork, 50*time.Hour, true)
	h.codex("019b0000-0000-7000-8000-000000000002", codexWork, 30*time.Hour, true)
	h.claude("11111111-2222-4333-8444-000000000003", claudeWork, 70*time.Hour, false)
	return h
}

// sandboxed runs argv with the network denied, or skips with the reason it cannot.
func sandboxed(t *testing.T, argv []string) []string {
	t.Helper()
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("sandbox-exec"); err != nil {
			skipProof(t, "sandbox-exec is not on this Mac")
		}
		t.Logf("the network is denied with sandbox-exec")
		return append([]string{"sandbox-exec", "-p", "(version 1)(allow default)(deny network*)"}, argv...)
	case "linux":
		// Each gives the run a network namespace of its own with only a loopback. unshare
		// needs unprivileged user namespaces; bwrap also works where AppArmor limits those
		// (Ubuntu 24.04 lets bwrap through by its own profile).
		var refused []string
		for _, s := range [][]string{
			{"unshare", "--user", "--map-root-user", "--net", "--"},
			{"bwrap", "--unshare-net", "--dev-bind", "/", "/", "--"},
		} {
			if _, err := exec.LookPath(s[0]); err != nil {
				refused = append(refused, s[0]+" is not installed")
				continue
			}
			probe := exec.Command(s[0], append(s[1:], "true")...)
			if out, err := probe.CombinedOutput(); err != nil {
				refused = append(refused, fmt.Sprintf("%s: %v %s", s[0], err, strings.TrimSpace(string(out))))
				continue
			}
			t.Logf("the network is denied with %s", s[0])
			return append(append([]string(nil), s...), argv...)
		}
		skipProof(t, "this host gives no unprivileged network namespace: %s", strings.Join(refused, "; "))
	}
	skipProof(t, "no network sandbox is known on %s", runtime.GOOS)
	return nil
}

// TestHelperDial is not a test: the sandbox control runs it to try the network.
func TestHelperDial(t *testing.T) {
	addr := os.Getenv("RESCUE_DIAL_ADDR")
	if addr == "" {
		t.Skip("only run by the sandbox control")
	}
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		os.Exit(3)
	}
	c.Close()
}

// TestProof2RunsWithTheNetworkDenied: each screen is the same inside a sandbox with no network
// as outside it. A control in the same sandbox shows the network is really denied: a dial to a
// listener this test holds succeeds outside and fails inside.
func TestProof2RunsWithTheNetworkDenied(t *testing.T) {
	h := settled(t)
	h.stubs("claude", "codex")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	dial := []string{os.Args[0], "-test.run=^TestHelperDial$"}
	env := append(os.Environ(), "RESCUE_DIAL_ADDR="+ln.Addr().String())
	outside := exec.Command(dial[0], dial[1:]...)
	outside.Env = env
	if err := outside.Run(); err != nil {
		t.Fatalf("the control cannot reach its listener outside the sandbox: %v", err)
	}
	inside := sandboxed(t, dial)
	control := exec.Command(inside[0], inside[1:]...)
	control.Env = env
	if err := control.Run(); err == nil {
		t.Fatal("the control reached the network inside the sandbox, so the sandbox denies nothing")
	}
	// Session 1 is the Codex one, so the last run continues it in another agent: it writes a
	// handover, reads git and prints the command to paste.
	for _, args := range [][]string{{}, {"--share"}, {"--json"}, {"list"}, {"list", "--all", "--titles"}, {"--dry-run"},
		{"resume", "1", "--to", agentid.ClaudeCode, "--print"}} {
		want := h.run(h.env(), args...)
		if want.code != 0 {
			t.Fatalf("%q outside the sandbox: code %d %s", args, want.code, want.stderr)
		}
		if len(args) > 0 && args[0] == "resume" && (!strings.Contains(want.stdout, "handover-") || h.gitRan() == nil) {
			t.Fatalf("%q wrote no handover or ran no git, so it proves nothing:\n%s", args, want.stdout)
		}
		// A second run outside after a clock tick shows the screen holds nothing that moves, so
		// a difference inside the sandbox is the sandbox's.
		time.Sleep(clockTick)
		if again := h.run(h.env(), args...); stripNow(again.stdout) != stripNow(want.stdout) {
			t.Fatalf("%q differs between two runs outside the sandbox, so the test compares something that moves:\n%s\n%s", args, want.stdout, again.stdout)
		}
		argv := sandboxed(t, append([]string{binary}, args...))
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = h.env()
		cmd.Dir = filepath.Dir(h.dir)
		got, err := cmd.Output()
		if err != nil {
			t.Fatalf("%q in the sandbox: %v", args, err)
		}
		if g, w := stripNow(string(got)), stripNow(want.stdout); g != w {
			t.Errorf("%q differs in the sandbox:\n%s\noutside:\n%s", args, g, w)
		}
	}
	// The hook verb, with an event on standard input, prints the same line inside.
	hookArgs := []string{rescue.HookVerb, agentid.ClaudeCode}
	want := h.runIn(hookLimitEvent, h.env(), hookArgs...)
	if want.stdout == "" {
		t.Fatal("the hook printed nothing outside the sandbox, so there is nothing to compare")
	}
	argv := sandboxed(t, append([]string{binary}, hookArgs...))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = h.env()
	cmd.Dir = filepath.Dir(h.dir)
	cmd.Stdin = strings.NewReader(hookLimitEvent)
	got, err := cmd.Output()
	if err != nil {
		t.Fatalf("the hook in the sandbox: %v", err)
	}
	if string(got) != want.stdout {
		t.Errorf("the hook differs in the sandbox:\n%s\noutside:\n%s", got, want.stdout)
	}
}

// stripNow drops the --json fields that hold the time of the run and writes a new handover's
// name and a new session's id as the dry run does.
func stripNow(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, `"now":`) || strings.Contains(l, `"since":`) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(placeholder(out), "\n")
}

// readOnly makes every folder and file under root unwritable and returns a function that puts
// the modes back.
func readOnly(t *testing.T, root string) func() {
	t.Helper()
	modes := map[string]os.FileMode{}
	var paths []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			modes[p] = fi.Mode().Perm()
			paths = append(paths, p)
		}
		return nil
	})
	// Children first, so a folder is made unwritable after its contents.
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	for _, p := range paths {
		os.Chmod(p, modes[p]&^0o222)
	}
	return func() {
		sort.Strings(paths)
		for _, p := range paths {
			os.Chmod(p, modes[p])
		}
	}
}

// TestProof3ReadsOnly: every verb runs with the log folders and the work folders denied for
// writing, by their modes and on a Mac also by the sandbox, and a hash of names, modes, change
// times and contents of those trees is the same before and after.
func TestProof3ReadsOnly(t *testing.T) {
	proofUnixOnly(t)
	if os.Geteuid() == 0 {
		skipProof(t, "root writes where the modes deny it")
	}
	h := settled(t)
	h.stubs("claude", "codex")
	trees := []string{filepath.Join(h.dir, ".claude"), filepath.Join(h.dir, ".codex"), filepath.Join(h.dir, "code")}
	verbs := [][]string{{}, {"--share"}, {"--json"}, {"--dry-run"}, {"list"}, {"list", "--all", "--titles"},
		{"resume", "1", "--dry-run"}, {"resume", "1", "--print"}, {"resume", "1", "--to", "claude-code", "--print"}}
	// First with the folders writable, so a write the denial would block still shows.
	before := map[string]string{}
	for _, tr := range trees {
		before[tr] = treeHash(t, tr)
	}
	for _, args := range verbs {
		if r := h.run(h.env(), args...); r.code != 0 {
			t.Errorf("%q: code %d %s", args, r.code, r.stderr)
		}
	}
	hookArgs := []string{rescue.HookVerb, agentid.ClaudeCode}
	if r := h.runIn(hookLimitEvent, h.env(), hookArgs...); r.code != 0 || r.stdout == "" {
		t.Errorf("%q: code %d, printed %q %s", hookArgs, r.code, r.stdout, r.stderr)
	}
	for _, tr := range trees {
		if treeHash(t, tr) != before[tr] {
			t.Fatalf("%s changed with the folders writable", tr)
		}
	}
	// Then denied for writing, so the command is shown to need no write there.
	for _, tr := range trees {
		t.Cleanup(readOnly(t, tr))
		before[tr] = treeHash(t, tr)
	}
	for i, args := range append(verbs, hookArgs) {
		argv := append([]string{binary}, args...)
		if runtime.GOOS == "darwin" {
			deny := "(version 1)(allow default)"
			for _, tr := range trees {
				deny += fmt.Sprintf("(deny file-write* (subpath %q))", tr)
			}
			argv = append([]string{"sandbox-exec", "-p", deny}, argv...)
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = h.env()
		cmd.Dir = filepath.Dir(h.dir)
		if i == len(verbs) {
			cmd.Stdin = strings.NewReader(hookLimitEvent)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%q: %v\n%s", args, err, out)
		}
	}
	for _, tr := range trees {
		if treeHash(t, tr) != before[tr] {
			t.Errorf("%s changed", tr)
		}
	}
}

// TestProof4NothingPrivateByDefault: the binary's own output, on standard output and standard
// error, holds no planted secret, home path, folder name, request text or session id in the
// first screen, --share, --json or any error message.
func TestProof4NothingPrivateByDefault(t *testing.T) {
	proofUnixOnly(t)
	h := settled(t)
	h.stubs("claude", "codex")
	gone := h.work(plantFolder + "-gone")
	h.claude("11111111-2222-4333-8444-000000000009", gone, 20*time.Hour, true)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	planted := []string{plantHome, plantFolder, plantPrompt, plantToken, "11111111-2222-4333-8444", "019b0000-0000-7000-8000"}
	runs := map[string]result{}
	for _, args := range [][]string{{}, {"--share"}, {"--json"}} {
		runs[strings.Join(args, " ")] = h.run(h.env(), args...)
	}
	// Errors: a usage error, a number not in the list, a session whose folder is gone, an
	// unknown agent, a folder that cannot be read and no home folder.
	runs["usage"] = h.run(h.env(), "list", "--json")
	runs["no such"] = h.run(h.env(), "resume", "99")
	runs["unknown agent"] = h.run(h.env(), "resume", "1", "--to", "nobody")
	for i := 1; i <= 3; i++ {
		r := h.run(h.env(), "resume", fmt.Sprint(i), "--print")
		if r.code != 0 {
			runs[fmt.Sprintf("refused %d", i)] = result{stderr: r.stderr, code: r.code}
		}
	}
	runs["no home"] = h.run([]string{"PATH=" + h.bin + ":/usr/bin:/bin", "TZ=UTC"})
	// The hook reads an event full of private fields and prints only its fixed line.
	runs["hook"] = h.runIn(hookLimitEvent, h.env(), rescue.HookVerb, agentid.ClaudeCode)
	if runs["hook"].stdout == "" {
		t.Fatal("the hook printed nothing, so its output was not checked")
	}
	// A cache folder that cannot be written: the handover write fails with an error that
	// holds its path.
	if os.Geteuid() != 0 {
		cache := filepath.Join(h.dir, ".cache")
		if runtime.GOOS == "darwin" {
			cache = filepath.Join(h.dir, "Library", "Caches")
		}
		if err := os.MkdirAll(cache, 0o700); err != nil {
			t.Fatal(err)
		}
		os.Chmod(cache, 0o500)
		for i := 1; i <= 3; i++ {
			r := h.run(h.env(), "resume", fmt.Sprint(i), "--to", "claude-code")
			if r.code == 1 && strings.Contains(r.stderr, "nothing was started") {
				runs["cache unwritable"] = r
			}
		}
		os.Chmod(cache, 0o700)
		if _, ok := runs["cache unwritable"]; !ok {
			t.Fatal("no resume failed on the cache folder, so its error was not checked")
		}
	}
	if os.Geteuid() != 0 {
		for _, d := range []string{".claude", ".codex"} {
			p := filepath.Join(h.dir, d)
			os.Chmod(p, 0)
			defer os.Chmod(p, 0o700)
		}
		runs["unreadable"] = h.run(h.env())
		runs["unreadable resume"] = h.run(h.env(), "resume", "1")
	}
	refused := false
	for name, r := range runs {
		if strings.HasPrefix(name, "refused") {
			refused = true
		}
		for _, p := range planted {
			if strings.Contains(r.stdout+r.stderr, p) {
				t.Errorf("%s holds the planted %q:\n%s%s", name, p, r.stdout, r.stderr)
			}
		}
	}
	if !refused {
		t.Fatal("no resume was refused, so the gone folder's error was not checked")
	}
}

// TestProof5SaysWhatItWillDoFirst: the files a real run opens, the folders it makes and deletes
// and the programs it starts are all in its --dry-run list. The run is watched from outside:
// a file's access time shows it was opened, and stub programs on PATH record each start.
func TestProof5SaysWhatItWillDoFirst(t *testing.T) {
	proofUnixOnly(t)
	h := settled(t)
	h.stubs("claude", "codex")
	// Files no run may open: an old session outside the window, a file in a config folder that
	// is not a session, and a work folder's own file.
	old := h.codex("019b0000-0000-7000-8000-00000000000a", h.work("old"), 40*24*time.Hour, true)
	stray := filepath.Join(h.dir, ".claude", "settings.json")
	own := filepath.Join(h.dir, "code", plantFolder+"-web", "main.go")
	for _, f := range []string{stray, own} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(h.dir, "Library", "Caches")
	if runtime.GOOS != "darwin" {
		cache = filepath.Join(h.dir, ".cache")
	}
	root := rescue.HandoverRoot(cache)
	stale := filepath.Join(root, "handover-"+time.Now().Add(-10*24*time.Hour).UTC().Format("20060102-150405")+"-0a1b2c3d")
	fresh := filepath.Join(root, "handover-"+time.Now().Add(-time.Hour).UTC().Format("20060102-150405")+"-0a1b2c3d")
	for _, d := range []string{stale, fresh} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	type step struct {
		dry, real []string
		input     string
	}
	for _, s := range []step{
		{dry: []string{"--dry-run"}, real: nil},
		{dry: []string{"list", "--dry-run"}, real: []string{"list", "--titles"}},
		{dry: []string{"resume", "1", "--to", "claude-code", "--dry-run"}, real: []string{"resume", "1", "--to", "claude-code"}, input: "y\n"},
	} {
		dry := h.run(h.env(), s.dry...)
		if dry.code != 0 {
			t.Fatalf("%q: %d %s", s.dry, dry.code, dry.stderr)
		}
		scanDry := h.run(h.env(), "--dry-run").stdout
		// The real run comes more than a second after the dry run, so nothing the dry run
		// prints may depend on the clock reading it saw.
		time.Sleep(clockTick)
		marked := markOld(t, h.dir)
		os.Remove(filepath.Join(h.logs, "git"))
		if s.input != "" {
			h.onTerminal(h.env(), s.input, s.real...)
		} else {
			h.run(h.env(), s.real...)
		}
		opened := openedSince(t, h.dir, marked)
		// Each file opened is a session file in a folder the scan's dry run counts, changed
		// inside the window, or a file the resume dry run names.
		counts := map[string]int{}
		for _, f := range opened {
			if strings.HasPrefix(f, root) {
				continue
			}
			switch {
			case f == old || f == stray || f == own:
				t.Errorf("%q opened %s, which no dry run lists", s.real, f)
			case strings.HasPrefix(f, filepath.Join(h.dir, ".claude")+"/"):
				counts["Claude Code"]++
			case strings.HasPrefix(f, filepath.Join(h.dir, ".codex")+"/"):
				counts["Codex"]++
			default:
				t.Errorf("%q opened %s, outside every folder the dry run counts", s.real, f)
			}
		}
		// The control: a run that opened no file shows this file system keeps no access times,
		// and the proof cannot see opens.
		if len(counts) == 0 {
			skipProof(t, "%q was seen opening no file, so this file system does not keep access times", s.real)
		}
		for agent, n := range counts {
			if !dryCounts(scanDry, agent, n) {
				t.Errorf("%q opened %d %s files, more than the dry run counts:\n%s", s.real, n, agent, scanDry)
			}
		}
		if s.input == "" {
			if h.gitRan() != nil || h.stubRan("claude") != nil || h.stubRan("codex") != nil {
				t.Errorf("%q started a program its dry run does not list", s.real)
			}
			continue
		}
		// Every git command and the agent's command are lines of the dry run.
		lines := map[string]bool{}
		for _, l := range strings.Split(dry.stdout, "\n") {
			lines[strings.TrimSpace(l)] = true
		}
		for _, g := range h.gitRan() {
			if !lines["git "+strings.Join(g, " ")] {
				t.Errorf("git ran %q, which the dry run does not list:\n%s", g, dry.stdout)
			}
		}
		got := h.stubRan("claude")
		if len(got) < 3 {
			t.Fatalf("the agent did not run: %q", got)
		}
		args := placeholder(got[2:])
		line := rescue.ShellLine(got[1], append([]string{"claude"}, args...), nil, h.dir)
		if !lines[line] {
			t.Errorf("the agent ran\n  %s\nwhich the dry run does not list:\n%s", line, dry.stdout)
		}
		// The old handover the dry run names is gone, the newer one stays, and the new folder
		// has the name the dry run gives with its random part.
		if !strings.Contains(dry.stdout, "~"+strings.TrimPrefix(stale, h.dir)) {
			t.Errorf("the dry run does not name the old handover:\n%s", dry.stdout)
		}
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Error("the old handover the dry run names was not deleted")
		}
		if _, err := os.Stat(fresh); err != nil {
			t.Error("a handover the dry run does not name was deleted")
		}
	}
}

// dryCounts reports whether the scan's dry run counts at least n session files for agent.
func dryCounts(dry, agent string, n int) bool {
	for _, l := range strings.Split(dry, "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), agent))
		if strings.HasPrefix(strings.TrimSpace(l), agent+" ") && len(f) >= 3 && f[1] == "session" {
			var listed int
			fmt.Sscan(f[0], &listed)
			return listed >= n
		}
	}
	return false
}

// clockTick is longer than the second a handover folder's name is stamped to.
const clockTick = 1100 * time.Millisecond

// handoverRandom finds a new handover folder's name, whose time and random part the dry run
// shows as placeholders.
var handoverRandom = regexp.MustCompile(`handover-\d{8}-\d{6}-[0-9a-f]+`)

// uuidAnywhere finds a new session's random id.
var uuidAnywhere = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)

// placeholder writes the random part of a handover folder's name as the dry run does.
func placeholder(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		a = handoverRandom.ReplaceAllString(a, "handover-YYYYMMDD-HHMMSS-XXXXXXXX")
		out[i] = uuidAnywhere.ReplaceAllString(a, "XXXXXXXX-XXXX-4XXX-XXXX-XXXXXXXXXXXX")
	}
	return out
}

// markOld sets every file's access time under root to long ago and returns that time.
func markOld(t *testing.T, root string) time.Time {
	t.Helper()
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			os.Chtimes(p, old, fi.ModTime())
		}
		return nil
	})
	return old
}

// openedSince lists the files under root read after their access time was set to marked.
func openedSince(t *testing.T, root string, marked time.Time) []string {
	t.Helper()
	var out []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() && accessTime(fi).After(marked.Add(time.Hour)) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// TestNetworkPackageCoversEveryNetworkPackage: the rule proof 1 applies names net, the packages
// under it, crypto/tls and golang.org/x/net, and no package that merely starts with "net".
func TestNetworkPackageCoversEveryNetworkPackage(t *testing.T) {
	for _, p := range []string{"net", "net/http", "net/url", "net/netip", "net/http/httptrace", "crypto/tls", "golang.org/x/net", "golang.org/x/net/http2"} {
		if !networkPackage(p) {
			t.Errorf("%s is not counted as a network package", p)
		}
	}
	for _, p := range []string{"netscape", "crypto/sha256", "golang.org/x/sys/unix", "golang.org/x/network"} {
		if networkPackage(p) {
			t.Errorf("%s is counted as a network package", p)
		}
	}
}
