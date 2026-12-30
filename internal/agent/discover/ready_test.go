package discover_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestWorktreesWithoutAnAgent(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	main, tree := testkit.TestRepo(t)
	at := func(dir string) *session.Session { s := testkit.Sess("x", session.Idle, 0); s.Cwd = dir; return s }

	snap := discover.Snapshot{Sessions: []*session.Session{at(main)}}
	snap.AddCheckouts()
	if len(snap.Worktrees) != 1 {
		t.Fatalf("worktrees = %v", snap.Worktrees)
	}
	w := snap.Worktrees[0]
	if w.Name != "feat-login" || w.Branch() != "feat/login" || w.Folder() != "api [1]" || w.Status != session.NoAgent || w.Pane != nil {
		t.Errorf("row = %+v", w)
	}
	cfg := testkit.TestConfig(t)
	cfg.AddRule(config.Rule{Session: w.Key()})
	if l := config.BuildListing(snap.Rows(), cfg, config.Filter{}, testkit.T0); l.Hidden != 1 {
		t.Error("a worktree can be hidden")
	}

	snap = discover.Snapshot{Sessions: []*session.Session{at(filepath.Join(tree, "web"))}}
	snap.AddCheckouts()
	if len(snap.Worktrees) != 0 || snap.Sessions[0].Branch() != "feat/login" {
		t.Errorf("an agent works there: %v", snap.Worktrees)
	}

	// A pane alone is enough to know the repo, and it is where Enter goes.
	p := &psmux.Pane{Session: "s", Path: tree}
	snap = discover.Snapshot{Panes: []*psmux.Pane{{Session: "m", Path: main}, p}}
	snap.AddCheckouts()
	if len(snap.Worktrees) != 1 || snap.Worktrees[0].Pane != p {
		t.Errorf("worktrees = %v", snap.Worktrees)
	}
	if !(discover.Snapshot{ClaudeFailed: true, Worktrees: snap.Worktrees}).Failed() {
		t.Error("worktrees must not hide that no agent could be read")
	}
}

func TestReady(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	now := time.Now().Truncate(time.Second)
	dir, _ := discover.SeenDir()
	if err := discover.Touch(filepath.Join(dir, discover.SeenStart), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	pane := &psmux.Pane{Session: "s", Active: true}
	finished := func(name string, ago time.Duration) *session.Session {
		return &session.Session{Agent: "pi", ID: name, Status: session.Idle, Since: now.Add(-ago), Pane: pane, Worked: true}
	}
	status := func(s *session.Session, clients ...psmux.Client) session.Status {
		discover.MarkReady([]*session.Session{s}, clients, now)
		return s.Status
	}
	used := func(ago time.Duration) psmux.Client {
		return psmux.Client{Session: "s", Activity: now.Add(-ago).Unix()}
	}

	if s := finished("new", time.Minute); status(s) != session.Ready || status(s) != session.Ready {
		t.Error("finished and not seen: ready")
	}
	if status(finished("before", 2*time.Hour)) != session.Idle {
		t.Error("what finished before taskmux kept track is not new")
	}
	never := finished("never", time.Minute)
	never.Worked = false
	if status(never) != session.Idle {
		t.Error("an agent that was only started has finished nothing")
	}
	desktop := finished("desktop", time.Minute)
	desktop.Pane = nil
	if status(desktop) != session.Idle {
		t.Error("only sessions in psmux count")
	}

	// Using a window that shows it counts as looking, and is remembered.
	s := finished("watched", time.Minute)
	if status(s, used(2*time.Minute)) != session.Ready {
		t.Error("used before it finished")
	}
	if status(s, used(30*time.Second)) != session.Idle || status(s) != session.Idle {
		t.Error("used after it finished")
	}
	s.Since = now // it finished something else
	if status(s) != session.Ready {
		t.Error("ready again after more work")
	}
	if status(finished("esc", time.Minute), used(61*time.Second)) != session.Idle {
		t.Error("a key pressed just before it stopped, such as Esc")
	}
	hidden := finished("elsewhere", time.Minute)
	hidden.Pane = &psmux.Pane{Session: "s"}
	if status(hidden, used(0)) != session.Ready {
		t.Error("another pane of that session is on screen")
	}

	s = finished("opened", time.Minute)
	discover.MarkSeen(s, now)
	if status(s) != session.Idle {
		t.Error("opened with taskmux")
	}
	discover.ForgetSeen(now.Add(discover.SeenKeep + 2*time.Hour))
	if left, _ := os.ReadDir(dir); len(left) != 1 || left[0].Name() != discover.SeenStart {
		t.Errorf("left: %v", left)
	}
}

func TestReadyWaitsForAFullLook(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	now := time.Now()
	dir, _ := discover.SeenDir()
	if err := discover.Touch(filepath.Join(dir, discover.SeenStart), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	pane := &psmux.Pane{Session: "s", ID: "%1", Active: true}
	// As of the last full look, you last typed there ten seconds ago.
	snap := discover.Snapshot{Panes: []*psmux.Pane{pane}, Clients: []psmux.Client{{Session: "s", Activity: now.Add(-10 * time.Second).Unix()}}}
	done := &session.Session{Agent: "pi", ID: "x", Status: session.Idle, Since: now.Add(-2 * time.Second), Worked: true, Reported: &session.PaneRef{Session: "s", ID: "%1"}}
	snap.SetReported([]*session.Session{done})
	if len(snap.Sessions) != 1 || snap.Sessions[0].Pane != pane {
		t.Fatalf("sessions %+v", snap.Sessions)
	}
	if done.Status != session.Idle {
		t.Error("old key presses decided that you have not seen it")
	}
	// The full look finds that you were not there: ready, and it stays so.
	discover.MarkReady(snap.Sessions, snap.Clients, now)
	snap.SetReported([]*session.Session{done})
	if done.Status != session.Ready {
		t.Errorf("after a full look: %v", done.Status)
	}
}
