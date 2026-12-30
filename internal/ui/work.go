package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/ui/style"
	"taskmux/internal/worktree"
)

// The keys that start, finish and drop work. They run the same code as the
// commands, in place of the list, so the same checks and questions apply.

type (
	ScreenMsg struct { // there is room for a program in place of the list
		cmd  tea.ExecCommand
		Done func(error) tea.Msg
	}
	WorkedMsg struct{ err error } // finish or drop has ended
	MadeMsg   struct {
		Pane *psmux.Pane // nil when it did not work, which was shown
		Work *worktree.NewWork
	}
)

// onScreen runs something in place of the list. In the dock it takes the
// whole window, as the list alone is too narrow.
func (m *Model) onScreen(cmd tea.ExecCommand, done func(error) tea.Msg) tea.Cmd {
	d := m.Dock
	return func() tea.Msg {
		if d != nil {
			if err := d.fill(context.Background(), true); err != nil {
				return dockedMsg{err}
			}
		}
		return ScreenMsg{cmd, done}
	}
}

// besides puts the list back on its edge after onScreen.
func (m *Model) besides() tea.Cmd {
	if m.Dock == nil {
		return nil
	}
	return m.docked(func(d *Dock, ctx context.Context) error { return d.fill(ctx, false) })
}

// WorkView runs a task on an empty screen, and leaves its text there until you
// have read it.
type WorkView struct {
	Task func(v *WorkView) (pause bool)
	In   io.Reader
	Out  io.Writer
	errs io.Writer
}

func (v *WorkView) SetStdin(r io.Reader)  { v.In = r }
func (v *WorkView) SetStdout(w io.Writer) { v.Out = w }
func (v *WorkView) SetStderr(w io.Writer) { v.errs = w }

func (v *WorkView) Run() error {
	defer platform.LineInput(v.In)()
	if f, ok := v.Out.(interface{ Fd() uintptr }); ok {
		if done := platform.OwnScreen(windows.Handle(f.Fd())); done != nil {
			fmt.Fprint(v.Out, "\x1b[?1049h\x1b[2J\x1b[H")
			defer func() {
				fmt.Fprint(v.Out, "\x1b[?1049l")
				done()
			}()
		}
	}
	if v.Task(v) {
		fmt.Fprint(v.Out, "\nPress Enter to go back. ")
		_, _ = bufio.NewReader(v.In).ReadString('\n')
	}
	return nil
}

// worktreeOf is the worktree of a session, for finish and drop.
func (m *Model) worktreeOf(s *session.Session) *git.Checkout {
	switch {
	case s == nil:
	case s.Tree == nil:
		m.fail(errors.New(s.Label() + " does not work in a git repo"))
	case !s.Tree.Linked:
		m.fail(errors.New(s.Label() + " works in the main checkout, not in a worktree"))
	default:
		return s.Tree
	}
	return nil
}

// command runs taskmux itself for a worktree. Finishing can end the psmux
// session that we are in, and for that the process that does it has to end.
func (m *Model) command(tree *git.Checkout, args ...string) tea.Cmd {
	exe, err := os.Executable()
	if err != nil {
		m.fail(err)
		return nil
	}
	cmd := WorkCommand(exe, tree, args...)
	return m.onScreen(&WorkView{Task: func(v *WorkView) bool {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = v.In, v.Out, v.errs
		var ee *exec.ExitError
		err := cmd.Run()
		if err != nil && !errors.As(err, &ee) { // it says itself what went wrong
			fmt.Fprintln(v.Out, "taskmux:", err)
		}
		if err == nil && cmd.Dir == "" { // the folder can go once we are out of it too
			_ = os.Chdir(tree.Main)
		}
		return true
	}}, func(err error) tea.Msg { return WorkedMsg{err} })
}

