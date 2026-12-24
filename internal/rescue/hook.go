package rescue

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The hook an agent plugin runs when a turn ends on an API error. It reads the event the agent
// writes on standard input and, only when the error is a spent usage window, prints one fixed
// line for the agent to show. It reads nothing else, writes no file, prints nothing for any
// other input and never fails, so it can never stop or slow the agent's session.

// The hook's limits and wording.
const (
	// HookVerb is the command a plugin's hook runs: conduit-rescue hook <agent>.
	HookVerb = "hook"
	// HookMaxInput bounds how much of standard input the hook reads. An event is a few
	// kilobytes; anything past this is not read.
	HookMaxInput = 1 << 20
	// HookLimitError is the error kind the agent gives a turn that ended on a usage limit. A
	// plugin's hook matcher keeps the hook to it, and the hook prints nothing for an event that
	// names another kind.
	HookLimitError = "rate_limit"
	// textHookLine is the one line the hook shows: the agent's name, then the commands. It
	// holds no semicolon and starts with no digit, since either would turn the notification
	// into another code in some terminals.
	textHookLine = "%[1]s hit its usage limit. Run %[2]s list in a terminal, then %[2]s resume to continue in another agent."
	// hookOSCStart and hookOSCEnd wrap the line as one desktop notification (OSC 9), the one
	// kind of text the agent still shows from this hook without a model reply. One sequence
	// only: terminals that read OSC 9 also read the other notification forms, so sending more
	// would show one limit twice.
	hookOSCStart = "\x1b]9;"
	hookOSCEnd   = "\x07"
)

// HookSequence is the terminal sequence the hook prints for a line. The line is fixed text;
// nothing from the event is ever put in it.
func HookSequence(line string) string { return hookOSCStart + line + hookOSCEnd }

// hookEvent holds the only fields of the event the hook reads: the error kind and the agent's
// own error text. The rest of the event, such as the transcript path and the folder, is never
// read.
type hookEvent struct {
	Error                *string `json:"error"`
	ErrorDetails         string  `json:"error_details"`
	LastAssistantMessage string  `json:"last_assistant_message"`
}

// hookOutput is what the hook prints: the agent's field for a terminal sequence it emits.
type hookOutput struct {
	TerminalSequence string `json:"terminalSequence"`
}

// HookLine is the one line the hook shows for an agent, or "" for an agent the command does
// not cover or whose error text is never read as a limit.
func HookLine(agent string) string {
	row, ok := sessionlog.AgentRowByID(agent)
	if !ok || !covered(row) || row.LimitText == nil || row.Name == "" {
		return ""
	}
	return fmt.Sprintf(textHookLine, row.Name, CommandName)
}

// Hook runs the hook for an agent: it reads one event from in and writes the line to out only
// when the event names no error kind or the usage limit kind, and its error text reads as a
// spent usage window by the agent's own row. Any other
// error, input it cannot read and an agent it does not cover write nothing. It never returns
// an error: the caller always exits with ExitDone.
func Hook(agent string, in io.Reader, out io.Writer, now time.Time) {
	line := HookLine(agent)
	if line == "" {
		return
	}
	row, _ := sessionlog.AgentRowByID(agent)
	b, err := io.ReadAll(io.LimitReader(in, HookMaxInput+1))
	if err != nil || len(b) > HookMaxInput {
		return
	}
	var ev hookEvent
	if json.Unmarshal(b, &ev) != nil || (ev.Error != nil && *ev.Error != HookLimitError) {
		return
	}
	text := ev.LastAssistantMessage + "\n" + ev.ErrorDetails
	if sessionlog.ClassifyLimitText(sessionlog.NewLimitRow(*row.LimitText), text, now).Class != sessionlog.QuotaExhausted {
		return
	}
	o, err := json.Marshal(hookOutput{TerminalSequence: HookSequence(line)})
	if err != nil {
		return
	}
	out.Write(append(o, '\n'))
}
