// Package git runs git, and reads checkouts.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// Checkout is a folder with a git branch in it: a repo's main checkout, or a
// worktree linked to it.
type Checkout struct {
	Root   string // its folder
	Main   string // the main checkout's folder; empty for a bare repo
	Branch string // or the start of a commit, in brackets
	Linked bool
	Distro string // the distro of WSL whose git it belongs to, see Side

	GitDir string
	Common string // the git folder that all checkouts of the repo share
}

// Repo names the repo that the checkout belongs to.
func (c *Checkout) Repo() string {
	if c.Main != "" {
		return filepath.Base(c.Main)
	}
	return strings.TrimSuffix(filepath.Base(c.Common), ".git")
}

// Find looks for the checkout that a folder is in. It only reads
// files, because it runs at every refresh. It never looks into a distro of
// WSL that does not run.
func Find(dir string) *Checkout {
	if dir = wsl.Canonical(dir); !filepath.IsAbs(dir) || !reachable(dir) {
		return nil
	}
	dir = filepath.Clean(dir)
	if _, _, slow := wsl.FromShare(dir); !slow {
		return find(dir)
	}
	return findRemembered(dir)
}

// findRemembered is find for a folder where every look takes a moment: where
// its checkout is, is remembered for a while.
func findRemembered(dir string) *Checkout {
	if root, ok := remembered(dir); ok {
		if root == "" {
			return nil
		}
		if c := Open(root); c != nil {
			return c
		}
	}
	c := find(dir)
	if c == nil {
		remember(dir, "")
	} else {
		remember(dir, c.Root)
	}
	return c
}

