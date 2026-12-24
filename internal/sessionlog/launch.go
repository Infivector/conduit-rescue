package sessionlog

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/agentid"
)

// Launch is how one agent's command line is built for a session that reads a handover or
// continues the agent's own session. The app's Direct mode and the free rescue
// command both call these, so the two never build different commands. A field the agent
// lacks is nil or false.
type Launch struct {
	// Agent is the agent id.
	Agent string
	// Start builds a fresh session that reads the handover in handoverDir. sessionID is the
	// new session's id for an agent that takes one (NeedsSessionID): Direct mode pins it
	// from its own session id, the free command passes a fresh random UUID. prompt is any
	// text that goes before the handover pointer.
	Start func(sessionID, prompt, handoverDir string) ([]string, error)
	// Resume continues the agent's own session ref. With a handoverDir the agent is pointed
	// at it; with none it continues with no added text.
	Resume func(ref, handoverDir string) ([]string, error)
	// Env is any variable the session adds to the environment, given the handover folder
	// and the environment it starts from. Nil means none.
	Env func(handoverDir string, getenv func(string) string) map[string]string
	// NeedsSessionID says Start takes the new session's id.
	NeedsSessionID bool
	// TypedPrompt says the agent takes no first prompt on its command line: the pointer
	// has to be typed once the agent is open.
	TypedPrompt bool
}

var launches = []Launch{
	{Agent: agentid.ClaudeCode, Start: claudeStart, Resume: claudeResume, NeedsSessionID: true},
	{Agent: agentid.Codex, Start: codexStart, Resume: codexResume},
	{Agent: agentid.OpenCode, Start: openCodeStart, Resume: openCodeResume, Env: openCodeEnv},
	{Agent: agentid.Hermes, Start: hermesStart, Resume: hermesResume, TypedPrompt: true},
}

// Launches returns a copy of every launch row, in table order.
func Launches() []Launch { return append([]Launch(nil), launches...) }

// LaunchFor returns the launch row of an agent. ok is false for an agent with none.
func LaunchFor(agent string) (Launch, bool) {
	for _, l := range launches {
		if l.Agent == agent {
			return l, true
		}
	}
	return Launch{}, false
}

// binaryOf is an agent's command name from its generated row.
func binaryOf(agent string) string {
	row, _ := AgentRowByID(agent)
	return row.Binary
}

// ValidSessionRef checks a session ref against the shape the agent's own CLI issues, from
// the agent's generated row. A leading dash is refused for every agent, so a ref can never
// be read as a flag, and an agent with no known shape refuses every ref.
func ValidSessionRef(agent, ref string) error {
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("sessionlog: %s session ref must not start with a dash", agent)
	}
	row, ok := AgentRowByID(agent)
	if !ok || !ValidRef(row.RefFormat, ref) {
		return fmt.Errorf("sessionlog: %s session ref has an unexpected shape", agent)
	}
	return nil
}

// StartPrompt joins a prompt with the handover pointer. Either part may be empty. The result
// is one line so a Windows shim cannot cut it.
func StartPrompt(prompt, handoverDir string, resumed bool) string {
	parts := make([]string, 0, 2)
	if p := strings.TrimSpace(prompt); p != "" {
		parts = append(parts, p)
	}
	if handoverDir != "" {
		parts = append(parts, HandoverPointer(handoverDir, resumed))
	}
	return SingleLineArg(strings.Join(parts, " "))
}

// PositionalPrompt appends a positional prompt to args. A prompt that starts with a dash goes
// after "--" so the CLI never reads it as a flag.
func PositionalPrompt(args []string, prompt string) []string {
	if prompt == "" {
		return args
	}
	if strings.HasPrefix(prompt, "-") {
		args = append(args, "--")
	}
	return append(args, prompt)
}

// SingleLineArg joins the lines of s with single spaces, so one argument never carries a line
// break.
func SingleLineArg(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' })
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// SafeInputLine reduces s to text that is safe to type: control characters are dropped, so a
// line can never carry an escape sequence or an early Enter.
func SafeInputLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// Claude Code. A start pins the session id, which Claude Code takes only as a UUID. The
// handover folder goes in the "=" form because --add-dir takes a list and would otherwise
// swallow the positional prompt that follows it.

func claudeStart(sessionID, prompt, handoverDir string) ([]string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("sessionlog: %s start needs a session id", agentid.ClaudeCode)
	}
	args := append([]string{binaryOf(agentid.ClaudeCode), "--session-id", sessionID}, claudeAddDir(handoverDir)...)
	return PositionalPrompt(args, StartPrompt(prompt, handoverDir, false)), nil
}

