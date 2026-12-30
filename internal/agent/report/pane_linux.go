package report

import (
	"os"

	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// ownPane is the psmux pane that this report comes from. In a distro of WSL
// only Windows knows, so the answer comes from there.
func ownPane() *session.PaneRef {
	return wsl.PaneOf(uint32(os.Getpid()))
}
