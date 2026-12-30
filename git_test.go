package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func gitDo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.autocrlf=false", "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Env = gitEnv("GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testRepo has a main checkout and a worktree on the branch feat/login.
func testRepo(t *testing.T) (main, tree string) {
	t.Helper()
	dir := t.TempDir()
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		dir = long
	}
	main, tree = filepath.Join(dir, "api [1]"), filepath.Join(dir, "api.worktrees", "feat-login")
	put(t, filepath.Join(main, "a.txt"), "1\n2\n3\n")
	put(t, filepath.Join(main, "web", "b.txt"), "b\n")
	put(t, filepath.Join(main, ".gitignore"), "*.log\n")
	gitDo(t, main, "init", "-q", "-b", "main")
	gitDo(t, main, "config", "core.autocrlf", "false")
	gitDo(t, main, "config", "user.name", "t")
	gitDo(t, main, "config", "user.email", "t@example.invalid")
	gitDo(t, main, "add", ".")
	gitDo(t, main, "commit", "-qm", "first")
	gitDo(t, main, "worktree", "add", "-q", "-b", "feat/login", tree)
	return main, tree
}

func TestFindCheckout(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	c := findCheckout(filepath.Join(main, "web"))
	if c == nil || !sameFolder(c.Root, main) || c.Branch != "main" || c.Linked {
		t.Fatalf("main checkout = %+v", c)
	}
	w := findCheckout(filepath.Join(tree, "web"))
	if w == nil || !sameFolder(w.Root, tree) || !sameFolder(w.Main, main) || w.Branch != "feat/login" || !w.Linked || w.repo() != "api [1]" {
		t.Fatalf("worktree = %+v", w)
	}
	if l := linkedCheckouts(c.common); len(l) != 1 || !sameFolder(l[0].Root, tree) {
		t.Errorf("linked = %v", l)
	}
	if w.used().IsZero() {
		t.Error("a worktree should say when it was last used")
	}
	gitDo(t, tree, "checkout", "-q", "--detach")
	if b := findCheckout(tree).Branch; len(b) != 9 || b[0] != '(' {
		t.Errorf("detached branch = %q", b)
	}
	for _, dir := range []string{"", "web", filepath.Dir(main), `Z:\no\such\folder`} {
		if c := findCheckout(dir); c != nil && !strings.HasPrefix(strings.ToLower(filepath.Dir(main)), strings.ToLower(c.Root)) {
			t.Errorf("%q: found %+v", dir, c)
		}
	}
	// A worktree whose folder is gone is not listed.
	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	if l := linkedCheckouts(c.common); len(l) != 0 {
		t.Errorf("a deleted worktree is still listed: %v", l)
	}
}

func TestCount(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	ctx := context.Background()
	check := func(what, dir string, want lineCount) {
		t.Helper()
		got, err := findCheckout(dir).count(ctx)
		if err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", what, got, err, want)
		}
	}
	check("nothing changed", tree, lineCount{})
	put(t, filepath.Join(tree, "a.txt"), "1\n2\n3\n4\n")
	gitDo(t, tree, "commit", "-qam", "more")
	put(t, filepath.Join(tree, "a.txt"), "1\n3\n4\n5\n") // not committed
	put(t, filepath.Join(tree, "new ü.txt"), "x\ny")     // not added
	put(t, filepath.Join(tree, "skip.log"), "ignored\n")
	put(t, filepath.Join(tree, "pic.bin"), "\x00\n\n")
	check("commit, edit and new file", tree, lineCount{4, 1})

	// Commits that main gets later are not the branch's doing.
	put(t, filepath.Join(main, "c.txt"), "c\n")
	gitDo(t, main, "add", ".")
	gitDo(t, main, "commit", "-qm", "main moves on")
	check("after main moved on", tree, lineCount{4, 1})
	check("main itself", main, lineCount{})
	put(t, filepath.Join(main, "c.txt"), "d\n")
	check("main with an edit", main, lineCount{1, 1})

	// The base that taskmux saved comes first.
	gitDo(t, main, "branch", "other", "feat/login")
	gitDo(t, main, "config", baseConfig("feat/login"), "other")
	if name, _, err := findCheckout(tree).base(ctx); name != "other" || err != nil {
		t.Errorf("base = %q, %v", name, err)
	}
}