func WorkCommand(exe string, tree *git.Checkout, args ...string) *exec.Cmd {
	target := tree.Branch
	if tree.Detached() {
		target = filepath.Base(tree.Root)
	}
	cmd := exec.Command(exe, append(args, target)...)
	// Not in the folder that goes away. When we are in it ourselves the
	// command has to see that, because then the folder cannot go.
	if cwd, err := os.Getwd(); err != nil || !platform.InsideFolder(cwd, tree.Root) {
		cmd.Dir = tree.Main
	}
	return cmd
}

// finishKey answers the question that f asks.
func (m *Model) finishKey(k string) tea.Cmd {
	m.Mode = ModeList
	switch k {
	case "m":
		return m.command(m.Finishing, "finish")
	case "p":
		return m.command(m.Finishing, "finish", "--pr")
	}
	return nil
}

// The lines of the form for new work.
const (
	fieldBranch = iota
	fieldTask
	FieldFork
	fieldMove
)

// workForm asks what taskmux new needs to know.
type workForm struct {
	Main   *git.Checkout
	Copy   *session.Session // whose window is copied; nil for the agent and a shell
	Field  int
	Branch string
	Task   string
	Fork   bool
	Move   bool
}

// startForm opens the form for the repo of the selected row, or else of the
// folder we were started in.
func (m *Model) startForm() {
	var tree *git.Checkout
	s := m.Current()
	if s != nil {
		tree = s.Tree
	}
	if tree == nil {
		if cwd, err := os.Getwd(); err == nil {
			tree = git.Find(cwd)
		}
	}
	if tree == nil {
		m.fail(errors.New("select a row that works in a git repo, or start taskmux in one"))
		return
	}
	if tree.Linked {
		main := git.Open(tree.Main)
		if tree.Main == "" || main == nil {
			m.fail(errors.New("this repo has no main checkout, which new work needs"))
			return
		}
		tree = main
	}
	f := &workForm{Main: tree}
	if s != nil && worktree.CanCopy(s, tree) {
		f.Copy = s
	} else {
		f.Copy = worktree.ChooseWindow(m.Snap, tree, worktree.OwnWindowPane(m.Snap.Panes))
	}
	m.Form, m.Mode = f, ModeNew
}

func (f *workForm) Fields() []int {
	if f.Copy == nil || worktree.ForkArgs[f.Copy.Agent] == nil {
		return []int{fieldBranch, fieldTask, fieldMove}
	}
	return []int{fieldBranch, fieldTask, FieldFork, fieldMove}
}

func (f *workForm) step(by int) {
	all := f.Fields()
	f.Field = all[(slices.Index(all, f.Field)+by+len(all))%len(all)]
}

// add takes typed or pasted text.
func (f *workForm) add(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, text)
	switch f.Field {
	case fieldBranch: // which cannot have spaces
		f.Branch += strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' }), "")
		f.Branch = strings.TrimLeft(strings.ReplaceAll(f.Branch, " ", "-"), "-")
	case fieldTask:
		f.Task += text
	}
}

func (f *workForm) text() *string {
	switch f.Field {
	case fieldBranch:
		return &f.Branch
	case fieldTask:
		return &f.Task
	}
	return nil
}

func (m *Model) formKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.Form
	m.Message = ""
	switch k := msg.String(); k {
	case "esc":
		m.Mode, m.Form = ModeList, nil
	case "tab", "down":
		f.step(1)
	case "shift+tab", "up":
		f.step(-1)
	case "backspace":
		if t := f.text(); t != nil {
			if r := []rune(*t); len(r) > 0 {
				*t = string(r[:len(r)-1])
			}
		}
	case "ctrl+u":
		if t := f.text(); t != nil {
			*t = ""
		}
	case "enter":
		if f.Branch == "" {
			f.Field = fieldBranch
			m.fail(errors.New("give the new branch a name"))
			return nil
		}
		m.Mode, m.Form = ModeList, nil
		return m.start(f)
	default:
		switch {
		case f.Field == FieldFork && k == "space":
			f.Fork = !f.Fork
		case f.Field == fieldMove && k == "space":
			f.Move = !f.Move
		case msg.Text != "":
			f.add(msg.Text)
		}
	}
	return nil
}

