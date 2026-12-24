package rescue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// TestAnUnreadableSessionFileIsNamed: a session file that cannot be read is left out of the
// figures, and the first screen, the shared text and --json say how many were, per agent,
// with no path or file name.
func TestAnUnreadableSessionFileIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	home := corpusHome(t)
	name := "rollout-2031-01-15T12-00-00-d3.jsonl"
	p := filepath.Join(home, ".codex", "sessions", "2031", "01", "15", name)
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	rep := Scan(corpusSources(t, home), corpusOptions(t))
	codex := rep.Agents[2]
	if codex.Agent != agentid.Codex || codex.Files.Skipped != 1 {
		t.Fatalf("codex files = %+v", codex.Files)
	}
	line := "Codex: 1 session file could not be read, so it is not counted."
	o := kolkata(t)
	for what, out := range map[string][]byte{"card": RenderCard(rep, o), "share": RenderShare(rep, o)} {
		s := string(out)
		if !strings.Contains(s, line) {
			t.Fatalf("%s does not say a file could not be read:\n%s", what, s)
		}
		if strings.Contains(s, name) || strings.Contains(s, home) || strings.Contains(s, "Claude Code 1:") {
			t.Fatalf("%s names a file or an agent with none unread:\n%s", what, s)
		}
	}
	js, err := RenderJSON(rep, o)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(js, &got); err != nil {
		t.Fatal(err)
	}
	for i, a := range got.Agents {
		want := 0.0
		if i == 2 {
			want = 1
		}
		if a["unreadable_files"] != want {
			t.Fatalf("--json agent %d unreadable_files = %v, want %v", i, a["unreadable_files"], want)
		}
	}
	if strings.Contains(string(js), name) {
		t.Fatal("--json names the file")
	}
}

// TestUnreadableFilesAreCountedInWords: two files read "2 session files ... they are", and an
// agent with none says nothing.
func TestUnreadableFilesAreCountedInWords(t *testing.T) {
	c := withFiles(newB(t).user(0, "2031-01-10T09:00:00Z").reply(0, "2031-01-10T09:01:00Z").src(agentid.ClaudeCode, "a"), 5)
	c.Files.Skipped = 2
	x := withFiles(newB(t).user(0, "2031-01-11T09:00:00Z").src(agentid.Codex, "b"), 3)
	card := string(RenderCard(count(t, nil, c, x), kolkata(t)))
	if !strings.Contains(card, "Claude Code: 2 session files could not be read, so they are not counted.") || strings.Contains(card, "Codex:") {
		t.Fatalf("screen:\n%s", card)
	}
}
