package connect

import (
	"taskmux/internal/agent/names"
	"taskmux/internal/session"
)

// SetupHint tells how to connect an agent, if that is possible.
func SetupHint(sessions ...*session.Session) string {
	for _, s := range sessions {
		if s != nil && s.Status == session.Unknown && s.Reason == names.NotConnected {
			return "to see what " + s.Agent + " is doing: taskmux setup " + s.Agent
		}
	}
	return ""
}
