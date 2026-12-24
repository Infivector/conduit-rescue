package agentid

import "testing"

func checkNames(t *testing.T, cases []struct{ got, want string }) {
	t.Helper()
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("constant = %q, want %q", c.got, c.want)
		}
	}
}

func TestNamesAreExact(t *testing.T) {
	checkNames(t, []struct{ got, want string }{
		{ClaudeCode, "claude-code"},
		{Codex, "codex"},
		{Gemini, "gemini"},
		{Hermes, "hermes"},
		{OpenCode, "opencode"},
	})
}
