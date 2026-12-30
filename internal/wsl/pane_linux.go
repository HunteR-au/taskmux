package wsl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"taskmux/internal/platform"
)

// A shell that wsl.exe opens runs below a process of WSL's own, which has a
// socket for starting programs of Windows. A program started through that
// socket is a child of that wsl.exe, in the pane's own environment. So
// taskmux.exe, started this way, knows the pane.

// sessionOf is the process of WSL above pid that has such a socket, or 0.
func sessionOf(table map[uint32]platform.Process, pid uint32) uint32 {
	for depth := 0; pid > 1 && depth < 64; depth++ {
		if _, err := os.Stat(interopSocket(pid)); err == nil {
			return pid
		}
		pid = table[pid].Parent
	}
	return 0
}

func interopSocket(pid uint32) string { return fmt.Sprintf("/run/WSL/%d_interop", pid) }

// PaneOf is the psmux pane that a process runs in, or nil.
func PaneOf(pid uint32) *PaneRef {
	table, err := platform.Processes()
	if err != nil {
		return nil
	}
	return NewPaneFinder(table).Of(pid)
}

// PaneFinder looks up the panes of many processes, asking Windows once for
// each shell that wsl.exe opened.
type PaneFinder struct {
	table map[uint32]platform.Process
	host  platform.HostInfo
	ok    bool
	known map[uint32]*PaneRef
}

func NewPaneFinder(table map[uint32]platform.Process) *PaneFinder {
	f := &PaneFinder{table: table, known: map[uint32]*PaneRef{}}
	f.host, f.ok = platform.Host()
	return f
}

func (f *PaneFinder) Of(pid uint32) *PaneRef {
	top := sessionOf(f.table, pid)
	if top == 0 || !f.ok || f.host.Exe == "" {
		return nil
	}
	if p, done := f.known[top]; done {
		return p
	}
	p := f.ask(top)
	f.known[top] = p
	return p
}

// ask starts taskmux.exe through the socket, or reads what it said before.
// The answer holds for as long as that process of WSL lives.
func (f *PaneFinder) ask(top uint32) *PaneRef {
	started, alive := platform.ProcessStart(top)
	if !alive {
		return nil
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("taskmux-%d", os.Getuid()))
	cache := filepath.Join(dir, fmt.Sprintf("pane-%d-%d", top, started))
	var p *PaneRef
	// /tmp is everybody's: an answer counts only from a folder of our own.
	ours := false
	if st, err := os.Lstat(dir); err == nil && st.IsDir() && st.Mode().Perm()&0o077 == 0 {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) == os.Getuid() {
			ours = true
		}
	}
	if b, err := os.ReadFile(cache); ours && err == nil && json.Unmarshal(b, &p) == nil {
		return p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.host.Exe, "where")
	cmd.Env = append(os.Environ(), "WSL_INTEROP="+interopSocket(top))
	cmd.Dir = "/" // a folder that Windows can always be given
	out, err := cmd.Output()
	if err != nil || json.Unmarshal(out, &p) != nil {
		return nil // not kept: Windows may answer the next time
	}
	if os.MkdirAll(dir, 0o700) == nil && (ours || os.Chmod(dir, 0o700) == nil) {
		_ = platform.WriteFile(cache, out)
		forgetPanes(dir, f.table)
	}
	return p
}

// forgetPanes removes the answers for shells that have closed.
func forgetPanes(dir string, table map[uint32]platform.Process) {
	old, _ := filepath.Glob(filepath.Join(dir, "pane-*"))
	for _, p := range old {
		var pid uint32
		var started int64
		if _, err := fmt.Sscanf(filepath.Base(p), "pane-%d-%d", &pid, &started); err != nil {
			continue
		}
		if at, alive := platform.ProcessStart(pid); !alive || at != started {
			_ = os.Remove(p)
		}
	}
}
