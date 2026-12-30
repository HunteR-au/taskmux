//go:build !windows

package discover

import (
	"context"

	"taskmux/internal/platform"
)

// Only taskmux.exe looks into distros of WSL.
func wslInUse(map[uint32]platform.Process) bool { return false }

func (s *Snapshot) askWSL(context.Context) []error { return nil }

func (s *Snapshot) addWSL(context.Context, map[uint32]platform.Process) []error { return nil }
