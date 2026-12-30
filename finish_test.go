package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func commit(t *testing.T, dir, file, text string) string {
	t.Helper()
	put(t, filepath.Join(dir, file), text)
	gitDo(t, dir, "add", ".")
	gitDo(t, dir, "commit", "-qm", "change "+file)
	return gitDo(t, dir, "rev-parse", "HEAD")
}

func looked(t *testing.T, dir string, snap Snapshot) *oldWork {
	t.Helper()
	w, err := inspect(context.Background(), snap, openCheckout(dir))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func state(t *testing.T, dir string) string {
	t.Helper()
	return gitDo(t, dir, "status", "--porcelain") + "\n" + gitDo(t, dir, "rev-parse", "HEAD") + "\n" + gitDo(t, dir, "branch", "-a")
}

func TestMergeAndRemove(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	ctx := context.Background()
	main, tree := testRepo(t)
	t.Chdir(main)
	head := commit(t, tree, "new.txt", "x\n")
	gitDo(t, main, "config", "branch.main.mergeoptions", "--squash --ff")
	put(t, filepath.Join(main, "scratch.txt"), "mine") // untracked files do not matter
	w := looked(t, tree, Snapshot{})
	if err := w.merge(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if got := gitDo(t, main, "log", "-1", "--format=%s|%P"); !strings.HasPrefix(got, "Merge branch 'feat/login'") || !strings.HasSuffix(got, head) || len(strings.Fields(strings.Split(got, "|")[1])) != 2 {
		t.Errorf("not a merge commit: %s", got)
	}
	put(t, filepath.Join(tree, "x.log"), "ignored") // and neither do ignored ones
	put(t, filepath.Join(tree, "bash.exe.stackdump"), "crash")
	if err := os.Chmod(filepath.Join(tree, "x.log"), 0o444); err != nil {
		t.Fatal(err)
	}
	if later, err := w.remove(ctx); later || err != nil {
		t.Fatal(later, err)
	}
	if _, err := os.Stat(filepath.Dir(tree)); err == nil {
		t.Error("the empty folder for worktrees is still there")
	}
	if got := gitDo(t, main, "branch", "--format=%(refname:short)"); got != "main" {
		t.Errorf("branches: %s", got)
	}
	if read(t, main, "new.txt") != "x\n" || read(t, main, "scratch.txt") != "mine" {
		t.Error("files are wrong")
	}
}

func TestMergeConflictChangesNothing(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	commit(t, tree, "a.txt", "theirs\n")
	commit(t, main, "a.txt", "ours\n")
	before := state(t, main) + state(t, tree)
	err := looked(t, tree, Snapshot{}).merge(context.Background(), "main")
	if err == nil || !strings.Contains(err.Error(), "    a.txt\n") || !strings.Contains(err.Error(), "git merge main") {
		t.Errorf("err = %v", err)
	}
	if after := state(t, main) + state(t, tree); after != before || inProgress(openCheckout(main)) != "" {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
}

func TestMergeRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testRepo(t)
	commit(t, tree, "new.txt", "x\n")
	try := func(want string) {
		t.Helper()
		before := state(t, main)
		if err := looked(t, tree, Snapshot{}).merge(ctx, "main"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if state(t, main) != before {
			t.Error("something changed")
		}
	}
	put(t, filepath.Join(main, "a.txt"), "changed\n")
	try("uncommitted changes")
	gitDo(t, main, "checkout", "-q", "a.txt")
	put(t, filepath.Join(main, "new.txt"), "in the way\n")
	try("new.txt")
	if read(t, main, "new.txt") != "in the way\n" {
		t.Error("overwrote a file")
	}
	_ = os.Remove(filepath.Join(main, "new.txt"))
	put(t, filepath.Join(main, ".git", "hooks", "pre-merge-commit"), "#!/bin/sh\necho no >&2\nexit 1\n")
	try("no")
	_ = os.Remove(filepath.Join(main, ".git", "hooks", "pre-merge-commit"))
	gitDo(t, main, "switch", "-qc", "other")
	try("git switch main")
}

func TestMergeWhereTheBaseIsOpen(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	second := filepath.Join(filepath.Dir(tree), "second")
	gitDo(t, main, "worktree", "add", "-q", "-b", "second", second, "feat/login")
	head := commit(t, second, "s.txt", "s\n")
	gitDo(t, main, "config", baseConfig("second"), "feat/login")
	w := looked(t, second, Snapshot{})
	base := w.tree.baseName(context.Background())
	if base != "feat/login" {
		t.Fatalf("base = %s", base)
	}
	if err := w.merge(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	gitDo(t, tree, "merge-base", "--is-ancestor", head, "HEAD")
	// When that branch is gone, it is the default one again.
	gitDo(t, main, "config", baseConfig("second"), "gone")
	if base := w.tree.baseName(context.Background()); base != "main" {
		t.Errorf("base = %s", base)
	}
}

func TestLanded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testRepo(t)
	try := func(want string) {
		t.Helper()
		in, copied := landed(ctx, main, gitDo(t, tree, "rev-parse", "HEAD"), "main")
		got := in
		if copied {
			got += " copied"
		}
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	try("main")
	commit(t, tree, "b.txt", "1\n")
	commit(t, tree, "c.txt", "2\n")
	try("")
	commit(t, main, "other.txt", "o\n")
	// Part of it is not enough.
	gitDo(t, main, "cherry-pick", "feat/login~1")
	try("")
	gitDo(t, main, "cherry-pick", "feat/login")
	try("main copied")
	gitDo(t, main, "reset", "-q", "--hard", "HEAD~2")
	gitDo(t, main, "merge", "-q", "--squash", "feat/login")
	gitDo(t, main, "commit", "-qm", "all at once")
	try("main copied")
	commit(t, tree, "d.txt", "3\n")
	try("")
	// Commits that cancel out look like any empty commit.
	gitDo(t, tree, "reset", "-q", "--hard", "main")
	commit(t, tree, "e.txt", "e\n")
	gitDo(t, tree, "revert", "--no-edit", "HEAD")
	gitDo(t, main, "commit", "-q", "--allow-empty", "-m", "empty")
	try("")
	// On origin only.
	gitDo(t, main, "update-ref", "refs/remotes/origin/main", "feat/login")
	try("origin/main")
}

func TestInspectRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testRepo(t)
	try := func(dir, want string, snap Snapshot) {
		t.Helper()
		if _, err := inspect(ctx, snap, openCheckout(dir)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	try(main, "main checkout", Snapshot{})
	try(tree, "psmux broke", Snapshot{Incomplete: true, Warnings: []string{"psmux broke"}})
	gitDo(t, main, "worktree", "lock", "--reason", "on a stick", tree)
	try(tree, "locked (on a stick)", Snapshot{})
	gitDo(t, main, "worktree", "unlock", tree)
	inner := filepath.Join(tree, "inner")
	gitDo(t, main, "worktree", "add", "-q", "-b", "inner", inner)
	try(tree, "another worktree", Snapshot{})
	gitDo(t, main, "worktree", "remove", inner)
	put(t, filepath.Join(openCheckout(tree).gitDir, "modules", "sub", "HEAD"), "")
	try(tree, "submodules", Snapshot{})
}

func TestWhatBelongsToAWorktree(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	gitDo(t, main, "config", sessionConfig("feat/login"), sessionRef{"dev", "made"}.String())
	pane := func(server, session string, window int, path string) *Pane {
		return &Pane{Server: server, Session: session, Window: window, Path: path}
	}
	sub := filepath.Join(tree, "web")
	snap := Snapshot{panes: []*Pane{
		pane("dev", "made", 0, tree), pane("dev", "made", 1, `C:\`), // made by taskmux new
		pane("", "byhand", 0, sub), pane("", "byhand", 1, tree), // nothing elsewhere
		pane("", "made", 0, main), pane("", "work", 0, main), // same name on another server
	}}
	w := looked(t, tree, snap)
	if want := []sessionRef{{"dev", "made"}, {"", "byhand"}}; !slices.Equal(w.ends, want) || len(w.others) != 0 {
		t.Errorf("ends %v, others %v", w.ends, w.others)
	}
	if err := w.blocked(false); err != nil {
		t.Error(err)
	}
	visit := pane("", "work", 1, sub)
	snap.panes = append(snap.panes, visit)
	w = looked(t, tree, snap)
	if len(w.ends) != 2 || len(w.others) != 1 || w.blocked(true) == nil {
		t.Errorf("a visiting pane: ends %v, others %v, %v", w.ends, w.others, w.blocked(true))
	}
}

func TestBusyAgentsBlock(t *testing.T) {
	t.Parallel()
	_, tree := testRepo(t)
	p := &Pane{Session: "s", Path: tree}
	for _, c := range []struct {
		status           Status
		pane             *Pane
		cwd              string
		finish, dropping bool // allowed
	}{
		{Idle, p, tree, true, true},
		{Ready, p, filepath.Join(tree, "web"), true, true},
		{Working, p, tree, false, true},
		{NeedsYou, p, tree, false, true},
		{Unknown, p, tree, false, true},
		{Idle, nil, tree, false, false}, // in the desktop app
		{Working, nil, tree + "-other", true, true},
	} {
		s := &Session{Agent: "claude", ID: "a", Status: c.status, Pane: c.pane, Cwd: c.cwd}
		w := looked(t, tree, Snapshot{Sessions: []*Session{s}, panes: []*Pane{p}})
		if got := w.blocked(false) == nil; got != c.finish {
			t.Errorf("%v: finish %v", c, w.blocked(false))
		}
		if got := w.blocked(true) == nil; got != c.dropping {
			t.Errorf("%v: drop %v", c, w.blocked(true))
		}
	}
}

func TestOwnFolderBlocks(t *testing.T) {
	_, tree := testRepo(t)
	for _, k := range []string{"TMUX", "PSMUX_SESSION", "PSMUX_POPUP"} {
		t.Setenv(k, "")
	}
	t.Chdir(filepath.Join(tree, "web"))
	snap := Snapshot{panes: []*Pane{{Session: "s", Path: tree}}}
	if w := looked(t, tree, snap); w.blocked(true) == nil || w.inside {
		t.Error("a terminal in the folder must block it")
	}
	t.Setenv("TMUX", "/tmp/psmux-1/default,1,0")
	t.Setenv("PSMUX_SESSION", "s")
	if w := looked(t, tree, snap); w.blocked(true) != nil || !w.inside {
		t.Error("its own session must not block it")
	}
}

func TestRemoveKeepsWhatIsNew(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	ctx := context.Background()
	main, tree := testRepo(t)
	t.Chdir(main)
	put(t, filepath.Join(tree, "known.txt"), "k")
	j := looked(t, tree, Snapshot{}).job()
	put(t, filepath.Join(tree, "late.txt"), "l")
	if err := j.run(ctx); err == nil || read(t, tree, "late.txt") != "l" {
		t.Errorf("a new file was lost: %v", err)
	}
	_ = os.Remove(filepath.Join(tree, "late.txt"))
	gitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "late")
	if err := j.run(ctx); err == nil || read(t, tree, "known.txt") != "k" {
		t.Errorf("a new commit was lost: %v", err)
	}
	// Dropping what you agreed to is fine, and links are not followed.
	j = looked(t, tree, Snapshot{}).job()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(tree, "x.log"), filepath.Join(main, "web")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f, err := os.Open(filepath.Join(tree, "known.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.run(ctx); err == nil || read(t, tree, "a.txt") == "missing" || !strings.Contains(gitDo(t, main, "branch"), "feat/login") {
		t.Errorf("a folder in use: %v", err)
	}
	f.Close()
	if err := j.run(ctx); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "web", "b.txt") != "b\n" {
		t.Error("deleted files behind a link")
	}
	if got := read(t, os.Getenv("TASKMUX_DATA"), "removed.txt"); !strings.Contains(got, "  "+j.Head[:12]+"  feat/login  ") {
		t.Errorf("log: %q", got)
	}
	if err := j.run(ctx); err == nil {
		t.Error("the second time there is nothing to remove")
	}
}

func TestOnlyHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testRepo(t)
	commit(t, tree, "b.txt", "1\n")
	commit(t, tree, "c.txt", "2\n")
	count := func(want int) {
		t.Helper()
		if got, err := looked(t, tree, Snapshot{}).onlyHere(ctx); err != nil || len(got) != want {
			t.Errorf("got %q, %v, want %d", got, err, want)
		}
	}
	count(2)
	gitDo(t, main, "branch", "copy", "feat/login~1")
	count(1)
	gitDo(t, main, "update-ref", "refs/remotes/origin/feat/login", "feat/login")
	count(0)
	gitDo(t, tree, "switch", "-q", "--detach")
	commit(t, tree, "d.txt", "3\n")
	count(1)
}

func TestCleanable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testRepo(t)
	try := func(want string, lost int) {
		t.Helper()
		_, reason, commits, err := cleanable(ctx, Snapshot{}, openCheckout(tree))
		if err != nil {
			reason = "kept: " + err.Error()
		}
		if reason != want || len(commits) != lost {
			t.Errorf("got %q and %q, want %q", reason, commits, want)
		}
	}
	try("kept: nothing was committed on it yet", 0)
	commit(t, tree, "b.txt", "1\n")
	try("kept: 1 commit not in main", 0)
	put(t, filepath.Join(tree, "c.txt"), "")
	try("kept: 1 file with uncommitted changes", 0)
	_ = os.Remove(filepath.Join(tree, "c.txt"))
	// Pushed, and deleted there.
	gitDo(t, main, "remote", "add", "origin", "nowhere")
	gitDo(t, main, "config", "branch.feat/login.remote", "origin")
	gitDo(t, main, "config", "branch.feat/login.merge", "refs/heads/feat/login")
	try("its branch on origin was deleted, but its changes were not found in main", 1)
	gitDo(t, main, "merge", "-q", "--squash", "feat/login")
	gitDo(t, main, "commit", "-qm", "s")
	try("its changes are in main, in other commits", 0)
	gitDo(t, main, "reset", "-q", "--hard", "HEAD~1")
	gitDo(t, main, "merge", "-q", "--ff-only", "feat/login")
	try("merged into main", 0)
}

func TestNextPane(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	j := cleanupJob{Main: main, Root: tree, Sessions: []sessionRef{{"", "old"}}}
	a := &Pane{Session: "a", Path: `C:\`, Active: true}
	b := &Pane{Session: "b", Path: filepath.Join(main, "web")}
	c := &Pane{Session: "b", Window: 1, Path: main, Active: true}
	old := &Pane{Session: "old", Path: main, Active: true}
	if got := nextPane([]*Pane{old, a, b, c}, j); got != c {
		t.Errorf("got %+v", got)
	}
	if got := nextPane([]*Pane{old}, j); got != nil {
		t.Errorf("got %+v", got)
	}
}

func TestCleanupProblemIsShownWhileItMatters(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	root := filepath.Join(t.TempDir(), "tree [1]")
	put(t, filepath.Join(root, "x"), "")
	noteCleanup(root, os.ErrPermission)
	if got := cleanupProblem(); !strings.Contains(got, "permission") {
		t.Errorf("got %q", got)
	}
	old := time.Now().Add(-25 * time.Hour)
	_ = os.Chtimes(cleanupFile(), old, old)
	if got := cleanupProblem(); got != "" {
		t.Errorf("after a day: %q", got)
	}
	noteCleanup(root, os.ErrPermission)
	if err := os.Rename(root, root+".removing-1"); err != nil {
		t.Fatal(err)
	}
	if cleanupProblem() == "" {
		t.Error("half a folder is left, and nothing says so")
	}
	noteCleanup(root, nil)
	if got := cleanupProblem(); got != "" {
		t.Errorf("solved, but got %q", got)
	}
}

func TestPullRequestPage(t *testing.T) {
	t.Parallel()
	for _, c := range [][4]string{
		{"git@github.com:o/r.git", "git@github.com:o/r.git", "feat/x", "https://github.com/o/r/compare/main...feat/x?expand=1"},
		{"https://github.com/o/r", "https://github.com/o/r", "fix#1 &a", "https://github.com/o/r/compare/main...fix%231%20&a?expand=1"},
		{"https://github.com/o/r.git", "ssh://git@github.com/me/r.git", "x", "https://github.com/o/r/compare/main...me:x?expand=1"},
		{"https://user@github.com/o/r.x.git", "https://user@github.com/o/r.x.git", "x", "https://github.com/o/r.x/compare/main...x?expand=1"},
		{"https://gitlab.com/o/r.git", "https://gitlab.com/o/r.git", "x", ""},
		{"https://evil.example/github.com/o/r", "https://evil.example/github.com/o/r", "x", ""},
		{`C:\repos\r`, `C:\repos\r`, "x", ""},
	} {
		if got := pullRequestPage(c[0], c[1], "main", c[2]); got != c[3] {
			t.Errorf("%s: got %q, want %q", c[0], got, c[3])
		}
	}
}
