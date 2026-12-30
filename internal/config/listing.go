package config

import (
	"sort"
	"strings"
	"time"

	"taskmux/internal/session"
)

// Filter selects which sessions to show.
type Filter struct {
	All    bool     // include hidden sessions
	Psmux  bool     // only sessions in a psmux pane
	Agents []string // only these agents
	Text   string   // matches name, model, folder, branch, agent or pane
}

func (f Filter) match(s *session.Session) bool {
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
	Status session.Status
	Rows   []*session.Session
}

// Listing is what the list and the interface draw.
type Listing struct {
	Groups      []Group
	Hidden      int
	HiddenNeeds int // hidden sessions that need you
}

// BuildListing applies the filter and hide rules, then groups and sorts.
func BuildListing(sessions []*session.Session, cfg *Config, f Filter, now time.Time) Listing {
	var out Listing
	byStatus := map[session.Status][]*session.Session{}
	for _, s := range sessions {
		if !f.match(s) {
			continue
		}
		s.Hidden = cfg.hiddenReason(s, now)
		if s.Hidden != "" {
			out.Hidden++
			if s.Status == session.NeedsYou {
				out.HiddenNeeds++
			}
			if !f.All {
				continue
			}
		}
		byStatus[s.Status] = append(byStatus[s.Status], s)
	}
	for _, st := range session.AllStatuses {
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
			return a.RowKey() < b.RowKey()
		})
		out.Groups = append(out.Groups, Group{st, rows})
	}
	return out
}

// Rows returns every session in display order.
func (l Listing) Rows() []*session.Session {
	var rows []*session.Session
	for _, g := range l.Groups {
		rows = append(rows, g.Rows...)
	}
	return rows
}
