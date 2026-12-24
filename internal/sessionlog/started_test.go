package sessionlog

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// TestCodexStartedRefusesASubagentRollout: Started reads a subagent's rollout as Read does,
// so a scan that does not parse the file still counts it as a sidechain.
func TestCodexStartedRefusesASubagentRollout(t *testing.T) {
	var codex FileReader
	for _, r := range FileReaders() {
		if r.Agent == agentid.Codex {
			codex = r
		}
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub.jsonl")
	own := filepath.Join(dir, "own.jsonl")
	head := `{"timestamp":"2031-01-05T09:00:00Z","type":"session_meta","payload":{"id":"x","cwd":"/w"`
	for path, body := range map[string]string{
		sub: head + `,"source":{"subagent":{"other":"review"}}}}` + "\n",
		own: head + `}}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := codex.Started(sub); !errors.Is(err, ErrSidechainSession) {
		t.Errorf("subagent rollout: err = %v", err)
	}
	if err := codex.Read(LimitRow{}, sub, Sink{}); !errors.Is(err, ErrSidechainSession) {
		t.Errorf("Read of the subagent rollout: err = %v", err)
	}
	if at, err := codex.Started(own); err != nil || at.IsZero() {
		t.Errorf("own rollout: %v, %v", at, err)
	}
}
