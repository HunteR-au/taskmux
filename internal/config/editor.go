package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// EditorConfig is what v opens a worktree in.
type EditorConfig struct {
	Name string `json:"name,omitempty"`
	Open string `json:"open,omitempty"` // OpenInline or OpenWindow; otherwise what suits the editor
	WSL  string `json:"wsl,omitempty"`  // WSLAuto or WSLNever; otherwise WSLAuto
}

const (
	OpenInline = "inline" // in place of the list
	OpenWindow = "window" // of psmux, or the editor's own

	WSLAuto  = "auto"  // in a distro of WSL, for a checkout or an agent that is in one
	WSLNever = "never" // always the editor of Windows
)

// Editor is a program that can open a folder.
type Editor struct {
	Name     string // in the settings
	Program  string
	Args     []string // for the current folder
	Terminal bool     // it runs in a terminal, and has no window of its own
}

var Editors = []Editor{
	{"helix", "hx", []string{"."}, true},
	{"vim", "vim", []string{"."}, true},
	{"vscode", "code", []string{"-n", "."}, false},
}

// Editor is the chosen editor, or nil when there is none.
func (c EditorConfig) Editor() *Editor {
	i := slices.IndexFunc(Editors, func(e Editor) bool { return e.Name == c.Name })
	if i < 0 {
		return nil
	}
	return &Editors[i]
}

// Inline reports whether the editor takes the place of the list.
func (c EditorConfig) Inline() bool {
	e := c.Editor()
	return e != nil && e.Terminal && c.Open != OpenWindow
}

// InWSL reports whether the editor may open a checkout in a distro of WSL.
func (c EditorConfig) InWSL() bool { return c.WSL != WSLNever }

func (c EditorConfig) check() error {
	if c.WSL != "" && c.WSL != WSLAuto && c.WSL != WSLNever {
		return fmt.Errorf("editor: wsl must be %s or %s, not %q", WSLAuto, WSLNever, c.WSL)
	}
	if c.Name == "" && c.Open == "" {
		return nil
	}
	e := c.Editor()
	switch {
	case e == nil:
		var known []string
		for _, e := range Editors {
			known = append(known, e.Name)
		}
		return fmt.Errorf("editor: name must be one of %s, not %q", strings.Join(known, ", "), c.Name)
	case c.Open != "" && c.Open != OpenInline && c.Open != OpenWindow:
		return fmt.Errorf("editor: open must be %s or %s, not %q", OpenInline, OpenWindow, c.Open)
	case c.Open == OpenInline && !e.Terminal:
		return errors.New("editor: " + e.Name + " has a window of its own, so it cannot open inline")
	}
	return nil
}
