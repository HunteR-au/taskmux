package worktree_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/git"
	"taskmux/internal/testkit"
	"taskmux/internal/worktree"
)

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
