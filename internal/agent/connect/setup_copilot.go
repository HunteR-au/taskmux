package connect

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// CopilotHooks are the events we listen to, with what each is limited to.
// preToolUse is left out: a hook that fails there blocks the tool.
var CopilotHooks = map[string]string{
	"sessionStart":        "",
	"userPromptSubmitted": "",
	"notification":        "permission_prompt|elicitation_dialog",
	"postToolUse":         "",
	"postToolUseFailure":  "",
	"agentStop":           "",
	"errorOccurred":       "",
	"sessionEnd":          "",
}

type copilotHook struct {
	Type    string   `json:"type"`
	Matcher string   `json:"matcher,omitempty"`
	Exec    string   `json:"exec"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeoutSec"`
}

// CopilotFile is a hook file of our own. Copilot reads every file in that
// folder, so nobody else's has to change.
func CopilotFile(exe string) string {
	hooks := map[string][]copilotHook{}
	for event, matcher := range CopilotHooks {
		hooks[event] = []copilotHook{{"command", matcher, exe, []string{"report", "copilot", event}, 5}}
	}
	b, _ := json.MarshalIndent(map[string]any{"version": 1, "hooks": hooks}, "", "  ")
	return string(b) + "\n"
}

func copilotHookPath() (string, error) {
	dir := os.Getenv("COPILOT_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".copilot")
	}
	return filepath.Join(dir, "hooks", "taskmux.json"), nil
}

func copilotSetup(remove bool) (Plan, error) {
	p := Plan{after: "Restart Copilot CLI for this to take effect."}
	path, err := copilotHookPath()
	if err != nil {
		return p, err
	}
	if remove {
		p.DeleteFile(path)
		return p, nil
	}
	if _, err := programVersion("copilot", "copilot is not on PATH"); err != nil {
		return p, err
	}
	exe, err := os.Executable()
	if err != nil {
		return p, err
	}
	p.WriteFile(path, CopilotFile(exe))
	return p, nil
}

func copilotStatus() string {
	path, err := copilotHookPath()
	if err != nil {
		return err.Error()
	}
	return FileStatus("copilot", path, CopilotFile)
}
