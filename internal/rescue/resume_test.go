package rescue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/gitread"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// stubExec stands in for the runner. It never starts a program.
type stubExec struct {
	installed map[string]bool
	// git answers a git read by its subcommand; a missing answer is a failure.
	git      map[string][]byte
	gitCalls [][]string
	gitEnv   [][]string
	// limits are how long each git read was given.
	limits   []time.Duration
	attached [][]string
	attEnv   []string
	exit     int
}

func (s *stubExec) Output(ctx context.Context, _ string, argv, env []string) ([]byte, error) {
	s.gitCalls = append(s.gitCalls, argv)
	s.gitEnv = append(s.gitEnv, env)
	if dl, ok := ctx.Deadline(); ok {
		s.limits = append(s.limits, time.Until(dl))
	} else {
		s.limits = append(s.limits, 0)
	}
	for _, a := range argv {
		if out, ok := s.git[a]; ok {
			return out, nil
		}
	}
	return nil, errors.New("stub: not a repository")
}

func (s *stubExec) Attach(_ string, argv, env []string) (int, error) {
	s.attached = append(s.attached, argv)
	s.attEnv = env
	return s.exit, nil
}

func (s *stubExec) LookPath(name string) (string, error) {
	if s.installed[name] {
		return "/stub/" + name, nil
	}
	return "", errors.New("stub: not found")
}

// binaries are the programs of the agents the command covers, from their rows.
func allInstalled() map[string]bool {
	m := map[string]bool{gitBinary: true}
	for _, r := range sessionlog.AgentRows() {
		if r.Binary != "" {
			m[r.Binary] = true
		}
	}
	return m
}

func noEnv(string) (string, bool) { return "", false }

const fixedID = "00000000-0000-4000-8000-000000000001"

// corpusList is the corpus's list as the person sees it, with the corpus's home.
func corpusList(t *testing.T) (string, []Source, Report, []ListRow) {
	t.Helper()
	home := corpusHome(t)
	src := corpusSources(t, home)
	rep := Scan(src, corpusOptions(t))
	rows := ListRows(rep, func(d string) bool { return d != "/work/beta" })
	return home, src, rep, rows
}

func rowFor(t *testing.T, rows []ListRow, agent string) ListRow {
	t.Helper()
	for _, r := range ShownRows(rows, false, Render{}) {
		if r.Agent == agent && r.CanContinue() {
			return r
		}
	}
	t.Fatalf("no row for %s", agent)
	return ListRow{}
}

func TestPickByNumberOrKeyAndItsRefusals(t *testing.T) {
	_, _, _, rows := corpusList(t)
	shown := ShownRows(rows, false, Render{})
	for i, r := range shown {
		got, err := Pick(rows, strings.TrimSpace(string(rune('1'+i))), Render{})
		switch {
		case r.FolderGone:
			if !errors.Is(err, ErrFolderGone) {
				t.Errorf("number %d: err = %v, want folder gone", i+1, err)
			}
		case err != nil || got.Key != r.Key:
			t.Errorf("number %d: got %q %v, want %q", i+1, got.Key, err, r.Key)
		}
		if !r.FolderGone {
			if got, err := Pick(rows, strings.ToUpper(r.Key), Render{}); err != nil || got.Key != r.Key {
				t.Errorf("key %s: got %q %v", r.Key, got.Key, err)
			}
		}
	}
	var picked ListRow
	for _, r := range ShownRows(rows, true, Render{}) {
		if r.PickedUp {
			picked = r
		}
	}
	if picked.Key == "" {
		t.Fatal("the corpus has no picked-up session")
	}
	// A session picked up again later is named by its key, which list --all shows. Numbers
	// follow the default list, so no number names it.
	if got, err := Pick(rows, picked.Key, Render{}); err != nil || got.Key != picked.Key {
		t.Errorf("picked-up key: got %q, %v", got.Key, err)
	}
	for i := range ShownRows(rows, false, Render{}) {
		if got, _ := Pick(rows, fmt.Sprint(i+1), Render{}); got.Key == picked.Key {
			t.Errorf("number %d names the picked-up session", i+1)
		}
	}
	for _, sel := range []string{"0", "99", "zzzzzz", "", "-1"} {
		if _, err := Pick(rows, sel, Render{}); !errors.Is(err, ErrNoSuchSession) {
			t.Errorf("%q: err = %v, want no such session", sel, err)
		}
	}
}

