package directhandover

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/fsatomic"
)

// File is one file of a handover directory.
type File struct {
	Name string
	Body []byte
}

// WriteFiles writes files into dir in the order given. It is the one place a
// handover reaches disk. The directory is created owner only and chmodded to 0700
// even when it existed. A symlinked directory is refused, before and after it is
// created, and the directory is opened without following links, so a handover
// never lands outside the per-session directory the engine chose. Each file is
// written atomically and owner only through a temp file and a rename, which
// replaces a symlink planted at the target instead of writing through it. Put the
// file the others point at first, so a reader never finds a dangling pointer.
func WriteFiles(dir string, files []File) error {
	if dir == "" {
		return fmt.Errorf("directhandover: write needs a directory")
	}
	if err := refuseSymlink(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("directhandover: create directory: %w", err)
	}
	if err := refuseSymlink(dir); err != nil {
		return err
	}
	if err := checkDirNoFollow(dir); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("directhandover: chmod directory: %w", err)
	}
	for _, f := range files {
		if f.Name == "" || filepath.Base(f.Name) != f.Name || f.Name == "." || f.Name == ".." || strings.ContainsRune(f.Name, 0) {
			return fmt.Errorf("directhandover: %q is not a plain file name", f.Name)
		}
		if err := fsatomic.WriteOwner(filepath.Join(dir, f.Name), f.Body); err != nil {
			return err
		}
	}
	return nil
}

func refuseSymlink(dir string) error {
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("directhandover: %s is a symlink", dir)
	}
	return nil
}
