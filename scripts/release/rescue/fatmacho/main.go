// Command fatmacho joins thin 64-bit Mach-O programs into one universal file, the
// layout lipo -create writes. It runs on any system, so a Linux build machine can make
// the macOS universal binary, and the same inputs always give the same bytes.
//
//	go run ./scripts/release/rescue/fatmacho <output> <thin> <thin>...
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

const (
	machoMagic64 = 0xfeedfacf // a thin 64-bit Mach-O, stored little endian
	fatMagic     = 0xcafebabe // a universal file, stored big endian
	fatHeader    = 8          // magic and count
	fatArch      = 20         // cputype, cpusubtype, offset, size, align

	cpuTypeX86_64 = 0x01000007
	cpuTypeARM64  = 0x0100000c

	// subtypeMask clears the capability bits of a subtype, as the fat entry does.
	subtypeMask = 0x00ffffff
)

// alignment is the power of two each architecture's slice starts on: the page size.
var alignment = map[uint32]uint32{
	cpuTypeX86_64: 12,
	cpuTypeARM64:  14,
}

type slice struct {
	name       string
	data       []byte
	cpuType    uint32
	cpuSubtype uint32
	align      uint32
	offset     uint32
}

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: fatmacho <output> <thin> <thin>...")
		os.Exit(2)
	}
	if err := join(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "fatmacho:", err)
		os.Exit(1)
	}
}

func join(out string, inputs []string) error {
	slices := make([]slice, 0, len(inputs))
	seen := map[uint32]string{}
	for _, name := range inputs {
		s, err := readThin(name)
		if err != nil {
			return err
		}
		if other, dup := seen[s.cpuType]; dup {
			return fmt.Errorf("%s and %s are the same architecture", other, name)
		}
		seen[s.cpuType] = name
		slices = append(slices, s)
	}
	// The smallest alignment goes first, as lipo orders them, so the file holds the
	// least padding and the order never depends on the order of the arguments.
	sort.Slice(slices, func(i, j int) bool {
		if slices[i].align != slices[j].align {
			return slices[i].align < slices[j].align
		}
		return slices[i].cpuType < slices[j].cpuType
	})
	offset := uint64(fatHeader + fatArch*len(slices))
	for i := range slices {
		step := uint64(1) << slices[i].align
		offset = (offset + step - 1) / step * step
		if offset+uint64(len(slices[i].data)) > 1<<32-1 {
			return errors.New("the universal file would pass 4 GiB")
		}
		slices[i].offset = uint32(offset)
		offset += uint64(len(slices[i].data))
	}
	return write(out, slices)
}

func readThin(name string) (slice, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return slice{}, err
	}
	if len(data) < 12 || binary.LittleEndian.Uint32(data) != machoMagic64 {
		return slice{}, fmt.Errorf("%s is not a thin 64-bit Mach-O program", name)
	}
	s := slice{
		name:       name,
		data:       data,
		cpuType:    binary.LittleEndian.Uint32(data[4:]),
		cpuSubtype: binary.LittleEndian.Uint32(data[8:]) & subtypeMask,
	}
	align, known := alignment[s.cpuType]
	if !known {
		return slice{}, fmt.Errorf("%s has an architecture this tool does not place (cputype %#x)", name, s.cpuType)
	}
	s.align = align
	return s, nil
}

func write(out string, slices []slice) (err error) {
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	head := make([]byte, fatHeader+fatArch*len(slices))
	binary.BigEndian.PutUint32(head, fatMagic)
	binary.BigEndian.PutUint32(head[4:], uint32(len(slices)))
	for i, s := range slices {
		e := head[fatHeader+fatArch*i:]
		binary.BigEndian.PutUint32(e, s.cpuType)
		binary.BigEndian.PutUint32(e[4:], s.cpuSubtype)
		binary.BigEndian.PutUint32(e[8:], s.offset)
		binary.BigEndian.PutUint32(e[12:], uint32(len(s.data)))
		binary.BigEndian.PutUint32(e[16:], s.align)
	}
	if _, err := f.Write(head); err != nil {
		return err
	}
	at := int64(len(head))
	for _, s := range slices {
		if _, err := io.CopyN(f, zeros{}, int64(s.offset)-at); err != nil {
			return err
		}
		if _, err := f.Write(s.data); err != nil {
			return err
		}
		at = int64(s.offset) + int64(len(s.data))
	}
	// Chmod as well, because an existing file keeps its old mode through O_TRUNC.
	return f.Chmod(0o755)
}

// zeros is an endless source of zero bytes, the padding between slices.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
