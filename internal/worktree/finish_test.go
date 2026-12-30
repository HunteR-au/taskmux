package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func commit(t *testing.T, dir, file, text string) string {
	t.Helper()
	testkit.Put(t, filepath.Join(dir, file), text)
	testkit.GitDo(t, dir, "add", ".")
	testkit.GitDo(t, dir, "commit", "-qm", "change "+file)
	return testkit.GitDo(t, dir, "rev-parse", "HEAD")
}

func looked(t *testing.T, dir string, snap discover.Snapshot) *OldWork {
	t.Helper()
	w, err := Inspect(context.Background(), snap, git.Open(dir))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func state(t *testing.T, dir string) string {
	t.Helper()
	return testkit.GitDo(t, dir, "status", "--porcelain") + "\n" + testkit.GitDo(t, dir, "rev-parse", "HEAD") + "\n" + testkit.GitDo(t, dir, "branch", "-a")
}

func TestMergeAndRemove(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	t.Chdir(main)
	head := commit(t, tree, "new.txt", "x\n")
	testkit.GitDo(t, main, "config", "branch.main.mergeoptions", "--squash --ff")
	testkit.Put(t, filepath.Join(main, "scratch.txt"), "mine") // untracked files do not matter
	w := looked(t, tree, discover.Snapshot{})
	if err := w.Merge(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if got := testkit.GitDo(t, main, "log", "-1", "--format=%s|%P"); !strings.HasPrefix(got, "Merge branch 'feat/login'") || !strings.HasSuffix(got, head) || len(strings.Fields(strings.Split(got, "|")[1])) != 2 {
		t.Errorf("not a merge commit: %s", got)
	}
	testkit.Put(t, filepath.Join(tree, "x.log"), "ignored") // and neither do ignored ones
	testkit.Put(t, filepath.Join(tree, "bash.exe.stackdump"), "crash")
	if err := os.Chmod(filepath.Join(tree, "x.log"), 0o444); err != nil {
		t.Fatal(err)
	}
	if later, err := w.Remove(ctx); later || err != nil {
		t.Fatal(later, err)
	}
	if _, err := os.Stat(filepath.Dir(tree)); err == nil {
		t.Error("the empty folder for worktrees is still there")
	}
	if got := testkit.GitDo(t, main, "branch", "--format=%(refname:short)"); got != "main" {
		t.Errorf("branches: %s", got)
	}
	if read(t, main, "new.txt") != "x\n" || read(t, main, "scratch.txt") != "mine" {
		t.Error("files are wrong")
	}
}

func TestMergeConflictChangesNothing(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	commit(t, tree, "a.txt", "theirs\n")
	commit(t, main, "a.txt", "ours\n")
	before := state(t, main) + state(t, tree)
	err := looked(t, tree, discover.Snapshot{}).Merge(context.Background(), "main")
	if err == nil || !strings.Contains(err.Error(), "    a.txt\n") || !strings.Contains(err.Error(), "git merge main") {
		t.Errorf("err = %v", err)
	}
	if after := state(t, main) + state(t, tree); after != before || InProgress(git.Open(main)) != "" {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
}

func TestMergeRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	commit(t, tree, "new.txt", "x\n")
	try := func(want string) {
		t.Helper()
		before := state(t, main)
		if err := looked(t, tree, discover.Snapshot{}).Merge(ctx, "main"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if state(t, main) != before {
			t.Error("something changed")
		}
	}
	testkit.Put(t, filepath.Join(main, "a.txt"), "changed\n")
	try("uncommitted changes")
	testkit.GitDo(t, main, "checkout", "-q", "a.txt")
	testkit.Put(t, filepath.Join(main, "new.txt"), "in the way\n")
	try("new.txt")
	if read(t, main, "new.txt") != "in the way\n" {
		t.Error("overwrote a file")
	}
	_ = os.Remove(filepath.Join(main, "new.txt"))
	testkit.Put(t, filepath.Join(main, ".git", "hooks", "pre-merge-commit"), "#!/bin/sh\necho no >&2\nexit 1\n")
	try("no")
	_ = os.Remove(filepath.Join(main, ".git", "hooks", "pre-merge-commit"))
	testkit.GitDo(t, main, "switch", "-qc", "other")
	try("git switch main")
}

func TestMergeWhereTheBaseIsOpen(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	second := filepath.Join(filepath.Dir(tree), "second")
	testkit.GitDo(t, main, "worktree", "add", "-q", "-b", "second", second, "feat/login")
	head := commit(t, second, "s.txt", "s\n")
	testkit.GitDo(t, main, "config", git.BaseConfig("second"), "feat/login")
	w := looked(t, second, discover.Snapshot{})
	base := w.Tree.BaseName(context.Background())
	if base != "feat/login" {
		t.Fatalf("base = %s", base)
	}
	if err := w.Merge(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	testkit.GitDo(t, tree, "merge-base", "--is-ancestor", head, "HEAD")
	// When that branch is gone, it is the default one again.
	testkit.GitDo(t, main, "config", git.BaseConfig("second"), "gone")
	if base := w.Tree.BaseName(context.Background()); base != "main" {
		t.Errorf("base = %s", base)
	}
}

func TestLanded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	try := func(want string) {
		t.Helper()
		in, copied := Landed(ctx, main, testkit.GitDo(t, tree, "rev-parse", "HEAD"), "main")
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
	testkit.GitDo(t, main, "cherry-pick", "feat/login~1")
	try("")
	testkit.GitDo(t, main, "cherry-pick", "feat/login")
	try("main copied")
	testkit.GitDo(t, main, "reset", "-q", "--hard", "HEAD~2")
	testkit.GitDo(t, main, "merge", "-q", "--squash", "feat/login")
	testkit.GitDo(t, main, "commit", "-qm", "all at once")
	try("main copied")
	commit(t, tree, "d.txt", "3\n")
	try("")
	// Commits that cancel out look like any empty commit.
	testkit.GitDo(t, tree, "reset", "-q", "--hard", "main")
	commit(t, tree, "e.txt", "e\n")
	testkit.GitDo(t, tree, "revert", "--no-edit", "HEAD")
	testkit.GitDo(t, main, "commit", "-q", "--allow-empty", "-m", "empty")
	try("")
	// On origin only.
	testkit.GitDo(t, main, "update-ref", "refs/remotes/origin/main", "feat/login")
	try("origin/main")
}

func TestInspectRefuses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	try := func(dir, want string, snap discover.Snapshot) {
		t.Helper()
		if _, err := Inspect(ctx, snap, git.Open(dir)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	try(main, "main checkout", discover.Snapshot{})
	try(tree, "psmux broke", discover.Snapshot{Incomplete: true, Warnings: []string{"psmux broke"}})
	testkit.GitDo(t, main, "worktree", "lock", "--reason", "on a stick", tree)
	try(tree, "locked (on a stick)", discover.Snapshot{})
	testkit.GitDo(t, main, "worktree", "unlock", tree)
	inner := filepath.Join(tree, "inner")
	testkit.GitDo(t, main, "worktree", "add", "-q", "-b", "inner", inner)
	try(tree, "another worktree", discover.Snapshot{})
	testkit.GitDo(t, main, "worktree", "remove", inner)
	testkit.Put(t, filepath.Join(git.Open(tree).GitDir, "modules", "sub", "HEAD"), "")
	try(tree, "submodules", discover.Snapshot{})
}

func TestWhatBelongsToAWorktree(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	testkit.GitDo(t, main, "config", SessionConfig("feat/login"), SessionRef{Server: "dev", Name: "made"}.String())
	pane := func(server, session string, window int, path string) *psmux.Pane {
		return &psmux.Pane{Server: server, Session: session, Window: window, Path: path}
	}
	sub := filepath.Join(tree, "web")
	snap := discover.Snapshot{Panes: []*psmux.Pane{
		pane("dev", "made", 0, tree), pane("dev", "made", 1, `C:\`), // made by taskmux new
		pane("", "byhand", 0, sub), pane("", "byhand", 1, tree), // nothing elsewhere
		pane("", "made", 0, main), pane("", "work", 0, main), // same name on another server
	}}
	w := looked(t, tree, snap)
	if want := []SessionRef{{Server: "dev", Name: "made"}, {Server: "", Name: "byhand"}}; !slices.Equal(w.Ends, want) || len(w.Others) != 0 {
		t.Errorf("ends %v, others %v", w.Ends, w.Others)
	}
	if err := w.Blocked(false); err != nil {
		t.Error(err)
	}
	visit := pane("", "work", 1, sub)
	snap.Panes = append(snap.Panes, visit)
	w = looked(t, tree, snap)
	if len(w.Ends) != 2 || len(w.Others) != 1 || w.Blocked(true) == nil {
		t.Errorf("a visiting pane: ends %v, others %v, %v", w.Ends, w.Others, w.Blocked(true))
	}
}

func TestBusyAgentsBlock(t *testing.T) {
	t.Parallel()
	_, tree := testkit.TestRepo(t)
	p := &psmux.Pane{Session: "s", Path: tree}
	for _, c := range []struct {
		status           session.Status
		pane             *psmux.Pane
		cwd              string
		finish, dropping bool // allowed
	}{
		{session.Idle, p, tree, true, true},
		{session.Ready, p, filepath.Join(tree, "web"), true, true},
		{session.Working, p, tree, false, true},
		{session.NeedsYou, p, tree, false, true},
		{session.Unknown, p, tree, false, true},
		{session.Idle, nil, tree, false, false}, // in the desktop app
		{session.Working, nil, tree + "-other", true, true},
	} {
		s := &session.Session{Agent: "claude", ID: "a", Status: c.status, Pane: c.pane, Cwd: c.cwd}
		w := looked(t, tree, discover.Snapshot{Sessions: []*session.Session{s}, Panes: []*psmux.Pane{p}})
		if got := w.Blocked(false) == nil; got != c.finish {
			t.Errorf("%v: finish %v", c, w.Blocked(false))
		}
		if got := w.Blocked(true) == nil; got != c.dropping {
			t.Errorf("%v: drop %v", c, w.Blocked(true))
		}
	}
}

func TestOpenEditorsBlockFinish(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	agent, shell := &psmux.Pane{Session: "s", Path: tree}, &psmux.Pane{Session: "s", Window: 1, Path: tree}
	inMain := &psmux.Pane{Session: "s", Window: 2, Path: main}
	bash := Program{`C:\Git\bin\bash.exe`, []string{"bash", "-l"}, 1}
	hx := Program{`C:\x\hx.exe`, []string{"hx", "."}, 2}
	vim := Program{`C:\Git\usr\bin\vim.exe`, []string{"vim", "COMMIT_EDITMSG"}, 3}
	git1 := Program{`C:\Git\cmd\git.exe`, []string{"git", "commit"}, 4}
	panes := []*psmux.Pane{agent, shell, inMain}
	running := map[*psmux.Pane][]Program{agent: {bash, git1, vim}, shell: {bash, hx}, inMain: {hx}}

	w := looked(t, tree, discover.Snapshot{Panes: []*psmux.Pane{agent, shell}})
	if w.Blocked(false) != nil {
		t.Fatal(w.Blocked(false))
	}
	w.editors = openEditors([]*psmux.Pane{agent, shell}, running)
	if len(w.editors) != 2 || w.editors[0].name != "vim" || w.editors[1].name != "helix" {
		t.Fatalf("found %v", w.editors)
	}
	if err := w.Blocked(false); err == nil || !strings.Contains(err.Error(), "vim is open in the psmux pane s:0.0; save") {
		t.Errorf("finish: %v", err)
	}
	if err := w.Blocked(true); err != nil {
		t.Errorf("drop asks instead: %v", err)
	}
	if got := openEditors([]*psmux.Pane{shell}, map[*psmux.Pane][]Program{shell: {bash}}); got != nil {
		t.Errorf("found %v in a shell", got)
	}

	helix, vimEditor := &config.Editors[0], &config.Editors[1]
	for _, c := range []struct {
		root   string
		editor *config.Editor
		want   *psmux.Pane
	}{
		{tree, helix, shell},
		{main, helix, inMain},
		{tree, vimEditor, nil}, // git has that one open
	} {
		if got := editorPane(panes, running, git.Open(c.root), c.editor); got != c.want {
			t.Errorf("%s in %s: %v", c.editor.Name, c.root, got)
		}
	}
}

func TestOwnFolderBlocks(t *testing.T) {
	_, tree := testkit.TestRepo(t)
	for _, k := range []string{"TMUX", "PSMUX_SESSION", "PSMUX_POPUP"} {
		t.Setenv(k, "")
	}
	t.Chdir(filepath.Join(tree, "web"))
	snap := discover.Snapshot{Panes: []*psmux.Pane{{Session: "s", Path: tree}}}
	if w := looked(t, tree, snap); w.Blocked(true) == nil || w.Inside {
		t.Error("a terminal in the folder must block it")
	}
	t.Setenv("TMUX", "/tmp/psmux-1/default,1,0")
	t.Setenv("PSMUX_SESSION", "s")
	if w := looked(t, tree, snap); w.Blocked(true) != nil || !w.Inside {
		t.Error("its own session must not block it")
	}
}

func TestRemoveKeepsWhatIsNew(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	t.Chdir(main)
	testkit.Put(t, filepath.Join(tree, "known.txt"), "k")
	j := looked(t, tree, discover.Snapshot{}).Job()
	testkit.Put(t, filepath.Join(tree, "late.txt"), "l")
	if err := j.Run(ctx); err == nil || read(t, tree, "late.txt") != "l" {
		t.Errorf("a new file was lost: %v", err)
	}
	_ = os.Remove(filepath.Join(tree, "late.txt"))
	testkit.GitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "late")
	if err := j.Run(ctx); err == nil || read(t, tree, "known.txt") != "k" {
		t.Errorf("a new commit was lost: %v", err)
	}
	// Dropping what you agreed to is fine, and links are not followed.
	j = looked(t, tree, discover.Snapshot{}).Job()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(tree, "x.log"), filepath.Join(main, "web")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f, err := os.Open(filepath.Join(tree, "known.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Run(ctx); err == nil || read(t, tree, "a.txt") == "missing" || !strings.Contains(testkit.GitDo(t, main, "branch"), "feat/login") {
		t.Errorf("a folder in use: %v", err)
	}
	f.Close()
	if err := j.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "web", "b.txt") != "b\n" {
		t.Error("deleted files behind a link")
	}
	if got := read(t, os.Getenv("TASKMUX_DATA"), "removed.txt"); !strings.Contains(got, "  "+j.Head[:12]+"  feat/login  ") {
		t.Errorf("log: %q", got)
	}
	if err := j.Run(ctx); err == nil {
		t.Error("the second time there is nothing to remove")
	}
}

func TestOnlyHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	commit(t, tree, "b.txt", "1\n")
	commit(t, tree, "c.txt", "2\n")
	count := func(want int) {
		t.Helper()
		if got, err := looked(t, tree, discover.Snapshot{}).OnlyHere(ctx); err != nil || len(got) != want {
			t.Errorf("got %q, %v, want %d", got, err, want)
		}
	}
	count(2)
	testkit.GitDo(t, main, "branch", "copy", "feat/login~1")
	count(1)
	testkit.GitDo(t, main, "update-ref", "refs/remotes/origin/feat/login", "feat/login")
	count(0)
	testkit.GitDo(t, tree, "switch", "-q", "--detach")
	commit(t, tree, "d.txt", "3\n")
	count(1)
}

func TestCleanable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	try := func(want string, lost int) {
		t.Helper()
		_, reason, commits, err := Cleanable(ctx, discover.Snapshot{}, git.Open(tree))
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
	testkit.Put(t, filepath.Join(tree, "c.txt"), "")
	try("kept: 1 file with uncommitted changes", 0)
	_ = os.Remove(filepath.Join(tree, "c.txt"))
	// Pushed, and deleted there.
	testkit.GitDo(t, main, "remote", "add", "origin", "nowhere")
	testkit.GitDo(t, main, "config", "branch.feat/login.remote", "origin")
	testkit.GitDo(t, main, "config", "branch.feat/login.merge", "refs/heads/feat/login")
	try("its branch on origin was deleted, but its changes were not found in main", 1)
	testkit.GitDo(t, main, "merge", "-q", "--squash", "feat/login")
	testkit.GitDo(t, main, "commit", "-qm", "s")
	try("its changes are in main, in other commits", 0)
	testkit.GitDo(t, main, "reset", "-q", "--hard", "HEAD~1")
	testkit.GitDo(t, main, "merge", "-q", "--ff-only", "feat/login")
	try("merged into main", 0)
}

func TestNextPane(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	j := CleanupJob{Main: main, Root: tree, Sessions: []SessionRef{{Server: "", Name: "old"}}}
	a := &psmux.Pane{Session: "a", Path: `C:\`, Active: true}
	b := &psmux.Pane{Session: "b", Path: filepath.Join(main, "web")}
	c := &psmux.Pane{Session: "b", Window: 1, Path: main, Active: true}
	old := &psmux.Pane{Session: "old", Path: main, Active: true}
	if got := NextPane([]*psmux.Pane{old, a, b, c}, j); got != c {
		t.Errorf("got %+v", got)
	}
	if got := NextPane([]*psmux.Pane{old}, j); got != nil {
		t.Errorf("got %+v", got)
	}
}

func TestCleanupProblemIsShownWhileItMatters(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	root := filepath.Join(t.TempDir(), "tree [1]")
	testkit.Put(t, filepath.Join(root, "x"), "")
	discover.NoteCleanup(root, os.ErrPermission)
	if got := discover.CleanupProblem(); !strings.Contains(got, "permission") {
		t.Errorf("got %q", got)
	}
	old := time.Now().Add(-25 * time.Hour)
	_ = os.Chtimes(discover.CleanupFile(), old, old)
	if got := discover.CleanupProblem(); got != "" {
		t.Errorf("after a day: %q", got)
	}
	discover.NoteCleanup(root, os.ErrPermission)
	if err := os.Rename(root, root+".removing-1"); err != nil {
		t.Fatal(err)
	}
	if discover.CleanupProblem() == "" {
		t.Error("half a folder is left, and nothing says so")
	}
	discover.NoteCleanup(root, nil)
	if got := discover.CleanupProblem(); got != "" {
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
		{"https://bitbucket.org/o/r.git", "https://bitbucket.org/o/r.git", "x", ""},
		{"https://evil.example/github.com/o/r", "https://evil.example/github.com/o/r", "x", ""},
		{`C:\repos\r`, `C:\repos\r`, "x", ""},
	} {
		if got := PullRequestPage(&config.Config{}, c[0], c[1], "main", c[2]); got != c[3] {
			t.Errorf("%s: got %q, want %q", c[0], got, c[3])
		}
	}
}

func TestMergeRequestPage(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{GitLab: []config.GitLabHost{
		{Host: "git.example.com"},
		{Host: "ssh.corp.test", URL: "https://code.corp.test/"},
		{Host: "below.test", URL: "http://below.test:8080/gitlab"},
	}}
	const query = "/-/merge_requests/new?merge_request%5Bsource_branch%5D=feat%2Fx&merge_request%5Btarget_branch%5D=main"
	for _, c := range [][3]string{
		{"git@git.example.com:group/sub/r.git", "git@git.example.com:group/sub/r.git", "https://git.example.com/group/sub/r" + query},
		{"ssh://git@GIT.example.com:2222/group/r.git", "ssh://git@GIT.example.com:2222/group/r.git", "https://git.example.com/group/r" + query},
		{"https://me:secret@git.example.com:8443/group/r.git/", "https://me:secret@git.example.com:8443/group/r.git/", "https://git.example.com:8443/group/r" + query},
		{"http://git.example.com/group/r", "http://git.example.com/group/r", "http://git.example.com/group/r" + query},
		// The page is in the fork, which is what was pushed to.
		{"git@git.example.com:group/r.git", "git@git.example.com:me/r.git", "https://git.example.com/me/r" + query},
		{"git@github.com:o/r.git", "git@git.example.com:me/r.git", "https://git.example.com/me/r" + query},
		{"git@ssh.corp.test:group/r.git", "git@ssh.corp.test:group/r.git", "https://code.corp.test/group/r" + query},
		{"https://ssh.corp.test/group/r.git", "https://ssh.corp.test/group/r.git", "https://code.corp.test/group/r" + query},
		{"git@below.test:group/r.git", "git@below.test:group/r.git", "http://below.test:8080/gitlab/group/r" + query},
		{"http://below.test:8080/gitlab/group/r.git", "http://below.test:8080/gitlab/group/r.git", "http://below.test:8080/gitlab/group/r" + query},
		{"git@gitlab.com:o/r.git", "git@gitlab.com:o/r.git", "https://gitlab.com/o/r" + query},
		{"git@other.example.com:o/r.git", "git@other.example.com:o/r.git", ""},
		{"https://evil.example/git.example.com/o/r", "https://evil.example/git.example.com/o/r", ""},
		{"git@git.example.com:r.git", "git@git.example.com:r.git", ""},
		{"git@git.example.com:o/r?x=1", "git@git.example.com:o/r?x=1", ""},
		{"file://git.example.com/o/r", "file://git.example.com/o/r", ""},
		{`C:\repos\r`, `C:\repos\r`, ""},
	} {
		if got := PullRequestPage(cfg, c[0], c[1], "main", "feat/x"); got != c[2] {
			t.Errorf("%s: got %q, want %q", c[1], got, c[2])
		}
	}
	want := "https://git.example.com/o/r/-/merge_requests/new?merge_request%5Bsource_branch%5D=fix%231+%26a&merge_request%5Btarget_branch%5D=release%2F1"
	if got := PullRequestPage(cfg, "", "git@git.example.com:o/r", "release/1", "fix#1 &a"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRevertedWorkHasNotLanded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, tree := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(tree, "a.txt"), "1\nX\n3\n")
	testkit.GitDo(t, tree, "commit", "-qam", "change a line")
	commit(t, tree, "b.txt", "1\n")
	head := testkit.GitDo(t, tree, "rev-parse", "HEAD")
	testkit.GitDo(t, main, "merge", "-q", "--squash", "feat/login")
	testkit.GitDo(t, main, "commit", "-qm", "all at once")
	if in, copied := Landed(ctx, main, head, "main"); in != "main" || !copied {
		t.Fatalf("squashed work: in %q, copied %v", in, copied)
	}
	// main goes on to change the same line: the work is still there.
	testkit.Put(t, filepath.Join(main, "a.txt"), "1\nY\n3\n")
	testkit.GitDo(t, main, "commit", "-qam", "change it again")
	if in, _ := Landed(ctx, main, head, "main"); in != "main" {
		t.Errorf("after a later change of the same line: in %q", in)
	}
	testkit.GitDo(t, main, "reset", "-q", "--hard", "HEAD~1")
	testkit.GitDo(t, main, "revert", "--no-edit", "HEAD")
	if in, _ := Landed(ctx, main, head, "main"); in != "" {
		t.Errorf("work that main reverted counts as landed in %q", in)
	}
	if n := len(git.LinkedCheckouts(git.Open(main).Common)); n != 1 {
		t.Errorf("%d worktrees", n)
	}
	if out := testkit.GitDo(t, main, "status", "--porcelain"); out != "" {
		t.Errorf("looking changed the checkout: %s", out)
	}
}

func TestAgentElsewhereInTheSessionBlocks(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	testkit.GitDo(t, main, "config", SessionConfig("feat/login"), ":s") // made by taskmux new
	in, out := &psmux.Pane{Session: "s", Path: tree}, &psmux.Pane{Session: "s", Window: 1, Path: main}
	busy := &session.Session{Agent: "claude", ID: "a", Status: session.Working, Pane: out, Cwd: main}
	w := looked(t, tree, discover.Snapshot{Sessions: []*session.Session{busy}, Panes: []*psmux.Pane{in, out}})
	if len(w.Ends) != 1 {
		t.Fatalf("ends %v", w.Ends)
	}
	if err := w.Blocked(false); err == nil || !strings.Contains(err.Error(), "is not done") {
		t.Errorf("finish would end a busy agent: %v", err)
	}
	if err := w.Blocked(true); err != nil {
		t.Errorf("drop asks instead: %v", err)
	}
}

func TestLooksAgainBeforeRemoving(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, tree := testkit.TestRepo(t)
	p := &psmux.Pane{Session: "s", Path: tree}
	agent := &session.Session{Agent: "claude", ID: "a", Status: session.Idle, Pane: p, Cwd: tree}
	quiet := discover.Snapshot{Sessions: []*session.Session{agent}, Panes: []*psmux.Pane{p}}
	w := looked(t, tree, quiet)
	if _, err := w.again(ctx, quiet); err != nil {
		t.Fatalf("nothing changed: %v", err)
	}
	// While you were answering, the agent got a new prompt.
	busy := *agent
	busy.Status = session.Working
	if _, err := w.again(ctx, discover.Snapshot{Sessions: []*session.Session{&busy}, Panes: []*psmux.Pane{p}}); err == nil || !strings.Contains(err.Error(), "is not done") {
		t.Errorf("a busy agent: %v", err)
	}
	testkit.Put(t, filepath.Join(tree, "new.txt"), "x\n")
	if _, err := w.again(ctx, quiet); err == nil || !strings.Contains(err.Error(), "something changed") {
		t.Errorf("a new file: %v", err)
	}
}

func TestInnerRepoIsNeverRemoved(t *testing.T) {
	t.Parallel()
	_, tree := testkit.TestRepo(t)
	inner := filepath.Join(tree, "inner")
	testkit.Put(t, filepath.Join(inner, "f.txt"), "x\n")
	testkit.GitDo(t, inner, "init", "-q")
	testkit.GitDo(t, inner, "add", ".")
	testkit.GitDo(t, inner, "commit", "-qm", "work that is pushed nowhere")
	testkit.GitDo(t, tree, "add", "inner")
	testkit.GitDo(t, tree, "commit", "-qm", "a link to it")
	if _, err := Inspect(context.Background(), discover.Snapshot{}, git.Open(tree)); err == nil || !strings.Contains(err.Error(), "a git repo of its own in it (inner)") {
		t.Errorf("err = %v", err)
	}
}

func TestFilesGitWasToldToSkipCount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, tree := testkit.TestRepo(t)
	testkit.GitDo(t, tree, "update-index", "--skip-worktree", "a.txt")
	testkit.GitDo(t, tree, "update-index", "--assume-unchanged", "web/b.txt")
	if files, err := changedFiles(ctx, tree); err != nil || len(files) != 0 {
		t.Fatalf("not edited yet: %q, %v", files, err)
	}
	testkit.Put(t, filepath.Join(tree, "a.txt"), "edited\n")
	testkit.Put(t, filepath.Join(tree, "web", "b.txt"), "edited\n")
	files, err := changedFiles(ctx, tree)
	if err != nil || !slices.Equal(files, []string{" M a.txt", " M web/b.txt"}) {
		t.Errorf("files = %q, err = %v", files, err)
	}
	if w := looked(t, tree, discover.Snapshot{}); len(w.files) != 2 {
		t.Errorf("finish would not see them: %q", w.files)
	}
}

func TestHelperWaitsWhenTheStartTimeIsUnknown(t *testing.T) {
	gone := exec.Command("cmd", "/c", "exit")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if err := (CleanupJob{Wait: uint32(gone.Process.Pid)}).waitForParent(); err != nil {
		t.Errorf("a process that has ended: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- CleanupJob{Wait: uint32(os.Getpid())}.waitForParent() }()
	select {
	case err := <-done:
		t.Errorf("did not wait for a process that is running: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
}
