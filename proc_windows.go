package main

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// quietCommand runs a helper program without a console window, so it can
// neither flash one up nor change the settings of ours.
func quietCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

type process struct {
	parent uint32
	name   string
}

// processes lists every running process.
func processes() (map[uint32]process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	table := map[uint32]process{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		table[e.ProcessID] = process{e.ParentProcessID, windows.UTF16ToString(e.ExeFile[:])}
	}
	return table, nil
}

// ancestor finds the nearest process with this name above pid, and the
// process just below it.
func ancestor(table map[uint32]process, pid uint32, name string) (found, child uint32) {
	for depth := 0; depth < 32; depth++ {
		parent := table[pid].parent
		if parent == 0 {
			break
		}
		if strings.EqualFold(table[parent].name, name) {
			return parent, pid
		}
		pid = parent
	}
	return 0, 0
}

// isUnder reports whether pid is top, or was started by it.
func isUnder(table map[uint32]process, pid, top uint32) bool {
	for depth := 0; pid != 0 && depth < 32; depth++ {
		if pid == top {
			return true
		}
		pid = table[pid].parent
	}
	return false
}

// isCodexServer reports whether a Codex process is a server for windows
// elsewhere, rather than a window itself. If that can't be read, it is assumed.
func isCodexServer(pid uint32) bool {
	args, err := commandLine(pid)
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

func commandLine(pid uint32) ([]string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint64, 1024) // aligned for the header
	for {
		size := uint32(len(buf) * 8)
		var need uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &need)
		if err == nil {
			break
		}
		if need <= size {
			return nil, err
		}
		buf = make([]uint64, need/8+1)
	}
	return windows.DecomposeCommandLine((*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String())
}

// consoleHost identifies the console that a program runs in, or returns 0.
// Every pane has a console of its own, which all programs in it share. Unlike
// the parent process, this cannot get lost: Git Bash starts scripts through a
// process that is gone right afterwards.
func consoleHost(pid uint32) uint32 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var host uintptr
	if windows.NtQueryInformationProcess(h, windows.ProcessConsoleHostProcess, unsafe.Pointer(&host), uint32(unsafe.Sizeof(host)), nil) != nil {
		return 0
	}
	return uint32(host &^ 3) // the low bits are flags
}

// lockReports makes hooks that run at the same moment take turns.
func lockReports() (unlock func()) {
	name, _ := windows.UTF16PtrFromString(`Local\taskmux-report`)
	runtime.LockOSThread() // a mutex belongs to a thread
	h, _ := windows.CreateMutex(nil, false, name)
	if h != 0 {
		_, _ = windows.WaitForSingleObject(h, 2000)
	}
	return func() {
		if h != 0 {
			_ = windows.ReleaseMutex(h)
			_ = windows.CloseHandle(h)
		}
		runtime.UnlockOSThread()
	}
}

// processStart returns when a process started, and whether it is running.
func processStart(pid uint32) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	const stillActive = 259
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != stillActive {
		return 0, false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0, false
	}
	return created.Nanoseconds(), true
}
