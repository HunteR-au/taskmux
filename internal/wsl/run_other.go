//go:build !windows

package wsl

// IsRunning is for Windows, which is where distros are looked at from.
func IsRunning(distro string) bool { return false }

func Any() string { return "" }
