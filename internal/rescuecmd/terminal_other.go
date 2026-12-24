//go:build !windows && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !linux

package rescuecmd

import "os"

// isTerminal reports whether f is a character device. On a system this command is not built
// for in a release, that is the best guess without a terminal call to make, and it takes the
// null device for a terminal.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
