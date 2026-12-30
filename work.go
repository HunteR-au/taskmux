package main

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
)

// The keys that start, finish and drop work. They run the same code as the
// commands, in place of the list, so the same checks and questions apply.

type (
	screenMsg struct { // there is room for a program in place of the list
		cmd  tea.ExecCommand
		done func(error) tea.Msg
	}
	workedMsg struct{ err error } // finish or drop has ended
	madeMsg   struct {
		pane *Pane // nil when it did not work, which was shown
		work *newWork
	}
)

// onScreen runs something in place of the list. In the dock it takes the
// whole window, as the list alone is too narrow.
func (m *model) onScreen(cmd tea.ExecCommand, done func(error) tea.Msg) tea.Cmd {
	d := m.dock
	return func() tea.Msg {
		if d != nil {
			if err := d.fill(context.Background(), true); err != nil {
				return dockedMsg{err}
			}
		}
		return screenMsg{cmd, done}
	}
}

// besides puts the list back on its edge after onScreen.
func (m *model) besides() tea.Cmd {
	if m.dock == nil {
		return nil
	}
	return m.docked(func(d *dock, ctx context.Context) error { return d.fill(ctx, false) })
}

// workView runs a task on an empty screen, and leaves its text there until you
// have read it.
type workView struct {
	run  func(v *workView) (pause bool)
	in   io.Reader
	out  io.Writer
	errs io.Writer
}

func (v *workView) SetStdin(r io.Reader)  { v.in = r }
func (v *workView) SetStdout(w io.Writer) { v.out = w }
func (v *workView) SetStderr(w io.Writer) { v.errs = w }

func (v *workView) Run() error {
	defer lineInput(v.in)()
	if f, ok := v.out.(interface{ Fd() uintptr }); ok {
		if done := ownScreen(windows.Handle(f.Fd())); done != nil {
			fmt.Fprint(v.out, "\x1b[?1049h\x1b[2J\x1b[H")
			defer func() {
				fmt.Fprint(v.out, "\x1b[?1049l")
				done()
			}()
		}
	}
	if v.run(v) {
		fmt.Fprint(v.out, "\nPress Enter to go back. ")
		_, _ = bufio.NewReader(v.in).ReadString('\n')
	}
	return nil
}

// lineMode is a console input mode in which you type a line and end it with
// Enter, whatever the mode was.
func lineMode(mode uint32) uint32 {
	mode |= windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT
	return mode &^ windows.ENABLE_VIRTUAL_TERMINAL_INPUT
}

