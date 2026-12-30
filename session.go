package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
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

var allStatuses = []Status{NeedsYou, Ready, Idle, Working, Unknown, NoAgent}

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
	Pane    *Pane
	Tree    *checkout // the git checkout it works in, if any
	Changes lineCount // since the branch left its base

	paneRef  string   // "session:@window.%pane", as Claude Code reports it
	reported *paneRef // the same, from `taskmux report`
	shared   bool     // PID is a server for several windows, which can be in other panes
	prompted int64    // when it was last given a prompt, in ns; Codex only
	found    bool     // only its process is known
	worked   bool     // it has been given something to do since it started
	file     string   // its record, when it reports
	seen     bool     // the status comes from its screen
	Hidden   string   // why it is hidden; empty when visible
}

// Key identifies a session, also after its agent is restarted.
func (s *Session) Key() string {
	if s.Status == NoAgent {
		return "worktree/" + s.ID
	}
	return s.Agent + "/" + s.ID
}

// rowKey tells apart two windows that have the same session open.
func (s *Session) rowKey() string { return fmt.Sprintf("%s#%d", s.Key(), s.PID) }

// Label is the name to show; sessions without one show a short ID.
func (s *Session) Label() string {
	if s.Name != "" {
		return s.Name
	}
	if s.found {
		return fmt.Sprintf("pid-%d", s.PID)
	}
	if len(s.ID) > 8 {
		return s.ID[:8]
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
		return s.Tree.repo()
	}
	if s.Cwd == "" {
		return "-"
	}
	return filepath.Base(s.Cwd)
}

// Location is where to find the session on screen.
func (s *Session) Location() string {
	if s.Pane != nil {
		return s.Pane.Target()
	}
	if s.Host != "" {
		return s.Host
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
	if s.seen {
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

// Filter selects which sessions to show.
type Filter struct {
	All    bool     // include hidden sessions
	Psmux  bool     // only sessions in a psmux pane
	Agents []string // only these agents
	Text   string   // matches name, model, folder, branch, agent or pane
}

func (f Filter) match(s *Session) bool {
	if f.Psmux && s.Pane == nil {
		return false
	}
	if len(f.Agents) > 0 {
		ok := false
		for _, a := range f.Agents {
			ok = ok || strings.EqualFold(a, s.Agent)
		}
		if !ok {
			return false
		}
	}
	if f.Text != "" {
		hay := strings.ToLower(strings.Join([]string{s.Label(), s.Model, s.Cwd, s.Folder(), s.Branch(), s.Agent, s.Location(), s.StatusText()}, "\n"))
		for _, word := range strings.Fields(strings.ToLower(f.Text)) {
			if !strings.Contains(hay, word) {
				return false
			}
		}
	}
	return true
}

// Group is the visible sessions that share a status.
type Group struct {
	Status Status
	Rows   []*Session
}

// Listing is what the list and the interface draw.
type Listing struct {
	Groups      []Group
	Hidden      int
	HiddenNeeds int // hidden sessions that need you
}

// buildListing applies the filter and hide rules, then groups and sorts.
func buildListing(sessions []*Session, cfg *Config, f Filter, now time.Time) Listing {
	var out Listing
	byStatus := map[Status][]*Session{}
	for _, s := range sessions {
		if !f.match(s) {
			continue
		}
		s.Hidden = cfg.hiddenReason(s, now)
		if s.Hidden != "" {
			out.Hidden++
			if s.Status == NeedsYou {
				out.HiddenNeeds++
			}
			if !f.All {
				continue
			}
		}
		byStatus[s.Status] = append(byStatus[s.Status], s)
	}
	for _, st := range allStatuses {
		rows := byStatus[st]
		if len(rows) == 0 {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a.Since.IsZero() != b.Since.IsZero() {
				return b.Since.IsZero() // unknown times go last
			}
			if !a.Since.Equal(b.Since) {
				return a.Since.Before(b.Since) // longest first
			}
			return a.rowKey() < b.rowKey()
		})
		out.Groups = append(out.Groups, Group{st, rows})
	}
	return out
}

// Rows returns every session in display order.
func (l Listing) Rows() []*Session {
	var rows []*Session
	for _, g := range l.Groups {
		rows = append(rows, g.Rows...)
	}
	return rows
}

// clean makes text from another program safe to print: no control or
// invisible formatting characters, and no line breaks.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
