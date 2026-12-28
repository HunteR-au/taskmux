package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// codexHooks are the events we listen to, with the tools each is limited to.
// PostToolUse is left out: one tool can finish while another one's prompt is
// still open. PreModelRequest comes when all of them are done.
var codexHooks = map[string]string{
	"SessionStart":      "",
	"UserPromptSubmit":  "",
	"PreModelRequest":   "",
	"PostModelRequest":  "",
	"PermissionRequest": "",
	"PreToolUse":        "^request_user_input$",
	"SubagentStop":      "",
	"Stop":              "",
	"Interrupt":         "",
	"SessionEnd":        "",
}

// hookGroup is an entry of a hook list in Codex and Gemini CLI.
type hookGroup struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Name    string `json:"name,omitempty"`
	Type    string `json:"type"`
	Command string `json:"command"`
	Async   bool   `json:"async,omitempty"`
	Timeout int    `json:"timeout"`
}

func codexFile(exe string) (hookFile, error) {
	exe, err := plainExe(exe)
	f := hookFile{agent: "codex", entries: map[string]any{}}
	for event, matcher := range codexHooks {
		h := hookCommand{Type: "command", Command: exe + " report codex", Async: true, Timeout: 10}
		switch event {
		case "SessionEnd": // always waited for
			h.Async, h.Timeout = false, 3
		case "Interrupt":
			h.Timeout = 3 // the most Codex allows
		}
		f.entries[event] = hookGroup{Matcher: matcher, Hooks: []hookCommand{h}}
	}
	return f, err
}

func codexSetup(remove bool) (plan, error) {
	dir, err := codexDir()
	if err != nil {
		return plan{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return plan{}, err
	}
	if !remove {
		v, err := programVersion("codex", "codex is not on PATH")
		if err != nil {
			return plan{}, err
		}
		if v[0] == 0 && v[1] < 180 {
			return plan{}, fmt.Errorf("Codex %d.%d.%d is too old, 0.180.0 or newer is needed", v[0], v[1], v[2])
		}
	}
	return planCodex(dir, exe, remove)
}

func planCodex(dir, exe string, remove bool) (plan, error) {
	f, err := codexFile(exe)
	path := filepath.Join(dir, "hooks.json")
	if remove {
		return planHooks(f, path, true, "Restart Codex for this to take effect.")
	}
	if err != nil {
		return plan{}, err
	}
	after := "Codex asks you to review these hooks the next time it starts. They do nothing until you trust them."
	if b, err := os.ReadFile(filepath.Join(dir, "config.toml")); err == nil && inlineHooks.Match(b) {
		after += "\nCodex will also warn that you have hooks in both config.toml and hooks.json. Both work."
	}
	return planHooks(f, path, false, after)
}

var inlineHooks = regexp.MustCompile(`(?m)^\s*\[\[\s*hooks\.`)

func codexHooksPath() (string, error) {
	dir, err := codexDir()
	return filepath.Join(dir, "hooks.json"), err
}

func codexStatus() string {
	status := hookStatus(codexFile, codexHooksPath)
	if status == "connected" {
		status += ", once you have trusted the hooks in Codex"
	}
	return status
}
