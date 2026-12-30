package connect

import (
	"os"
	"path/filepath"
)

// GeminiHooks are the events we listen to. BeforeTool is left out: it comes
// before the permission prompt, and slows down every tool.
var GeminiHooks = []string{"SessionStart", "BeforeAgent", "AfterTool", "AfterAgent", "Notification", "SessionEnd"}

func GeminiFile(exe string) (HookFile, error) {
	exe, err := PlainExe(exe)
	f := HookFile{agent: "gemini", entries: map[string]any{}}
	for _, event := range GeminiHooks {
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

func geminiSetup(remove bool) (Plan, error) {
	return setupHooks(GeminiFile, geminiSettings, "gemini", remove, "Restart Gemini CLI for this to take effect.")
}

func geminiStatus() string { return hookStatus(GeminiFile, geminiSettings) }
