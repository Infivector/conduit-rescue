//go:build !darwin && !linux

package main

import (
	"os"
	"time"
)

// accessTime is not read here: the proof that uses it runs on darwin and linux only.
func accessTime(fi os.FileInfo) time.Time { return fi.ModTime() }
