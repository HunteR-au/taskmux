package wsl

import "encoding/json"

// HelperPath is where the helper is in a distro, from the home folder.
const HelperPath = ".local/share/taskmux/taskmux"

// PaneRef is where a program said it runs: the names that psmux gives its
// panes in their environment.
type PaneRef struct {
	Server  string `json:"server"`
	Session string `json:"session"`
	ID      string `json:"id"`
}

// Proc is a process in a distro.
type Proc struct {
	PID    uint32   `json:"pid"`
	Parent uint32   `json:"parent,omitempty"`
	Start  int64    `json:"start"`
	Name   string   `json:"name"`
	Argv   []string `json:"argv,omitempty"`
	Cwd    string   `json:"cwd,omitempty"`
	TTY    int      `json:"tty,omitempty"`

	// The psmux pane whose wsl.exe it runs under, when there is one.
	Pane *PaneRef `json:"pane,omitempty"`
}

// Snapshot is what the helper in a distro tells taskmux.exe: everything that
// taskmux.exe would ask Windows about a program there.
type Snapshot struct {
	Helper string `json:"helper"` // which build answered
	Distro string `json:"distro"`
	Home   string `json:"home"`
	Mount  string `json:"mount"`
	Procs  []Proc `json:"procs"`

	Claude    json.RawMessage `json:"claude,omitempty"` // a discover.ClaudeAnswer
	ClaudeErr string          `json:"claude_error,omitempty"`
}

// HostSetup is what taskmux.exe tells a helper that it has just put in place.
// The folders are named as Windows does; the helper asks the distro for its
// own names of them.
type HostSetup struct {
	Distro string `json:"distro"`
	Data   string `json:"data"`
	Exe    string `json:"exe"`
	Helper string `json:"helper"`
}