// lineInput makes Enter end a line, and returns how to put the console back.
// psmux and other programs can leave a console in which Enter does not.
func lineInput(in any) (done func()) {
	h, mode, ok := consoleMode(in)
	if !ok || windows.SetConsoleMode(h, lineMode(mode)) != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// keepInput remembers how the console reads keys, and returns how to put that
// back after programs that change it.
func keepInput(in any) (done func()) {
	h, mode, ok := consoleMode(in)
	if !ok {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

func consoleMode(file any) (h windows.Handle, mode uint32, ok bool) {
	f, isFile := file.(interface{ Fd() uintptr })
	if !isFile {
		return 0, 0, false
	}
	h = windows.Handle(f.Fd())
	ok = windows.GetConsoleMode(h, &mode) == nil
	return h, mode, ok
}

// ownScreen makes the console understand codes, and returns how to put that
// back. It is nil when this is not a console.
func ownScreen(h windows.Handle) (done func()) {
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return nil
	}
	if windows.SetConsoleMode(h, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		return nil
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// worktreeOf is the worktree of a session, for finish and drop.
func (m *model) worktreeOf(s *Session) *checkout {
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
func (m *model) command(tree *checkout, args ...string) tea.Cmd {
	exe, err := os.Executable()
	if err != nil {
		m.fail(err)
		return nil
	}
	cmd := workCommand(exe, tree, args...)
	return m.onScreen(&workView{run: func(v *workView) bool {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = v.in, v.out, v.errs
		var ee *exec.ExitError
		err := cmd.Run()
		if err != nil && !errors.As(err, &ee) { // it says itself what went wrong
			fmt.Fprintln(v.out, "taskmux:", err)
		}
		if err == nil && cmd.Dir == "" { // the folder can go once we are out of it too
			_ = os.Chdir(tree.Main)
		}
		return true
	}}, func(err error) tea.Msg { return workedMsg{err} })
}

func workCommand(exe string, tree *checkout, args ...string) *exec.Cmd {
	target := tree.Branch
	if tree.detached() {
		target = filepath.Base(tree.Root)
	}
	cmd := exec.Command(exe, append(args, target)...)
	// Not in the folder that goes away. When we are in it ourselves the
	// command has to see that, because then the folder cannot go.
	if cwd, err := os.Getwd(); err != nil || !insideFolder(cwd, tree.Root) {
		cmd.Dir = tree.Main
	}
	return cmd
}

// finishKey answers the question that f asks.
func (m *model) finishKey(k string) tea.Cmd {
	m.mode = modeList
	switch k {
	case "m":
		return m.command(m.finishing, "finish")
	case "p":
		return m.command(m.finishing, "finish", "--pr")
	}
	return nil
}

// The lines of the form for new work.
const (
	fieldBranch = iota
	fieldTask
	fieldFork
	fieldMove
)

// workForm asks what taskmux new needs to know.
type workForm struct {
	main   *checkout
	copy   *Session // whose window is copied; nil for the agent and a shell
	field  int
	branch string
	task   string
	fork   bool
	move   bool
}

// startForm opens the form for the repo of the selected row, or else of the
// folder we were started in.
func (m *model) startForm() {
	var tree *checkout
	s := m.current()
	if s != nil {
		tree = s.Tree
	}
	if tree == nil {
		if cwd, err := os.Getwd(); err == nil {
			tree = findCheckout(cwd)
		}
	}
	if tree == nil {
		m.fail(errors.New("select a row that works in a git repo, or start taskmux in one"))
		return
	}
	if tree.Linked {
		main := openCheckout(tree.Main)
		if tree.Main == "" || main == nil {
			m.fail(errors.New("this repo has no main checkout, which new work needs"))
			return
		}
		tree = main
	}
	f := &workForm{main: tree}
	if s != nil && canCopy(s, tree) {
		f.copy = s
	} else {
		f.copy = chooseWindow(m.snap, tree, ownWindowPane(m.snap.panes))
	}
	m.form, m.mode = f, modeNew
}

func (f *workForm) fields() []int {
	if f.copy == nil || forkArgs[f.copy.Agent] == nil {
		return []int{fieldBranch, fieldTask, fieldMove}
	}
	return []int{fieldBranch, fieldTask, fieldFork, fieldMove}
}

func (f *workForm) step(by int) {
	all := f.fields()
	f.field = all[(slices.Index(all, f.field)+by+len(all))%len(all)]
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
	switch f.field {
	case fieldBranch: // which cannot have spaces
		f.branch += strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' }), "")
		f.branch = strings.TrimLeft(strings.ReplaceAll(f.branch, " ", "-"), "-")
	case fieldTask:
		f.task += text
	}
}

func (f *workForm) text() *string {
	switch f.field {
	case fieldBranch:
		return &f.branch
	case fieldTask:
		return &f.task
	}
	return nil
}

func (m *model) formKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.form
	m.message = ""
	switch k := msg.String(); k {
	case "esc":
		m.mode, m.form = modeList, nil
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
		if f.branch == "" {
			f.field = fieldBranch
			m.fail(errors.New("give the new branch a name"))
			return nil
		}
		m.mode, m.form = modeList, nil
		return m.start(f)
	default:
		switch {
		case f.field == fieldFork && k == "space":
			f.fork = !f.fork
		case f.field == fieldMove && k == "space":
			f.move = !f.move
		case msg.Text != "":
			f.add(msg.Text)
		}
	}
	return nil
}

// start makes the worktree. It runs in this process, because the place of the
// new agent is needed to go to it.
func (m *model) start(f *workForm) tea.Cmd {
	w := &newWork{look: collect, copy: f.copy, fork: f.fork, move: f.move}
	var pane *Pane
	pick := m.pick
	return m.onScreen(&workView{run: func(v *workView) bool {
		fmt.Fprintf(v.out, "Starting %s in %s...\n", f.branch, f.main.repo())
		ctx := context.Background()
		cfg, err := loadConfig()
		if err == nil {
			err = w.plan(ctx, cfg, f.main.Root, f.branch, "", "", strings.TrimSpace(f.task))
		}
		if err == nil {
			w.describe(v.out, false)
			pane, err = w.make(ctx)
		}
		if err != nil {
			fmt.Fprintln(v.out, "taskmux:", err)
			return true
		}
		return pick && w.reminder() != "" // the picker closes, and could not say it
	}}, func(error) tea.Msg { return madeMsg{pane, w} })
}

// made goes to the new agent, the way Enter does.
func (m *model) made(msg madeMsg) tea.Cmd {
	if msg.pane == nil {
		return m.besides()
	}
	m.after = msg.work.reminder()
	s := &Session{Agent: msg.work.agent, Name: msg.work.branch, Pane: msg.pane}
	return tea.Sequence(m.besides(), m.goTo(s))
}

// reminder is what you should know when the new work has started.
func (w *newWork) reminder() string {
	var parts []string
	if w.fork && !w.told {
		parts = append(parts, "tell the copy to use its new folder")
	}
	if w.dirty > 0 && !w.move {
		parts = append(parts, "uncommitted changes stay in the main checkout")
	}
	return strings.Join(parts, "; ")
}

func (m *model) renderForm(width, height int) []string {
	f := m.form
	bold, dim := lipgloss.NewStyle().Bold(true), lipgloss.NewStyle().Foreground(colDim)
	lines := []string{bold.Render("New work in "+clean(f.main.repo())) + dim.Render(", from "+clean(f.main.Branch))}
	tick := func(on bool, text string) string {
		if on {
			return "[x] " + text
		}
		return "[ ] " + text
	}
	fields := f.fields()
	roomy := height >= len(fields)+4
	if roomy {
		lines = append(lines, "")
	}
	for _, i := range fields {
		var name, value string
		switch i {
		case fieldBranch:
			name, value = "Branch", f.branch
		case fieldTask:
			name, value = "Task", strings.ReplaceAll(f.task, "\n", " ↵ ")
		case fieldFork:
			name, value = "Fork", tick(f.fork, "copy the conversation too")
		case fieldMove:
			name, value = "Changes", tick(f.move, "move uncommitted ones there")
		}
		mark, style := "  ", dim
		if i == f.field {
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
	if f.copy != nil {
		what = fmt.Sprintf("Copies the window of %s (%s).", f.copy.Label(), f.copy.Agent)
	}
	return append(lines, dim.Render(what))
}

// keysThatFit joins hints, and leaves out the ones before the last two when
// there is no room.
func keysThatFit(width int, hints ...string) string {
	const sep = " · "
	for len(hints) > 3 && ansi.StringWidth(strings.Join(hints, sep)) > width {
		hints = slices.Delete(slices.Clone(hints), len(hints)-3, len(hints)-2)
	}
	return strings.Join(hints, sep)
}