func TestDiffShowsNewFilesAndLeavesTheIndexAlone(t *testing.T) {
	t.Parallel()
	_, tree := testRepo(t)
	c := findCheckout(tree)
	var out bytes.Buffer
	run := func() string {
		out.Reset()
		if err := (&diffView{tree: c, in: strings.NewReader(""), out: &out, errs: &out}).Run(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run(); !strings.Contains(got, "no changes since main") {
		t.Errorf("got %q", got)
	}
	put(t, filepath.Join(tree, "a.txt"), "1\n3\n")
	put(t, filepath.Join(tree, "web", "new.txt"), "fresh\n")
	before := gitDo(t, tree, "status", "--porcelain")
	got := run()
	if !strings.Contains(got, "\n-2\n") || !strings.Contains(got, "\n+fresh\n") {
		t.Errorf("diff is missing something:\n%s", got)
	}
	if after := gitDo(t, tree, "status", "--porcelain"); after != before || !strings.Contains(after, "?? web/new.txt") {
		t.Errorf("status changed from %q to %q", before, after)
	}
}

func TestMatchCheckout(t *testing.T) {
	a := &checkout{Root: `C:\a.worktrees\fix`, Branch: "fix/one", Linked: true}
	b := &checkout{Root: `C:\b`, Branch: "main"}
	b2 := &checkout{Root: `C:\c`, Branch: "main"}
	all := []*checkout{a, b, b, b2}
	if c, err := matchCheckout(all, "fix/one"); c != a || err != nil {
		t.Error("by branch", c, err)
	}
	if c, err := matchCheckout(all, "FIX"); c != a || err != nil {
		t.Error("by folder", c, err)
	}
	if _, err := matchCheckout(all, "main"); err == nil {
		t.Error("main is in two repos, so it should ask")
	}
	if c, err := matchCheckout(all, "nope"); c != nil || err != nil {
		t.Error("no match", c, err)
	}
}

func TestWorktreesWithoutAnAgent(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	main, tree := testRepo(t)
	at := func(dir string) *Session { s := sess("x", Idle, 0); s.Cwd = dir; return s }

	snap := Snapshot{Sessions: []*Session{at(main)}}
	snap.addCheckouts()
	if len(snap.Worktrees) != 1 {
		t.Fatalf("worktrees = %v", snap.Worktrees)
	}
	w := snap.Worktrees[0]
	if w.Name != "feat-login" || w.Branch() != "feat/login" || w.Folder() != "api [1]" || w.Status != NoAgent || w.Pane != nil {
		t.Errorf("row = %+v", w)
	}
	cfg := testConfig(t)
	cfg.addRule(Rule{Session: w.Key()})
	if l := buildListing(snap.rows(), cfg, Filter{}, t0); l.Hidden != 1 {
		t.Error("a worktree can be hidden")
	}

	snap = Snapshot{Sessions: []*Session{at(filepath.Join(tree, "web"))}}
	snap.addCheckouts()
	if len(snap.Worktrees) != 0 || snap.Sessions[0].Branch() != "feat/login" {
		t.Errorf("an agent works there: %v", snap.Worktrees)
	}

	// A pane alone is enough to know the repo, and it is where Enter goes.
	p := &Pane{Session: "s", Path: tree}
	snap = Snapshot{panes: []*Pane{{Session: "m", Path: main}, p}}
	snap.addCheckouts()
	if len(snap.Worktrees) != 1 || snap.Worktrees[0].Pane != p {
		t.Errorf("worktrees = %v", snap.Worktrees)
	}
	if !(Snapshot{ClaudeFailed: true, Worktrees: snap.Worktrees}).failed() {
		t.Error("worktrees must not hide that no agent could be read")
	}
}

func TestReady(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	now := time.Now().Truncate(time.Second)
	dir, _ := seenDir()
	if err := touch(filepath.Join(dir, seenStart), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	pane := &Pane{Session: "s", Active: true}
	finished := func(name string, ago time.Duration) *Session {
		return &Session{Agent: "pi", ID: name, Status: Idle, Since: now.Add(-ago), Pane: pane, worked: true}
	}
	status := func(s *Session, clients ...Client) Status {
		markReady([]*Session{s}, clients, now)
		return s.Status
	}
	used := func(ago time.Duration) Client { return Client{Session: "s", Activity: now.Add(-ago).Unix()} }

	if s := finished("new", time.Minute); status(s) != Ready || status(s) != Ready {
		t.Error("finished and not seen: ready")
	}
	if status(finished("before", 2*time.Hour)) != Idle {
		t.Error("what finished before taskmux kept track is not new")
	}
	never := finished("never", time.Minute)
	never.worked = false
	if status(never) != Idle {
		t.Error("an agent that was only started has finished nothing")
	}
	desktop := finished("desktop", time.Minute)
	desktop.Pane = nil
	if status(desktop) != Idle {
		t.Error("only sessions in psmux count")
	}

	// Using a window that shows it counts as looking, and is remembered.
	s := finished("watched", time.Minute)
	if status(s, used(2*time.Minute)) != Ready {
		t.Error("used before it finished")
	}
	if status(s, used(30*time.Second)) != Idle || status(s) != Idle {
		t.Error("used after it finished")
	}
	s.Since = now // it finished something else
	if status(s) != Ready {
		t.Error("ready again after more work")
	}
	if status(finished("esc", time.Minute), used(61*time.Second)) != Idle {
		t.Error("a key pressed just before it stopped, such as Esc")
	}
	hidden := finished("elsewhere", time.Minute)
	hidden.Pane = &Pane{Session: "s"}
	if status(hidden, used(0)) != Ready {
		t.Error("another pane of that session is on screen")
	}

	s = finished("opened", time.Minute)
	markSeen(s, now)
	if status(s) != Idle {
		t.Error("opened with taskmux")
	}
	forgetSeen(now.Add(seenKeep + 2*time.Hour))
	if left, _ := os.ReadDir(dir); len(left) != 1 || left[0].Name() != seenStart {
		t.Errorf("left: %v", left)
	}
}

func TestReadyIsNextAfterNeedsYou(t *testing.T) {
	ready, waiting, idle := sess("r", Ready, time.Hour), sess("w", NeedsYou, time.Minute), sess("i", Idle, time.Hour)
	cfg := testConfig(t)
	if s := nextWaiting(buildListing([]*Session{idle, ready, waiting}, cfg, Filter{}, t0)); s != waiting {
		t.Errorf("next = %v", s)
	}
	if s := nextWaiting(buildListing([]*Session{idle, ready}, cfg, Filter{}, t0)); s != ready {
		t.Errorf("next = %v", s)
	}
	if s := nextWaiting(buildListing([]*Session{idle}, cfg, Filter{}, t0)); s != nil {
		t.Errorf("next = %v", s)
	}
	ready.Since = t0.Add(-100 * time.Hour)
	if l := buildListing([]*Session{ready}, cfg, Filter{}, t0); l.Hidden != 0 {
		t.Error("the idle cutoff must not hide something you have not seen")
	}
}

func TestWorkedSurvivesReports(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	last := func() *Session {
		t.Helper()
		all := collectReported()
		if len(all) != 1 {
			t.Fatalf("sessions = %v", all)
		}
		return all[0]
	}
	say := func(id, state string) {
		t.Helper()
		in := `{"agent":"pi","session_id":"` + id + `","pid":` + strconv.Itoa(os.Getpid()) + `,"state":"` + state + `"}`
		if err := report(strings.NewReader(in), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	say("a", "idle")
	if last().worked {
		t.Error("only started")
	}
	say("a", "working")
	say("a", "idle")
	if !last().worked {
		t.Error("it has worked")
	}
	say("b", "idle")
	if last().worked {
		t.Error("a new session has not")
	}
}

func TestCountsShowInRowsOnlyWhenThereAreAny(t *testing.T) {
	s := sess("task", Ready, time.Minute)
	s.Tree = &checkout{Root: `C:\r`, Branch: "feat/login"}
	k := newCounter()
	k.run = func(context.Context, *checkout) (lineCount, error) { return lineCount{120, 8}, nil }
	rows := []*Session{s, sess("other", Idle, 0)}
	k.fill(rows)
	if e := extrasOf(rows); !e.branch || e.changes {
		t.Errorf("before counting: %+v", e)
	}
	<-k.update(rows)
	k.fill(rows)
	row := ansi.Strip(renderRow(s, 1, 120, false, t0, extrasOf(rows)))
	for _, want := range []string{"feat/login", "+120 -8", "◆ ready"} {
		if !strings.Contains(row, want) {
			t.Errorf("%q is missing in %q", want, row)
		}
	}
	calls := 0
	k.run = func(context.Context, *checkout) (lineCount, error) { calls++; return lineCount{}, nil }
	<-k.update(rows)
	if calls != 0 {
		t.Error("counted again too soon")
	}
	s.Tree = &checkout{Root: `C:\r`, Branch: "another"}
	<-k.update(rows)
	if calls != 1 {
		t.Error("another branch needs a new count")
	}
}
