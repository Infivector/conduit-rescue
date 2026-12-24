package fsatomic

import (
	"os"
	"path/filepath"
	"testing"
)

// WriteOwner writes the bytes owner-only and atomically replaces a prior file.
func TestWriteOwnerReplaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.json")
	if err := WriteOwner(p, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "first" {
		t.Fatalf("first write: %q", b)
	}
	// Replace: the prior file is atomically superseded, not appended.
	if err := WriteOwner(p, []byte("second")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "second" {
		t.Fatalf("replace: %q", b)
	}
	// Owner-only mode.
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("must be owner-only 0600, got %v", info.Mode().Perm())
	}
	// No temp file left behind.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "f.json" {
			t.Fatalf("stray file left behind: %s", e.Name())
		}
	}
}

// WriteOwner errors when the parent directory does not exist (the caller ensures the dir; the
// writer does not create it).
func TestWriteOwnerMissingDir(t *testing.T) {
	if err := WriteOwner(filepath.Join(t.TempDir(), "no", "such", "f"), []byte("x")); err == nil {
		t.Fatal("write into a missing directory must error")
	}
}
