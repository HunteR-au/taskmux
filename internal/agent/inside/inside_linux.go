// Package inside is the part of taskmux that runs in a distro of WSL, as a
// helper of taskmux.exe.
package inside

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// Snapshot tells everything that taskmux.exe wants to know about this distro.
func Snapshot(ctx context.Context) wsl.Snapshot {
	host, _ := platform.Host()
	home, _ := os.UserHomeDir()
	snap := wsl.Snapshot{Helper: host.Helper, Distro: os.Getenv("WSL_DISTRO_NAME"), Home: home, Mount: host.Mount}
	table, err := platform.Processes()
	if err != nil {
		return snap
	}
	panes := wsl.NewPaneFinder(table)
	self := uint32(os.Getpid())
	claude := ""
	for pid, proc := range table {
		if pid == self {
			continue
		}
		start, alive := platform.ProcessStart(pid)
		if !alive {
			continue
		}
		p := wsl.Proc{PID: pid, Parent: proc.Parent, Start: start, Name: proc.Name, Cwd: platform.ProcessFolder(pid), TTY: platform.Terminal(pid)}
		p.Argv, _ = platform.CommandLine(pid)
		// npm installs an agent as a link in a bin folder. Only what the link
		// points to says which package the script is from, and taskmux.exe
		// cannot follow links here.
		if names.IsInterpreter(platform.ProgramName(proc.Name)) {
			for i := 1; i < len(p.Argv) && i < 16; i++ {
				if strings.HasPrefix(p.Argv[i], "/") {
					if real, err := filepath.EvalSymlinks(p.Argv[i]); err == nil {
						p.Argv[i] = real
					}
				}
			}
		}
		if p.TTY != 0 {
			p.Pane = panes.Of(pid)
		}
		if platform.ProgramName(proc.Name) == "claude" && claude == "" {
			claude = platform.ImagePath(pid)
		}
		snap.Procs = append(snap.Procs, p)
	}
	// Claude Code is asked only when it runs, with the program that runs: the
	// helper is not started by a shell that would know where it is installed.
	if claude != "" {
		a, err := discover.AskClaude(ctx, claude)
		if err != nil {
			snap.ClaudeErr = platform.Clean(err.Error())
		} else {
			snap.Claude, _ = json.Marshal(a)
		}
	}
	return snap
}

// SetHost keeps what taskmux.exe says about itself, in this distro's own
// names for the folders of Windows.
func SetHost(in io.Reader) error {
	var s wsl.HostSetup
	if err := json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&s); err != nil {
		return err
	}
	if !wsl.ValidName(s.Distro) || s.Data == "" || s.Exe == "" {
		return errors.New("host is used by taskmux.exe")
	}
	h := platform.HostInfo{Distro: s.Distro, Helper: s.Helper}
	var err error
	if h.Data, err = linuxPath(s.Data); err != nil {
		return err
	}
	if h.Exe, err = linuxPath(s.Exe); err != nil {
		return err
	}
	drive, err := linuxPath(`C:\`)
	if err != nil {
		return err
	}
	h.Mount = strings.TrimSuffix(strings.TrimSuffix(drive, "/"), "c")
	if err := os.MkdirAll(filepath.Join(h.Data, "sessions"), 0o700); err != nil {
		return fmt.Errorf("cannot write to %s, the folder of Windows that reports go to: %w", h.Data, err)
	}
	file, err := platform.HostFile()
	if err != nil {
		return err
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return platform.WriteFile(file, b)
}

// linuxPath asks WSL what it calls a folder of Windows, which depends on the
// distro's settings.
func linuxPath(windows string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "wslpath", "-u", windows).Output()
	p := strings.TrimRight(string(out), "\r\n")
	if err != nil || !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("wslpath does not know %s", windows)
	}
	return p, nil
}

// ToWindows hands a command to taskmux.exe, which does everything that needs
// psmux.
func ToWindows(args []string) error {
	host, ok := platform.Host()
	if !ok || host.Exe == "" {
		return errors.New("this is the helper that taskmux.exe keeps in a distro of WSL; it only knows report, setup and snapshot")
	}
	cmd := exec.Command(host.Exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		os.Exit(ee.ExitCode())
	}
	return err
}
