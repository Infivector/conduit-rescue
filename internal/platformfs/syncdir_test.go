package platformfs

import "testing"

// This test runs against the platform-selected implementation. On Windows it
// guards the clean-install failure where os.File.Sync on a directory returned
// access denied. On Unix it exercises the real directory fsync path.
func TestSyncDirOnHost(t *testing.T) {
	if err := SyncDir(t.TempDir()); err != nil {
		t.Fatalf("SyncDir(temp dir): %v", err)
	}
}
