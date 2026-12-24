package rescue

import (
	"bytes"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

var update = flag.Bool("update", false, "rewrite the golden reports under testdata/golden")

// The corpus under testdata/corpus is made up: no line, path, folder name or id comes from a
// real log. Its files are copied to a temporary home and each file's change time is set to the
// latest time in it, as the agent that wrote it would have left it.

var corpusTimeRe = regexp.MustCompile(`"timestamp"\s*:\s*"([^"]+)"`)

func corpusHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	src := filepath.Join("testdata", "corpus")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(home, rel)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return err
		}
		var last time.Time
		for _, m := range corpusTimeRe.FindAllSubmatch(b, -1) {
			if at := sessionlog.ParseLogTime(string(m[1])); at.After(last) {
				last = at
			}
		}
		if !last.IsZero() {
			return os.Chtimes(dst, last, last)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// corpusSources are the corpus's sources: Claude Code in two config folders, Codex and Gemini
// CLI.
func corpusSources(t *testing.T, home string) []Source {
	t.Helper()
	readers := map[string]sessionlog.FileReader{}
	for _, r := range sessionlog.FileReaders() {
		readers[r.Agent] = r
	}
	return []Source{
		{Reader: readers[agentid.ClaudeCode], ConfigDir: filepath.Join(home, ".claude")},
		{Reader: readers[agentid.ClaudeCode], ConfigDir: filepath.Join(home, ".claude-work")},
		{Reader: readers[agentid.Codex], ConfigDir: filepath.Join(home, ".codex")},
		{Reader: readers[agentid.Gemini], ConfigDir: filepath.Join(home, ".gemini")},
	}
}

func corpusOptions(t *testing.T) Options {
	return Options{Days: 30, Now: tm(t, "2031-01-20T12:00:00Z"), Location: zone(t, "Asia/Kolkata")}
}

// goldenSource is one source's report with its private facts made relative to the corpus.
type goldenSource struct {
	ConfigDir      string           `json:"config_dir"`
	Report         AgentReport      `json:"report"`
	CutOffSessions []goldenCutOffAt `json:"cut_off_sessions"`
}

type goldenCutOffAt struct {
	File       string `json:"file"`
	SessionRef string `json:"session_ref"`
	WorkDir    string `json:"work_dir"`
}

func goldenOf(t *testing.T, home string, rep Report) map[string][]goldenSource {
	t.Helper()
	rel := func(p string) string {
		r, err := filepath.Rel(home, p)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(r)
	}
	out := map[string][]goldenSource{}
	for _, a := range rep.Agents {
		g := goldenSource{ConfigDir: rel(a.ConfigDir), Report: a, CutOffSessions: []goldenCutOffAt{}}
		for _, c := range a.CutOffSessions {
			g.CutOffSessions = append(g.CutOffSessions, goldenCutOffAt{File: rel(c.File), SessionRef: c.SessionRef, WorkDir: c.WorkDir})
		}
		out[a.Agent] = append(out[a.Agent], g)
	}
	return out
}

// TestGoldenReportPerAgent compares the scan of the corpus with the golden report of each
// agent. A change to a golden file is made only with -update and read in the diff.
func TestGoldenReportPerAgent(t *testing.T) {
	home := corpusHome(t)
	rep := Scan(corpusSources(t, home), corpusOptions(t))
	if rep.Zone != "Asia/Kolkata" || rep.Days != 30 {
		t.Fatalf("report header = %+v", rep)
	}
	for agent, sources := range goldenOf(t, home, rep) {
		got, err := json.MarshalIndent(sources, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		path := filepath.Join("testdata", "golden", agent+".json")
		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v (run with -update to write it)", agent, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the report differs from %s:\n%s", agent, path, got)
		}
	}
}

