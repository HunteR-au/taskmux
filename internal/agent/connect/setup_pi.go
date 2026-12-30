package connect

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed plugins/pi.js
var PiPlugin string

// PiDir is where pi keeps its files.
func PiDir() (string, error) {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent"), err
}

func piExtensionPath() (string, error) {
	dir, err := PiDir()
	return filepath.Join(dir, "extensions", "taskmux.js"), err
}

func piSetup(remove bool) (Plan, error) {
	path, err := piExtensionPath()
	if err != nil {
		return Plan{}, err
	}
	if !remove {
		if _, err := programVersion("pi", "pi is not on PATH"); err != nil {
			return Plan{}, err
		}
	}
	return planPi(path, remove)
}

func planPi(path string, remove bool) (Plan, error) {
	p := Plan{after: "Restart pi, or type /reload in it, for this to take effect."}
	if remove {
		p.DeleteFile(path)
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	p.WriteFile(path, PluginFor(PiPlugin, exe))
	return p, nil
}

func piStatus() string {
	path, err := piExtensionPath()
	if err != nil {
		return err.Error()
	}
	return FileStatus("pi", path, func(exe string) string { return PluginFor(PiPlugin, exe) })
}
