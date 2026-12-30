package inside

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// paneJob is the part of a pane's job that the helper does: a program in a
// folder, with some variables. taskmux.exe packs it, see worktree.PaneJob.
type paneJob struct {
	Run []string          `json:"run"`
	Env map[string]string `json:"env"`
	Dir string            `json:"dir"`
}

// RunPane is what a pane of a new worktree runs when its agent lives in this
// distro: the agent, and then a shell, so that the pane stays open. The job
// is one argument, so that no shell on the way can change the task in it.
func RunPane(args []string) error {
	var j paneJob
	if len(args) != 1 {
		return errors.New("pane is used by taskmux new")
	}
	b, err := base64.RawURLEncoding.DecodeString(args[0])
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err != nil {
		return errors.New("pane is used by taskmux new")
	}
	for name, value := range j.Env {
		_ = os.Setenv(name, value)
	}
	shell := loginShell()
	if len(j.Run) > 0 {
		// The agent must not start anywhere but in its worktree.
		if err := os.Chdir(j.Dir); err != nil {
			fmt.Printf("taskmux: %v, so this was not started: %s\n", err, j.Run[0])
		} else {
			runAgent(shell, j.Run)
		}
	} else if j.Dir != "" {
		_ = os.Chdir(j.Dir)
	}
	// The shell takes our place, as a login shell.
	return syscall.Exec(shell, []string{"-" + filepath.Base(shell)}, os.Environ())
}

// loginShell is the shell that the user of this distro has chosen.
func loginShell() string {
	if s := os.Getenv("SHELL"); executable(s) {
		return s
	}
	if f, err := os.Open("/etc/passwd"); err == nil {
		defer f.Close()
		uid := strconv.Itoa(os.Getuid())
		for lines := bufio.NewScanner(f); lines.Scan(); {
			if p := strings.Split(lines.Text(), ":"); len(p) == 7 && p[2] == uid && executable(p[6]) {
				return p[6]
			}
		}
	}
	return "/bin/sh"
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && filepath.IsAbs(path) && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// throughShell is how each kind of shell starts a program with arguments that
// it leaves as they are.
func throughShell(shell string) (script string, ok bool) {
	switch filepath.Base(shell) {
	case "bash", "zsh", "sh", "dash", "ash", "ksh":
		return `exec "$@"`, true
	case "fish":
		return `exec $argv`, true
	}
	return "", false
}

// agentCommand starts an agent the way the user's shell would find it. Many
// are installed where only a shell that is set up knows of them: one for
// logging in, or only one for typing in. The arguments are never part of a
// command line that a shell reads.
func agentCommand(shell string, run []string) *exec.Cmd {
	script, ok := throughShell(shell)
	if !ok {
		return exec.Command(run[0], run[1:]...)
	}
	args := func(options string) []string {
		a := []string{options, script}
		if !strings.Contains(script, "argv") {
			a = append(a, "taskmux") // its $0
		}
		return append(a, run...)
	}
	// Asking costs a moment, and a shell for typing in can do more at its
	// start than is wanted here, so that one comes last.
	if found(shell, "-lc", run[0]) || !found(shell, "-lic", run[0]) {
		return exec.Command(shell, args("-lc")...)
	}
	return exec.Command(shell, args("-lic")...)
}

// found asks a shell whether it knows a program.
func found(shell, options, program string) bool {
	cmd := exec.Command(shell, options, `command -v "$0" >/dev/null 2>&1`, program)
	if filepath.Base(shell) == "fish" {
		cmd = exec.Command(shell, options, `command -v $argv[1] >/dev/null 2>&1`, program)
	}
	return cmd.Run() == nil
}

func runAgent(shell string, run []string) {
	// Ctrl+C is for the agent. A signal that is only noted does not end us,
	// and the agent starts without that.
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	defer signal.Stop(c)
	cmd := agentCommand(shell, run)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	takeTerminal()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		fmt.Printf("taskmux: %s was not started: %v\n", run[0], err)
	}
}

// takeTerminal makes this process the one that the terminal listens to
// again. A shell for typing in takes that for itself and for what it starts,
// and the next shell would wait for it for good.
func takeTerminal() {
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		if unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCSPGRP, unix.Getpgrp()) == nil {
			return
		}
	}
}