// start makes the worktree. It runs in this process, because the place of the
// new agent is needed to go to it.
func (m *Model) start(f *workForm) tea.Cmd {
	w := &worktree.NewWork{Look: discover.Collect, Copy: f.Copy, Fork: f.Fork, Move: f.Move}
	var pane *psmux.Pane
	pick := m.Pick
	return m.onScreen(&WorkView{Task: func(v *WorkView) bool {
		fmt.Fprintf(v.Out, "Starting %s in %s...\n", f.Branch, f.Main.Repo())
		ctx := context.Background()
		cfg, err := config.LoadConfig()
		if err == nil {
			err = w.Plan(ctx, cfg, f.Main.Root, f.Branch, "", "", strings.TrimSpace(f.Task))
		}
		if err == nil {
			w.Describe(v.Out, false)
			pane, err = w.Make(ctx)
		}
		if err != nil {
			fmt.Fprintln(v.Out, "taskmux:", err)
			return true
		}
		return pick && w.Reminder() != "" // the picker closes, and could not say it
	}}, func(error) tea.Msg { return MadeMsg{pane, w} })
}

// Made goes to the new agent, the way Enter does.
func (m *Model) Made(msg MadeMsg) tea.Cmd {
	if msg.Pane == nil {
		return m.besides()
	}
	m.after = msg.Work.Reminder()
	s := &session.Session{Agent: msg.Work.Agent, Name: msg.Work.Branch, Pane: msg.Pane}
	return tea.Sequence(m.besides(), m.GoTo(s))
}

func (m *Model) renderForm(width, height int) []string {
	f := m.Form
	bold, dim := lipgloss.NewStyle().Bold(true), lipgloss.NewStyle().Foreground(style.Dim)
	lines := []string{bold.Render("New work in "+platform.Clean(f.Main.Repo())) + dim.Render(", from "+platform.Clean(f.Main.Branch))}
	tick := func(on bool, text string) string {
		if on {
			return "[x] " + text
		}
		return "[ ] " + text
	}
	fields := f.Fields()
	roomy := height >= len(fields)+4
	if roomy {
		lines = append(lines, "")
	}
	for _, i := range fields {
		var name, value string
		switch i {
		case fieldBranch:
			name, value = "Branch", f.Branch
		case fieldTask:
			name, value = "Task", strings.ReplaceAll(f.Task, "\n", " ↵ ")
		case FieldFork:
			name, value = "Fork", tick(f.Fork, "copy the conversation too")
		case fieldMove:
			name, value = "Changes", tick(f.Move, "move uncommitted ones there")
		}
		mark, style := "  ", dim
		if i == f.Field {
			mark, style = "> ", bold
			if f.text() != nil {
				// The end is where you type.
				value += "█"
				if over := ansi.StringWidth(value) - max(4, width-11); over > 0 {
					value = "…" + ansi.TruncateLeft(value, over+1, "")
				}
			}
		}
		lines = append(lines, mark+style.Render(fmt.Sprintf("%-9s", name))+value)
	}
	if roomy {
		lines = append(lines, "")
	}
	what := "Opens an agent and a shell."
	if f.Copy != nil {
		what = fmt.Sprintf("Copies the window of %s (%s).", f.Copy.Label(), f.Copy.Agent)
	}
	return append(lines, dim.Render(what))
}

// KeysThatFit joins hints, and leaves out the ones before the last two when
// there is no room.
func KeysThatFit(width int, hints ...string) string {
	const sep = " · "
	for len(hints) > 3 && ansi.StringWidth(strings.Join(hints, sep)) > width {
		hints = slices.Delete(slices.Clone(hints), len(hints)-3, len(hints)-2)
	}
	return strings.Join(hints, sep)
}
