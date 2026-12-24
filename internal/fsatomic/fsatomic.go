// Package fsatomic is the shared owner-only atomic file writer used across the instance layout,
// the lifecycle journal, the service state and the later service log and repair journals. It is
// the single home for the temp+fsync+rename owner-only pattern so a fix or the Windows ACL work
// lands in one place instead of drifting across per-package copies.
//
// WriteOwner writes body to a path through an owner-only temp file in the same directory,
// fsyncs it, renames it into place (atomic on the same filesystem) and commits the parent
// namespace where the host provides directory fsync. A crash mid-write leaves the prior file
// intact and a reader never observes a partial file.
//
// On Windows a chmod is NOT an ACL: an owner-only file there needs an owner-only ACL, a
// security-descriptor create that this package does not do yet. Until it does, an installed
// Windows file must not be treated as access-restricted. This note is anchored HERE, for every
// caller.
package fsatomic

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Infivector/conduit-rescue/internal/platformfs"
)

// WriteOwner atomically writes body to path with owner-only (0600) permissions.
func WriteOwner(path string, body []byte) error { return WriteOwnerBeforeRename(path, body, nil) }

// WriteOwnerBeforeRename is WriteOwner with beforeRename, when not nil, run
// after the temp file is written and synced and before it is renamed into
// place. It is a seam for a caller that must test what happens to path in
// that window; WriteOwner passes nil and so is unchanged.
func WriteOwnerBeforeRename(path string, body []byte, beforeRename func()) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("fsatomic: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("fsatomic: chmod temp: %w", err)
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return fmt.Errorf("fsatomic: write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("fsatomic: sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fsatomic: close temp: %w", err)
	}
	if beforeRename != nil {
		beforeRename()
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("fsatomic: rename into place: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("fsatomic: chmod published: %w", err)
	}
	if err := platformfs.SyncDir(dir); err != nil {
		return fmt.Errorf("fsatomic: sync dir: %w", err)
	}
	return nil
}
