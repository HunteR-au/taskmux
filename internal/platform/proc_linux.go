package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// QuietCommand runs a helper program. Linux has no window to keep away.
func QuietCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// stat reads what /proc/<pid>/stat says after the name, which can itself
// contain spaces and brackets: the state, the parent, and so on.
func stat(pid uint32) (name string, fields []string, ok bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", nil, false
	}
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return "", nil, false
	}
	return string(b[open+1 : end]), strings.Fields(string(b[end+1:])), true
}

// Processes lists every running process that this user can see.
func Processes() (map[uint32]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	table := map[uint32]Process{}
	for _, e := range entries {
		n, err := strconv.ParseUint(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		name, f, ok := stat(uint32(n))
		if !ok || len(f) < 2 {
			continue
		}
		parent, _ := strconv.ParseUint(f[1], 10, 32)
		// The kernel cuts a name off at 15 characters.
		if len(name) == 15 {
			if exe := filepath.Base(ImagePath(uint32(n))); strings.HasPrefix(exe, name) {
				name = exe
			}
		}
		table[uint32(n)] = Process{uint32(parent), name}
	}
	return table, nil
}

func CommandLine(pid uint32) ([]string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New("no command line")
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00"), nil
}

// ConsoleHost has no meaning on Linux.
func ConsoleHost(pid uint32) uint32 { return 0 }

// Terminal is the number of the terminal that a process has, or 0.
func Terminal(pid uint32) int {
	_, f, ok := stat(pid)
	if !ok || len(f) < 5 {
		return 0
	}
	n, _ := strconv.Atoi(f[4])
	return n
}

// LockReports makes hooks that run at the same moment take turns.
func LockReports() (unlock func()) { return Lock("taskmux-report") }

// Lock makes the programs that ask for the same name take turns, for at most
// two seconds each.
func Lock(lock string) (unlock func()) {
	f, err := os.OpenFile(filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d.lock", lock, os.Getuid())), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	for began := time.Now(); time.Since(began) < 2*time.Second; time.Sleep(10 * time.Millisecond) {
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			break
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}

// ProcessStart returns when a process started, and whether it is running. The
// time is in the kernel's ticks since it started, which is all that is needed
// to tell two processes with the same number apart.
func ProcessStart(pid uint32) (int64, bool) {
	_, f, ok := stat(pid)
	if !ok || len(f) < 20 || f[0] == "Z" {
		return 0, false
	}
	at, err := strconv.ParseInt(f[19], 10, 64)
	return at, err == nil
}

// ImagePath is the full path of the program that a process runs, or "".
func ImagePath(pid uint32) string {
	p, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(p, " (deleted)")
}

// ProcessFolder is the current folder of a process, or "".
func ProcessFolder(pid uint32) string {
	p, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	if err != nil || !filepath.IsAbs(p) {
		return ""
	}
	return strings.TrimSuffix(p, " (deleted)")
}

// LineInput and KeepInput are for consoles of Windows.
func LineInput(in any) (done func()) { return func() {} }
func KeepInput(in any) (done func()) { return func() {} }

// ShortPath is for paths of Windows.
func ShortPath(path string) string { return path }

// HostInfo is what taskmux.exe tells the helper that it puts into a distro.
type HostInfo struct {
	Distro string `json:"distro"`
	Data   string `json:"data"`   // the folder of Windows to report to, as this distro calls it
	Exe    string `json:"exe"`    // taskmux.exe, likewise
	Mount  string `json:"mount"`  // where the drives of Windows are, such as /mnt/
	Helper string `json:"helper"` // which build of the helper this is
}

// HostFile is where the helper keeps that.
func HostFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "taskmux", "host.json"), err
}

// Host reads it. Without it, this is a plain Linux machine.
func Host() (HostInfo, bool) {
	var h HostInfo
	path, err := HostFile()
	if err != nil {
		return h, false
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &h) != nil || h.Data == "" {
		return HostInfo{}, false
	}
	return h, true
}

func dataDir() (string, error) {
	if h, ok := Host(); ok {
		return h.Data, nil
	}
	return LocalDir()
}
