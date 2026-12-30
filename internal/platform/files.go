package platform

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// DataDir is where sessions report to. On Windows that is in the home folder
// rather than %LOCALAPPDATA%, because Windows gives programs started by some
// packaged apps a private copy of that one. In a distro of WSL it is a folder
// of Windows, so that taskmux.exe can read it without starting anything.
func DataDir() (string, error) {
	if d := os.Getenv("TASKMUX_DATA"); d != "" {
		return d, nil
	}
	return dataDir()
}

// LocalDir is for what belongs to this machine alone, such as the copies that
// setup keeps of config files. In a distro of WSL that is the distro.
func LocalDir() (string, error) {
	if d := os.Getenv("TASKMUX_DATA"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".taskmux"), nil
}

// WriteFile replaces a file in one step, so that readers never see half of it.
func WriteFile(path string, b []byte) error {
	// A file that is a link, into a dotfiles repo for example, stays one:
	// what it points to is replaced.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".taskmux-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	// Windows refuses while another program has the old file open.
	for try := 0; err == nil; try++ {
		if err = os.Rename(tmp.Name(), path); err == nil || try == 10 {
			return err
		}
		err = nil
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// CommandError prefers what the command printed over "exit status 1".
func CommandError(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if msg := Clean(string(ee.Stderr)); msg != "" {
			return msg
		}
	}
	return strings.TrimSpace(err.Error())
}

// Clean makes text from another program safe to print: no control or
// invisible formatting characters, and no line breaks.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func ProgramName(exe string) string {
	return strings.TrimSuffix(strings.ToLower(path.Base(strings.ReplaceAll(exe, `\`, "/"))), ".exe")
}
