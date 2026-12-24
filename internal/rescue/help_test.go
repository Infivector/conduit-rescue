package rescue

import (
	"strings"
	"testing"
)

// TestTheHelpSaysWhatPrintAndDryRunDo: --print starts no agent but may still write, and a dry
// run writes and runs nothing, so the help claims no more than that.
func TestTheHelpSaysWhatPrintAndDryRunDo(t *testing.T) {
	help := HelpText()
	for _, want := range []string{
		"  --print        resume: show the command to paste and start no agent\n",
		"  --dry-run      say what it would read, write and run. Writes and runs nothing\n",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("the help lacks %q:\n%s", want, help)
		}
	}
}