func claudeResume(ref, handoverDir string) ([]string, error) {
	if err := ValidSessionRef(agentid.ClaudeCode, ref); err != nil {
		return nil, err
	}
	args := append([]string{binaryOf(agentid.ClaudeCode), "--resume", ref}, claudeAddDir(handoverDir)...)
	return PositionalPrompt(args, StartPrompt("", handoverDir, true)), nil
}

func claudeAddDir(handoverDir string) []string {
	if handoverDir == "" {
		return nil
	}
	return []string{"--add-dir=" + handoverDir}
}

// Codex keeps its own sandbox and approval flow: no flag of either kind is passed.

func codexStart(_, prompt, handoverDir string) ([]string, error) {
	return PositionalPrompt([]string{binaryOf(agentid.Codex)}, StartPrompt(prompt, handoverDir, false)), nil
}

func codexResume(ref, handoverDir string) ([]string, error) {
	if err := ValidSessionRef(agentid.Codex, ref); err != nil {
		return nil, err
	}
	return PositionalPrompt([]string{binaryOf(agentid.Codex), "resume", ref}, StartPrompt("", handoverDir, true)), nil
}

// OpenCode takes a first prompt with --prompt and continues a session with --session. The
// "=" form keeps a prompt that starts with a dash from being read as a flag.

func openCodeStart(_, prompt, handoverDir string) ([]string, error) {
	args := []string{binaryOf(agentid.OpenCode)}
	if p := StartPrompt(prompt, handoverDir, false); p != "" {
		args = append(args, "--prompt="+p)
	}
	return args, nil
}

func openCodeResume(ref, handoverDir string) ([]string, error) {
	if err := ValidSessionRef(agentid.OpenCode, ref); err != nil {
		return nil, err
	}
	args := []string{binaryOf(agentid.OpenCode), "--session", ref}
	if p := StartPrompt("", handoverDir, true); p != "" {
		args = append(args, "--prompt="+p)
	}
	return args, nil
}

// EnvSet reports whether a variable's value counts as set by the person: a value that is
// empty or only blank space counts as unset. The line to paste and the run both use it, so
// the run adds a variable exactly when the screen shows it.
func EnvSet(value string) bool { return strings.TrimSpace(value) != "" }

// openCodeEnv is OpenCode's handover variable (OpenCodeSessionEnv under its declared name).
func openCodeEnv(handoverDir string, getenv func(string) string) map[string]string {
	row, _ := AgentRowByID(agentid.OpenCode)
	return OpenCodeSessionEnv(row.HandoverEnv, handoverDir, getenv)
}

// OpenCodeSessionEnv pre-allows the handover folder through the inline config variable name.
// That folder sits outside the project, so OpenCode would ask for permission on every access.
// The external_directory permission governs every tool that touches a path outside the
// project, edits included, so the inline config allows exactly that one folder's files and
// nothing else.
//
// When the environment already sets the variable, the user has inline config of their own.
// This leaves it alone and adds nothing: merging into it would mean re-serializing a value
// that may hold secrets. OpenCode then asks for permission on the handover folder, as for any
// outside path.
func OpenCodeSessionEnv(name, handoverDir string, getenv func(string) string) map[string]string {
	if name == "" || handoverDir == "" || EnvSet(getenv(name)) {
		return nil
	}
	cfg, err := json.Marshal(map[string]any{
		"permission": map[string]any{
			"external_directory": map[string]string{filepath.Join(handoverDir, "*"): "allow"},
		},
	})
	if err != nil {
		return nil
	}
	return map[string]string{name: string(cfg)}
}

// Hermes has no flag that starts a session with a first prompt, so a start runs plain
// hermes and the pointer is typed once it is open (TypedPrompt). It continues a recorded
// session with --resume.

func hermesStart(_, _, _ string) ([]string, error) { return []string{binaryOf(agentid.Hermes)}, nil }

func hermesResume(ref, _ string) ([]string, error) {
	if err := ValidSessionRef(agentid.Hermes, ref); err != nil {
		return nil, err
	}
	return []string{binaryOf(agentid.Hermes), "--resume", ref}, nil
}