// TestPickNumbersMatchTheList: the number Pick takes is the number the list prints.
func TestPickNumbersMatchTheList(t *testing.T) {
	_, _, rep, rows := corpusList(t)
	list := string(RenderList(rows, rep, false, Render{}))
	for i, r := range ShownRows(rows, false, Render{}) {
		want := regexp.MustCompile(`(?m)^\s+` + regexp.QuoteMeta(string(rune('1'+i))) + `\s+` + r.Key + `\s`)
		if !want.MatchString(list) {
			t.Errorf("row %d is not %s on the list:\n%s", i+1, r.Key, list)
		}
	}
}

func TestTargetsComeFromTheRows(t *testing.T) {
	x := &stubExec{installed: map[string]bool{}}
	for _, r := range sessionlog.AgentRows() {
		if r.ID == agentid.ClaudeCode || r.ID == agentid.Codex {
			x.installed[r.Binary] = true
		}
	}
	var got []string
	installed := map[string]bool{}
	for _, tg := range Targets(Render{}, x) {
		got = append(got, tg.Agent)
		installed[tg.Agent] = tg.Installed
	}
	want := []string{agentid.ClaudeCode, agentid.Codex, agentid.Hermes, agentid.OpenCode}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v", got, want)
	}
	if !installed[agentid.ClaudeCode] || !installed[agentid.Codex] || installed[agentid.OpenCode] || installed[agentid.Hermes] {
		t.Fatalf("installed = %v", installed)
	}
	// An agent joins by its declared facts alone: one covered and with a launch line is a
	// target, and the same agent no longer covered is not.
	rows := sessionlog.AgentRows()
	for i := range rows {
		if rows[i].ID == agentid.Hermes {
			rows[i].Rescue = false
		}
	}
	for _, tg := range Targets(Render{Agents: rows}, x) {
		if tg.Agent == agentid.Hermes {
			t.Fatal("an agent the command does not cover is a target")
		}
	}
}

func TestSameAgentResumesItsOwnSession(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	row := rowFor(t, rows, agentid.Codex)
	root := filepath.Join(t.TempDir(), "cache", CommandName, handoverFolder)
	x := &stubExec{installed: allInstalled()}
	p, err := PrepareResume(ResumeInput{Row: row, Report: rep, Sources: src, Now: row.Stopped.Add(time.Minute),
		HandoverRoot: root, Lookup: noEnv, Exec: x})
	if err != nil {
		t.Fatal(err)
	}
	launch, _ := sessionlog.LaunchFor(agentid.Codex)
	want, _ := launch.Resume(row.SessionRef, "")
	if !p.Same || !reflect.DeepEqual(p.Argv, want) || p.HandoverDir != "" || len(p.Env) != 0 || p.TypedLine != "" {
		t.Fatalf("plan = %+v, want %v and no handover", p, want)
	}
	if len(x.gitCalls) != 0 {
		t.Fatal("the same agent read the folder's change")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("the same agent wrote a handover folder")
	}
}

func TestSameAgentSaysWhenTheLimitStillHolds(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	row := rowFor(t, rows, agentid.ClaudeCode)
	reset := row.Stopped.Add(3 * time.Hour)
	row.Reset = &reset
	x := &stubExec{installed: allInstalled()}
	in := ResumeInput{Row: row, Report: rep, Sources: src, HandoverRoot: t.TempDir(), Lookup: noEnv, Exec: x}
	in.Now = reset.Add(-time.Hour)
	p, err := PrepareResume(in)
	if err != nil || p.HeldUntil == nil || !p.HeldUntil.Equal(reset) {
		t.Fatalf("held = %v, %v", p.HeldUntil, err)
	}
	if !strings.Contains(flat(RenderConfirm(p, Render{})), "may still work") {
		t.Fatal("the screen does not say another model may still work")
	}
	in.Now = reset.Add(time.Hour)
	if p, _ := PrepareResume(in); p.HeldUntil != nil {
		t.Fatal("a passed reset is said to hold")
	}
}

func TestASessionIDShapedAsAFlagOrHoldingAShellCharacterIsRefused(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	for _, agent := range []string{agentid.ClaudeCode, agentid.Codex} {
		row := rowFor(t, rows, agent)
		for _, ref := range []string{"-x", "--dangerously-skip-permissions", "a;b", "$(id)", "a b", "a\nb"} {
			row.SessionRef = ref
			_, err := PrepareResume(ResumeInput{Row: row, Report: rep, Sources: src, HandoverRoot: t.TempDir(),
				Lookup: noEnv, Exec: &stubExec{installed: allInstalled()}})
			if !errors.Is(err, ErrBadSessionRef) {
				t.Errorf("%s %q: err = %v, want refused", agent, ref, err)
			}
		}
	}
}