func find(dir string) *Checkout {
	for {
		if c := Open(dir); c != nil {
			return c
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func Open(root string) *Checkout {
	if root = wsl.Canonical(root); !reachable(root) {
		return nil
	}
	dot := filepath.Join(root, ".git")
	st, err := os.Stat(dot)
	if err != nil {
		return nil
	}
	c := &Checkout{Root: root, Main: root, GitDir: dot, Common: dot}
	c.Distro, _, _ = wsl.FromShare(root)
	if !st.IsDir() {
		dir, ok := strings.CutPrefix(ReadLine(dot), "gitdir:")
		if !ok {
			return nil
		}
		dir = strings.TrimSpace(dir)
		if c.GitDir = pathFrom(root, dir); c.GitDir == "" {
			return nil
		}
		if c.Distro == "" && linuxPath(dir) {
			c.Distro = madeBy(c.GitDir)
		}
		c.Common = c.GitDir
		// Without this file it is a submodule, which is a repo of its own.
		if common := ReadLine(filepath.Join(c.GitDir, "commondir")); common != "" {
			if c.Common = pathFrom(c.GitDir, common); c.Common == "" {
				return nil
			}
			c.Linked, c.Main = true, mainOf(c.Common)
		}
	}
	if c.Branch = branchOf(c.GitDir); c.Branch == "" {
		return nil
	}
	return c
}

// mainOf is the main checkout that a shared git folder belongs to.
func mainOf(common string) string {
	if strings.EqualFold(filepath.Base(common), ".git") {
		return filepath.Dir(common)
	}
	return ""
}

func branchOf(gitDir string) string {
	head := ReadLine(filepath.Join(gitDir, "HEAD"))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		return platform.Clean(strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/"))
	}
	if len(head) < 7 {
		return ""
	}
	return "(" + platform.Clean(head[:7]) + ")"
}

// ReadLine returns the first line of a small file, or "".
func ReadLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// pathFrom reads a path from one of git's files in base. The git of a distro
// writes its own names for folders there; the result is the name that
// Windows has, or "" when it has none.
func pathFrom(base, p string) string {
	if linuxPath(p) {
		return fromLinux(base, p)
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// LinkedCheckouts lists the worktrees of a repo whose folder still exists.
func LinkedCheckouts(common string) []*Checkout {
	if !reachable(common) {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(GlobEscape(common), "worktrees", "*", "gitdir"))
	var out []*Checkout
	for _, f := range files {
		dot := ReadLine(f)
		if dot == "" {
			continue
		}
		at := pathFrom(filepath.Dir(f), dot)
		if at == "" {
			continue
		}
		if c := Open(filepath.Dir(at)); c != nil && c.Linked {
			out = append(out, c)
		}
	}
	return out
}

// GlobEscape keeps a folder with a [ in its name from being a pattern.
// Windows has no escape character for this, but ? matches any one.
func GlobEscape(dir string) string { return strings.ReplaceAll(dir, "[", "?") }

// Used is when something was last committed or checked out there.
func (c *Checkout) Used() time.Time {
	for _, name := range []string{"logs/HEAD", "HEAD"} {
		if st, err := os.Stat(filepath.Join(c.GitDir, name)); err == nil {
			return st.ModTime()
		}
	}
	return time.Time{}
}

var ErrNoGit = errors.New("git: not found on PATH")

// Run runs a command that only reads, with the git that the checkout in dir
// belongs to.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	return SideOf(dir).Run(ctx, dir, args...)
}

// Command is for the cases that Run and Change do not cover.
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	return SideOf(dir).Command(ctx, dir, args...)
}

// Change runs a command that changes something.
func Change(ctx context.Context, dir string, args ...string) error {
	return SideOf(dir).Change(ctx, dir, args...)
}

// Env drops the variables that git sets for its own hooks, because they
// would point every command at one repo.
func Env(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY":
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// BaseConfig is where the branch that a branch started from is kept.
func BaseConfig(branch string) string { return "branch." + branch + ".taskmuxbase" }

// Base finds what to compare a checkout with: the name of the branch it left,
// and the commit where it did. On the repo's main branch that is the last
// commit, so that only uncommitted work counts.
func (c *Checkout) Base(ctx context.Context) (name, commit string, err error) {
	head, err := Run(ctx, c.Root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, ErrNoGit) {
			return "", "", errors.New("there are no commits yet")
		}
		return "", "", err
	}
	head = strings.TrimSpace(head)
	name = c.BaseName(ctx)
	if name == "" || name == c.Branch {
		return "the last commit", head, nil
	}
	// Whichever of the two is nearer: a local main is often behind.
	args := []string{"merge-base", head}
	for _, ref := range []string{"refs/heads/" + name, "refs/remotes/origin/" + name, name} {
		if len(args) == 4 {
			break
		}
		if _, err := Run(ctx, c.Root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"); err == nil {
			args = append(args, ref)
		}
	}
	if len(args) == 2 {
		return "the last commit", head, nil
	}
	out, err := Run(ctx, c.Root, args...)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", err
		}
		return "the last commit", head, nil // unrelated history
	}
	return name, strings.TrimSpace(out), nil
}

func (c *Checkout) BaseName(ctx context.Context) string {
	if out, err := Run(ctx, c.Root, "config", "--get", BaseConfig(c.Branch)); err == nil {
		// It can be gone since, for example because it was finished.
		if name := strings.TrimSpace(out); len(BranchRefs(ctx, c.Root, name)) > 0 {
			return name
		}
	}
	if out, err := Run(ctx, c.Root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(strings.TrimSpace(out), "origin/")
	}
	if out, err := Run(ctx, c.Root, "for-each-ref", "--format=%(refname:short)", "refs/heads/main", "refs/heads/master"); err == nil {
		if name, _, _ := strings.Cut(strings.TrimSpace(out), "\n"); name != "" {
			return strings.TrimSpace(name)
		}
	}
	if c.Linked && c.Main != "" {
		if b := branchOf(c.Common); !strings.HasPrefix(b, "(") {
			return b
		}
	}
	return ""
}

// LineCount is how many lines a checkout adds and deletes.
type LineCount struct{ Added, Deleted int }

// Short keeps a number within four characters.
func Short(n int) string {
	switch {
	case n < 10_000:
		return strconv.Itoa(n)
	case n < 1_000_000:
		return strconv.Itoa(n/1000) + "k"
	}
	return strconv.Itoa(min(n/1_000_000, 999)) + "M"
}

// Count compares the files as they are now with the base, new files included.
func (c *Checkout) Count(ctx context.Context) (LineCount, error) {
	var n LineCount
	_, commit, err := c.Base(ctx)
	if err != nil {
		return n, err
	}
	out, err := Run(ctx, c.Root, "diff", "--numstat", "--no-ext-diff", "--no-textconv", "--no-renames", commit, "--")
	if err != nil {
		return n, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) == 3 { // binary files have "-" instead of numbers
			a, _ := strconv.Atoi(f[0])
			d, _ := strconv.Atoi(f[1])
			n.Added, n.Deleted = n.Added+a, n.Deleted+d
		}
	}
	files, err := c.Untracked(ctx)
	if err != nil {
		return n, err
	}
	for i, name := range files {
		if i == 500 { // probably something that should be ignored
			break
		}
		n.Added += countLines(c.file(name))
	}
	return n, nil
}

