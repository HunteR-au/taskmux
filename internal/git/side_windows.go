package git

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"taskmux/internal/wsl"
)

// distroEnv is the environment for wsl.exe. Git in the distro gets none of
// it, except what SetEnv adds.
func distroEnv() []string {
	return append(Env(), "WSL_UTF8=1", "WSLENV="+os.Getenv("WSLENV"))
}

// pass names a variable in WSLENV, which is how WSL is told to hand it on. A
// variable that is named there without being set arrives empty, so only the
// ones that are set are named. With /p a path of Windows is turned into the
// distro's name for it.
func pass(cmd *exec.Cmd, name string) {
	if strings.EqualFold(name, "GIT_INDEX_FILE") {
		name += "/p"
	}
	for i := len(cmd.Env) - 1; i >= 0; i-- {
		if old, ok := strings.CutPrefix(cmd.Env[i], "WSLENV="); ok {
			cmd.Env[i] = "WSLENV=" + strings.TrimPrefix(old+":"+name, ":")
			return
		}
	}
}

// inDistro runs the git of a distro. The folder is given to git, which stops
// when it is not there.
func (s Side) inDistro(ctx context.Context, dir string, args []string) *exec.Cmd {
	linux := s.Path(dir)
	switch {
	case linux == "":
		return errCommand(errNoPath)
	case !running(s.Distro):
		return errCommand(errStopped(s.Distro))
	}
	cmd := wsl.Command(ctx, s.Distro, append([]string{"git", "-C", linux}, args...)...)
	cmd.Env = distroEnv()
	return cmd
}

func (s Side) shownInDistro(ctx context.Context, dir string, login bool, args []string) *exec.Cmd {
	linux := s.Path(dir)
	switch {
	case linux == "":
		return errCommand(errNoPath)
	case !running(s.Distro):
		return errCommand(errStopped(s.Distro))
	}
	var cmd *exec.Cmd
	if login {
		// wsl.exe gives the rest of its command line to the user's shell as
		// it is, so every argument is quoted for that shell.
		line := "wsl.exe -d " + s.Distro + " --cd / --shell-type login -- git -C " + shellQuote(linux)
		for _, a := range args {
			line += " " + shellQuote(a)
		}
		cmd = exec.CommandContext(ctx, wsl.Exe())
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	} else {
		cmd = exec.CommandContext(ctx, wsl.Exe(), append([]string{"-d", s.Distro, "--cd", "/", "-e", "git", "-C", linux}, args...)...)
	}
	cmd.Env = distroEnv()
	return cmd
}

// shellQuote makes one word of a text for a shell of Linux.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
