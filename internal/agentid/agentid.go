// Package agentid is the one place agent names are written. Every other
// package refers to an agent through these constants. The package holds no
// list and no map of the names, so a build only carries the names it uses.
// The agents Conduit does not name in public yet are in agentid_private.go,
// which the public copy of the rescue command leaves out.
package agentid

const (
	ClaudeCode = "claude-code"
	Codex      = "codex"
	Gemini     = "gemini"
	Hermes     = "hermes"
	OpenCode   = "opencode"
)