func TestRefusals(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	row := rowFor(t, rows, agentid.Codex)
	in := ResumeInput{Report: rep, Sources: src, HandoverRoot: t.TempDir(), Lookup: noEnv}
	cases := []struct {
		name string
		edit func(*ResumeInput)
		want error
	}{
		{"folder gone", func(i *ResumeInput) { i.Row.FolderGone = true }, ErrFolderGone},
		{"folder not known", func(i *ResumeInput) { i.Row.WorkDir = "" }, ErrFolderGone},
		{"folder with a terminal code", func(i *ResumeInput) { i.Row.WorkDir = "/work/a\x1b[2Jb" }, ErrUnsafeFolder},
		{"not a target", func(i *ResumeInput) { i.To = agentid.Gemini }, ErrNotTarget},
		{"not installed", func(i *ResumeInput) {
			i.To = agentid.OpenCode
			i.Exec = &stubExec{installed: map[string]bool{gitBinary: true}}
		}, ErrNotInstalled},
		{"no session id", func(i *ResumeInput) { i.Row.SessionRef = "" }, ErrNoSessionRef},
	}
	for _, c := range cases {
		i := in
		i.Row = row
		i.Exec = &stubExec{installed: allInstalled()}
		c.edit(&i)
		if _, err := PrepareResume(i); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

// otherAgent prepares a Codex session for Claude Code on the corpus.
func otherAgent(t *testing.T, x *stubExec, edit func(*ResumeInput)) (ResumePlan, ResumeInput) {
	t.Helper()
	home, src, rep, rows := corpusList(t)
	in := ResumeInput{Row: rowFor(t, rows, agentid.Codex), Report: rep, Sources: src, To: agentid.ClaudeCode,
		Now: corpusOptions(t).Now, HandoverRoot: HandoverRoot(filepath.Join(home, ".cache")), Home: home,
		Lookup: noEnv, Exec: x, NewID: func() string { return fixedID }}
	if edit != nil {
		edit(&in)
	}
	p, err := PrepareResume(in)
	if err != nil {
		t.Fatal(err)
	}
	return p, in
}

func gitAnswers() map[string][]byte {
	return map[string][]byte{
		"config": []byte("core.bare\x00filter.lfs.clean\x00filter.lfs.process\x00filter.lfs.required\x00"),
		"status": []byte(" M src/app.go\x00?? notes.md\x00R  new.go\x00old.go\x00"),
		"diff":   []byte(" src/app.go | 4 ++--\n 1 file changed, 2 insertions(+), 2 deletions(-)\n"),
	}
}

func TestOtherAgentGetsAHandoverAndItsOwnStartLine(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers()}
	p, in := otherAgent(t, x, nil)
	launch, _ := sessionlog.LaunchFor(agentid.ClaudeCode)
	want, _ := launch.Start(fixedID, "", p.HandoverDir)
	if p.Same || !reflect.DeepEqual(p.Argv, want) {
		t.Fatalf("argv = %q, want %q", p.Argv, want)
	}
	if filepath.Dir(p.HandoverDir) != in.HandoverRoot || !handoverName.MatchString(filepath.Base(p.HandoverDir)) {
		t.Fatalf("handover folder %s is not under %s with the command's name", p.HandoverDir, in.HandoverRoot)
	}
	for _, d := range []string{filepath.Dir(in.HandoverRoot), in.HandoverRoot, p.HandoverDir} {
		fi, err := os.Stat(d)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v, %v, want 0700", d, fi.Mode(), err)
		}
	}
	for _, name := range []string{sessionlog.HandoverFileName, sessionlog.ConversationFullFileName} {
		if _, err := os.Stat(filepath.Join(p.HandoverDir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, f := range []string{"src/app.go", "notes.md", "new.go"} {
		if !strings.Contains(p.Handover, f) {
			t.Errorf("the handover does not name %s", f)
		}
	}
	if got := statusPaths(gitAnswers()["status"]); !reflect.DeepEqual(got, []string{"src/app.go", "notes.md", "new.go"}) {
		t.Errorf("status paths = %q: a rename's old path is not a change", got)
	}
	if !strings.Contains(p.Handover, "2 insertions") {
		t.Error("the handover has no diff summary")
	}
}

// TestTheChangeIsReadUnderTheEngineGuard: both reads carry the guard's -c overrides, no
// optional locks, no external diff and no text converter, and run with the engine's small
// environment, not the person's.
func TestTheChangeIsReadUnderTheEngineGuard(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers()}
	lookup := func(k string) (string, bool) {
		if k == "GIT_EXTERNAL_DIFF" || k == "SECRET_TOKEN" {
			return "planted", true
		}
		return os.LookupEnv(k)
	}
	otherAgent(t, x, func(i *ResumeInput) { i.Lookup = lookup })
	if len(x.gitCalls) != 3 {
		t.Fatalf("git calls = %q", x.gitCalls)
	}
	for _, c := range x.gitCalls[1:] {
		line := strings.Join(c, " ")
		for _, k := range []string{"clean", "smudge", "process"} {
			if !strings.Contains(line, "-c filter.lfs."+k+"= ") {
				t.Errorf("%s does not empty filter.lfs.%s", line, k)
			}
		}
		if !strings.Contains(line, "-c filter.lfs.required=false") || !strings.Contains(line, noSubmodules) {
			t.Errorf("%s leaves a filter required or enters submodules", line)
		}
	}
	prefix := append(append([]string{gitBinary}, gitread.ConfigArgs()...), gitread.NoOptionalLocks)
	for i, c := range x.gitCalls {
		if !reflect.DeepEqual(c[:len(prefix)], prefix) {
			t.Errorf("call %d = %q, want it to start %q", i, c, prefix)
		}
		if !reflect.DeepEqual(x.gitEnv[i], append(gitread.Env(lookup), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none")) {
			t.Errorf("call %d env = %q", i, x.gitEnv[i])
		}
		for _, kv := range x.gitEnv[i] {
			if strings.Contains(kv, "planted") {
				t.Errorf("call %d passed %s", i, kv)
			}
		}
	}
	for i, l := range x.limits {
		if l <= 0 || l > GitTimeout {
			t.Errorf("call %d had %v, want at most %v", i, l, GitTimeout)
		}
	}
	diff := strings.Join(x.gitCalls[2], " ")
	if !strings.Contains(diff, gitread.NoExtDiff) || !strings.Contains(diff, gitread.NoTextconv) {
		t.Errorf("the diff read is %s", diff)
	}
}

func TestAFailedReadSaysTheChangeIsNotKnown(t *testing.T) {
	for name, x := range map[string]*stubExec{
		"no repository": {installed: allInstalled()},
		"no commit":     {installed: allInstalled(), git: map[string][]byte{"config": nil, "status": nil}},
		"a filter that cannot be turned off": {installed: allInstalled(), git: map[string][]byte{
			"config": []byte("filter.a=b.clean\x00"), "status": nil, "diff": nil}},
		"no git": {installed: func() map[string]bool {
			m := allInstalled()
			delete(m, gitBinary)
			return m
		}()},
	} {
		p, _ := otherAgent(t, x, nil)
		if p.ChangeUnknown == "" || !strings.Contains(p.Handover, "Files changed: not known") || strings.Contains(p.Handover, "none yet") {
			t.Errorf("%s: unknown %q, handover:\n%s", name, p.ChangeUnknown, p.Handover)
		}
		if !strings.Contains(flat(RenderConfirm(p, Render{})), "could not be read") {
			t.Errorf("%s: the confirm screen does not say so", name)
		}
	}
}

func TestATypedPromptAgentGetsALineToPaste(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers()}
	p, _ := otherAgent(t, x, func(i *ResumeInput) { i.To = agentid.Hermes })
	launch, _ := sessionlog.LaunchFor(agentid.Hermes)
	want, _ := launch.Start("", "", "")
	if !reflect.DeepEqual(p.Argv, want) || !strings.Contains(p.TypedLine, p.HandoverDir) {
		t.Fatalf("argv %q, line %q", p.Argv, p.TypedLine)
	}
	if strings.ContainsAny(p.TypedLine, "\r\n") {
		t.Fatal("the line to paste has a line break")
	}
	if !strings.Contains(flat(RenderConfirm(p, Render{})), "paste this line") {
		t.Fatal("the screen does not say to paste the line")
	}
}

func TestOpenCodeGetsItsVariableUnlessThePersonSetIt(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers()}
	row, _ := sessionlog.AgentRowByID(agentid.OpenCode)
	p, _ := otherAgent(t, x, func(i *ResumeInput) { i.To = agentid.OpenCode })
	if len(p.Env) != 1 || p.Env[row.HandoverEnv] == "" || p.EnvKept != "" {
		t.Fatalf("env = %v, kept %q", p.Env, p.EnvKept)
	}
	own := func(k string) (string, bool) {
		if k == row.HandoverEnv {
			return `{"model":"mine"}`, true
		}
		return "", false
	}
	p, _ = otherAgent(t, x, func(i *ResumeInput) { i.To = agentid.OpenCode; i.Lookup = own })
	if len(p.Env) != 0 || p.EnvKept != row.HandoverEnv {
		t.Fatalf("with the person's own value: env = %v, kept %q", p.Env, p.EnvKept)
	}
	if !strings.Contains(flat(RenderConfirm(p, Render{})), "will ask") {
		t.Fatal("the screen does not say OpenCode will ask")
	}
	got := runEnv([]string{row.HandoverEnv + `={"model":"mine"}`, "A=1"}, map[string]string{row.HandoverEnv: "x", "B": "2"})
	if !reflect.DeepEqual(got, []string{row.HandoverEnv + `={"model":"mine"}`, "A=1", "B=2"}) {
		t.Fatalf("run env = %q", got)
	}
}

func TestTheConfirmScreenSaysWhatGoesWhere(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers()}
	p, in := otherAgent(t, x, nil)
	raw := string(RenderConfirm(p, Render{}))
	s := flat([]byte(raw))
	for _, want := range []string{
		"Continue this session in Claude Code", "From", "Codex", "Folder", "Stopped",
		"read a record of the earlier conversation", "Claude Code's provider",
		"Known secret shapes were removed", "cannot catch every secret",
		"deletes handover files older than 7 days the next time you continue a session in another agent", "~/.cache/" + CommandName + "/" + handoverFolder + "/handover-",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the screen lacks %q:\n%s", want, raw)
		}
	}
	// The command is printed whole on one line, so it pastes as one.
	if !strings.Contains(raw, "\n  "+ShellLine(p.Dir, p.Argv, p.Env, in.Home)+"\n") {
		t.Errorf("the command is not on a line of its own:\n%s", raw)
	}
	if strings.Contains(raw, in.Home) {
		t.Errorf("the screen shows the home path:\n%s", raw)
	}
}

