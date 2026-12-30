package connect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

func init() {
	setupInDistro = runInDistro
	showDistros = printDistros
}

// findDistro looks a distro up by the name that the user typed.
func findDistro(list []wsl.Distro, name string) (wsl.Distro, error) {
	var names []string
	for _, d := range list {
		if !d.Usable() {
			continue
		}
		if strings.EqualFold(d.Name, name) {
			return d, nil
		}
		names = append(names, d.Name)
	}
	if len(names) == 0 {
		return wsl.Distro{}, errors.New("WSL has no distro that agents can run in")
	}
	return wsl.Distro{}, fmt.Errorf("WSL has no distro %q that agents can run in; only %s", name, strings.Join(names, ", "))
}

// withHelper lists the distros that can be asked without starting anything:
// the running ones that have the helper.
func withHelper(list []wsl.Distro, installed func(distro string) string) []string {
	var names []string
	for _, d := range list {
		if d.Usable() && d.Running && installed(d.Name) != "" {
			names = append(names, d.Name)
		}
	}
	return names
}

// PutHelper makes sure that a distro has the helper of this taskmux.exe. It
// starts the distro when that is stopped.
func PutHelper(ctx context.Context, distro string) error {
	_, build, err := wsl.Helper()
	have := wsl.Installed(distro)
	if err != nil {
		if have != "" {
			return nil // an older helper is better than none
		}
		return err
	}
	if have == build {
		return nil
	}
	return wsl.Install(ctx, distro)
}

// runInDistro runs the helper's own setup in a distro, in this window. You
// named the distro, so it is started when it is stopped.
func runInDistro(name string, args []string) error {
	ctx := context.Background()
	list, err := wsl.List(ctx)
	if err != nil {
		return err
	}
	d, err := findDistro(list, name)
	if err != nil {
		return err
	}
	if err := PutHelper(ctx, d.Name); err != nil {
		return err
	}
	err = wsl.Run(ctx, d.Name, append([]string{"setup"}, args...)...)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("setup in %s did not finish", d.Name) // the helper has said why
	}
	return err
}

// printDistros shows what is connected in each running distro.
func printDistros() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := wsl.List(ctx)
	if err != nil {
		return // no WSL, so nothing to show
	}
	for _, name := range withHelper(list, wsl.Installed) {
		fmt.Printf("\nWSL: %s\n", name)
		if err := wsl.Run(ctx, name, "setup"); err != nil {
			fmt.Printf("could not be asked: %s\n", platform.CommandError(err))
		}
	}
}

// AskDistro asks the helper in a running distro what is installed and
// connected there. A login shell starts it, as for setup.
func AskDistro(ctx context.Context, distro string) (HostStatus, error) {
	if !wsl.ValidName(distro) {
		return HostStatus{}, fmt.Errorf("%q is not a name that a distro can have", distro)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	out, err := platform.QuietCommand(ctx, bin, "-d", distro, "--cd", "~", "--shell-type", "login", "--", "./"+wsl.HelperPath, "setup", "--json").Output()
	if err != nil {
		return HostStatus{}, fmt.Errorf("the helper in %s: %s", distro, platform.CommandError(err))
	}
	h, err := ParseHostStatus(out)
	if err != nil {
		return h, fmt.Errorf("the helper in %s %w", distro, err)
	}
	return h, nil
}
