package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
)

func runDiff(args []string) error {
	fs := newFlags()
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("use: taskmux diff [branch|name]")
	}
	ctx := context.Background()
	c, err := pickCheckout(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	signal.Ignore(os.Interrupt) // Ctrl+C belongs to the pager
	return (&diffView{tree: c, in: os.Stdin, out: os.Stdout, errs: os.Stderr}).Run()
}

// pickCheckout finds a checkout by branch, by folder or by the session that
// works in it. Without a target it is the one of the current folder.
func pickCheckout(ctx context.Context, target string) (*checkout, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	here := findCheckout(cwd)
	if target == "" {
		if here == nil {
			return nil, errors.New("this folder is not in a git repo; give a branch or a session name")
		}
		return here, nil
	}
	if here != nil {
		all := append([]*checkout{here}, linkedCheckouts(here.common)...)
		if here.Linked && here.Main != "" {
			if c := openCheckout(here.Main); c != nil {
				all = append(all, c)
			}
		}
		if c, err := matchCheckout(all, target); c != nil || err != nil {
			return c, err
		}
	}
	snap, err := liveSessions(ctx)
	if err != nil {
		return nil, err
	}
	var all []*checkout
	for _, s := range snap.rows() {
		if s.Tree != nil {
			all = append(all, s.Tree)
		}
	}
	if c, err := matchCheckout(all, target); c != nil || err != nil {
		return c, err
	}
	s, err := findSession(snap.Sessions, target)
	if err != nil {
		return nil, fmt.Errorf("no checked-out branch, worktree or session is named %q", target)
	}
	if s.Tree == nil {
		return nil, fmt.Errorf("%s does not work in a git repo", s.Label())
	}
	return s.Tree, nil
}

// matchCheckout looks for a branch, and then for a worktree's folder name.
func matchCheckout(all []*checkout, target string) (*checkout, error) {
	for _, same := range []func(*checkout) bool{
		func(c *checkout) bool { return c.Branch == target },
		func(c *checkout) bool { return c.Linked && strings.EqualFold(filepath.Base(c.Root), target) },
	} {
		var found *checkout
		for _, c := range all {
			if !same(c) || found != nil && sameFolder(found.Root, c.Root) {
				continue
			}
			if found != nil {
				return nil, fmt.Errorf("%q is in more than one repo: %s and %s; run this in one of them", target, found.Root, c.Root)
			}
			found = c
		}
		if found != nil {
			return found, nil
		}
	}
	return nil, nil
}

// diffView shows a checkout's changes with git's own diff and pager. The
// interface runs it in place of itself.
type diffView struct {
	tree *checkout
	stay bool   // keep a short diff on screen until you leave it, and print nothing when there is none
	none string // set when there was no diff
	in   io.Reader
	out  io.Writer
	errs io.Writer
}

func (v *diffView) SetStdin(r io.Reader)  { v.in = r }
func (v *diffView) SetStdout(w io.Writer) { v.out = w }
func (v *diffView) SetStderr(w io.Writer) { v.errs = w }

func (v *diffView) Run() error {
	defer lineInput(v.in)()
	ctx, c := context.Background(), v.tree
	name, commit, err := c.base(ctx)
	if err != nil {
		return err
	}
	env := gitEnv()
	files, err := c.untracked(ctx)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		index, err := c.indexWith(ctx, files)
		if err != nil {
			return err
		}
		defer os.Remove(index)
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	pause := false
	if v.stay {
		pause = !c.pages(ctx)
		// Git makes less quit at once when everything fits on the screen.
		env = append(env, "LESS="+strings.TrimSpace(os.Getenv("LESS")+" -R -+F"))
	}
	check := exec.Command("git", "-C", c.Root, "diff", "--quiet", "--no-ext-diff", commit, "--")
	check.Env = env
	if check.Run() == nil {
		v.none = fmt.Sprintf("%s: no changes since %s", c.Branch, name)
		if !v.stay {
			fmt.Fprintln(v.out, v.none)
		}
		return nil
	}
	cmd := exec.Command("git", "-C", c.Root, "diff", commit, "--")
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = v.in, v.out, v.errs
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	if pause {
		fmt.Fprint(v.out, "\nPress Enter to go back. ")
		_, _ = bufio.NewReader(v.in).ReadString('\n')
	}
	return nil
}

// pages reports whether git shows a diff in a pager, which waits for you.
func (c *checkout) pages(ctx context.Context) bool {
	pager, err := git(ctx, c.Root, "config", "--get", "pager.diff")
	if p := strings.TrimSpace(pager); err != nil || p == "true" {
		pager, _ = git(ctx, c.Root, "var", "GIT_PAGER")
	}
	pager = strings.TrimSpace(pager)
	return pager != "" && pager != "cat" && pager != "false"
}

// indexWith makes a copy of git's index that also knows the new files, so
// that they show up in a diff. The real index stays as it is.
func (c *checkout) indexWith(ctx context.Context, files []string) (path string, err error) {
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
	src, err := os.Open(filepath.Join(c.gitDir, "index"))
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
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", errNoGit
	}
	cmd := quietCommand(ctx, bin, "-C", c.Root, "--literal-pathspecs", "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul")
	cmd.Env = gitEnv("GIT_INDEX_FILE=" + path)
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	if _, err = cmd.Output(); err != nil {
		return "", fmt.Errorf("git add: %s", commandError(err))
	}
	return path, nil
}
