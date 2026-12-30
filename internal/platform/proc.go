// Package platform holds the calls that differ between Windows and Linux, and
// other small helpers.
package platform

import (
	"os"
	"strings"
)

type Process struct {
	Parent uint32
	Name   string
}

// ParentOf is the process that started pid, or 0. Windows keeps only the
// number of the parent, and gives that number to another process once the
// parent has ended. Such a process started after pid, so it is not its parent.
func ParentOf(table map[uint32]Process, pid uint32) uint32 {
	parent := table[pid].Parent
	if parent == 0 {
		return 0
	}
	child, known := ProcessStart(pid)
	if older, ok := ProcessStart(parent); known && ok && older > child {
		return 0
	}
	return parent
}

// Ancestor finds the nearest process with this name above pid, and the
// process just below it.
func Ancestor(table map[uint32]Process, pid uint32, name string) (found, child uint32) {
	for depth := 0; depth < 32; depth++ {
		parent := ParentOf(table, pid)
		if parent == 0 {
			break
		}
		if strings.EqualFold(table[parent].Name, name) {
			return parent, pid
		}
		pid = parent
	}
	return 0, 0
}

// IsUnder reports whether pid is top, or was started by it.
func IsUnder(table map[uint32]Process, pid, top uint32) bool {
	for depth := 0; pid != 0 && depth < 32; depth++ {
		if pid == top {
			return true
		}
		pid = ParentOf(table, pid)
	}
	return false
}

// IsCodexServer reports whether a Codex process is a server for windows
// elsewhere, rather than a window itself. If that can't be read, it is assumed.
func IsCodexServer(pid uint32) bool {
	args, err := CommandLine(pid)
	if err != nil {
		return true
	}
	for _, a := range args[min(1, len(args)):] {
		if a == "app-server" {
			return true
		}
	}
	return false
}

// IsUs is true for this process, for the helper that taskmux runs in the
// panes it makes, and for the console's own.
func IsUs(pid uint32, argv []string) bool {
	name := ProgramName(argv[0])
	return pid == uint32(os.Getpid()) || name == "conhost" || name == "openconsole" || name == "taskmux" && len(argv) > 1 && argv[1] == "pane"
}
