package wsl

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"taskmux/internal/platform"
)

// State is what was last learned about a distro.
type State struct {
	Distro  string
	At      time.Time
	Running bool
	Snap    *Snapshot // nil when its helper did not answer
	Err     error     // why not
}

var (
	mu     sync.Mutex
	latest = map[string]State{}
)

// Remember keeps what a look at a distro gave, for the parts of taskmux that
// read reports between two such looks.
func Remember(s State) {
	mu.Lock()
	defer mu.Unlock()
	latest[s.Distro] = s
}

// Latest is what is known about a distro, if it was looked at.
func Latest(distro string) (State, bool) {
	mu.Lock()
	defer mu.Unlock()
	s, ok := latest[distro]
	return s, ok
}

// Forget is for tests.
func Forget() {
	mu.Lock()
	defer mu.Unlock()
	latest = map[string]State{}
}

// Proc finds a process of the snapshot.
func (s *Snapshot) Proc(pid uint32) *Proc {
	for i := range s.Procs {
		if s.Procs[i].PID == pid {
			return &s.Procs[i]
		}
	}
	return nil
}

// Under tells whether pid is top, or was started by it.
func (s *Snapshot) Under(pid, top uint32) bool {
	for depth := 0; pid != 0 && depth < 64; depth++ {
		if pid == top {
			return true
		}
		p := s.Proc(pid)
		if p == nil {
			return false
		}
		pid = p.Parent
	}
	return false
}

// Windows is the name that Windows has for a folder of the snapshot's distro,
// or the folder as it is when Windows has none.
func (s *Snapshot) Windows(dir string) string {
	if w := ToWindows(s.Distro, s.Mount, dir); w != "" {
		return w
	}
	return dir
}

// Alive tells whether a process that reported is still there. known is false
// when that cannot be said: nobody looked at the distro yet, its helper did
// not answer, or the report is newer than the last look.
func Alive(distro string, pid uint32, started int64, reported time.Time) (alive, known bool) {
	st, ok := Latest(distro)
	switch {
	case !ok:
		return false, false
	case !st.Running:
		// It may have been started since, with the agent that wrote this.
		return false, reported.Before(st.At.Add(-2 * time.Second))
	case st.Snap == nil:
		return false, false
	}
	if p := st.Snap.Proc(pid); p != nil && p.Start == started {
		return true, true
	}
	return false, reported.Before(st.At.Add(-2 * time.Second))
}

// dataFor is the folder of Windows that a distro's helper reports to.
func dataFor(distro string) (string, error) {
	dir, err := platform.DataDir()
	return filepath.Join(dir, "wsl", distro), err
}

// DataDirs are those folders for every distro that has one, by distro.
func DataDirs() map[string]string {
	dir, err := platform.DataDir()
	if err != nil {
		return nil
	}
	found, _ := filepath.Glob(filepath.Join(dir, "wsl", "*"))
	dirs := map[string]string{}
	for _, d := range found {
		if st, err := os.Stat(d); err == nil && st.IsDir() && ValidName(filepath.Base(d)) {
			dirs[filepath.Base(d)] = d
		}
	}
	return dirs
}
