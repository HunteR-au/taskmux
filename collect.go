package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Snapshot is everything known at one moment.
type Snapshot struct {
	Sessions     []*Session
	Clients      []Client
	Warnings     []string
	ClaudeFailed bool // Claude Code could not be asked, so its rows are missing

	panes    []*Pane
	byHost   map[uint32]*Pane // the same, by console
	reported []*Session       // from `taskmux report`
	found    []*Session       // every agent process in a pane
}

// failed reports that nothing could be read, so that an empty list would
// wrongly look like "nothing is running".
func (s Snapshot) failed() bool { return s.ClaudeFailed && len(s.Sessions) == 0 }

// setReported replaces the sessions that came from `taskmux report`.
func (s *Snapshot) setReported(reported []*Session) {
	s.reported = reported
	var table map[uint32]process
	if len(reported)+len(s.found) > 0 {
		table, _ = processes()
	}
	var all []*Session
	shared := false
	for _, old := range s.Sessions {
		if old.Agent == "claude" && !old.found {
			all = append(all, old)
		}
	}
	for _, r := range reported {
		if r.Agent == "claude" {
			continue // Claude Code has a better source
		}
		if r.shared {
			shared = true
		} else {
			r.Pane = findPane(r, s.panes, s.byHost, table)
		}
		all = append(all, r)
	}
	if shared {
		placeShared(all, codexWindows(s.byHost, table))
	}
	s.Sessions = append(all, uncovered(s.found, all, table)...)
}

func collect(ctx context.Context) Snapshot {
	var (
		snap      Snapshot
		claudeErr error
		mu        sync.Mutex
		wg        sync.WaitGroup
	)
	warn := func(err error) {
		if err != nil {
			snap.Warnings = append(snap.Warnings, clean(err.Error()))
		}
	}
	wg.Go(func() {
		sessions, err := collectClaude(ctx)
		mu.Lock()
		defer mu.Unlock()
		snap.Sessions, claudeErr = sessions, err
	})
	for _, server := range psmuxServers() {
		wg.Go(func() {
			ps, err := listPanes(ctx, server)
			var cs []Client
			if err == nil && len(ps) > 0 {
				cs, err = listClients(ctx, server)
			}
			mu.Lock()
			defer mu.Unlock()
			snap.panes = append(snap.panes, ps...)
			snap.Clients = append(snap.Clients, cs...)
			warn(err)
		})
	}
	wg.Wait()

	table, err := processes()
	warn(err)
	snap.byHost = panesByConsole(snap.panes)
	for _, s := range snap.Sessions {
		s.Pane = findPane(s, snap.panes, snap.byHost, table)
	}
	snap.found = detect(candidates(table, snap.byHost), func(pid uint32) []string {
		args, _ := commandLine(pid)
		return args
	})
	explain(snap.found)
	snap.setReported(collectReported())
	if checkScreens(ctx, snap.Sessions, time.Now()) {
		snap.setReported(collectReported())
	}
	// Not having Claude Code is fine when other agents are in use.
	if claudeErr != nil && !(errors.Is(claudeErr, errNoClaude) && len(snap.Sessions) > 0) {
		snap.ClaudeFailed = true
		warn(claudeErr)
	}
	return snap
}
