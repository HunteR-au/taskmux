package main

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
	"sync"
	"time"
)

// checkout is a folder with a git branch in it: a repo's main checkout, or a
// worktree linked to it.
type checkout struct {
	Root   string // its folder
	Main   string // the main checkout's folder; empty for a bare repo
	Branch string // or the start of a commit, in brackets
	Linked bool

	gitDir string
	common string // the git folder that all checkouts of the repo share
}

// repo names the repo that the checkout belongs to.
func (c *checkout) repo() string {
	if c.Main != "" {
		return filepath.Base(c.Main)
	}
	return strings.TrimSuffix(filepath.Base(c.common), ".git")
}

// findCheckout looks for the checkout that a folder is in. It only reads
// files, because it runs at every refresh.
func findCheckout(dir string) *checkout {
	if !filepath.IsAbs(dir) {
		return nil
	}
	for dir = filepath.Clean(dir); ; {
		if c := openCheckout(dir); c != nil {
			return c
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func openCheckout(root string) *checkout {
	dot := filepath.Join(root, ".git")
	st, err := os.Stat(dot)
	if err != nil {
		return nil
	}
	c := &checkout{Root: root, Main: root, gitDir: dot, common: dot}
	if !st.IsDir() {
		dir, ok := strings.CutPrefix(readLine(dot), "gitdir:")
		if !ok {
			return nil
		}
		c.gitDir = pathFrom(root, strings.TrimSpace(dir))
		c.common = c.gitDir
		// Without this file it is a submodule, which is a repo of its own.
		if common := readLine(filepath.Join(c.gitDir, "commondir")); common != "" {
			c.common = pathFrom(c.gitDir, common)
			c.Linked, c.Main = true, mainOf(c.common)
		}
	}
	if c.Branch = branchOf(c.gitDir); c.Branch == "" {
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
	head := readLine(filepath.Join(gitDir, "HEAD"))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		return clean(strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/"))
	}
	if len(head) < 7 {
		return ""
	}
	return "(" + clean(head[:7]) + ")"
}

// readLine returns the first line of a small file, or "".
func readLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

func pathFrom(base, p string) string {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// linkedCheckouts lists the worktrees of a repo whose folder still exists.
func linkedCheckouts(common string) []*checkout {
	files, _ := filepath.Glob(filepath.Join(globEscape(common), "worktrees", "*", "gitdir"))
	var out []*checkout
	for _, f := range files {
		dot := readLine(f)
		if dot == "" {
			continue
		}
		if c := openCheckout(filepath.Dir(pathFrom(filepath.Dir(f), dot))); c != nil && c.Linked {
			out = append(out, c)
		}
	}
	return out
}

// globEscape keeps a folder with a [ in its name from being a pattern.
// Windows has no escape character for this, but ? matches any one.
func globEscape(dir string) string { return strings.ReplaceAll(dir, "[", "?") }

// used is when something was last committed or checked out there.
func (c *checkout) used() time.Time {
	for _, name := range []string{"logs/HEAD", "HEAD"} {
		if st, err := os.Stat(filepath.Join(c.gitDir, name)); err == nil {
			return st.ModTime()
		}
	}
	return time.Time{}
}

var errNoGit = errors.New("git: not found on PATH")

// git runs a command that only reads. It never takes git's locks, so it
// cannot get in the way of an agent.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", errNoGit
	}
	cmd := quietCommand(ctx, bin, append([]string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.quotepath=false"}, args...)...)
	cmd.Env = gitEnv("GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], commandError(err))
	}
	return string(out), nil
}

// gitCommand is for the cases that git and gitChange do not cover.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := quietCommand(ctx, "git", append([]string{"-C", dir, "-c", "core.quotepath=false"}, args...)...)
	cmd.Env = gitEnv()
	return cmd
}

// gitChange runs a command that changes something.
func gitChange(ctx context.Context, dir string, args ...string) error {
	if out, err := gitCommand(ctx, dir, args...).CombinedOutput(); err != nil {
		msg := clean(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("git %s: %s", args[0], msg)
	}
	return nil
}

// gitEnv drops the variables that git sets for its own hooks, because they
// would point every command at one repo.
func gitEnv(extra ...string) []string {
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

// baseConfig is where the branch that a branch started from is kept.
func baseConfig(branch string) string { return "branch." + branch + ".taskmuxbase" }

// base finds what to compare a checkout with: the name of the branch it left,
// and the commit where it did. On the repo's main branch that is the last
// commit, so that only uncommitted work counts.
func (c *checkout) base(ctx context.Context) (name, commit string, err error) {
	head, err := git(ctx, c.Root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, errNoGit) {
			return "", "", errors.New("there are no commits yet")
		}
		return "", "", err
	}
	head = strings.TrimSpace(head)
	name = c.baseName(ctx)
	if name == "" || name == c.Branch {
		return "the last commit", head, nil
	}
	// Whichever of the two is nearer: a local main is often behind.
	args := []string{"merge-base", head}
	for _, ref := range []string{"refs/heads/" + name, "refs/remotes/origin/" + name, name} {
		if len(args) == 4 {
			break
		}
		if _, err := git(ctx, c.Root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"); err == nil {
			args = append(args, ref)
		}
	}
	if len(args) == 2 {
		return "the last commit", head, nil
	}
	out, err := git(ctx, c.Root, args...)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", err
		}
		return "the last commit", head, nil // unrelated history
	}
	return name, strings.TrimSpace(out), nil
}

func (c *checkout) baseName(ctx context.Context) string {
	if out, err := git(ctx, c.Root, "config", "--get", baseConfig(c.Branch)); err == nil {
		// It can be gone since, for example because it was finished.
		if name := strings.TrimSpace(out); len(branchRefs(ctx, c.Root, name)) > 0 {
			return name
		}
	}
	if out, err := git(ctx, c.Root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(strings.TrimSpace(out), "origin/")
	}
	if out, err := git(ctx, c.Root, "for-each-ref", "--format=%(refname:short)", "refs/heads/main", "refs/heads/master"); err == nil {
		if name, _, _ := strings.Cut(strings.TrimSpace(out), "\n"); name != "" {
			return strings.TrimSpace(name)
		}
	}
	if c.Linked && c.Main != "" {
		if b := branchOf(c.common); !strings.HasPrefix(b, "(") {
			return b
		}
	}
	return ""
}

// lineCount is how many lines a checkout adds and deletes.
type lineCount struct{ added, deleted int }

// short keeps a number within four characters.
func short(n int) string {
	switch {
	case n < 10_000:
		return strconv.Itoa(n)
	case n < 1_000_000:
		return strconv.Itoa(n/1000) + "k"
	}
	return strconv.Itoa(min(n/1_000_000, 999)) + "M"
}

// count compares the files as they are now with the base, new files included.
func (c *checkout) count(ctx context.Context) (lineCount, error) {
	var n lineCount
	_, commit, err := c.base(ctx)
	if err != nil {
		return n, err
	}
	out, err := git(ctx, c.Root, "diff", "--numstat", "--no-ext-diff", "--no-textconv", "--no-renames", commit, "--")
	if err != nil {
		return n, err
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) == 3 { // binary files have "-" instead of numbers
			a, _ := strconv.Atoi(f[0])
			d, _ := strconv.Atoi(f[1])
			n.added, n.deleted = n.added+a, n.deleted+d
		}
	}
	files, err := c.untracked(ctx)
	if err != nil {
		return n, err
	}
	for i, name := range files {
		if i == 500 { // probably something that should be ignored
			break
		}
		n.added += countLines(filepath.Join(c.Root, filepath.FromSlash(name)))
	}
	return n, nil
}

// untracked lists new files that are not ignored. Repos inside this one are
// left out; git gives those as a folder.
func (c *checkout) untracked(ctx context.Context) ([]string, error) {
	out, err := git(ctx, c.Root, "ls-files", "--others", "--exclude-standard", "-z")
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

const (
	countEvery = 10 * time.Second
	countMost  = 20 * time.Second // a repo that takes longer shows no count
)

// counter keeps the line counts of checkouts. Counting takes git a moment, so
// it happens in the background and the list shows the last result.
type counter struct {
	mu    sync.Mutex
	trees map[string]*counted
	slots chan struct{}
	run   func(context.Context, *checkout) (lineCount, error)
}

type counted struct {
	lineCount
	branch string
	busy   bool
	next   time.Time
}

func newCounter() *counter {
	return &counter{trees: map[string]*counted{}, slots: make(chan struct{}, 4), run: func(ctx context.Context, c *checkout) (lineCount, error) { return c.count(ctx) }}
}

var counts = newCounter()

func countKey(c *checkout) string { return strings.ToLower(c.Root) }

// get is the last known count.
func (k *counter) get(c *checkout) lineCount {
	k.mu.Lock()
	defer k.mu.Unlock()
	if t := k.trees[countKey(c)]; t != nil && t.branch == c.Branch {
		return t.lineCount
	}
	return lineCount{}
}

// fill puts the last known counts in the rows.
func (k *counter) fill(rows []*Session) {
	for _, s := range rows {
		if s.Tree != nil {
			s.Changes = k.get(s.Tree)
		}
	}
}

// update counts again where the last count is old. The returned channel closes
// when these counts are done.
func (k *counter) update(rows []*Session) <-chan struct{} {
	var wg sync.WaitGroup
	k.mu.Lock()
	for _, s := range rows {
		c := s.Tree
		if c == nil {
			continue
		}
		t := k.trees[countKey(c)]
		if t == nil {
			t = &counted{}
			k.trees[countKey(c)] = t
		}
		if t.busy || t.branch == c.Branch && time.Now().Before(t.next) {
			continue
		}
		t.busy = true
		wg.Go(func() {
			k.slots <- struct{}{}
			defer func() { <-k.slots }()
			ctx, cancel := context.WithTimeout(context.Background(), countMost)
			defer cancel()
			start := time.Now()
			n, err := k.run(ctx, c)
			took := time.Since(start)
			k.mu.Lock()
			defer k.mu.Unlock()
			if err != nil {
				n = lineCount{}
			}
			// A large repo is counted less often, to leave the disk alone.
			t.lineCount, t.branch, t.busy, t.next = n, c.Branch, false, time.Now().Add(max(countEvery, 20*took))
		})
	}
	k.mu.Unlock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	return done
}
