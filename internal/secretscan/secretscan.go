// Package secretscan redacts credentials from captured process output before it
// is ever persisted, logged or surfaced. It is a leaf package (standard library
// only) shared by the custom adapter diagnostic path and the confined operation
// runner, so one credential scanner covers both instead of two regexes drifting
// apart.
//
// Two redaction primitives:
//
//   - Patterns scrubs known credential SHAPES (provider keys, tokens, PEM
//     blocks, JWTs, key:value secrets). It is deliberately broad: a false
//     redaction is safe, a leaked secret is not.
//   - RedactOutput runs the design's two-pass operation-output redaction: first
//     it removes every nonempty forwarded environment VALUE wherever it appears
//     (so a secret the operation itself echoes is caught even when it matches no
//     known pattern), then it runs the pattern scan. The forwarded-value pass
//     is exact-string, never derived from a name predicate, so redaction never
//     depends on a name looking sensitive.
package secretscan

import (
	"regexp"
	"sort"
	"strings"
)

// Patterns matches common credential and key shapes so a raw secret in captured
// output is redacted. It is shared by the adapter diagnostic redactor and the
// operation-output redactor; a new shape added here protects both.
var Patterns = regexp.MustCompile(
	`(?i)` +
		`(sk-[A-Za-z0-9_-]{16,})` + // OpenAI-style keys
		`|(xox[baprs]-[A-Za-z0-9-]{8,})` + // Slack tokens
		`|(gh[opsu]_[A-Za-z0-9]{20,})` + // GitHub tokens
		`|(AKIA[0-9A-Z]{16})` + // AWS access key id
		`|(-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----)` + // PEM keys
		`|(eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})` + // JWTs
		`|(eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{20,})` + // control-channel capability (base64url payload.mac)
		`|(IV_CONTROL_CAPABILITY=[A-Za-z0-9._-]+)` + // control capability as an env assignment
		`|((?:api[_-]?key|secret|token|password|bearer)["'` + "`" + `]?\s*[:=]\s*["'` + "`" + `]?[A-Za-z0-9._-]{12,})`, // key: value secrets
)

// Placeholder replaces a redacted span. It is a fixed marker so redacted output
// is stable and never carries a hint of the original length.
const Placeholder = "[redacted]"

// Redact replaces every known credential shape in s with Placeholder. It is the
// single-pass pattern scrub used for adapter diagnostics, where no forwarded env
// set is in play.
func Redact(s string) string {
	return Patterns.ReplaceAllString(s, Placeholder)
}

// sensitivePrefixes and sensitiveSuffixes name the environment-variable shapes
// that carry credentials or provider access. A name matching any is surfaced as
// sensitive in review and approval displays so a person sees which secrets a
// subprocess would receive. It is never a deny set. Kept here, in the shared leaf,
// so every caller shares one predicate instead of several drifting copies.
//
// Two callers, with deliberately different redaction scopes:
//
//   - Operation output (RedactOutput, in the engine's operation runner) removes EVERY
//     forwarded value regardless of name, so redaction never depends on a name
//     looking sensitive. An operation's env is a small declared set.
//   - Turn and passthrough capture (in the engine's adapters) scopes its exact-match pass
//     to names matching this predicate. A turn's env also carries PATH, HOME and
//     USER, and removing those would erase every path from the person's own
//     triage output. The pattern scan still runs over everything, so an unmatched
//     name's credential is caught by shape.
var (
	sensitivePrefixes = []string{"AWS_", "ANTHROPIC_", "OPENAI_", "GOOGLE_", "AZURE_"}
	sensitiveSuffixes = []string{"_TOKEN", "_KEY", "_SECRET", "_PASSWORD", "_CREDENTIAL", "_API_KEY"}
)

// IsSensitiveEnvName reports whether an environment variable name looks like it
// carries a credential or provider access, by known prefix or suffix. The check
// is case-sensitive because env names are validated uppercase. PATH is
// deliberately not sensitive: it is an execution-environment var, not a secret.
func IsSensitiveEnvName(name string) bool {
	for _, p := range sensitivePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	for _, s := range sensitiveSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// RedactOutput runs the two-pass operation-output redaction. envValues is every
// nonempty value forwarded to the operation process (the resolved env, not the
// names): each is removed by exact substring first, then the pattern scan runs.
// Longer values are removed before shorter ones so a value that contains another
// is not partially unmasked. An empty or whitespace-only value is skipped: it
// would otherwise match everywhere and destroy the output without protecting
// anything.
func RedactOutput(s string, envValues []string) string {
	vals := make([]string, 0, len(envValues))
	for _, v := range envValues {
		if strings.TrimSpace(v) == "" {
			continue
		}
		vals = append(vals, v)
	}
	// Longest first so a superstring value is redacted before a substring of it.
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for _, v := range vals {
		s = strings.ReplaceAll(s, v, Placeholder)
	}
	return Redact(s)
}