func TestNothingRunsWithoutAYes(t *testing.T) {
	x := &stubExec{installed: allInstalled(), git: gitAnswers(), exit: 7}
	p, _ := otherAgent(t, x, nil)
	for name, a := range map[string]Ask{
		"no terminal":  {In: strings.NewReader("y\n"), Terminal: false},
		"print only":   {In: strings.NewReader("y\n"), Terminal: true, PrintOnly: true},
		"empty answer": {In: strings.NewReader("\n"), Terminal: true},
		"end of input": {In: strings.NewReader(""), Terminal: true},
		"n":            {In: strings.NewReader("n\n"), Terminal: true},
		"other word":   {In: strings.NewReader("sure\n"), Terminal: true},
	} {
		var out strings.Builder
		a.Out = &out
		ran, _, err := Resume(p, x, a, Render{}, nil)
		if err != nil || ran || len(x.attached) != 0 {
			t.Fatalf("%s: ran %v, attached %d, %v", name, ran, len(x.attached), err)
		}
		if !strings.Contains(out.String(), ShellLine(p.Dir, p.Argv, p.Env, p.Home)) {
			t.Errorf("%s: the command is not printed", name)
		}
	}
	var out strings.Builder
	ran, code, err := Resume(p, x, Ask{In: strings.NewReader("Y\n"), Out: &out, Terminal: true}, Render{}, []string{"HOME=/h"})
	if err != nil || !ran || code != 7 || len(x.attached) != 1 || !reflect.DeepEqual(x.attached[0], p.Argv) {
		t.Fatalf("yes: ran %v code %d attached %q %v", ran, code, x.attached, err)
	}
	if !reflect.DeepEqual(x.attEnv, []string{"HOME=/h"}) {
		t.Fatalf("env = %q", x.attEnv)
	}
}

