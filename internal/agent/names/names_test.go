package names_test

import (
	"strings"
	"testing"

	"taskmux/internal/agent/names"
)

func TestAgentOf(t *testing.T) {
	for line, want := range map[string]string{
		// Native programs.
		`codex.exe`: "codex", `C:\x\Grok.EXE`: "grok", `kiro-cli.exe|chat`: "kiro", `agy.exe`: "antigravity",
		`copilot.exe|-p|hello`: "copilot", `goose.exe|session`: "goose", `aider.exe`: "aider",
		// npm and other node installs.
		`node.exe|C:\n/node_modules/@google/gemini-cli/bundle/gemini.js`:                                 "gemini",
		`node|--no-warnings|-r|C:\hook.js|C:\n\node_modules\@earendil-works\pi-coding-agent\dist\cli.js`: "pi",
		`node.exe|C:\Users\me\AppData\Local\cursor-agent\versions\2026.1\index.js`:                       "cursor",
		`bun.exe|run|C:\n\node_modules\@oh-my-pi\pi-coding-agent\dist\cli.js`:                            "omp",
		`node|C:\n\node_modules\.pnpm\x\node_modules\@qwen-code\qwen-code\cli-entry.js`:                  "qwen",
		// Python.
		`python.exe|C:\uv\tools\aider-chat\Scripts\aider.exe`: "aider", `python3.12.exe|-X|utf8|-m|kimi_cli`: "kimi", `python|C:\s\vibe-script.py`: "vibe",
		// Not agents.
		`node.exe|server.js|C:\n\node_modules\@google\gemini-cli\bundle\gemini.js`: "",
		`node.exe|C:\n\node_modules\@google\gemini-cli-core\x.js`:                  "",
		`node.exe`: "", `node.exe|-e|1`: "", `python.exe|-m|http.server`: "", `bash.exe`: "", `agent.exe`: "", `taskmux.exe`: "",
		// Agents that serve other programs.
		`codex.exe|-c|a=b|app-server|--listen|unix://`: "", `opencode.exe|serve`: "", `claude.exe|mcp|serve`: "",
		`opencode.exe|--print-logs|serve`: "", `claude.exe|fix the web page`: "claude",
	} {
		args := strings.Split(line, "|")
		if got := names.Of(args[0], func() []string { return args }); got != want {
			t.Errorf("%s = %q, want %q", line, got, want)
		}
	}
	if names.Of("codex.exe", func() []string { return nil }) != "codex" {
		t.Error("unreadable arguments should not hide a native program")
	}
}
