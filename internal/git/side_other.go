//go:build !windows

package git

import (
	"context"
	"errors"
	"os/exec"
)

var errNotWindows = errors.New("only taskmux.exe runs the git of a distro")

func (s Side) inDistro(ctx context.Context, dir string, args []string) *exec.Cmd {
	return errCommand(errNotWindows)
}

func (s Side) shownInDistro(ctx context.Context, dir string, login bool, args []string) *exec.Cmd {
	return errCommand(errNotWindows)
}

func pass(cmd *exec.Cmd, name string) {}
