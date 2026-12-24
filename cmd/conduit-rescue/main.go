// Command conduit-rescue counts the usage limits in the session logs of the coding agents on
// this machine and continues a session a limit cut off, in the same agent or another one. It
// reads local files only and links no network code. Its flags and wiring are in
// internal/rescuecmd and its rules in internal/rescue.
package main

import (
	"os"

	"github.com/Infivector/conduit-rescue/internal/rescuecmd"
)

func main() { os.Exit(rescuecmd.Main(os.Args[1:], rescuecmd.OS())) }
