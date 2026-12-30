package platform

import (
	"golang.org/x/sys/windows"
)

// LineMode is a console input mode in which you type a line and end it with
// Enter, whatever the mode was.
func LineMode(mode uint32) uint32 {
	mode |= windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT
	return mode &^ windows.ENABLE_VIRTUAL_TERMINAL_INPUT
}

// LineInput makes Enter end a line, and returns how to put the console back.
// psmux and other programs can leave a console in which Enter does not.
func LineInput(in any) (done func()) {
	h, mode, ok := consoleMode(in)
	if !ok || windows.SetConsoleMode(h, LineMode(mode)) != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// KeepInput remembers how the console reads keys, and returns how to put that
// back after programs that change it.
func KeepInput(in any) (done func()) {
	h, mode, ok := consoleMode(in)
	if !ok {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

func consoleMode(file any) (h windows.Handle, mode uint32, ok bool) {
	f, isFile := file.(interface{ Fd() uintptr })
	if !isFile {
		return 0, 0, false
	}
	h = windows.Handle(f.Fd())
	ok = windows.GetConsoleMode(h, &mode) == nil
	return h, mode, ok
}

// OwnScreen makes the console understand codes, and returns how to put that
// back. It is nil when this is not a console.
func OwnScreen(h windows.Handle) (done func()) {
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return nil
	}
	if windows.SetConsoleMode(h, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		return nil
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}
