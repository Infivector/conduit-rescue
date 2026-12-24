package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// thin writes a stand-in thin Mach-O: the 64-bit magic, a cputype and subtype, then body.
func thin(t *testing.T, dir, name string, cpu, sub uint32, body string) string {
	t.Helper()
	b := make([]byte, 12, 12+len(body))
	binary.LittleEndian.PutUint32(b, machoMagic64)
	binary.LittleEndian.PutUint32(b[4:], cpu)
	binary.LittleEndian.PutUint32(b[8:], sub)
	b = append(b, body...)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLayoutMatchesLipo(t *testing.T) {
	dir := t.TempDir()
	arm := thin(t, dir, "arm", cpuTypeARM64, 0x80000000, "arm body")
	x86 := thin(t, dir, "x86", cpuTypeX86_64, 3, "x86 body that is longer")
	out := filepath.Join(dir, "fat")
	// Arm first on the command line: the file must still put x86_64 first.
	if err := join(out, []string{arm, x86}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	if be.Uint32(got) != fatMagic || be.Uint32(got[4:]) != 2 {
		t.Fatalf("header = % x", got[:8])
	}
	type entry struct{ cpu, sub, off, size, align uint32 }
	read := func(i int) entry {
		e := got[fatHeader+fatArch*i:]
		return entry{be.Uint32(e), be.Uint32(e[4:]), be.Uint32(e[8:]), be.Uint32(e[12:]), be.Uint32(e[16:])}
	}
	x86Size := uint32(12 + len("x86 body that is longer"))
	armSize := uint32(12 + len("arm body"))
	want := []entry{
		{cpuTypeX86_64, 3, 4096, x86Size, 12},
		// The capability bit of the arm subtype is cleared, and the slice starts on 16 KiB.
		{cpuTypeARM64, 0, 16384, armSize, 14},
	}
	for i, w := range want {
		if g := read(i); g != w {
			t.Errorf("entry %d = %+v, want %+v", i, g, w)
		}
	}
	if len(got) != int(16384+armSize) {
		t.Errorf("file is %d bytes, want %d with no padding after the last slice", len(got), 16384+armSize)
	}
	if !bytes.Equal(got[4096:4096+x86Size], mustRead(t, x86)) || !bytes.Equal(got[16384:], mustRead(t, arm)) {
		t.Error("a slice does not hold its input")
	}
	for _, b := range got[fatHeader+fatArch*2 : 4096] {
		if b != 0 {
			t.Fatal("the padding is not zero")
		}
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode().Perm())
	}
}

func TestRefusesWhatItCannotJoin(t *testing.T) {
	dir := t.TempDir()
	a := thin(t, dir, "a", cpuTypeARM64, 0, "a")
	b := thin(t, dir, "b", cpuTypeARM64, 0, "b")
	odd := thin(t, dir, "odd", 0x12, 0, "c")
	notMacho := filepath.Join(dir, "elf")
	if err := os.WriteFile(notMacho, []byte("\x7fELF and more bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string][]string{
		"same architecture twice": {a, b},
		"unknown architecture":    {a, odd},
		"not a Mach-O":            {a, notMacho},
	} {
		if err := join(filepath.Join(dir, "out"), in); err == nil {
			t.Errorf("%s: joined", name)
		}
	}
}

// TestSameBytesAsLipo builds a small program for both Mac architectures and compares
// the file with what lipo writes. It runs only where lipo is installed.
func TestSameBytesAsLipo(t *testing.T) {
	lipo, err := exec.LookPath("lipo")
	if err != nil {
		t.Skip("lipo is not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var thins []string
	for _, arch := range []string{"arm64", "amd64"} {
		p := filepath.Join(dir, arch)
		cmd := exec.Command("go", "build", "-trimpath", "-o", p, src)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=darwin", "GOARCH="+arch, "GOFLAGS=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", arch, err, out)
		}
		thins = append(thins, p)
	}
	mine := filepath.Join(dir, "mine")
	if err := join(mine, thins); err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(dir, "theirs")
	if out, err := exec.Command(lipo, append([]string{"-create", "-output", theirs}, thins...)...).CombinedOutput(); err != nil {
		t.Fatalf("lipo: %v\n%s", err, out)
	}
	if !bytes.Equal(mustRead(t, mine), mustRead(t, theirs)) {
		t.Fatal("the universal file differs from lipo's")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
