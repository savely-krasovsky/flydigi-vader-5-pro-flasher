package out

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableColor turns on the escape sequences of a Windows console. Consoles
// before Windows 10 refuse, and then the output stays plain.
func enableColor(f *os.File) bool {
	h := windows.Handle(f.Fd())

	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}

	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
