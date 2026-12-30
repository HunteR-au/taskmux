package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
	"taskmux/internal/worktree"
)

func TestFindCheckout(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	c := git.Find(filepath.Join(main, "web"))
	if c == nil || !platform.SameFolder(c.Root, main) || c.Branch != "main" || c.Linked {
		t.Fatalf("main checkout = %+v", c)
	}
	w := git.Find(filepath.Join(tree, "web"))
	if w == nil || !platform.SameFolder(w.Root, tree) || !platform.SameFolder(w.Main, main) || w.Branch != "feat/login" || !w.Linked || w.Repo() != "api [1]" {
		t.Fatalf("worktree = %+v", w)
	}
	if l := git.LinkedCheckouts(c.Common); len(l) != 1 || !platform.SameFolder(l[0].Root, tree) {
		t.Errorf("linked = %v", l)
	}
	if w.Used().IsZero() {
		t.Error("a worktree should say when it was last used")
	}
	testkit.GitDo(t, tree, "checkout", "-q", "--detach")
	if b := git.Find(tree).Branch; len(b) != 9 || b[0] != '(' {
		t.Errorf("detached branch = %q", b)
	}
	for _, dir := range []string{"", "web", filepath.Dir(main), `Z:\no\such\folder`} {
		if c := git.Find(dir); c != nil && !strings.HasPrefix(strings.ToLower(filepath.Dir(main)), strings.ToLower(c.Root)) {
			t.Errorf("%q: found %+v", dir, c)
		}
	}
	// A worktree whose folder is gone is not listed.
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if l := git.LinkedCheckouts(c.Common); len(l) != 0 {
		t.Errorf("a deleted worktree is still listed: %v", l)
	}
}

func TestCount(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	ctx := context.Background()
	check := func(what, dir string, want git.LineCount) {
		t.Helper()
		got, err := git.Find(dir).Count(ctx)
		if err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", what, got, err, want)
		}
	}
	check("nothing changed", tree, git.LineCount{})
	testkit.Put(t, filepath.Join(tree, "a.txt"), "1\n2\n3\n4\n")
	testkit.GitDo(t, tree, "commit", "-qam", "more")
	testkit.Put(t, filepath.Join(tree, "a.txt"), "1\n3\n4\n5\n") // not committed
	testkit.Put(t, filepath.Join(tree, "new ü.txt"), "x\ny")     // not added
	testkit.Put(t, filepath.Join(tree, "skip.log"), "ignored\n")
	testkit.Put(t, filepath.Join(tree, "pic.bin"), "\x00\n\n")
	check("commit, edit and new file", tree, git.LineCount{Added: 4, Deleted: 1})

	// Commits that main gets later are not the branch's doing.
	testkit.Put(t, filepath.Join(main, "c.txt"), "c\n")
	testkit.GitDo(t, main, "add", ".")
	testkit.GitDo(t, main, "commit", "-qm", "main moves on")
	check("after main moved on", tree, git.LineCount{Added: 4, Deleted: 1})
	check("main itself", main, git.LineCount{})
	testkit.Put(t, filepath.Join(main, "c.txt"), "d\n")
	check("main with an edit", main, git.LineCount{Added: 1, Deleted: 1})

	// The base that taskmux saved comes first.
	testkit.GitDo(t, main, "branch", "other", "feat/login")
	testkit.GitDo(t, main, "config", git.BaseConfig("feat/login"), "other")
	if name, _, err := git.Find(tree).Base(ctx); name != "other" || err != nil {
		t.Errorf("base = %q, %v", name, err)
	}
}

