//go:build !windows

package rescuecmd

import (
	"os"

	"golang.org/x/sys/unix"
)

// termWidth is the width of the terminal f is, or 0 when it is not one.
func termWidth(f *os.File) int {
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0
	}
	return int(ws.Col)
}
