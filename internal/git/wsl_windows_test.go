package git_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/testkit"
)

// A repo in a distro is read through its share, and its git runs there.
func TestRepoInDistro(t *testing.T) {
	distro, main, tree := testkit.DistroRepo(t)
	ctx := context.Background()
	c := git.Find(main + `\web`)
	if c == nil || !platform.SameFolder(c.Root, main) || c.Branch != "main" || c.Linked || c.Distro != distro {
		t.Fatalf("main checkout = %+v", c)
	}
	w := git.Find(tree + `\web`)
	if w == nil || !platform.SameFolder(w.Root, tree) || !platform.SameFolder(w.Main, main) || w.Branch != "feat/login" || !w.Linked || w.Distro != distro {
		t.Fatalf("worktree = %+v", w)
	}
	if l := git.LinkedCheckouts(c.Common); len(l) != 1 || !platform.SameFolder(l[0].Root, tree) {
		t.Errorf("linked = %v", l)
	}
	// The other name of the share is the same folder.
	if o := git.Open(strings.Replace(tree, `\\wsl.localhost\`, `//wsl$/`, 1)); o == nil || o.Root != w.Root {
		t.Errorf("by its other name = %+v", o)
	}

	side := git.SideOf(main)
	// The git of Windows would call every file changed there, for its mode.
	if out, err := git.Run(ctx, tree, "status", "--porcelain"); err != nil || out != "" {
		t.Errorf("status = %q, %v", out, err)
	}
	if name, _, err := w.Base(ctx); err != nil || name != "main" {
		t.Errorf("base = %q, %v", name, err)
	}

	// Names and text pass as they are, in both directions.
	odd := "new \"file\" $x 'y' ü.txt"
	testkit.InDistro(t, distro, "/", `cd "$1" && printf 'one\r\ntwo\n' > "$2" && printf 'x\n' >> a.txt && echo l > skip.log`, side.Path(w.Root), odd)
	files, err := w.Untracked(ctx)
	if err != nil || len(files) != 1 || files[0] != odd {
		t.Fatalf("untracked = %q, %v", files, err)
	}
	if n, err := w.Count(ctx); err != nil || n != (git.LineCount{Added: 3}) {
		t.Errorf("count = %+v, %v", n, err)
	}
	index, err := w.IndexWith(ctx, files)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(index)
	cmd := git.Command(ctx, tree, "diff", "--name-only", "-z", "HEAD", "--")
	git.SetEnv(cmd, "GIT_INDEX_FILE="+index)
	out, err := cmd.Output()
	if err != nil || string(out) != "a.txt\x00"+odd+"\x00" {
		t.Errorf("diff with the new file = %q, %v", out, err)
	}
	if out, _ := git.Run(ctx, tree, "status", "--porcelain", "-z"); out != " M a.txt\x00?? "+odd+"\x00" {
		t.Errorf("the real index changed: %q", out)
	}

	// What is read from us arrives as it is.
	hash := git.Command(ctx, tree, "hash-object", "--stdin")
	hash.Stdin = strings.NewReader("one\r\ntwo\n")
	want, _ := git.Run(ctx, tree, "hash-object", "--", odd)
	if got, err := hash.Output(); err != nil || string(got) != want || want == "" {
		t.Errorf("hash of piped text = %q, %v; of the file %q", got, err, want)
	}

	// A change, with a folder that has to be named for that git.
	added := main + `.worktrees\two words`
	if err := side.Change(ctx, main, "worktree", "add", "--quiet", "-b", "two", "--", side.Path(added), "HEAD"); err != nil {
		t.Fatal(err)
	}
	if a := git.Open(added); a == nil || a.Branch != "two" || !a.Linked {
		t.Errorf("added worktree = %+v", a)
	}
	if err := git.Change(ctx, main, "worktree", "add", "--quiet", "--", side.Path(added), "main"); err == nil || !strings.Contains(err.Error(), "git worktree") {
		t.Errorf("a failure should carry what git said: %v", err)
	}
	// A folder that is not there is an error, and never another folder.
	if _, err := git.Run(ctx, main+`\gone`, "status"); err == nil {
		t.Error("git ran in a folder that is not there")
	}

	// In this window, with the shell of its user in between.
	for _, login := range []bool{false, true} {
		cmd := side.Shown(ctx, main, login, "log", "-1", "--format=%s $HOME 'q' \"d\"")
		var b strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, &b, &b
		if err := cmd.Run(); err != nil || strings.TrimSpace(b.String()) != `first $HOME 'q' "d"` {
			t.Errorf("shown (login %v) = %q, %v", login, b.String(), err)
		}
	}
	if major, minor := side.Version(ctx, main); major < 2 {
		t.Errorf("version = %d.%d", major, minor)
	}
}

// A worktree on a drive of Windows that the git of a distro made belongs to
// that git, and the main checkout to the one of Windows.
func TestWorktreeOfDistroOnDrive(t *testing.T) {
	distro, _, _ := testkit.Distro(t)
	main, _ := testkit.TestRepo(t)
	ctx := context.Background()
	side := git.Side{Distro: distro}
	if side.Path(main) == "" {
		t.Skip("the distro cannot reach the folder for tests")
	}
	tree := main + `.worktrees\lin`
	if err := side.Change(ctx, main, "worktree", "add", "--quiet", "-b", "lin", "--", side.Path(tree), "HEAD"); err != nil {
		t.Fatal(err)
	}
	c := git.Open(tree)
	if c == nil || !c.Linked || c.Branch != "lin" || !platform.SameFolder(c.Main, main) {
		t.Fatalf("worktree = %+v", c)
	}
	if err := git.NoteDistro(c, distro); err != nil {
		t.Fatal(err)
	}
	if c = git.Open(tree); c.Distro != distro || git.SideOf(tree).Distro != distro || git.SideOf(main).Distro != "" {
		t.Errorf("worktree belongs to %q, side %+v; main to %+v", c.Distro, git.SideOf(tree), git.SideOf(main))
	}
	// The git of Windows cannot read it at all.
	if exec.Command("git", "-C", tree, "status").Run() == nil {
		t.Error("the git of Windows reads a worktree of Linux now; then this is not needed")
	}
	testkit.Put(t, tree+`\new.txt`, "a\nb\n")
	if n, err := c.Count(ctx); err != nil || n != (git.LineCount{Added: 2}) {
		t.Errorf("count = %+v, %v", n, err)
	}
	found := false
	for _, l := range git.LinkedCheckouts(c.Common) {
		found = found || platform.SameFolder(l.Root, tree) && l.Distro == distro
	}
	if !found {
		t.Error("the main checkout does not list it")
	}
	if err := side.Change(ctx, main, "worktree", "remove", "--force", "--", side.Path(tree)); err != nil {
		t.Fatal(err)
	}
}
