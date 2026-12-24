package directhandover

import (
	"strings"
	"testing"
)

// TestAnUnknownChangeIsNeverNone: a change that could not be read is said to be not known,
// never that nothing changed, and its reason is redacted like any other text.
func TestAnUnknownChangeIsNeverNone(t *testing.T) {
	secret := "s3cr3t-value-1234"
	out := Build(Input{Goal: "fix it", Diff: DiffSummary{Unknown: "not a repository " + secret, Files: []string{"stale.go"}, Stat: "stale stat"}, Secrets: []string{secret}})
	if !strings.Contains(out.Handover, "Files changed: not known (not a repository") {
		t.Fatalf("handover:\n%s", out.Handover)
	}
	for _, bad := range []string{"none yet", "stale.go", "stale stat", secret} {
		if strings.Contains(out.Handover, bad) {
			t.Errorf("the handover holds %q", bad)
		}
	}
	if out := Build(Input{Goal: "fix it"}); !strings.Contains(out.Handover, "Files changed: none yet") {
		t.Fatalf("a known empty change changed wording:\n%s", out.Handover)
	}
}