// TestPlantedTextNeverReachesTheScreenOrTheHandoverRaw: a secret, the home path and terminal
// codes in the conversation and in a changed file's name are removed or made harmless.
func TestPlantedTextNeverReachesTheScreenOrTheHandoverRaw(t *testing.T) {
	home := filepath.Join(t.TempDir(), plantHome+"-user")
	work := filepath.Join(home, "code", "app")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	const token = "ghp_0123456789abcdefghijklmnopqrstuvwx"
	const esc = "\x1b]0;owned\x07\x1b[2J"
	xid := "019b0000-0000-7000-8000-000000000002"
	type m = map[string]any
	writeLines(t, filepath.Join(home, ".codex", "sessions", "2031", "01", "15", "rollout-2031-01-15T10-00-00-"+xid+".jsonl"), tm(t, "2031-01-15T10:05:00Z"),
		m{"timestamp": "2031-01-15T10:00:00Z", "type": "session_meta", "payload": m{"id": xid, "cwd": work}},
		m{"timestamp": "2031-01-15T10:01:00Z", "type": "event_msg", "payload": m{"type": "item_completed",
			"item": m{"type": "UserMessage", "content": []m{{"type": "text", "text": "use " + token + " and read " + home + "/notes" + esc}}}}},
		m{"timestamp": "2031-01-15T10:02:00Z", "type": "event_msg", "payload": m{"type": "item_completed",
			"item": m{"type": "AgentMessage", "content": []m{{"type": "text", "text": "Saved to " + home + "/out" + esc}}}}},
		m{"timestamp": "2031-01-15T10:05:00Z", "type": "event_msg", "payload": m{"type": "error",
			"message": "You've hit your usage limit. Try again in 3 hours."}},
	)
	readers := map[string]sessionlog.FileReader{}
	for _, r := range sessionlog.FileReaders() {
		readers[r.Agent] = r
	}
	src := []Source{{Reader: readers[agentid.Codex], ConfigDir: filepath.Join(home, ".codex")}}
	opt := corpusOptions(t)
	rep := Scan(src, opt)
	rows := ListRows(rep, func(string) bool { return true })
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	x := &stubExec{installed: allInstalled(), git: map[string][]byte{
		"status": []byte(" M bad" + esc + "name.go\x00"),
		"diff":   []byte(" bad name.go | 1 +\n"),
	}}
	p, err := PrepareResume(ResumeInput{Row: rows[0], Report: rep, Sources: src, To: agentid.ClaudeCode, Now: opt.Now,
		HandoverRoot: HandoverRoot(filepath.Join(home, ".cache")), Home: home, Lookup: noEnv, Exec: x,
		NewID: func() string { return fixedID }})
	if err != nil {
		t.Fatal(err)
	}
	full, err := os.ReadFile(filepath.Join(p.HandoverDir, sessionlog.ConversationFullFileName))
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"screen":   string(RenderConfirm(p, Render{})),
		"handover": p.Handover,
		"record":   string(full),
	} {
		if strings.Contains(text, token) {
			t.Errorf("%s holds the token", name)
		}
		if strings.Contains(text, plantHome) {
			t.Errorf("%s holds the home path:\n%s", name, text)
		}
		if strings.ContainsAny(text, "\x1b\x07") {
			t.Errorf("%s holds a terminal code: %q", name, text)
		}
	}
	if !strings.Contains(p.Handover, "~/out") {
		t.Errorf("the handover does not write the home as ~:\n%s", p.Handover)
	}
}

