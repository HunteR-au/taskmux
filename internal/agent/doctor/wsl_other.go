//go:build !windows

package doctor

import "context"

// checkWSL is for taskmux.exe. The helper in a distro has no doctor.
func checkWSL(ctx context.Context) (mode string, distros []DistroCheck) { return "", nil }
