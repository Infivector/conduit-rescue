//go:build windows

package directhandover

// checkDirNoFollow has no O_NOFOLLOW on Windows. The Lstat check in WriteFiles
// is the guard there.
func checkDirNoFollow(string) error { return nil }
