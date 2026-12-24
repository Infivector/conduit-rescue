//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package rescuecmd

import "golang.org/x/sys/unix"

// ioctlReadTermios is the request that reads a terminal's settings on this system.
const ioctlReadTermios = unix.TIOCGETA
