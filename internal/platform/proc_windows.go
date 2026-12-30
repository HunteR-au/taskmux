// Package platform holds Windows calls and other small helpers.
package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// QuietCommand runs a helper program without a console window, so it can
// neither flash one up nor change the settings of ours.
//
// A program that is started through a .cmd file runs under cmd.exe. Ending
// cmd.exe leaves the program itself running with our pipe open, and without
// WaitDelay reading its output would then wait for good.
func QuietCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

type Process struct {
	Parent uint32
	Name   string
}

// Processes lists every running process.
func Processes() (map[uint32]Process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	table := map[uint32]Process{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		table[e.ProcessID] = Process{e.ParentProcessID, windows.UTF16ToString(e.ExeFile[:])}
	}
	return table, nil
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

func CommandLine(pid uint32) ([]string, error) {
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

// ConsoleHost identifies the console that a program runs in, or returns 0.
// Every pane has a console of its own, which all programs in it share. Unlike
// the parent process, this cannot get lost: Git Bash starts scripts through a
// process that is gone right afterwards.
func ConsoleHost(pid uint32) uint32 {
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

// LockReports makes hooks that run at the same moment take turns.
func LockReports() (unlock func()) { return Lock("taskmux-report") }

// Lock makes the programs that ask for the same name take turns, for at most
// two seconds each.
func Lock(lock string) (unlock func()) {
	name, _ := windows.UTF16PtrFromString(`Local\` + lock)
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

// ProcessStart returns when a process started, and whether it is running.
func ProcessStart(pid uint32) (int64, bool) {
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

// ImagePath is the full path of the .exe that a process runs, or "".
func ImagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// IsUs is true for this process, for the helper that taskmux runs in the
// panes it makes, and for the console's own.
func IsUs(pid uint32, argv []string) bool {
	name := ProgramName(argv[0])
	return pid == uint32(os.Getpid()) || name == "conhost" || name == "openconsole" || name == "taskmux" && len(argv) > 1 && argv[1] == "pane"
}

// ProcessFolder is the current folder of a process, or "". Windows has no
// call for it, so it is read from where the process keeps it.
func ProcessFolder(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	read := func(at, to unsafe.Pointer, size uintptr) bool {
		var n uintptr
		return at != nil && windows.ReadProcessMemory(h, uintptr(at), (*byte)(to), size, &n) == nil && n == size
	}
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
		return ""
	}
	var peb windows.PEB
	var params windows.RTL_USER_PROCESS_PARAMETERS
	if !read(unsafe.Pointer(info.PebBaseAddress), unsafe.Pointer(&peb), unsafe.Sizeof(peb)) ||
		!read(unsafe.Pointer(peb.ProcessParameters), unsafe.Pointer(&params), unsafe.Sizeof(params)) {
		return ""
	}
	path := params.CurrentDirectory.DosPath
	if path.Length == 0 || path.Length%2 != 0 {
		return ""
	}
	buf := make([]uint16, path.Length/2)
	if !read(unsafe.Pointer(path.Buffer), unsafe.Pointer(&buf[0]), uintptr(path.Length)) {
		return ""
	}
	dir := windows.UTF16ToString(buf)
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Clean(dir)
}
