package main

import (
	"os"
	"path/filepath"
)

// cursorHooks are the events we listen to. None of them can block anything.
var cursorHooks = []string{"sessionStart", "beforeSubmitPrompt", "stop", "sessionEnd"}

type cursorHook struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func cursorFile(exe string) (hookFile, error) {
	exe, err := plainExe(exe)
	f := hookFile{agent: "cursor", start: `{"version":1}`, entries: map[string]any{}}
	for _, event := range cursorHooks {
		f.entries[event] = cursorHook{exe + " report cursor " + event, 5}
	}
	return f, err
}

func cursorHooksPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".cursor", "hooks.json"), err
}

func cursorSetup(remove bool) (plan, error) {
	return setupHooks(cursorFile, cursorHooksPath, "cursor-agent", remove, "Restart Cursor CLI for this to take effect.")
}

func cursorStatus() string { return hookStatus(cursorFile, cursorHooksPath) }
