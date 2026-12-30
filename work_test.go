package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
	"taskmux/internal/worktree"
)

// workModel has an agent in the main checkout and one in a worktree.
func workModel(t *testing.T) (m *ui.Model, main, tree string) {
	main, tree = testkit.TestRepo(t)
	a, b, c := sess("on main", session.NeedsYou, time.Minute), sess("on login", session.Idle, 2*time.Minute), sess("no repo", session.Idle, time.Minute)
	a.Tree, b.Tree = git.Open(main), git.Open(tree)
	a.Pane = &psmux.Pane{Session: "work", ID: "%1"}
	m = newModel(t, a, b, c)
	m.Height = 14
	return m, main, tree
}

func typed(m *ui.Model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Text: string(r), Code: r})
	}
}

func TestFinishAndDropKeys(t *testing.T) {
	m, _, tree := workModel(t)
	for _, k := range []string{"f", "D"} {
		if cmd := press(m, k); cmd != nil || m.Mode != ui.ModeList || !strings.Contains(m.Message, "main checkout, not in a worktree") {
			t.Errorf("%s on main: mode %d, %q", k, m.Mode, m.Message)
		}
	}
	press(m, "down")
	if press(m, "f"); m.Mode != ui.ModeFinish || !strings.Contains(m.Render(), "Finish feat/login: m merge it") {
		t.Fatalf("no question:\n%s", m.Render())
	}
	// A refresh that moves the selection must not change what is finished.
	m.ApplySnapshot(discover.Snapshot{Sessions: m.Snap.Sessions[:1]})
	if m.Current() == nil || m.Finishing.Root != git.Open(tree).Root {
		t.Error("finishes another worktree")
	}
	if press(m, "x") != nil || m.Mode != ui.ModeList {
		t.Error("another key should cancel")
	}

	m, _, _ = workModel(t)
	press(m, "down")
	for _, keys := range [][]string{{"f", "m"}, {"f", "p"}, {"D"}} {
		cmd := press(m, keys...)
		if cmd == nil {
			t.Fatalf("%v does nothing", keys)
		}
		if msg, ok := cmd().(ui.ScreenMsg); !ok || msg.Done(nil) != (ui.WorkedMsg{}) {
			t.Errorf("%v: %#v", keys, msg)
		}
	}
	press(m, "down")
	if press(m, "f"); m.Mode != ui.ModeList || !strings.Contains(m.Message, "does not work in a git repo") {
		t.Errorf("no repo: %q", m.Message)
	}
}

func TestEditorKey(t *testing.T) {
	m, _, _ := workModel(t)
	says := func(want string) {
		t.Helper()
		if cmd := press(m, "v"); cmd != nil || !m.IsError || !strings.Contains(m.Message, want) {
			t.Errorf("%q, want %q", m.Message, want)
		}
	}
	says(`"editor": {"name": "helix"}`)
	m.Cfg.Editor = config.EditorConfig{Name: "helix"}
	for range 2 { // the main checkout, and a worktree
		if cmd := press(m, "v"); cmd == nil {
			t.Error("does nothing")
		} else if msg, ok := cmd().(ui.ScreenMsg); !ok || msg.Done(nil) != (ui.WorkedMsg{}) {
			t.Errorf("%#v", msg)
		}
		press(m, "down")
	}
	says("does not work in a git repo")
	m.Cfg.Editor.Open = config.OpenWindow
	press(m, "up")
	says(`is not in psmux, so there is no place for a window; "open": "inline" works here`)
	press(m, "up")
	if press(m, "v") == nil || m.Message != "" {
		t.Errorf("no window: %q", m.Message)
	}
	m.Cfg.Editor = config.EditorConfig{Name: "vscode"}
	if press(m, "down", "v") == nil || m.Message != "Opening vscode in feat/login" {
		t.Errorf("no VS Code: %q", m.Message)
	}

	if m.Update(ui.EditedMsg{Name: "vscode in x"}); m.Message != "Opened vscode in x" {
		t.Error(m.Message)
	}
	if m.Update(ui.EditedMsg{Err: errors.New("gone")}); m.Message != "gone" || !m.IsError {
		t.Error(m.Message)
	}
	if _, cmd := m.Update(ui.EditedMsg{Name: "helix in x", Pane: &psmux.Pane{}}); cmd == nil {
		t.Error("does not go to the window")
	}
	m.Pick = true
	if _, cmd := m.Update(ui.EditedMsg{Name: "vscode in x"}); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Error("the picker stays open")
	}
}

