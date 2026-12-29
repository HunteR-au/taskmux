package main

import (
	"os"
	"path/filepath"
)

// geminiHooks are the events we listen to. BeforeTool is left out: it comes
// before the permission prompt, and slows down every tool.
var geminiHooks = []string{"SessionStart", "BeforeAgent", "AfterTool", "AfterAgent", "Notification", "SessionEnd"}

func geminiFile(exe string) (hookFile, error) {
	exe, err := plainExe(exe)
	f := hookFile{agent: "gemini", entries: map[string]any{}}
	for _, event := range geminiHooks {
		f.entries[event] = hookGroup{Hooks: []hookCommand{{Name: "taskmux", Type: "command", Command: exe + " report gemini " + event, Timeout: 5000}}}
	}
	return f, err
}

func geminiSettings() (string, error) {
	home := os.Getenv("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(home, ".gemini", "settings.json"), nil
}

func geminiSetup(remove bool) (plan, error) {
	return setupHooks(geminiFile, geminiSettings, "gemini", remove, "Restart Gemini CLI for this to take effect.")
}

func geminiStatus() string { return hookStatus(geminiFile, geminiSettings) }
