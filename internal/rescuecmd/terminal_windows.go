//go:build windows

package rescuecmd

import (
	"os"
	"syscall"
)

// isTerminal reports whether f is a console: whether it has a console mode to read. The null
// device and a pipe have none. The call is made through syscall, as termWidth's is.
func isTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
