//go:build darwin || linux

package main

import (
	"os"
	"syscall"
	"time"
)

// accessTime is when the file was last read.
func accessTime(fi os.FileInfo) time.Time {
	st := fi.Sys().(*syscall.Stat_t)
	return time.Unix(atimeOf(st))
}