// TestTwoPassScanEqualsAFullParse: the scan that parses only marked files and the files the
// second pass reaches gives the report a parse of every file gives, apart from how many files
// each pass parsed. That holds for every count a screen shows. OddLines and Untimed are
// counted only in parsed files, so they could be lower in a scan; the corpus holds no odd
// line or untimed entry in a file the scan leaves unparsed, so they are compared too.
func TestTwoPassScanEqualsAFullParse(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)
	scan := Scan(src, corpusOptions(t))
	full := FullParse(src, corpusOptions(t))
	strip := func(r Report) Report {
		for i := range r.Agents {
			r.Agents[i].Files.FirstPass, r.Agents[i].Files.SecondPass = 0, 0
		}
		return r
	}
	scanFiles := scan.Agents[0].Files
	if !reflect.DeepEqual(strip(scan), strip(full)) {
		a, _ := json.MarshalIndent(strip(scan), "", " ")
		b, _ := json.MarshalIndent(strip(full), "", " ")
		t.Fatalf("two-pass scan differs from a full parse:\nscan %s\nfull %s", a, b)
	}
	if scanFiles.SecondPass == 0 || scanFiles.FirstPass+scanFiles.SecondPass >= scanFiles.Listed {
		t.Fatalf("the corpus must exercise both passes and leave a file unread: %+v", scanFiles)
	}
}

// TestScanNamesTheResumedSessionOnce: the resumed session gives one limit line and one cut-off,
// picked up in its newer file.
func TestScanNamesTheResumedSessionOnce(t *testing.T) {
	home := corpusHome(t)
	rep := Scan(corpusSources(t, home), corpusOptions(t))
	at := tm(t, "2031-01-14T08:05:00Z")
	var found []CutOffSession
	lines := 0
	for _, l := range rep.Agents[0].Limits {
		if l.Start.Equal(at) {
			lines += l.Lines
		}
	}
	for _, c := range rep.Agents[0].CutOffSessions {
		if c.At.Equal(at) {
			found = append(found, c)
		}
	}
	if lines != 1 || len(found) != 1 || !found[0].PickedUp || !strings.HasSuffix(found[0].File, "000000000006.jsonl") {
		t.Fatalf("resumed session: %d lines, cut-offs %+v", lines, found)
	}
	if found[0].WorkDir != "/work/alpha" || found[0].SessionRef != "a1000000-0000-0000-0000-000000000006" {
		t.Fatalf("resumed session facts: %+v", found[0])
	}
}

// TestScanReportsAFolderItCannotRead: a missing config folder and one that cannot be resolved
// are reported for that agent, and the others are still counted.
func TestScanReportsAFolderItCannotRead(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)
	src[1].ConfigDir = filepath.Join(home, "absent")
	src[2].ConfigDir, src[2].ConfigErr = "", os.ErrPermission
	rep := Scan(src, corpusOptions(t))
	if rep.Agents[1].Status != StatusConfigMissing || rep.Agents[2].Status != StatusConfigUnreadable {
		t.Fatalf("statuses = %s, %s", rep.Agents[1].Status, rep.Agents[2].Status)
	}
	if rep.Agents[0].Status != StatusCounted || rep.Agents[0].LimitLines == 0 {
		t.Fatalf("the other sources must still be counted: %+v", rep.Agents[0])
	}
}

// TestScanSkipsAFileThatVanishes: a file that is gone by the time it is read is skipped and
// counted, and the run goes on.
func TestScanSkipsAFileThatVanishes(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)
	list := src[0].Reader.List
	src[0].Reader.List = func(dir string, since time.Time) ([]sessionlog.SessionFile, error) {
		files, err := list(dir, since)
		files = append(files, sessionlog.SessionFile{Path: filepath.Join(dir, "projects", "-work-alpha", "gone.jsonl"), ModTime: since.Add(time.Hour)})
		return files, err
	}
	rep := Scan(src, corpusOptions(t))
	if rep.Agents[0].Files.Skipped != 1 || rep.Agents[0].LimitLines == 0 {
		t.Fatalf("files = %+v, lines %d", rep.Agents[0].Files, rep.Agents[0].LimitLines)
	}
}

