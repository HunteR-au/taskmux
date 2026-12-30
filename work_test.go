package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

// workModel has an agent in the main checkout and one in a worktree.
func workModel(t *testing.T) (m *model, main, tree string) {
	main, tree = testRepo(t)
	a, b, c := sess("on main", NeedsYou, time.Minute), sess("on login", Idle, 2*time.Minute), sess("no repo", Idle, time.Minute)
	a.Tree, b.Tree = openCheckout(main), openCheckout(tree)
	a.Pane = &Pane{Session: "work", ID: "%1"}
	m = newModel(t, a, b, c)
	m.height = 14
	return m, main, tree
}

func typed(m *model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Text: string(r), Code: r})
	}
}

func TestFinishAndDropKeys(t *testing.T) {
	m, _, tree := workModel(t)
	for _, k := range []string{"f", "D"} {
		if cmd := press(m, k); cmd != nil || m.mode != modeList || !strings.Contains(m.message, "main checkout, not in a worktree") {
			t.Errorf("%s on main: mode %d, %q", k, m.mode, m.message)
		}
	}
	press(m, "down")
	if press(m, "f"); m.mode != modeFinish || !strings.Contains(m.render(), "Finish feat/login: m merge it") {
		t.Fatalf("no question:\n%s", m.render())
	}
	// A refresh that moves the selection must not change what is finished.
	m.applySnapshot(Snapshot{Sessions: m.snap.Sessions[:1]})
	if m.current() == nil || m.finishing.Root != openCheckout(tree).Root {
		t.Error("finishes another worktree")
	}
	if press(m, "x") != nil || m.mode != modeList {
		t.Error("another key should cancel")
	}

	m, _, _ = workModel(t)
	press(m, "down")
	for _, keys := range [][]string{{"f", "m"}, {"f", "p"}, {"D"}} {
		cmd := press(m, keys...)
		if cmd == nil {
			t.Fatalf("%v does nothing", keys)
		}
		if msg, ok := cmd().(screenMsg); !ok || msg.done(nil) != (workedMsg{}) {
			t.Errorf("%v: %#v", keys, msg)
		}
	}
	press(m, "down")
	if press(m, "f"); m.mode != modeList || !strings.Contains(m.message, "does not work in a git repo") {
		t.Errorf("no repo: %q", m.message)
	}
}

func TestWorkCommand(t *testing.T) {
	main, dir := testRepo(t)
	tree := openCheckout(dir)
	cmd := workCommand("x.exe", tree, "finish", "--pr")
	if got := strings.Join(cmd.Args[1:], " "); got != "finish --pr feat/login" || !sameFolder(cmd.Dir, main) {
		t.Errorf("%s in %s", got, cmd.Dir)
	}
	t.Chdir(filepath.Join(dir, "web"))
	if cmd := workCommand("x.exe", tree, "drop"); cmd.Dir != "" {
		t.Errorf("hides that we are in the folder: %s", cmd.Dir)
	}
	gitDo(t, dir, "checkout", "-q", "--detach")
	if cmd := workCommand("x.exe", openCheckout(dir), "drop"); cmd.Args[2] != "feat-login" {
		t.Errorf("%q", cmd.Args)
	}
}

