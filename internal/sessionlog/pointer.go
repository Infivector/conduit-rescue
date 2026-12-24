package sessionlog

import (
	"path/filepath"
	"strings"
)

// Handover file names. The engine writes them into a per-session directory under
// the data root, and the initial prompt of the next agent names them. Both the
// adapters and the directhandover package use these constants so the pointer text
// and the files never drift apart.
const (
	HandoverFileName         = "handover.md"
	ConversationFullFileName = "conversation-full.md"
)

// HandoverPointer is the only text Conduit adds at session start. It names the
// handover files and carries no conversation content.
func HandoverPointer(handoverDir string, resumed bool) string {
	h := filepath.Join(handoverDir, HandoverFileName)
	f := filepath.Join(handoverDir, ConversationFullFileName)
	if resumed {
		return "Other agents worked on this task since your last session here. " +
			"A summary is at " + h + " and the full record is at " + f + ". " +
			"Read the summary first, then continue this task. Ask me if anything is unclear."
	}
	return "This task has a handover at " + h + " and a full conversation record at " + f + ". " +
		"They hold the goal and any earlier agent sessions. " +
		"Read the handover first, then continue from where the work stands. Ask me if anything is unclear."
}

// IsHandoverPointer reports whether text is the pointer Conduit adds at session
// start, which a session log records as if the owner had typed it.
func IsHandoverPointer(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "This task has a handover at ") ||
		strings.HasPrefix(t, "Other agents worked on this task since your last session here.")
}