// Untracked lists new files that are not ignored. Repos inside this one are
// left out; git gives those as a folder.
func (c *Checkout) Untracked(ctx context.Context) ([]string, error) {
	out, err := Run(ctx, c.Root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" && !strings.HasSuffix(f, "/") {
			files = append(files, f)
		}
	}
	return files, nil
}

// countLines counts the lines of a text file; large and binary ones have none.
func countLines(path string) int {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
		return 0
	}
	n := bytes.Count(b, []byte("\n"))
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// branchRef is a branch here or on origin.
type branchRef struct{ Ref, Name string }

// BranchRefs finds a branch here and on origin.
func BranchRefs(ctx context.Context, dir, branch string) []branchRef {
	var found []branchRef
	for _, b := range []branchRef{{"refs/heads/" + branch, branch}, {"refs/remotes/origin/" + branch, "origin/" + branch}} {
		if _, err := Run(ctx, dir, "rev-parse", "--verify", "--quiet", b.Ref); err == nil {
			found = append(found, b)
		}
	}
	return found
}

// detached is true when no branch is checked out.
func (c *Checkout) Detached() bool { return strings.HasPrefix(c.Branch, "(") }

// pages reports whether git shows a diff in a pager, which waits for you.
func (c *Checkout) Pages(ctx context.Context) bool {
	pager, err := Run(ctx, c.Root, "config", "--get", "pager.diff")
	if p := strings.TrimSpace(pager); err != nil || p == "true" {
		pager, _ = Run(ctx, c.Root, "var", "GIT_PAGER")
	}
	pager = strings.TrimSpace(pager)
	return pager != "" && pager != "cat" && pager != "false"
}

// indexWith makes a copy of git's index that also knows the new files, so
// that they show up in a diff. The real index stays as it is.
func (c *Checkout) IndexWith(ctx context.Context, files []string) (path string, err error) {
	tmp, err := os.CreateTemp("", "taskmux-index-*")
	if err != nil {
		return "", err
	}
	path = tmp.Name()
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	src, err := os.Open(filepath.Join(c.GitDir, "index"))
	if err == nil {
		_, err = io.Copy(tmp, src)
		src.Close()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	// An agent can have deleted or renamed a file since the list was made,
	// and git add stops at the first one that is not there.
	var there []string
	for _, f := range files {
		if _, err := os.Lstat(c.file(f)); err == nil {
			there = append(there, f)
		}
	}
	if len(there) == 0 {
		return path, nil
	}
	cmd := Command(ctx, c.Root, "--literal-pathspecs", "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul")
	SetEnv(cmd, "GIT_INDEX_FILE="+path)
	cmd.Stdin = strings.NewReader(strings.Join(there, "\x00") + "\x00")
	if _, err = cmd.Output(); err != nil {
		return "", fmt.Errorf("git add: %s", platform.CommandError(err))
	}
	return path, nil
}
