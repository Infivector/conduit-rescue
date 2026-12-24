package secretscan

import (
	"strings"
	"testing"
)

// A known credential shape is scrubbed by the single-pass Redact.
func TestRedactScrubsKnownShapes(t *testing.T) {
	cases := []string{
		"sk-abcdefghij0123456789ABCDEF",
		"ghp_0123456789abcdefghijklmnopqrstuvwx",
		"AKIA0123456789ABCDEF",
		"api_key=sk-abcdefghij0123456789ABCDEF",
	}
	for _, c := range cases {
		if got := Redact("leak " + c); strings.Contains(got, c) {
			t.Fatalf("Redact left %q in %q", c, got)
		}
	}
}

// RedactOutput removes a forwarded env value even when it matches no known
// credential shape: a bare secret the operation echoes must not survive just
// because it does not look like a token.
func TestRedactOutputRemovesForwardedValues(t *testing.T) {
	secret := "plaintext-not-a-known-shape-9931"
	out := RedactOutput("the value was "+secret+" ok", []string{secret})
	if strings.Contains(out, secret) {
		t.Fatalf("forwarded value survived redaction: %q", out)
	}
	if !strings.Contains(out, Placeholder) {
		t.Fatalf("expected placeholder in %q", out)
	}
}

// An empty or whitespace-only forwarded value must be skipped: it would match
// everywhere and destroy the output without protecting anything.
func TestRedactOutputSkipsEmptyValues(t *testing.T) {
	out := RedactOutput("keep this text", []string{"", "   ", "\t"})
	if out != "keep this text" {
		t.Fatalf("empty value must not alter output, got %q", out)
	}
}

// When one forwarded value is a substring of another, the longer is redacted
// first so the shorter cannot leave a partially unmasked fragment.
func TestRedactOutputLongestFirst(t *testing.T) {
	short := "SECRET"
	long := "SECRET-EXTENDED-TAIL"
	out := RedactOutput("val "+long+" end", []string{short, long})
	if strings.Contains(out, "EXTENDED") {
		t.Fatalf("longer value not fully redacted: %q", out)
	}
	if strings.Contains(out, long) {
		t.Fatalf("longer value survived: %q", out)
	}
}

// RedactOutput still runs the pattern pass after removing forwarded values, so a
// credential shape that was never a forwarded value is caught too.
func TestRedactOutputRunsPatternPass(t *testing.T) {
	token := "ghp_0123456789abcdefghijklmnopqrstuvwx"
	out := RedactOutput("saw "+token, nil)
	if strings.Contains(out, token) {
		t.Fatalf("pattern pass did not run: %q", out)
	}
}