// TestScanReportsAnAgentWithNoWordingAsNotCounted: a row whose agent declares no limit wording
// is reported as not counted, never as zero limits.
func TestScanReportsAnAgentWithNoWordingAsNotCounted(t *testing.T) {
	home := corpusHome(t)
	src := corpusSources(t, home)[:1]
	src[0].Reader.Agent = "no-such-agent"
	rep := Scan(src, corpusOptions(t))
	if rep.Agents[0].Status != StatusNotCounted || rep.Agents[0].Files.Listed != 0 {
		t.Fatalf("got %+v", rep.Agents[0])
	}
}

// TestParallelScanDoesNotDependOnFinishOrder: files are read on a pool and finish in any order.
// Here every read waits longer the earlier its file sorts, so the files finish in reverse, and
// the report still equals the one-at-a-time parse.
func TestParallelScanDoesNotDependOnFinishOrder(t *testing.T) {
	if readers(2) < 2 {
		t.Skip("one CPU: the pool reads one file at a time")
	}
	home := corpusHome(t)
	src := corpusSources(t, home)
	full := FullParse(src, corpusOptions(t))
	for si := range src {
		list, read := src[si].Reader.List, src[si].Reader.Read
		var order map[string]int
		src[si].Reader.List = func(dir string, since time.Time) ([]sessionlog.SessionFile, error) {
			files, err := list(dir, since)
			order = map[string]int{}
			for i, f := range files {
				order[f.Path] = len(files) - i
			}
			return files, err
		}
		src[si].Reader.Read = func(row sessionlog.LimitRow, path string, s sessionlog.Sink) error {
			time.Sleep(time.Duration(order[path]) * 3 * time.Millisecond)
			return read(row, path, s)
		}
	}
	scan := Scan(src, corpusOptions(t))
	strip := func(r Report) Report {
		for i := range r.Agents {
			r.Agents[i].Files.FirstPass, r.Agents[i].Files.SecondPass = 0, 0
		}
		return r
	}
	if !reflect.DeepEqual(strip(scan), strip(full)) {
		a, _ := json.MarshalIndent(strip(scan), "", " ")
		t.Fatalf("a parallel scan whose files finish in reverse differs from the plain parse:\n%s", a)
	}
}

// TestReadersAreBounded: the pool never exceeds MaxReaders or the number of files.
func TestReadersAreBounded(t *testing.T) {
	if n := readers(1000); n > MaxReaders || n < 1 {
		t.Fatalf("readers(1000) = %d", n)
	}
	if n := readers(1); n != 1 {
		t.Fatalf("readers(1) = %d", n)
	}
	if n := readers(0); n != 1 {
		t.Fatalf("readers(0) = %d", n)
	}
}

// TestScanSkimsAndTheFullParseDoesNot: the scan asks its readers to skip inert lines, and the
// reference parse reads every line, so the equality tests compare the two.
func TestScanSkimsAndTheFullParseDoesNot(t *testing.T) {
	home := corpusHome(t)
	for _, c := range []struct {
		name string
		run  func([]Source, Options) Report
		want bool
	}{{"scan", Scan, true}, {"full parse", FullParse, false}} {
		src := corpusSources(t, home)
		var mu sync.Mutex
		seen := map[bool]int{}
		read := src[0].Reader.Read
		src[0].Reader.Read = func(row sessionlog.LimitRow, path string, s sessionlog.Sink) error {
			mu.Lock()
			seen[s.Skim]++
			mu.Unlock()
			return read(row, path, s)
		}
		c.run(src, corpusOptions(t))
		if seen[!c.want] != 0 || seen[c.want] == 0 {
			t.Fatalf("%s: reads by skim = %v, want all %v", c.name, seen, c.want)
		}
	}
}
