package main

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed plugins/pi.js
var piPlugin string

func piExtensionPath() (string, error) {
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".pi", "agent")
	}
	return filepath.Join(dir, "extensions", "taskmux.js"), nil
}

func piSetup(remove bool) (plan, error) {
	path, err := piExtensionPath()
	if err != nil {
		return plan{}, err
	}
	if !remove {
		if _, err := programVersion("pi", "pi is not on PATH"); err != nil {
			return plan{}, err
		}
	}
	return planPi(path, remove)
}

func planPi(path string, remove bool) (plan, error) {
	p := plan{after: "Restart pi, or type /reload in it, for this to take effect."}
	if remove {
		p.deleteFile(path)
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	p.writeFile(path, pluginFor(piPlugin, exe))
	return p, nil
}

func piStatus() string {
	path, err := piExtensionPath()
	if err != nil {
		return err.Error()
	}
	return fileStatus("pi", path, func(exe string) string { return pluginFor(piPlugin, exe) })
}