func TestNewWorkForm(t *testing.T) {
	m, main, _ := workModel(t)
	press(m, "w")
	if m.mode != modeNew || !sameFolder(m.form.main.Root, main) || m.form.copy != m.snap.Sessions[0] {
		t.Fatalf("mode %d, %q, %+v", m.mode, m.message, m.form)
	}
	if press(m, "enter") != nil || m.mode != modeNew || !m.isError {
		t.Error("started without a name")
	}
	typed(m, "-fix login q")
	press(m, "backspace", "backspace", "tab")
	typed(m, "Do it, then")
	press(m, "space")
	m.Update(tea.PasteMsg{Content: "a\r\nb\x1b"})
	press(m, "down", "space", "x", "down", "space", "space")
	f := m.form
	if f.branch != "fix-login" || f.task != "Do it, then a\nb" || !f.fork || f.move {
		t.Errorf("%+v", f)
	}
	for _, want := range []string{"New work in api [1], from main", "> Changes", "fix-login", "Do it, then a ↵ b", "[x] copy the conversation", "Copies the window of on main (claude)"} {
		if !strings.Contains(ansi.Strip(m.render()), want) {
			t.Errorf("%q is missing in:\n%s", want, ansi.Strip(m.render()))
		}
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.selIndex != 1 {
		t.Error("the wheel moved the list behind the form")
	}
	if press(m, "enter") == nil || m.mode != modeList || m.form != nil {
		t.Error("did not start")
	}

	// From a worktree it is new work in the same repo, from the same agent.
	press(m, "down", "w")
	if !sameFolder(m.form.main.Root, main) || m.form.copy != m.snap.Sessions[0] {
		t.Errorf("%+v", m.form)
	}
	press(m, "up", "up")
	if m.form.field != fieldFork {
		t.Errorf("field %d", m.form.field)
	}
	if press(m, "esc"); m.mode != modeList || m.form != nil {
		t.Error("Esc should cancel")
	}

	// An agent that cannot be forked is not offered for it.
	m.snap.Sessions[0].Agent = "gemini"
	if press(m, "up", "w"); len(m.form.fields()) != 3 || strings.Contains(m.render(), "conversation") {
		t.Errorf("offers to fork gemini:\n%s", m.render())
	}
}

func TestFormFitsSmallWindows(t *testing.T) {
	m, _, _ := workModel(t)
	press(m, "w")
	typed(m, strings.Repeat("long-", 30)+"END")
	for _, size := range [][2]int{{40, 30}, {120, 10}, {24, 4}, {3, 1}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(ansi.Strip(m.render()), "\n")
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
	m := newModel(t, sess("a", Idle, 0))
	if m.made(madeMsg{}) != nil {
		t.Error("goes somewhere after a failure")
	}
	w := &newWork{branch: "fix", agent: "claude", dirty: 2, fork: true}
	if m.made(madeMsg{&Pane{}, w}) == nil {
		t.Error("does not go to the new agent")
	}
	m.Update(wentMsg{name: "fix"})
	if m.message != "Showing fix; tell the copy to use its new folder; uncommitted changes stay in the main checkout" {
		t.Error(m.message)
	}
	if m.Update(wentMsg{name: "b"}); m.message != "Showing b" {
		t.Error(m.message)
	}
}

func TestWorkViewWaits(t *testing.T) {
	for _, pause := range []bool{false, true} {
		var out bytes.Buffer
		v := &workView{run: func(*workView) bool { return pause }, in: strings.NewReader("\n"), out: &out}
		if err := v.Run(); err != nil || strings.Contains(out.String(), "Press Enter") != pause {
			t.Errorf("%v: %q, %v", pause, out.String(), err)
		}
	}
}

func TestLineMode(t *testing.T) {
	const line = windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT
	// Normal, left by psmux, left by another program, and with codes for keys.
	for _, mode := range []uint32{0x1f7, 0x1f0, 0x8, 0x3f0} {
		got := lineMode(mode)
		if got&line != line || got&windows.ENABLE_VIRTUAL_TERMINAL_INPUT != 0 || got&0x1f0 != mode&0x1f0 {
			t.Errorf("%#x becomes %#x", mode, got)
		}
	}
	for _, in := range []any{nil, strings.NewReader("")} {
		lineInput(in)() // not a console: nothing to do
		keepInput(in)()
	}
}

func TestChosenWindowMustStillBeOpen(t *testing.T) {
	m, main, _ := workModel(t)
	chosen := m.snap.Sessions[0]
	w := &newWork{copy: chosen, look: func(context.Context) Snapshot { return Snapshot{} }}
	if err := w.prepare(context.Background(), &Config{}, main, "x", "", "", ""); err == nil || !strings.Contains(err.Error(), "on main is no longer open") {
		t.Error(err)
	}
	if stillOpen(m.snap, openCheckout(main), chosen) != chosen {
		t.Error("cannot find it again")
	}
}

func TestKeysThatFit(t *testing.T) {
	all := []string{"Enter go", "n next", "w new", "d changes", "? help", "q quit"}
	if got := keysThatFit(100, all...); got != strings.Join(all, " · ") {
		t.Error(got)
	}
	if got := keysThatFit(40, all...); got != "Enter go · n next · ? help · q quit" {
		t.Error(got)
	}
	if all[3] != "d changes" {
		t.Error("changed its input")
	}
}
