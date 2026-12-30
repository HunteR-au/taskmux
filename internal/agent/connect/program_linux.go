package connect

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

// windowsMount is where this distro has the drives of Windows, or "" on a
// machine that is not WSL.
func windowsMount() string {
	if h, ok := platform.Host(); ok && h.Mount != "" {
		return h.Mount
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return "/mnt/"
	}
	return ""
}

// findProgram looks for an agent's program on PATH. A program that only a
// shell you type in finds, such as one that nvm installed, counts too: the
// lines for it are in a file that other shells do not read.
func findProgram(name string) (string, error) {
	for _, dir := range ownFolders(os.Getenv("PATH"), windowsMount()) {
		if bin := filepath.Join(dir, name); filepath.IsAbs(bin) && isProgram(bin) {
			return bin, nil
		}
	}
	if bin := shellPrograms()[name]; bin != "" {
		return bin, nil
	}
	return "", exec.ErrNotFound
}

var (
	askShell sync.Once
	inShell  map[string]string
)

// shellPrograms asks a shell like the one you type in where the known
// programs are, once.
func shellPrograms() map[string]string {
	askShell.Do(func() {
		shell := os.Getenv("SHELL")
		if !filepath.IsAbs(shell) {
			shell = "/bin/sh"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// The names are our own, so the shell reads nothing of anyone else's.
		cmd := platform.QuietCommand(ctx, shell, "-ic", "command -v "+strings.Join(knownPrograms(), " "))
		out, _ := cmd.Output() // it fails when one of them is missing
		inShell = map[string]string{}
		for name, bin := range shellAnswer(string(out), windowsMount(), knownPrograms()) {
			if isProgram(bin) {
				inShell[name] = bin
			}
		}
	})
	return inShell
}

// programEnv is the environment to ask a program for its version in. Its
// folder comes first on PATH, because a script of npm starts the node that
// is installed beside it.
func programEnv(bin string) []string {
	return append(os.Environ(), "PATH="+filepath.Dir(bin)+":"+os.Getenv("PATH"))
}

// helperBuild is which build of the helper this is, as taskmux.exe named it.
func helperBuild() string {
	h, _ := platform.Host()
	return h.Helper
}
