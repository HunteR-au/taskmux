package git_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/testkit"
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

func TestDiffWhenAFileHasJustGone(t *testing.T) {
	t.Parallel()
	_, tree := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(tree, "here.txt"), "x\n")
	for _, files := range [][]string{{"here.txt", "gone.txt"}, {"gone.txt"}} {
		index, err := git.Open(tree).IndexWith(context.Background(), files)
		if err != nil {
			t.Errorf("%v: %v", files, err)
			continue
		}
		os.Remove(index)
	}
}
