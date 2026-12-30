// Package session is what an agent session is.
package session

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/wsl"
)

// Status is what a session is doing. The order is the display order.
type Status int

const (
	NeedsYou Status = iota
	Ready           // idle, and finished since you last looked
	Idle
	Working
	Unknown
	NoAgent // a worktree, not a session
)

var AllStatuses = []Status{NeedsYou, Ready, Idle, Working, Unknown, NoAgent}

func (s Status) String() string {
	return [...]string{"needs you", "ready", "idle", "working", "unknown", "no agent"}[s]
}

// Session is one agent session, whichever agent it came from.
type Session struct {
	Agent   string
	ID      string
	PID     uint32
	Status  Status
	Reason  string // why it needs you, or why the status is unknown
	Name    string
	Model   string // empty when the agent does not say
	Cwd     string
	Since   time.Time // last status change; zero when unknown
	Host    string    // where it runs when it is not in psmux, e.g. "desktop"
	WSL     string    // the distro of WSL it runs in; its PID is one of that distro then
	Pane    *psmux.Pane
	Tree    *git.Checkout // the git checkout it works in, if any
	Changes git.LineCount // since the branch left its base

	PaneRef  string   // "session:@window.%pane", as Claude Code reports it
	Reported *PaneRef // the same, from `taskmux report`
	Shared   bool     // PID is a server for several windows, which can be in other panes
	Prompted int64    // when it was last given a prompt, in ns; Codex only
	Opened   int64    // when it was last opened or resumed, in ns; Codex only
	Found    bool     // only its process is known
	Worked   bool     // it has been given something to do since it started
	File     string   // its record, when it reports
	Seen     bool     // the status comes from its screen
	Hidden   string   // why it is hidden; empty when visible
}

// Key identifies a session, also after its agent is restarted.
func (s *Session) Key() string {
	if s.Status == NoAgent {
		return "worktree/" + s.ID
	}
	if s.WSL != "" {
		return s.Agent + "/" + wsl.Host(s.WSL) + "/" + s.ID
	}
	return s.Agent + "/" + s.ID
}

// RowKey tells apart two windows that have the same session open.
func (s *Session) RowKey() string { return fmt.Sprintf("%s#%d", s.Key(), s.PID) }

// Label is the name to show; sessions without one show a short ID.
func (s *Session) Label() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Found {
		return fmt.Sprintf("pid-%d", s.PID)
	}
	if id := []rune(s.ID); len(id) > 8 {
		return string(id[:8]) // whole characters, not bytes
	}
	return s.ID
}

var modelDate = regexp.MustCompile(`-20\d{6}$`)

// ModelName is the model to show, without the parts that only take up room:
// the provider, "claude-" and the release date.
func (s *Session) ModelName() string {
	m := s.Model[strings.LastIndex(s.Model, "/")+1:]
	m = modelDate.ReplaceAllString(strings.TrimPrefix(m, "claude-"), "")
	if m == "" {
		return "-"
	}
	return m
}

// Folder is the last part of the working directory. For a worktree it is the
// repo, because the branch already tells which worktree.
func (s *Session) Folder() string {
	if s.Tree != nil && s.Tree.Linked {
		return s.Tree.Repo()
	}
	if s.Cwd == "" {
		return "-"
	}
	return filepath.Base(s.Cwd)
}

// Location is where to find the session on screen. It is for people to read:
// a psmux session can have any name, so it is made safe to print.
func (s *Session) Location() string {
	if s.Pane != nil {
		return platform.Clean(s.Pane.Target())
	}
	if s.Host != "" {
		return s.Host
	}
	if s.WSL != "" {
		return platform.Clean(wsl.Host(s.WSL))
	}
	return "-"
}

// Branch is the git branch that is checked out where the session works.
func (s *Session) Branch() string {
	if s.Tree == nil {
		return ""
	}
	return s.Tree.Branch
}

// StatusText is the word shown beside the status symbol.
func (s *Session) StatusText() string {
	if s.Seen {
		return "~" + s.statusWord()
	}
	return s.statusWord()
}

func (s *Session) statusWord() string {
	if (s.Status == NeedsYou || s.Status == Unknown) && s.Reason != "" {
		return s.Reason
	}
	if s.Status == Unknown {
		return "status unknown"
	}
	return s.Status.String()
}

// PaneRef is where the agent said it runs.
type PaneRef = wsl.PaneRef
