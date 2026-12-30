package worktree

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

	"taskmux/internal/agent/discover"
	"taskmux/internal/git"
	"taskmux/internal/platform"
)

func RunDiff(args []string) error {
	fs := platform.NewFlags()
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
	return (&DiffView{Tree: c, In: os.Stdin, Out: os.Stdout, Errs: os.Stderr}).Run()
}

// pickCheckout finds a checkout by branch, by folder or by the session that
// works in it. Without a target it is the one of the current folder.
func pickCheckout(ctx context.Context, target string) (*git.Checkout, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	here := git.Find(cwd)
	if target == "" {
		if here == nil {
			return nil, errors.New("this folder is not in a git repo; give a branch or a session name")
		}
		return here, nil
	}
	if here != nil {
		all := append([]*git.Checkout{here}, git.LinkedCheckouts(here.Common)...)
		if here.Linked && here.Main != "" {
			if c := git.Open(here.Main); c != nil {
				all = append(all, c)
			}
		}
		if c, err := MatchCheckout(all, target); c != nil || err != nil {
			return c, err
		}
	}
	snap, err := discover.LiveSessions(ctx)
	if err != nil {
		return nil, err
	}
	var all []*git.Checkout
	for _, s := range snap.Rows() {
		if s.Tree != nil {
			all = append(all, s.Tree)
		}
	}
	if c, err := MatchCheckout(all, target); c != nil || err != nil {
		return c, err
	}
	s, err := discover.FindSession(snap.Sessions, target)
	if err != nil {
		return nil, fmt.Errorf("no checked-out branch, worktree or session is named %q", target)
	}
	if s.Tree == nil {
		return nil, fmt.Errorf("%s does not work in a git repo", s.Label())
	}
	return s.Tree, nil
}

// MatchCheckout looks for a branch, and then for a worktree's folder name.
func MatchCheckout(all []*git.Checkout, target string) (*git.Checkout, error) {
	for _, same := range []func(*git.Checkout) bool{
		func(c *git.Checkout) bool { return c.Branch == target },
		func(c *git.Checkout) bool { return c.Linked && strings.EqualFold(filepath.Base(c.Root), target) },
	} {
		var found *git.Checkout
		for _, c := range all {
			if !same(c) || found != nil && platform.SameFolder(found.Root, c.Root) {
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

// DiffView shows a checkout's changes with git's own diff and pager. The
// interface runs it in place of itself.
type DiffView struct {
	Tree *git.Checkout
	Stay bool   // keep a short diff on screen until you leave it, and print nothing when there is none
	None string // set when there was no diff
	In   io.Reader
	Out  io.Writer
	Errs io.Writer
}

func (v *DiffView) SetStdin(r io.Reader)  { v.In = r }
func (v *DiffView) SetStdout(w io.Writer) { v.Out = w }
func (v *DiffView) SetStderr(w io.Writer) { v.Errs = w }

func (v *DiffView) Run() error {
	defer platform.LineInput(v.In)()
	ctx, c := context.Background(), v.Tree
	name, commit, err := c.Base(ctx)
	if err != nil {
		return err
	}
	env := git.Env()
	files, err := c.Untracked(ctx)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		index, err := c.IndexWith(ctx, files)
		if err != nil {
			return err
		}
		defer os.Remove(index)
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	pause := false
	if v.Stay {
		pause = !c.Pages(ctx)
		// Git makes less quit at once when everything fits on the screen.
		env = append(env, "LESS="+strings.TrimSpace(os.Getenv("LESS")+" -R -+F"))
	}
	check := exec.Command("git", "-C", c.Root, "diff", "--quiet", "--no-ext-diff", commit, "--")
	check.Env = env
	if check.Run() == nil {
		v.None = fmt.Sprintf("%s: no changes since %s", c.Branch, name)
		if !v.Stay {
			fmt.Fprintln(v.Out, v.None)
		}
		return nil
	}
	cmd := exec.Command("git", "-C", c.Root, "diff", commit, "--")
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = v.In, v.Out, v.Errs
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	if pause {
		fmt.Fprint(v.Out, "\nPress Enter to go back. ")
		_, _ = bufio.NewReader(v.In).ReadString('\n')
	}
	return nil
}
