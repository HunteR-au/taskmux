package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Snapshot is everything known at one moment.
type Snapshot struct {
	Sessions     []*Session
	Worktrees    []*Session // the ones without an agent
	Clients      []Client
	Warnings     []string
	ClaudeFailed bool // Claude Code could not be asked, so its rows are missing
	Incomplete   bool // something could not be read, so there may be more than this

	panes    []*Pane
	byHost   map[uint32]*Pane // the same, by console
	reported []*Session       // from `taskmux report`
	found    []*Session       // every agent process in a pane
	trees    *treeIndex
}

// rows is everything there is to list.
func (s Snapshot) rows() []*Session { return append(slices.Clone(s.Sessions), s.Worktrees...) }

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
	s.addCheckouts()
	markReady(s.Sessions, s.Clients, time.Now())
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
			snap.Incomplete = snap.Incomplete || !errors.Is(err, errNoClaude)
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
	if p := cleanupProblem(); p != "" {
		snap.Warnings = append(snap.Warnings, p)
	}
	return snap
}

// treeIndex remembers the checkouts found during one refresh.
type treeIndex struct {
	byDir  map[string]*checkout // by folder; nil when it is in none
	linked []*checkout          // every worktree of the repos in use
	panes  []*Pane              // the ones that are in a checkout
}

func (t *treeIndex) find(dir string) *checkout {
	if dir == "" {
		return nil
	}
	key := strings.ToLower(dir)
	c, ok := t.byDir[key]
	if !ok {
		c = findCheckout(dir)
		t.byDir[key] = c
	}
	return c
}

func indexTrees(sessions []*Session, panes []*Pane, projects map[string]Project) *treeIndex {
	t := &treeIndex{byDir: map[string]*checkout{}}
	repos := map[string]bool{}
	add := func(dir string) bool {
		c := t.find(dir)
		if c == nil {
			return false
		}
		if key := strings.ToLower(c.common); !repos[key] {
			repos[key] = true
			t.linked = append(t.linked, linkedCheckouts(c.common)...)
		}
		return true
	}
	for _, s := range sessions {
		add(s.Cwd)
	}
	for dir := range projects {
		add(filepath.FromSlash(dir))
	}
	for _, p := range panes {
		if add(p.Path) {
			t.panes = append(t.panes, p)
		}
	}
	return t
}

// addCheckouts tells each session which checkout it works in, and lists the
// worktrees that no agent works in. Repos count when a session or a pane is
// in one of their folders, or when they are in the settings.
func (s *Snapshot) addCheckouts() {
	if s.trees == nil {
		var projects map[string]Project
		if cfg, err := loadConfig(); err == nil {
			projects = cfg.Projects
		}
		s.trees = indexTrees(s.Sessions, s.panes, projects)
	}
	busy := map[string]bool{}
	for _, one := range s.Sessions {
		if one.Tree = s.trees.find(one.Cwd); one.Tree != nil {
			busy[strings.ToLower(one.Tree.Root)] = true
		}
	}
	s.Worktrees = nil
	for _, c := range s.trees.linked {
		if busy[strings.ToLower(c.Root)] {
			continue
		}
		w := &Session{ID: clean(c.Root), Name: clean(filepath.Base(c.Root)), Status: NoAgent, Cwd: c.Root, Since: c.used(), Tree: c}
		for _, p := range s.trees.panes {
			if at := s.trees.find(p.Path); at != nil && sameFolder(at.Root, c.Root) && (w.Pane == nil || p.Active) {
				w.Pane = p
			}
		}
		s.Worktrees = append(s.Worktrees, w)
	}
}