func TestDiffShowsNewFilesAndLeavesTheIndexAlone(t *testing.T) {
	t.Parallel()
	_, tree := testkit.TestRepo(t)
	c := git.Find(tree)
	var out bytes.Buffer
	run := func() string {
		out.Reset()
		if err := (&worktree.DiffView{Tree: c, In: strings.NewReader(""), Out: &out, Errs: &out}).Run(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run(); !strings.Contains(got, "no changes since main") {
		t.Errorf("got %q", got)
	}
	testkit.Put(t, filepath.Join(tree, "a.txt"), "1\n3\n")
	testkit.Put(t, filepath.Join(tree, "web", "new.txt"), "fresh\n")
	before := testkit.GitDo(t, tree, "status", "--porcelain")
	got := run()
	if !strings.Contains(got, "\n-2\n") || !strings.Contains(got, "\n+fresh\n") {
		t.Errorf("diff is missing something:\n%s", got)
	}
	if after := testkit.GitDo(t, tree, "status", "--porcelain"); after != before || !strings.Contains(after, "?? web/new.txt") {
		t.Errorf("status changed from %q to %q", before, after)
	}
}

func TestMatchCheckout(t *testing.T) {
	a := &git.Checkout{Root: `C:\a.worktrees\fix`, Branch: "fix/one", Linked: true}
	b := &git.Checkout{Root: `C:\b`, Branch: "main"}
	b2 := &git.Checkout{Root: `C:\c`, Branch: "main"}
	all := []*git.Checkout{a, b, b, b2}
	if c, err := worktree.MatchCheckout(all, "fix/one"); c != a || err != nil {
		t.Error("by branch", c, err)
	}
	if c, err := worktree.MatchCheckout(all, "FIX"); c != a || err != nil {
		t.Error("by folder", c, err)
	}
	if _, err := worktree.MatchCheckout(all, "main"); err == nil {
		t.Error("main is in two repos, so it should ask")
	}
	if c, err := worktree.MatchCheckout(all, "nope"); c != nil || err != nil {
		t.Error("no match", c, err)
	}
}

func TestWorktreesWithoutAnAgent(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	main, tree := testkit.TestRepo(t)
	at := func(dir string) *session.Session { s := sess("x", session.Idle, 0); s.Cwd = dir; return s }

	snap := discover.Snapshot{Sessions: []*session.Session{at(main)}}
	snap.AddCheckouts()
	if len(snap.Worktrees) != 1 {
		t.Fatalf("worktrees = %v", snap.Worktrees)
	}
	w := snap.Worktrees[0]
	if w.Name != "feat-login" || w.Branch() != "feat/login" || w.Folder() != "api [1]" || w.Status != session.NoAgent || w.Pane != nil {
		t.Errorf("row = %+v", w)
	}
	cfg := testConfig(t)
	cfg.AddRule(config.Rule{Session: w.Key()})
	if l := config.BuildListing(snap.Rows(), cfg, config.Filter{}, t0); l.Hidden != 1 {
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

func TestReadyIsNextAfterNeedsYou(t *testing.T) {
	ready, waiting, idle := sess("r", session.Ready, time.Hour), sess("w", session.NeedsYou, time.Minute), sess("i", session.Idle, time.Hour)
	cfg := testConfig(t)
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle, ready, waiting}, cfg, config.Filter{}, t0)); s != waiting {
		t.Errorf("next = %v", s)
	}
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle, ready}, cfg, config.Filter{}, t0)); s != ready {
		t.Errorf("next = %v", s)
	}
	if s := ui.NextWaiting(config.BuildListing([]*session.Session{idle}, cfg, config.Filter{}, t0)); s != nil {
		t.Errorf("next = %v", s)
	}
	ready.Since = t0.Add(-100 * time.Hour)
	if l := config.BuildListing([]*session.Session{ready}, cfg, config.Filter{}, t0); l.Hidden != 0 {
		t.Error("the idle cutoff must not hide something you have not seen")
	}
}

func TestWorkedSurvivesReports(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	last := func() *session.Session {
		t.Helper()
		all := report.CollectReported()
		if len(all) != 1 {
			t.Fatalf("sessions = %v", all)
		}
		return all[0]
	}
	say := func(id, state string) {
		t.Helper()
		in := `{"agent":"pi","session_id":"` + id + `","pid":` + strconv.Itoa(os.Getpid()) + `,"state":"` + state + `"}`
		if err := report.Report(strings.NewReader(in), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	say("a", "idle")
	if last().Worked {
		t.Error("only started")
	}
	say("a", "working")
	say("a", "idle")
	if !last().Worked {
		t.Error("it has worked")
	}
	say("b", "idle")
	if last().Worked {
		t.Error("a new session has not")
	}
}

func TestCountsShowInRowsOnlyWhenThereAreAny(t *testing.T) {
	s := sess("task", session.Ready, time.Minute)
	s.Tree = &git.Checkout{Root: `C:\r`, Branch: "feat/login"}
	k := session.NewCounter()
	k.Run = func(context.Context, *git.Checkout) (git.LineCount, error) {
		return git.LineCount{Added: 120, Deleted: 8}, nil
	}
	rows := []*session.Session{s, sess("other", session.Idle, 0)}
	k.Fill(rows)
	if e := ui.ExtrasOf(rows); !e.Branch || e.Changes {
		t.Errorf("before counting: %+v", e)
	}
	<-k.Update(rows)
	k.Fill(rows)
	row := ansi.Strip(ui.RenderRow(s, 1, 120, false, t0, ui.ExtrasOf(rows)))
	for _, want := range []string{"feat/login", "+120 -8", "◆ ready"} {
		if !strings.Contains(row, want) {
			t.Errorf("%q is missing in %q", want, row)
		}
	}
	calls := 0
	k.Run = func(context.Context, *git.Checkout) (git.LineCount, error) { calls++; return git.LineCount{}, nil }
	<-k.Update(rows)
	if calls != 0 {
		t.Error("counted again too soon")
	}
	s.Tree = &git.Checkout{Root: `C:\r`, Branch: "another"}
	<-k.Update(rows)
	if calls != 1 {
		t.Error("another branch needs a new count")
	}
}
