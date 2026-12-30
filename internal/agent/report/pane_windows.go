package report

import (
	"os"

	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

// ownPane is the psmux pane that this report comes from. psmux says so in the
// environment of every program in a pane.
func ownPane() *session.PaneRef {
	server, name, ok := psmux.OwnClient()
	if !ok {
		return nil
	}
	return &session.PaneRef{Server: limit(server, 128), Session: limit(name, 128), ID: limit(os.Getenv("TMUX_PANE"), 16)}
}

// Where is ownPane for the helper in a distro of WSL, which asks by starting
// taskmux.exe from there.
func Where() *session.PaneRef { return ownPane() }
