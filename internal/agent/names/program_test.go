package names_test

import (
	"strings"
	"testing"

	"taskmux/internal/agent/names"
)

func TestProgramOfAnAgent(t *testing.T) {
	for agent, want := range map[string]string{
		"claude": "claude", "cursor": "cursor-agent", "antigravity": "agy",
		// The program has another name than the agent.
		"kiro": "kiro-cli", "qoder": "qodercli",
		"grok": "grok", "kimi": "kimi",
		"kiro-cli": "kiro-cli", // as it was accepted before
		"nothing":  "", "": "",
	} {
		if got := names.Program(agent); got != want {
			t.Errorf("%q: %q, want %q", agent, got, want)
		}
	}
}

func TestServerCommandAfterAnOptionsValue(t *testing.T) {
	for line, want := range map[string]string{
		"codex -m gpt-5 mcp":             "",
		"opencode --port 4096 serve":     "",
		"codex --model=gpt-5 mcp":        "",
		"claude --verbose fix the build": "claude",
		"codex -m gpt-5":                 "codex",
		"codex -m gpt-5 fix serve":       "codex", // a prompt, not a command
	} {
		args := strings.Fields(line)
		if got := names.Of(args[0]+".exe", func() []string { return args }); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}
