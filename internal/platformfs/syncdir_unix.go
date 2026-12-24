//go:build !windows

package platformfs

import "os"

// SyncDir fsyncs a directory after an atomic link or rename. A platform that
// cannot open a directory for sync gets the documented best-effort behavior,
// while an error from an opened handle remains fatal.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	return d.Sync()
}
