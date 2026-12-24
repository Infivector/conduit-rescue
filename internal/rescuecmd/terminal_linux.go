//go:build linux

package rescuecmd

import "golang.org/x/sys/unix"

// ioctlReadTermios is the request that reads a terminal's settings on this system.
const ioctlReadTermios = unix.TCGETS
