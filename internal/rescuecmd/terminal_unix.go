//go:build darwin || dragonfly || freebsd || netbsd || openbsd || linux

package rescuecmd

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal reports whether f is a terminal: whether it has terminal settings to read. A
// character device that is not a terminal, such as the null device, has none.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), ioctlReadTermios)
	return err == nil
}
