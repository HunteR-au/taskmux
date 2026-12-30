package wsl

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"taskmux/internal/platform"
)

// Exe is where wsl.exe is.
func Exe() string { return filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe") }

// Command runs a program in a distro, without a shell: every argument arrives
// as it is, and what it reads and prints is not changed on the way. The
// environment does not go along, except for what WSLENV names.
//
// The folder is not given to wsl.exe: when it cannot go there it says so, and
// then runs the program somewhere else.
func Command(ctx context.Context, distro string, argv ...string) *exec.Cmd {
	cmd := platform.QuietCommand(ctx, Exe(), append([]string{"-d", distro, "--cd", "/", "-e"}, argv...)...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	return cmd
}

var (
	listMu sync.Mutex
	listed []Distro
	listAt time.Time
)

// Listed is List, asked at most every few seconds.
func Listed() []Distro {
	listMu.Lock()
	defer listMu.Unlock()
	if time.Since(listAt) > 3*time.Second {
		listed, _ = List(context.Background())
		listAt = time.Now()
	}
	return listed
}

// IsRunning tells whether a distro runs, without starting it. Reading a
// folder on the share of one that does not would start it.
func IsRunning(distro string) bool {
	if st, ok := Latest(distro); ok && time.Since(st.At) < 5*time.Second {
		return st.Running
	}
	for _, d := range Listed() {
		if strings.EqualFold(d.Name, distro) {
			return d.Running
		}
	}
	return false
}

// Any is the distro to use when nothing says which: the default one when it
// runs, or else one that does, or else one that would have to be started. It
// is "" when there is none to work in.
func Any() string {
	running, stopped := "", ""
	for _, d := range Listed() {
		switch {
		case !d.Usable():
		case d.Running && d.Default:
			return d.Name
		case d.Running && running == "":
			running = d.Name
		case !d.Running && (stopped == "" || d.Default):
			stopped = d.Name
		}
	}
	if running != "" {
		return running
	}
	return stopped
}
