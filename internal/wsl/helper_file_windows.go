//go:build !embedhelper

package wsl

import (
	"fmt"
	"os"
	"path/filepath"
)

// helperFor reads the helper from beside taskmux.exe. A taskmux.exe made by
// build.ps1 carries it inside instead.
func helperFor(arch string) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	name := "taskmux-linux-" + arch
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), name))
	if err != nil {
		return nil, fmt.Errorf("this taskmux.exe was built without its helper for WSL; build it with build.ps1, or put %s beside it", name)
	}
	return b, nil
}