func TestCleanupDeletesOnlyItsOwnOldFolders(t *testing.T) {
	now := tm(t, "2031-01-20T12:00:00Z")
	root := filepath.Join(t.TempDir(), "handovers")
	outside := filepath.Join(t.TempDir(), "keep")
	mk := func(p string) {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "f"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	name := func(at time.Time, tail string) string {
		return handoverPrefix + at.UTC().Format(handoverStamp) + "-" + tail
	}
	old := name(now.Add(-HandoverKeep-time.Hour), "0a1b2c3d")
	newer := name(now.Add(-HandoverKeep+time.Hour), "0a1b2c3d")
	stranger := []string{name(now.Add(-30*24*time.Hour), "nothex!!"), "handover-old", "notes", name(now.Add(-30*24*time.Hour), "0a1b2c3d") + ".bak"}
	link := name(now.Add(-30*24*time.Hour), "11111111")
	mk(filepath.Join(root, old))
	mk(filepath.Join(root, newer))
	for _, s := range stranger {
		mk(filepath.Join(root, s))
	}
	mk(outside)
	if err := os.Symlink(outside, filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	n, err := CleanHandovers(root, now)
	if err != nil || n != 1 {
		t.Fatalf("removed %d, %v; want 1", n, err)
	}
	if _, err := os.Lstat(filepath.Join(root, old)); !os.IsNotExist(err) {
		t.Error("the old folder is still there")
	}
	for _, keep := range append([]string{newer, link}, stranger...) {
		if _, err := os.Lstat(filepath.Join(root, keep)); err != nil {
			t.Errorf("%s was removed", keep)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); err != nil {
		t.Error("the link's target was touched")
	}
	// A root that is a link is refused, and its target left alone.
	linkRoot := filepath.Join(t.TempDir(), "handovers")
	if err := os.Symlink(root, linkRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanHandovers(linkRoot, now.Add(365*24*time.Hour)); !errors.Is(err, ErrUnsafeHandover) {
		t.Fatalf("a linked root: err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, newer)); err != nil {
		t.Fatal("a linked root's folders were removed")
	}
}

func TestShellWordQuoting(t *testing.T) {
	home := "/Users/pat"
	cases := map[string]string{
		"plain":                  "plain",
		"":                       "''",
		"a b":                    "'a b'",
		"it's":                   `'it'\''s'`,
		"$(id)":                  "'$(id)'",
		"=cmd":                   "'=cmd'",
		"~root":                  "'~root'",
		"/Users/pat":             `"$HOME"`,
		"/Users/pat/code/a b":    `"$HOME"'/code/a b'`,
		"/Users/patrick/code":    "/Users/patrick/code",
		"--add-dir=/Users/pat/x": `--add-dir="$HOME"/x`,
	}
	for in, want := range cases {
		if got := shellWord(in, home); got != want {
			t.Errorf("shellWord(%q) = %s, want %s", in, got, want)
		}
	}
}

// flat is a screen with its wrapping undone, for finding a sentence in it.
func flat(b []byte) string { return strings.Join(strings.Fields(string(b)), " ") }

// TestALinkedCacheFolderIsRefused: the handover is never written through a link.
func TestALinkedCacheFolderIsRefused(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	base := t.TempDir()
	elsewhere := filepath.Join(base, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(base, "cache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(cache, CommandName)); err != nil {
		t.Fatal(err)
	}
	_, err := PrepareResume(ResumeInput{Row: rowFor(t, rows, agentid.Codex), Report: rep, Sources: src, To: agentid.ClaudeCode,
		HandoverRoot: HandoverRoot(cache), Lookup: noEnv, Exec: &stubExec{installed: allInstalled(), git: gitAnswers()}})
	if !errors.Is(err, ErrUnsafeHandover) {
		t.Fatalf("err = %v", err)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Fatalf("wrote through the link: %v", left)
	}
}

// TestTheCommandIsNeverMadeASCII: a terminal that shows only ASCII still gets the exact
// command, since a changed byte would change what a paste runs.
func TestTheCommandIsNeverMadeASCII(t *testing.T) {
	p := ResumePlan{Same: true, FromName: "Codex", ToName: "Codex", Dir: "/work/café", Argv: []string{"codex", "resume", "x"}}
	got := string(RenderConfirm(p, Render{ASCII: true}))
	if !strings.Contains(got, "\n  "+ShellLine(p.Dir, p.Argv, nil, "")+"\n") {
		t.Fatalf("the command changed:\n%s", got)
	}
}

var handoverSuffix = regexp.MustCompile(`(handover-[0-9]{8}-[0-9]{6}-)[0-9a-f]{8}`)

// TestConfirmScreensOnTheCorpus: the confirm screen for the same agent and for another agent,
// on the made-up corpus. The handover folder's random part is fixed for the golden.
func TestConfirmScreensOnTheCorpus(t *testing.T) {
	o := kolkata(t)
	_, src, rep, rows := corpusList(t)
	same, err := PrepareResume(ResumeInput{Row: rowFor(t, rows, agentid.Codex), Report: rep, Sources: src,
		Now: corpusOptions(t).Now, HandoverRoot: t.TempDir(), Lookup: noEnv, Exec: &stubExec{installed: allInstalled()}, Render: o})
	if err != nil {
		t.Fatal(err)
	}
	goldenEndingBlank(t, "resume-same", RenderConfirm(same, o))
	other, _ := otherAgent(t, &stubExec{installed: allInstalled(), git: gitAnswers()}, func(i *ResumeInput) { i.Render = o })
	goldenEndingBlank(t, "resume-other", handoverSuffix.ReplaceAll(RenderConfirm(other, o), []byte("${1}0a1b2c3d")))
	typed, in := otherAgent(t, &stubExec{installed: allInstalled(), git: gitAnswers()}, func(i *ResumeInput) { i.Render = o; i.To = agentid.Hermes })
	screen := bytes.ReplaceAll(RenderConfirm(typed, o), []byte(in.Home), []byte("/home/pat"))
	goldenEndingBlank(t, "resume-typed", handoverSuffix.ReplaceAll(screen, []byte("${1}0a1b2c3d")))
}

// TestAFilterThatCannotBeTurnedOffStopsTheRead: no status or diff runs.
func TestAFilterThatCannotBeTurnedOffStopsTheRead(t *testing.T) {
	for _, bad := range []string{"filter..clean", "FILTER..process", "filter.a=b.clean", "filter.a\x1bb.process", "filter.a\nb.smudge"} {
		x := &stubExec{installed: allInstalled(), git: map[string][]byte{"config": []byte(bad + "\x00"), "status": nil, "diff": nil}}
		if d := ReadChange(x, "/work", noEnv); d.Unknown != reasonFilter || len(x.gitCalls) != 1 {
			t.Errorf("%q: %+v after %d calls", bad, d, len(x.gitCalls))
		}
	}
}

// TestAPartialCloneIsNotRead: a repository that may fetch a missing object runs no status or
// diff, and the handover says the change is not known.
func TestAPartialCloneIsNotRead(t *testing.T) {
	for _, key := range []string{"extensions.partialclone", "extensions.partialClone", "remote.origin.promisor", "remote.origin.partialclonefilter"} {
		x := &stubExec{installed: allInstalled(), git: map[string][]byte{"config": []byte("core.bare\x00" + key + "\x00"), "status": nil, "diff": nil}}
		if d := ReadChange(x, "/work", noEnv); d.Unknown != reasonPromisor || len(x.gitCalls) != 1 {
			t.Errorf("%s: %+v after %d calls", key, d, len(x.gitCalls))
		}
	}
}

// TestNotInstalledNamesTheAgent: an agent that is not installed is named, from its row, in the
// sentence the command prints.
func TestNotInstalledNamesTheAgent(t *testing.T) {
	_, src, rep, rows := corpusList(t)
	_, err := PrepareResume(ResumeInput{Row: rowFor(t, rows, agentid.Codex), Report: rep, Sources: src, HandoverRoot: t.TempDir(),
		Lookup: noEnv, To: agentid.OpenCode, Exec: &stubExec{installed: map[string]bool{gitBinary: true}}})
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v, want not installed", err)
	}
	if got, want := ErrorText(err), "OpenCode is not installed on this machine."; got != want {
		t.Fatalf("ErrorText = %q, want %q", got, want)
	}
}

// TestABlankVariableGivesWayOnTheScreenAndInTheRun: a handover variable set to an empty or blank
// value counts as unset in both places, so the screen shows it in the line to paste and the
// run passes that same value, not the blank one.
func TestABlankVariableGivesWayOnTheScreenAndInTheRun(t *testing.T) {
	row, _ := sessionlog.AgentRowByID(agentid.OpenCode)
	for _, blank := range []string{"", "  "} {
		x := &stubExec{installed: allInstalled(), git: gitAnswers()}
		lookup := func(k string) (string, bool) {
			if k == row.HandoverEnv {
				return blank, true
			}
			return "", false
		}
		p, _ := otherAgent(t, x, func(i *ResumeInput) { i.To = agentid.OpenCode; i.Lookup = lookup })
		want, ok := p.Env[row.HandoverEnv]
		if !ok || p.EnvKept != "" {
			t.Fatalf("%q: the screen keeps the blank value: env %v, kept %q", blank, p.Env, p.EnvKept)
		}
		got := runEnv([]string{row.HandoverEnv + "=" + blank, "A=1"}, p.Env)
		if !reflect.DeepEqual(got, []string{"A=1", row.HandoverEnv + "=" + want}) {
			t.Fatalf("%q: run env = %q", blank, got)
		}
	}
}
