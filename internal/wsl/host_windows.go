package wsl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"taskmux/internal/platform"
)

func command(ctx context.Context, args ...string) ([]byte, error) {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	if _, err := os.Stat(bin); err != nil {
		return nil, errors.New("WSL is not installed")
	}
	cmd := platform.QuietCommand(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	out, err := cmd.Output()
	return text(out), err
}

// text reads what wsl.exe prints about itself, which older versions write
// with two bytes for every character.
func text(b []byte) []byte {
	if !bytes.Contains(b, []byte{0}) {
		return b
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return []byte(string(utf16.Decode(u)))
}

// List asks WSL for its distros. It starts none of them.
func List(ctx context.Context) ([]Distro, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := command(ctx, "--list", "--verbose")
	if err != nil {
		return nil, fmt.Errorf("wsl --list: %s", platform.CommandError(err))
	}
	return ParseList(string(out)), nil
}

// in runs the helper in a distro. The folder is the home folder, so that the
// command line needs nothing that a shell would have to fill in.
func in(ctx context.Context, distro string, stdin io.Reader, args ...string) ([]byte, error) {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	cmd := platform.QuietCommand(ctx, bin, append([]string{"-d", distro, "--cd", "~", "-e", HelperPath}, args...)...)
	cmd.Stdin = stdin
	return cmd.Output()
}

// Helper is the Linux build of taskmux for this machine, and a name for that
// build.
func Helper() ([]byte, string, error) {
	helperOnce.Do(func() {
		helperBytes, helperErr = helperFor(runtime.GOARCH)
		if helperErr == nil {
			sum := sha256.Sum256(helperBytes)
			helperHash = hex.EncodeToString(sum[:8])
		}
	})
	return helperBytes, helperHash, helperErr
}

var (
	helperOnce  sync.Once
	helperBytes []byte
	helperHash  string
	helperErr   error
)

// Installed is the build of the helper that was last put into a distro, or "".
func Installed(distro string) string {
	dir, err := dataFor(distro)
	if err != nil {
		return ""
	}
	b, _ := os.ReadFile(filepath.Join(dir, "helper"))
	return strings.TrimSpace(string(b))
}

// Forgotten notes that a distro has lost its helper, so that the next Install
// puts it there again.
func Forgotten(distro string) {
	if dir, err := dataFor(distro); err == nil {
		_ = os.Remove(filepath.Join(dir, "helper"))
	}
}

// Install puts the helper into a running distro and tells it where
// taskmux.exe is. Nothing else in the distro is changed.
func Install(ctx context.Context, distro string) error {
	if !ValidName(distro) {
		return fmt.Errorf("%q is not a name that a distro can have", distro)
	}
	helper, hash, err := Helper()
	if err != nil {
		return err
	}
	data, err := dataFor(distro)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	defer platform.Lock("taskmux-wsl-install")()
	if Installed(distro) == hash {
		return nil // another taskmux did it meanwhile
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := os.MkdirAll(filepath.Join(data, "sessions"), 0o700); err != nil {
		return err
	}
	// The new file takes the place of the old one in one step, so a hook that
	// runs right now keeps the one it has.
	dir, name := filepath.ToSlash(filepath.Dir(HelperPath)), filepath.Base(HelperPath)
	script := fmt.Sprintf("mkdir -p %[1]s && cd %[1]s && cat > %[2]s.new && chmod 755 %[2]s.new && sha256sum %[2]s.new && mv -f %[2]s.new %[2]s", dir, name)
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	cmd := platform.QuietCommand(ctx, bin, "-d", distro, "--cd", "~", "-e", "sh", "-c", script)
	cmd.Stdin = bytes.NewReader(helper)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("putting the helper into %s: %s", distro, platform.CommandError(err))
	}
	sum := sha256.Sum256(helper)
	if !strings.HasPrefix(strings.TrimSpace(string(out)), hex.EncodeToString(sum[:])) {
		return fmt.Errorf("the helper did not arrive whole in %s", distro)
	}
	b, err := json.Marshal(HostSetup{Distro: distro, Data: data, Exe: exe, Helper: hash})
	if err != nil {
		return err
	}
	if _, err := in(ctx, distro, bytes.NewReader(b), "host"); err != nil {
		return fmt.Errorf("the helper in %s: %s", distro, platform.CommandError(err))
	}
	return platform.WriteFile(filepath.Join(data, "helper"), []byte(hash+"\n"))
}

// Ask gets a snapshot from the helper in a running distro.
func Ask(ctx context.Context, distro string) (*Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := in(ctx, distro, nil, "snapshot")
	if err != nil {
		return nil, fmt.Errorf("the helper in %s: %s", distro, platform.CommandError(err))
	}
	var s Snapshot
	if err := json.Unmarshal(out, &s); err != nil {
		return nil, fmt.Errorf("the helper in %s gave an answer that cannot be read", distro)
	}
	s.Distro = distro // as Windows calls it, whatever the distro says
	if s.Mount == "" {
		s.Mount = DefaultMount
	}
	return &s, nil
}

// Run runs the helper in a distro, in this window. A login shell starts it,
// so that it finds the agents that are installed for the user.
func Run(ctx context.Context, distro string, args ...string) error {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	all := append([]string{"-d", distro, "--cd", "~", "--shell-type", "login", "--", "./" + HelperPath}, args...)
	cmd := platform.QuietCommand(ctx, bin, all...)
	cmd.SysProcAttr = nil // it talks to the user in this window
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Folders lists the current folders of the programs in a running distro,
// without the helper: for a distro that has none, when all that matters is
// whether something is in a folder that is about to go.
func Folders(ctx context.Context, distro string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	out, err := platform.QuietCommand(ctx, bin, "-d", distro, "--cd", "/", "-e", "sh", "-c", "for p in /proc/[0-9]*; do readlink $p/cwd; done; true").Output()
	if err != nil {
		return nil, fmt.Errorf("WSL: %s could not be asked: %s", distro, platform.CommandError(err))
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n"), nil
}
