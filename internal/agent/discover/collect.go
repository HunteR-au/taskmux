// Package discover finds what is running, and whether it needs you.
package discover

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// Snapshot is everything known at one moment.
type Snapshot struct {
	Sessions     []*session.Session
	Worktrees    []*session.Session // the ones without an agent
	Clients      []psmux.Client
	Warnings     []string
	ClaudeFailed bool // Claude Code could not be asked, so its rows are missing
	Incomplete   bool // something could not be read, so there may be more than this

	// What the distros of WSL said, by distro. A distro that is missing here
	// was not asked or did not answer.
	Distros    []wsl.Distro
	WSL        map[string]*wsl.Snapshot
	PaneDistro map[*psmux.Pane]string // the panes that show a distro
	Unseen     []*psmux.Pane          // of those, the ones that nothing is known about

	Panes    []*psmux.Pane
	byHost   map[uint32]*psmux.Pane // the same, by console
	Reported []*session.Session     // from `taskmux report`
	Found    []*session.Session     // every agent process in a pane
	trees    *treeIndex
}

// Rows is everything there is to list.
func (s Snapshot) Rows() []*session.Session { return append(slices.Clone(s.Sessions), s.Worktrees...) }

// Failed reports that nothing could be read, so that an empty list would
// wrongly look like "nothing is running".
func (s Snapshot) Failed() bool { return s.ClaudeFailed && len(s.Sessions) == 0 }

// SetReported replaces the sessions that came from `taskmux report`.
func (s *Snapshot) SetReported(reported []*session.Session) {
	s.Reported = reported
	ready := map[string]bool{}
	for _, old := range s.Sessions {
		if old.Status == session.Ready {
			ready[old.RowKey()] = true
		}
	}
	var table map[uint32]platform.Process
	if len(reported)+len(s.Found) > 0 {
		table, _ = platform.Processes()
	}
	var all []*session.Session
	shared := false
	for _, old := range s.Sessions {
		if old.Agent == "claude" && !old.Found {
			all = append(all, old)
		}
	}
	for _, r := range reported {
		if r.Agent == "claude" {
			continue // Claude Code has a better source
		}
		if r.Shared {
			shared = true
		} else {
			r.Pane = FindPane(r, s.Panes, s.byHost, table)
		}
		all = append(all, r)
	}
	if shared {
		// Only those of Windows: the windows of a distro's server are not
		// known here, and a folder can have the same name on both sides.
		var here []*session.Session
		for _, one := range all {
			if one.WSL == "" {
				here = append(here, one)
			}
		}
		report.PlaceShared(here, report.CodexWindows(s.byHost, table))
	}
	s.Sessions = append(all, Uncovered(s.Found, all, table)...)
	s.AddCheckouts()
	MarkReady(s.Sessions, s.Clients, time.Now())
	// When you last used each window is as old as the last full look, so it
	// cannot tell that you have not seen what just finished. That look decides.
	for _, now := range s.Sessions {
		if now.Status == session.Ready && !ready[now.RowKey()] {
			now.Status = session.Idle
		}
	}
}

func Collect(ctx context.Context) Snapshot {
	var (
		snap      Snapshot
		claudeErr error
		mu        sync.Mutex
		wg        sync.WaitGroup
	)
	warn := func(err error) {
		if err != nil {
			snap.Warnings = append(snap.Warnings, platform.Clean(err.Error()))
			snap.Incomplete = snap.Incomplete || !errors.Is(err, errNoClaude)
		}
	}
	wg.Go(func() {
		sessions, err := collectClaude(ctx)
		mu.Lock()
		defer mu.Unlock()
		snap.Sessions, claudeErr = sessions, err
	})
	for _, server := range psmux.Servers() {
		wg.Go(func() {
			ps, err := psmux.ListPanes(ctx, server)
			var cs []psmux.Client
			if err == nil && len(ps) > 0 {
				cs, err = psmux.ListClients(ctx, server)
			}
			mu.Lock()
			defer mu.Unlock()
			snap.Panes = append(snap.Panes, ps...)
			snap.Clients = append(snap.Clients, cs...)
			warn(err)
		})
	}
	table, err := platform.Processes()
	var wslProblems []error
	if wslInUse(table) {
		wg.Go(func() { wslProblems = snap.askWSL(ctx) })
	}
	wg.Wait()

	warn(err)
	snap.byHost = PanesByConsole(snap.Panes)
	for _, s := range snap.Sessions {
		s.Pane = FindPane(s, snap.Panes, snap.byHost, table)
	}
	if snap.Distros != nil {
		wslProblems = append(wslProblems, snap.addWSL(ctx, table)...)
	}
	for _, p := range wslProblems {
		warn(p)
	}
	local := Detect(candidates(table, snap.byHost), func(pid uint32) []string {
		args, _ := platform.CommandLine(pid)
		return args
	})
	Explain(local)
	snap.Found = append(local, snap.Found...)
	snap.SetReported(report.CollectReported())
	if checkScreens(ctx, snap.Sessions, time.Now()) {
		snap.SetReported(report.CollectReported())
	}
	// Not having Claude Code is fine when other agents are in use.
	if claudeErr != nil && !(errors.Is(claudeErr, errNoClaude) && len(snap.Sessions) > 0) {
		snap.ClaudeFailed = true
		warn(claudeErr)
	}
	if p := CleanupProblem(); p != "" {
		snap.Warnings = append(snap.Warnings, p)
	}
	return snap
}

