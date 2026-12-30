package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/wsl"
)

func TestPathFromLinux(t *testing.T) {
	for _, c := range []struct{ base, p, want string }{
		{`G:\repo\.git\worktrees\x`, "../..", `G:\repo\.git`},
		{`G:\repo.worktrees\x`, "G:/repo/.git/worktrees/x", `G:\repo\.git\worktrees\x`},
		{`G:\repo.worktrees\x`, "//server/share/repo/.git", `\\server\share\repo\.git`},
		// Written by the git of a distro, through its mount of the drive.
		{`G:\repo.worktrees\x`, "/mnt/g/repo/.git/worktrees/x", `G:\repo\.git\worktrees\x`},
		{`G:\repo\.git\worktrees\x`, "/mnt/g/repo.worktrees/x/.git", `G:\repo.worktrees\x\.git`},
		{`G:\repo.worktrees\x`, "/mnt/c/Users/me/a b/.git/worktrees/x", `C:\Users\me\a b\.git\worktrees\x`},
		// A folder of the distro has no name here without the distro.
		{`G:\repo.worktrees\x`, "/home/me/repo/.git/worktrees/x", ""},
		// In a distro.
		{`\\wsl.localhost\Ubuntu\home\me\repo.worktrees\x`, "/home/me/repo/.git/worktrees/x", `\\wsl.localhost\Ubuntu\home\me\repo\.git\worktrees\x`},
		{`\\wsl$\Ubuntu\home\me\repo.worktrees\x`, "/home/me/repo/.git/worktrees/x", `\\wsl.localhost\Ubuntu\home\me\repo\.git\worktrees\x`},
		{`\\wsl.localhost\Ubuntu\home\me\repo\.git\worktrees\x`, "../..", `\\wsl.localhost\Ubuntu\home\me\repo\.git`},
		{`\\wsl.localhost\Ubuntu\home\me\wt\x`, "/mnt/g/repo/.git/worktrees/x", `G:\repo\.git\worktrees\x`},
	} {
		if got := pathFrom(c.base, c.p); got != c.want {
			t.Errorf("pathFrom(%q, %q) = %q, want %q", c.base, c.p, got, c.want)
		}
	}
}

// linuxName is what a distro with the usual mount calls a folder on a drive.
func linuxName(t *testing.T, dir string) string {
	t.Helper()
	p := wsl.ToLinux("any", "", dir)
	if p == "" {
		t.Skipf("%s is not on a drive", dir)
	}
	return p
}

// A worktree on a drive that the git of a distro made is read like any other,
// and belongs to that git.
func TestOpenWorktreeOfDistro(t *testing.T) {
	dir := t.TempDir()
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		dir = long
	}
	main, tree := filepath.Join(dir, "repo"), filepath.Join(dir, "repo.worktrees", "x")
	admin := filepath.Join(main, ".git", "worktrees", "x")
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	put(filepath.Join(admin, "HEAD"), "ref: refs/heads/x\n")
	put(filepath.Join(admin, "commondir"), "../..\n")
	put(filepath.Join(admin, "gitdir"), linuxName(t, tree)+"/.git\n")
	put(filepath.Join(tree, ".git"), "gitdir: "+linuxName(t, admin)+"\n")
	put(filepath.Join(admin, distroNote), "Debian\n")

	c := Open(tree)
	if c == nil || !c.Linked || c.Branch != "x" || !strings.EqualFold(c.Main, main) || !strings.EqualFold(c.GitDir, admin) || c.Distro != "Debian" {
		t.Fatalf("worktree = %+v", c)
	}
	if s := SideOf(tree); s.Distro != "Debian" {
		t.Errorf("side of the worktree = %+v", s)
	}
	if got, want := (Side{"Debian"}).Path(tree), linuxName(t, tree); got != want {
		t.Errorf("path for its git = %q, want %q", got, want)
	}
	if m := Open(main); m == nil || m.Distro != "" || SideOf(main).Distro != "" {
		t.Errorf("the main checkout belongs to the git of Windows: %+v", m)
	}
	if l := LinkedCheckouts(filepath.Join(main, ".git")); len(l) != 1 || !strings.EqualFold(l[0].Root, tree) || l[0].Distro != "Debian" {
		t.Errorf("linked = %+v", l)
	}
}

// Nothing on the share of a distro that does not run is looked at, because
// that would start it.
func TestStoppedDistroIsLeftAlone(t *testing.T) {
	asked := 0
	old := running
	running = func(distro string) bool { asked++; return false }
	defer func() { running = old }()
	// Reading this share would fail too, but only after Windows has tried.
	root := `\\wsl.localhost\taskmux-test-none\home\me\repo`
	if c := Find(root + `\web`); c != nil {
		t.Errorf("found %+v", c)
	}
	if c := Open(root); c != nil {
		t.Errorf("opened %+v", c)
	}
	if l := LinkedCheckouts(root + `\.git`); l != nil {
		t.Errorf("linked = %v", l)
	}
	if asked != 3 {
		t.Errorf("asked %d times whether it runs", asked)
	}
	if _, err := Run(t.Context(), root, "status"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("git ran, or failed otherwise: %v", err)
	}
	if err := Change(t.Context(), root, "status"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("git ran, or failed otherwise: %v", err)
	}
}

func TestParseVersion(t *testing.T) {
	for in, want := range map[string][2]int{
		"git version 2.33.0.windows.1\n": {2, 33},
		"git version 2.48.1":             {2, 48},
		"git version 3.0":                {3, 0},
		"nonsense":                       {0, 0},
	} {
		if major, minor := ParseVersion(in); [2]int{major, minor} != want {
			t.Errorf("%q = %d.%d", in, major, minor)
		}
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"a": `'a'`, "a b": `'a b'`, "it's": `'it'\''s'`, "": `''`, "$x": `'$x'`} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q = %s, want %s", in, got, want)
		}
	}
}

// Where the checkout of a folder is, is remembered; what is open there is not.
func TestFindRemembers(t *testing.T) {
	dir := t.TempDir()
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	repo, deep, other := filepath.Join(dir, "repo"), filepath.Join(dir, "repo", "a", "b"), filepath.Join(dir, "other")
	put(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	put(filepath.Join(deep, "f.txt"), "")
	put(filepath.Join(other, "f.txt"), "")
	if c := findRemembered(deep); c == nil || c.Root != repo || c.Branch != "main" {
		t.Fatalf("found %+v", c)
	}
	if c := findRemembered(other); c != nil && strings.HasPrefix(other, c.Root) {
		t.Fatalf("found %+v", c)
	}
	// The branch is read every time.
	put(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/next\n")
	if c := findRemembered(deep); c == nil || c.Branch != "next" {
		t.Errorf("after a switch: %+v", c)
	}
	// A repo that is new below it, or where there was none, shows up later.
	put(filepath.Join(repo, "a", ".git", "HEAD"), "ref: refs/heads/inner\n")
	put(filepath.Join(other, ".git", "HEAD"), "ref: refs/heads/new\n")
	if c := findRemembered(deep); c == nil || c.Root != repo {
		t.Errorf("looked again: %+v", c)
	}
	if c := findRemembered(other); c != nil && c.Root == other {
		t.Errorf("looked again: %+v", c)
	}
	// One that is gone is looked for again at once.
	if err := os.RemoveAll(filepath.Join(repo, ".git")); err != nil {
		t.Fatal(err)
	}
	if c := findRemembered(deep); c == nil || c.Branch != "inner" {
		t.Errorf("after the repo went: %+v", c)
	}
}
