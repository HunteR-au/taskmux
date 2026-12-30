package platform

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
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

// ShortPath is the name that Windows keeps for a file for old programs, which
// has no spaces. It is the path itself when there is none.
func ShortPath(path string) string {
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_PATH)
	if n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf))); err == nil && int(n) < len(buf) {
		return windows.UTF16ToString(buf[:n])
	}
	return path
}

func dataDir() (string, error) { return LocalDir() }
