package sessionlog

import (
	"path/filepath"
	"strings"
)

// The config folder helpers take the environment and home lookups as arguments, so the
// engine can pass its own (tests replace them) and a command can pass os.Getenv and
// os.UserHomeDir.

// ClaudeConfigDir is Claude Code's config directory: CLAUDE_CONFIG_DIR, else
// ~/.claude.
func ClaudeConfigDir(getenv func(string) string, home func() (string, error)) (string, error) {
	if d := strings.TrimSpace(getenv("CLAUDE_CONFIG_DIR")); d != "" {
		return d, nil
	}
	h, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".claude"), nil
}

// CodexHome is Codex's home directory: CODEX_HOME, else ~/.codex.
func CodexHome(getenv func(string) string, home func() (string, error)) (string, error) {
	if d := strings.TrimSpace(getenv("CODEX_HOME")); d != "" {
		return d, nil
	}
	h, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".codex"), nil
}

// GeminiHome is Gemini's global directory: ~/.gemini under the user home.
func GeminiHome(home func() (string, error)) (string, error) {
	h, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".gemini"), nil
}