// treeIndex remembers the checkouts found during one refresh.
type treeIndex struct {
	byDir  map[string]*git.Checkout // by folder; nil when it is in none
	linked []*git.Checkout          // every worktree of the repos in use
	panes  []*psmux.Pane            // the ones that are in a checkout
}

func (t *treeIndex) find(dir string) *git.Checkout {
	if dir == "" {
		return nil
	}
	key := strings.ToLower(dir)
	c, ok := t.byDir[key]
	if !ok {
		c = git.Find(dir)
		t.byDir[key] = c
	}
	return c
}

func indexTrees(sessions []*session.Session, panes []*psmux.Pane, projects map[string]config.Project) *treeIndex {
	t := &treeIndex{byDir: map[string]*git.Checkout{}}
	repos := map[string]bool{}
	add := func(dir string) bool {
		c := t.find(dir)
		if c == nil {
			return false
		}
		if key := strings.ToLower(c.Common); !repos[key] {
			repos[key] = true
			t.linked = append(t.linked, git.LinkedCheckouts(c.Common)...)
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

// AddCheckouts tells each session which checkout it works in, and lists the
// worktrees that no agent works in. Repos count when a session or a pane is
// in one of their folders, or when they are in the settings.
func (s *Snapshot) AddCheckouts() {
	if s.trees == nil {
		var projects map[string]config.Project
		if cfg, err := config.LoadConfig(); err == nil {
			projects = cfg.Projects
		}
		s.trees = indexTrees(s.Sessions, s.Panes, projects)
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
		w := &session.Session{ID: platform.Clean(c.Root), Name: platform.Clean(filepath.Base(c.Root)), Status: session.NoAgent, Cwd: c.Root, Since: c.Used(), Tree: c}
		for _, p := range s.trees.panes {
			if at := s.trees.find(p.Path); at != nil && platform.SameFolder(at.Root, c.Root) && (w.Pane == nil || p.Active) {
				w.Pane = p
			}
		}
		s.Worktrees = append(s.Worktrees, w)
	}
}

// FindPane locates a session's pane. Its console and the process tree are tried
// first because they are right even when two servers have a session with the
// same name.
func FindPane(s *session.Session, panes []*psmux.Pane, byHost map[uint32]*psmux.Pane, table map[uint32]platform.Process) *psmux.Pane {
	if s.WSL != "" {
		// Its PID is one of the distro, which says nothing here.
		for _, p := range panes {
			if r := s.Reported; r != nil && r.ID != "" && r.Server == p.Server && r.Session == p.Session && r.ID == p.ID {
				return p
			}
		}
		return nil
	}
	if len(byHost) > 0 && s.PID != 0 {
		if p := byHost[platform.ConsoleHost(s.PID)]; p != nil {
			return p
		}
	}
	byPID := map[uint32]*psmux.Pane{}
	for _, p := range panes {
		byPID[p.PID] = p
	}
	pid := s.PID
	for depth := 0; pid != 0 && depth < 32; depth++ {
		if p := byPID[pid]; p != nil {
			return p
		}
		pid = platform.ParentOf(table, pid)
	}
	var found *psmux.Pane
	for _, p := range panes {
		if r := s.Reported; r != nil && r.ID != "" && r.Server == p.Server && r.Session == p.Session && r.ID == p.ID {
			return p
		}
		if s.PaneRef != "" && s.PaneRef == p.Session+":"+p.WindowID+"."+p.ID {
			if found != nil {
				return nil // ambiguous: better no pane than the wrong one
			}
			found = p
		}
	}
	return found
}
