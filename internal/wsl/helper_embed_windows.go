//go:build embedhelper

package wsl

import (
	"embed"
	"fmt"
)

// build.ps1 puts the Linux builds here before it builds taskmux.exe.
//
//go:embed helper/taskmux-linux-*
var helpers embed.FS

func helperFor(arch string) ([]byte, error) {
	b, err := helpers.ReadFile("helper/taskmux-linux-" + arch)
	if err != nil {
		return nil, fmt.Errorf("this taskmux.exe has no helper for WSL on %s", arch)
	}
	return b, nil
}
