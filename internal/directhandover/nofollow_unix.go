//go:build !windows

package directhandover

import (
	"fmt"
	"os"
	"syscall"
)

// checkDirNoFollow opens dir with O_NOFOLLOW, so a link swapped in after the
// Lstat check fails the open instead of being followed.
func checkDirNoFollow(dir string) error {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("directhandover: open directory: %w", err)
	}
	return f.Close()
}