func TestWorkCommand(t *testing.T) {
	main, dir := testkit.TestRepo(t)
	tree := git.Open(dir)
	cmd := ui.WorkCommand("x.exe", tree, "finish", "--pr")
	if got := strings.Join(cmd.Args[1:], " "); got != "finish --pr feat/login" || !platform.SameFolder(cmd.Dir, main) {
		t.Errorf("%s in %s", got, cmd.Dir)
	}
	t.Chdir(filepath.Join(dir, "web"))
	if cmd := ui.WorkCommand("x.exe", tree, "drop"); cmd.Dir != "" {
		t.Errorf("hides that we are in the folder: %s", cmd.Dir)
	}
	testkit.GitDo(t, dir, "checkout", "-q", "--detach")
	if cmd := ui.WorkCommand("x.exe", git.Open(dir), "drop"); cmd.Args[2] != "feat-login" {
		t.Errorf("%q", cmd.Args)
	}
}

func TestNewWorkForm(t *testing.T) {
	m, main, _ := workModel(t)
	press(m, "w")
	if m.Mode != ui.ModeNew || !platform.SameFolder(m.Form.Main.Root, main) || m.Form.Copy != m.Snap.Sessions[0] {
		t.Fatalf("mode %d, %q, %+v", m.Mode, m.Message, m.Form)
	}
	if press(m, "enter") != nil || m.Mode != ui.ModeNew || !m.IsError {
		t.Error("started without a name")
	}
	typed(m, "-fix login q")
	press(m, "backspace", "backspace", "tab")
	typed(m, "Do it, then")
	press(m, "space")
	m.Update(tea.PasteMsg{Content: "a\r\nb\x1b"})
	press(m, "down", "space", "x", "down", "space", "space")
	f := m.Form
	if f.Branch != "fix-login" || f.Task != "Do it, then a\nb" || !f.Fork || f.Move {
		t.Errorf("%+v", f)
	}
	for _, want := range []string{"New work in api [1], from main", "> Changes", "fix-login", "Do it, then a ↵ b", "[x] copy the conversation", "Copies the window of on main (claude)"} {
		if !strings.Contains(ansi.Strip(m.Render()), want) {
			t.Errorf("%q is missing in:\n%s", want, ansi.Strip(m.Render()))
		}
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.SelIndex != 1 {
		t.Error("the wheel moved the list behind the form")
	}
	if press(m, "enter") == nil || m.Mode != ui.ModeList || m.Form != nil {
		t.Error("did not start")
	}

	// From a worktree it is new work in the same repo, from the same agent.
	press(m, "down", "w")
	if !platform.SameFolder(m.Form.Main.Root, main) || m.Form.Copy != m.Snap.Sessions[0] {
		t.Errorf("%+v", m.Form)
	}
	press(m, "up", "up")
	if m.Form.Field != ui.FieldFork {
		t.Errorf("field %d", m.Form.Field)
	}
	if press(m, "esc"); m.Mode != ui.ModeList || m.Form != nil {
		t.Error("Esc should cancel")
	}

	// An agent that cannot be forked is not offered for it.
	m.Snap.Sessions[0].Agent = "gemini"
	if press(m, "up", "w"); len(m.Form.Fields()) != 3 || strings.Contains(m.Render(), "conversation") {
		t.Errorf("offers to fork gemini:\n%s", m.Render())
	}
}

func TestFormFitsSmallWindows(t *testing.T) {
	m, _, _ := workModel(t)
	press(m, "w")
	typed(m, strings.Repeat("long-", 30)+"END")
	for _, size := range [][2]int{{40, 30}, {120, 10}, {24, 4}, {3, 1}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(ansi.Strip(m.Render()), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for _, l := range lines {
			if ansi.StringWidth(l) > size[0] {
				t.Errorf("%v: too wide: %q", size, l)
			}
		}
		if size[1] > 3 && !strings.Contains(strings.Join(lines, "\n"), "END█") {
			t.Errorf("%v: the end is not in sight:\n%s", size, strings.Join(lines, "\n"))
		}
	}
}

func TestAfterNewWork(t *testing.T) {
	m := newModel(t, sess("a", session.Idle, 0))
	if m.Made(ui.MadeMsg{}) != nil {
		t.Error("goes somewhere after a failure")
	}
	w := &worktree.NewWork{Branch: "fix", Agent: "claude", Dirty: 2, Fork: true}
	if m.Made(ui.MadeMsg{Pane: &psmux.Pane{}, Work: w}) == nil {
		t.Error("does not go to the new agent")
	}
	m.Update(ui.WentMsg{Name: "fix"})
	if m.Message != "Showing fix; tell the copy to use its new folder; uncommitted changes stay in the main checkout" {
		t.Error(m.Message)
	}
	if m.Update(ui.WentMsg{Name: "b"}); m.Message != "Showing b" {
		t.Error(m.Message)
	}
}

func TestWorkViewWaits(t *testing.T) {
	for _, pause := range []bool{false, true} {
		var out bytes.Buffer
		v := &ui.WorkView{Task: func(*ui.WorkView) bool { return pause }, In: strings.NewReader("\n"), Out: &out}
		if err := v.Run(); err != nil || strings.Contains(out.String(), "Press Enter") != pause {
			t.Errorf("%v: %q, %v", pause, out.String(), err)
		}
	}
}

func TestLineMode(t *testing.T) {
	const line = windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT
	// Normal, left by psmux, left by another program, and with codes for keys.
	for _, mode := range []uint32{0x1f7, 0x1f0, 0x8, 0x3f0} {
		got := platform.LineMode(mode)
		if got&line != line || got&windows.ENABLE_VIRTUAL_TERMINAL_INPUT != 0 || got&0x1f0 != mode&0x1f0 {
			t.Errorf("%#x becomes %#x", mode, got)
		}
	}
	for _, in := range []any{nil, strings.NewReader("")} {
		platform.LineInput(in)() // not a console: nothing to do
		platform.KeepInput(in)()
	}
}

func TestChosenWindowMustStillBeOpen(t *testing.T) {
	m, main, _ := workModel(t)
	chosen := m.Snap.Sessions[0]
	w := &worktree.NewWork{Copy: chosen, Look: func(context.Context) discover.Snapshot { return discover.Snapshot{} }}
	if err := w.Prepare(context.Background(), &config.Config{}, main, "x", "", "", ""); err == nil || !strings.Contains(err.Error(), "on main is no longer open") {
		t.Error(err)
	}
	if worktree.StillOpen(m.Snap, git.Open(main), chosen) != chosen {
		t.Error("cannot find it again")
	}
}

func TestKeysThatFit(t *testing.T) {
	all := []string{"Enter go", "n next", "w new", "d changes", "? help", "q quit"}
	if got := ui.KeysThatFit(100, all...); got != strings.Join(all, " · ") {
		t.Error(got)
	}
	if got := ui.KeysThatFit(40, all...); got != "Enter go · n next · ? help · q quit" {
		t.Error(got)
	}
	if all[3] != "d changes" {
		t.Error("changed its input")
	}
}
