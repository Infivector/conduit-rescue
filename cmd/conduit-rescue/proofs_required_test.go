package main

import (
	"fmt"
	"strings"
	"testing"
)

// recordTB records what skipProof calls instead of ending the test.
type recordTB struct {
	testing.TB
	fatal, skip string
}

func (r *recordTB) Helper()                           {}
func (r *recordTB) Fatalf(format string, args ...any) { r.fatal = fmt.Sprintf(format, args...) }
func (r *recordTB) Skipf(format string, args ...any)  { r.skip = fmt.Sprintf(format, args...) }

// TestAProofThatCannotRunFailsWhenRequired: with CONDUIT_RESCUE_PROOFS=required a proof that
// cannot run fails with its reason. Without it the proof skips with the same reason.
func TestAProofThatCannotRunFailsWhenRequired(t *testing.T) {
	t.Setenv(proofsEnv, proofsRequired)
	r := &recordTB{TB: t}
	skipProof(r, "no sandbox on %s", "this host")
	if r.skip != "" || !strings.Contains(r.fatal, "no sandbox on this host") || !strings.Contains(r.fatal, proofsEnv+"="+proofsRequired) {
		t.Errorf("required: fatal %q, skip %q", r.fatal, r.skip)
	}
	for _, v := range []string{"", "yes", "Required"} {
		t.Setenv(proofsEnv, v)
		r := &recordTB{TB: t}
		skipProof(r, "no sandbox on %s", "this host")
		if r.fatal != "" || r.skip != "no sandbox on this host" {
			t.Errorf("%s=%q: fatal %q, skip %q", proofsEnv, v, r.fatal, r.skip)
		}
	}
}
