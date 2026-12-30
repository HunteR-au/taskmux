package connect

import (
	"os"
	"path/filepath"
)

// CursorHooks are the events we listen to. None of them can block anything.
var CursorHooks = []string{"sessionStart", "beforeSubmitPrompt", "stop", "sessionEnd"}

type cursorHook struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func CursorFile(exe string) (HookFile, error) {
	exe, err := PlainExe(exe)
	f := HookFile{agent: "cursor", start: `{"version":1}`, entries: map[string]any{}}
	for _, event := range CursorHooks {
		f.entries[event] = cursorHook{exe + " report cursor " + event, 5}
	}
	return f, err
}

func cursorHooksPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".cursor", "hooks.json"), err
}

func cursorSetup(remove bool) (Plan, error) {
	return setupHooks(CursorFile, cursorHooksPath, "cursor-agent", remove, "Restart Cursor CLI for this to take effect.")
}

func cursorStatus() string { return hookStatus(CursorFile, cursorHooksPath) }
