//go:build windows

package rescuecmd

import (
	"os"
	"syscall"
	"unsafe"
)

// The console call is made through syscall, not golang.org/x/sys/windows, because that package
// links net and the command links no network code.
var getConsoleScreenBufferInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleScreenBufferInfo")

type coord struct{ x, y int16 }

type smallRect struct{ left, top, right, bottom int16 }

// consoleScreenBufferInfo is CONSOLE_SCREEN_BUFFER_INFO.
type consoleScreenBufferInfo struct {
	size              coord
	writePosition     coord // where the console writes next; read nowhere, it holds its place in the layout
	attributes        uint16
	window            smallRect
	maximumWindowSize coord
}

// termWidth is the width of the console f is, or 0 when it is not one.
func termWidth(f *os.File) int {
	var info consoleScreenBufferInfo
	ok, _, _ := getConsoleScreenBufferInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0
	}
	return int(info.window.right-info.window.left) + 1
}
