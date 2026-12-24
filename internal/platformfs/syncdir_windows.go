package platformfs

// SyncDir completes after the caller has synced the file and atomically linked
// or renamed it into place. Windows does not provide the Unix directory-fsync
// primitive through Go, and FlushFileBuffers rejects directory handles. The
// synced file plus atomic namespace operation is the durability ordering
// available on this platform, so success is correct here.
func SyncDir(string) error { return nil }
