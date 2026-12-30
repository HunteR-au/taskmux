package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/worktree"
)

// ParseListArgs reads the options that ui, dock and pick share.
func ParseListArgs(args []string) (cfg *config.Config, f config.Filter, older string, err error) {
	cfg, f, older, asJSON, err := ParseListOptions(args)
	if err == nil && asJSON {
		err = errors.New("--json works only with the printed list")
	}
	return cfg, f, older, err
}

func ParseListOptions(args []string) (cfg *config.Config, f config.Filter, olderThan string, asJSON bool, err error) {
	fs := platform.NewFlags()
	fs.BoolVar(&f.All, "all", false, "")
	fs.BoolVar(&f.Psmux, "psmux", false, "")
	agents := fs.String("agent", "", "")
	older := fs.String("older-than", "", "")
	fs.BoolVar(&asJSON, "json", false, "")
	if err := fs.Parse(args); err != nil {
		return nil, f, "", false, err
	}
	if fs.NArg() > 0 {
		return nil, f, "", false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for _, a := range strings.Split(*agents, ",") {
		if a = strings.TrimSpace(a); a != "" {
			f.Agents = append(f.Agents, a)
		}
	}
	if *older != "" {
		if _, err := config.ParseAge(*older); err != nil {
			return nil, f, "", false, err
		}
	}
	cfg, err = config.LoadWithCutoff(*older)
	return cfg, f, *older, asJSON, err
}

// NextWaiting is the session that has needed you longest, or else has been
// ready longest.
func NextWaiting(l config.Listing) *session.Session {
	for _, g := range l.Groups { // in that order
		if g.Status == session.NeedsYou || g.Status == session.Ready {
			return g.Rows[0]
		}
	}
	return nil
}

var ErrNoClient = errors.New("no psmux window is open to switch")

func notInPane(s *session.Session) error {
	where := "is not in a psmux pane"
	if s.Status == session.NoAgent {
		where = "has no agent and no psmux pane; it is in " + s.Cwd
	}
	if s.Host != "" {
		where = "is a " + s.Host + " session, not in a psmux pane"
	}
	return fmt.Errorf("%s %s", s.Label(), where)
}

// GoTo switches a psmux window to the session's pane.
func GoTo(ctx context.Context, s *session.Session, clients []psmux.Client, chosen string, skipOwn bool) (psmux.Client, error) {
	if s.Pane == nil {
		return psmux.Client{}, notInPane(s)
	}
	server, session, in := psmux.OwnClient()
	var c psmux.Client
	for range 2 {
		// Ask again which session each window shows: only the server of that
		// session can switch it, and it changes with every switch.
		var now []psmux.Client
		var cerr error
		var wg sync.WaitGroup
		wg.Go(func() { now, cerr = psmux.ListClients(ctx, s.Pane.Server) })
		p, err := psmux.CurrentPane(ctx, s.Pane)
		wg.Wait()
		if err != nil {
			return psmux.Client{}, err
		}
		if cerr == nil {
			clients = now
		}
		var ok bool
		if c, ok = psmux.ChooseClient(clients, p.Server, chosen, server, session, in && skipOwn); !ok {
			return psmux.Client{}, ErrNoClient
		}
		if err := psmux.SwitchClient(ctx, c, p); err != nil {
			return c, err
		}
		if worktree.Switched(ctx, c, p, 5) {
			discover.MarkSeen(s, time.Now())
			return c, nil
		}
	}
	return c, ErrNotSwitched
}

var ErrNotSwitched = errors.New("psmux did not switch the window; try again")
