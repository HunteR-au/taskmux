package worktree

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"time"

	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
)

// findEditor is the full path of an editor.
func findEditor(e *config.Editor) (string, error) {
	p, err := exec.LookPath(e.Program)
	if err != nil {
		return "", fmt.Errorf("%s: %s was not found on PATH", e.Name, e.Program)
	}
	return p, nil
}

// EditorView opens a checkout in an editor in this terminal. The interface
// runs it in place of itself.
type EditorView struct {
	Tree   *git.Checkout
	Editor *config.Editor
	In     io.Reader
	Out    io.Writer
	Errs   io.Writer
}

func (v *EditorView) SetStdin(r io.Reader)  { v.In = r }
func (v *EditorView) SetStdout(w io.Writer) { v.Out = w }
func (v *EditorView) SetStderr(w io.Writer) { v.Errs = w }

func (v *EditorView) Run() error {
	path, err := findEditor(v.Editor)
	if err != nil {
		return err
	}
	defer platform.KeepInput(v.In)()
	cmd := exec.Command(path, v.Editor.Args...)
	cmd.Dir = v.Tree.Root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = v.In, v.Out, v.Errs
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", v.Editor.Name, err)
	}
	return nil
}

// OpenOwnWindow starts an editor that has a window of its own.
func OpenOwnWindow(ctx context.Context, tree *git.Checkout, e *config.Editor) error {
	path, err := findEditor(e)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// It gets the folder as its current one: a name with & or % in it would
	// not survive the .cmd file that starts VS Code.
	cmd := platform.QuietCommand(ctx, path, e.Args...)
	cmd.Dir = tree.Root
	cmd.Env = SessionEnv(psmux.Env())
	// The editor's window can keep our pipe open after its starter has ended.
	// That is not a failure.
	if _, err := cmd.Output(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("%s: %s", e.Name, platform.CommandError(err))
	}
	return nil
}

// OpenEditorWindow opens a checkout in a new window of the psmux session that
// beside is in, or finds the window where that editor has it open already.
func OpenEditorWindow(ctx context.Context, tree *git.Checkout, e *config.Editor, beside *psmux.Pane) (*psmux.Pane, error) {
	path, err := findEditor(e)
	if err != nil {
		return nil, err
	}
	if beside, err = psmux.CurrentPane(ctx, beside); err != nil {
		return nil, err
	}
	in := SessionRef{beside.Server, beside.Session}
	panes, err := in.panes(ctx)
	if err != nil {
		return nil, err
	}
	if p := editorPane(panes, programsIn(panes), tree, e); p != nil {
		return p, nil
	}
	args := append([]string{"new-window", "-d", "-t", in.Name + ":", "-n", e.Name, "-c", tree.Root, "--", path}, e.Args...)
	if _, err := psmux.Run(ctx, in.Server, args...); err != nil {
		return nil, err
	}
	for range 30 {
		now, err := in.panes(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range now {
			if !slices.ContainsFunc(panes, func(old *psmux.Pane) bool { return old.ID == p.ID }) {
				return p, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New(e.Name + " closed at once, or psmux did not open a window for it")
}

func (r SessionRef) panes(ctx context.Context) ([]*psmux.Pane, error) {
	all, err := psmux.ListPanes(ctx, r.Server)
	return slices.DeleteFunc(all, func(p *psmux.Pane) bool { return !r.has(p) }), err
}

// editorPane is the pane where somebody has the checkout open in the editor.
func editorPane(panes []*psmux.Pane, programs map[*psmux.Pane][]Program, tree *git.Checkout, e *config.Editor) *psmux.Pane {
	for _, p := range panes {
		if q := Foreground(programs[p]); q == nil || q.name() != e.Program {
			continue
		}
		// A worktree can be inside the main checkout, so the folder alone
		// does not tell.
		if at := git.Find(p.Path); at != nil && platform.SameFolder(at.Root, tree.Root) {
			return p
		}
	}
	return nil
}

// openEditor is an editor that a psmux session would take with it, with text
// that may not have been saved.
type openEditor struct {
	name string
	pane *psmux.Pane
}

func (o openEditor) String() string { return o.name + " is open in the psmux pane " + o.pane.Target() }

// openEditors finds the editors in some panes. One that another program has
// started, as git does for a message, counts too.
func openEditors(panes []*psmux.Pane, programs map[*psmux.Pane][]Program) []openEditor {
	var open []openEditor
	for _, p := range panes {
		for _, q := range programs[p] {
			i := slices.IndexFunc(config.Editors, func(e config.Editor) bool { return e.Terminal && e.Program == q.name() })
			if i >= 0 {
				open = append(open, openEditor{config.Editors[i].Name, p})
				break
			}
		}
	}
	return open
}
