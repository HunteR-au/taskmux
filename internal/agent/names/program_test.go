package names_test

import (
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
