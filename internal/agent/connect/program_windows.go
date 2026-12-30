package connect

import "os/exec"

// findProgram looks for an agent's program on PATH.
func findProgram(name string) (string, error) { return exec.LookPath(name) }

// programEnv is the environment to ask a program for its version in.
func programEnv(bin string) []string { return nil }

// helperBuild is for the helper in a distro of WSL.
func helperBuild() string { return "" }
