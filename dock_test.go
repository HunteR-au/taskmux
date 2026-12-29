package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestDockSizes(t *testing.T) {
	// How psmux 3.4.0 applies the two commands, starting from any weights.
	for _, c := range []struct {
		edge         string
		size, window int
	}{{"left", 40, 150}, {"right", 40, 111}, {"top", 10, 39}, {"bottom", 3, 24}, {"left", 60, 300}} {
		args := sizeArgs("%1", "%2", c.edge, c.size, c.window)
		if args[1] != "-t" || args[2] != "%2" {
			t.Fatal("the view must be made larger first, so that no agent is squeezed")
		}
		first, _ := strconv.Atoi(args[4])
		second, _ := strconv.Atoi(args[10])
		view, list := first, 1
		view, list = view-(second-list), second
		got := list * (c.window - 1) / (view + list)
		if !listFirst(c.edge) {
			got = c.window - 1 - view*(c.window-1)/(view+list)
		}
		if got != c.size {
			t.Errorf("%+v: list is %d", c, got)
		}
	}
	d := DockConfig{}.withDefaults()
	if d.Edge != "left" || d.wantedSize([2]int{200, 50}) != 40 || d.wantedSize([2]int{60, 50}) != 24 {
		t.Errorf("defaults: %+v", d)
	}
	d.Edge = "bottom"
	if d.wantedSize([2]int{200, 50}) != 10 || d.wantedSize([2]int{200, 15}) != 6 {
		t.Error("a low window must keep most of it for the agent")
	}
}

func TestParseDockPanes(t *testing.T) {
	got := parseDockPanes("%1|10|150|39|0|0|40|39|1|0\r\n%5|11|150|39|41|0|109|39|0|1\nrubbish\n")
	if len(got) != 2 || !got[0].active || got[1].active || got[0].zoomed || !got[1].zoomed || got[1].id != "%5" || got[1].pid != 11 || got[1].left != 41 || got[1].size("left") != 109 || got[1].size("top") != 39 {
		t.Errorf("got %+v", got)
	}
}

func TestDockAndPickKeys(t *testing.T) {
	press := func(m *model, k tea.KeyPressMsg) tea.Cmd { _, cmd := m.Update(k); return cmd }
	quits := func(cmd tea.Cmd) bool {
		if cmd == nil {
			return false
		}
		_, ok := cmd().(tea.QuitMsg)
		return ok
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	m := newModel(t, sess("a", NeedsYou, 0))
	m.pick = true
	m.filter.Text = "a"
	if quits(press(m, esc)) || m.filter.Text != "" {
		t.Error("Esc should first clear the filter")
	}
	if !quits(press(m, esc)) {
		t.Error("Esc should then close pick")
	}
	if _, cmd := m.Update(wentMsg{name: "a"}); !quits(cmd) {
		t.Error("pick should close after going to an agent")
	}
	if _, cmd := m.Update(wentMsg{name: "a", err: errPaneGone}); cmd != nil || !m.isError {
		t.Error("pick should stay open to show an error")
	}

	m = newModel(t, sess("a", NeedsYou, 0))
	if press(m, tea.KeyPressMsg{Code: tea.KeyRight}) != nil {
		t.Error("Right means something only in the dock")
	}
	m.dock = &dock{}
	if quits(press(m, esc)) {
		t.Error("Esc must not close the dock")
	}
	for _, k := range []string{"alt+shift+left", "alt+shift+down", "e", "+", "-"} {
		if cmd, ok := m.dockKey(k); !ok || cmd == nil {
			t.Errorf("%s does nothing", k)
		}
	}
	if k := (tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt | tea.ModShift}).String(); k != "alt+shift+left" {
		t.Errorf("Alt+Shift+Left is called %q", k)
	}
	m.width, m.height, m.mode = 150, 8, modeHelp
	if s := m.render(); !strings.Contains(s, "close the dock") || !strings.Contains(s, "Enter") {
		t.Errorf("help does not fit a low dock:\n%s", s)
	}
}

func TestPsmuxKeys(t *testing.T) {
	keys, err := psmuxKeys(`C:\my tools\taskmux.exe`)
	if err != nil || !strings.Contains(keys, `"& 'C:/my tools/taskmux.exe' pick"`) {
		t.Fatalf("%q %v", keys, err)
	}
	if _, err := psmuxKeys(`C:\o'brien\taskmux.exe`); err == nil {
		t.Error("a quote in the path would break the key")
	}
	for _, src := range []string{"", "set -g prefix C-p\n", "set -g a b\r\nbind x y\r\n"} {
		added, changed, err := addPsmuxKeys([]byte(src), keys)
		if err != nil || !changed {
			t.Fatal(err)
		}
		if _, again, _ := addPsmuxKeys(added, keys); again {
			t.Errorf("adding twice must do nothing: %q", added)
		}
		moved, changed, _ := addPsmuxKeys(added, strings.ReplaceAll(keys, "my tools", "new"))
		if !changed || strings.Count(string(moved), "taskmux.exe") != 2 || strings.Contains(string(moved), "my tools") {
			t.Errorf("moved: %q", moved)
		}
		if out, _, _ := removePsmuxKeys(added); string(out) != src {
			t.Errorf("removed: %q, want %q", out, src)
		}
	}
	for _, taken := range []string{"bind g x\n", "bind-key -r G x\n", "  bind-key -T prefix g x\n"} {
		if _, _, err := addPsmuxKeys([]byte(taken), keys); err == nil {
			t.Errorf("%q: your own key would be replaced", taken)
		}
	}
	for _, free := range []string{"bind -n g x\n", "# bind g x\n", "bind-key C-g x\n"} {
		if _, _, err := addPsmuxKeys([]byte(free), keys); err != nil {
			t.Errorf("%q: %v", free, err)
		}
	}
	testData(t)
	file := filepath.Join(t.TempDir(), "psmux.conf")
	t.Setenv("PSMUX_CONFIG_FILE", file)
	os.WriteFile(file, []byte("set -g a b"), 0o600) // no line break at the end
	for _, remove := range []bool{false, true} {
		p, err := psmuxSetup(remove)
		if err != nil || len(p.steps) != 1 {
			t.Fatalf("%+v %v", p, err)
		}
		if err := p.steps[0].do(); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != "set -g a b" {
		t.Errorf("left %q", b)
	}
}

func TestPsmuxEnvIsClean(t *testing.T) {
	for _, k := range []string{"TMUX", "TMUX_PANE", "PSMUX_SESSION", "PSMUX_POPUP", "PSMUX_CONFIG_FILE", "PSMUX_TARGET_SESSION"} {
		t.Setenv(k, "x")
	}
	if i := slices.IndexFunc(psmuxEnv(), func(kv string) bool { return strings.HasSuffix(kv, "=x") }); i >= 0 {
		t.Error("left in:", psmuxEnv()[i])
	}
}

func TestPickStaysOnItsServer(t *testing.T) {
	near, far := sess("near", NeedsYou, 0), sess("far", Idle, 0)
	near.Pane, far.Pane = &Pane{Server: "", Session: "a"}, &Pane{Server: "x", Session: "b"}
	m := newModel(t, near, far)
	m.pick, m.own = true, Client{Name: "c"}.id()
	if m.outOfReach(near) || !m.outOfReach(far) {
		t.Error("only the agent on the other server is out of reach")
	}
	if m.goTo(far) != nil || !m.isError {
		t.Error("that should be explained, not tried")
	}
	if m.own = ""; m.outOfReach(far) {
		t.Error("outside psmux, any server will do")
	}
}

func TestPopupServer(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"main": "10:1344", "x__main": "20:1344", "x____warm__": "30:1344", "old__main": "junk"} {
		os.WriteFile(filepath.Join(dir, name+".pid"), []byte(text), 0o600)
	}
	table := map[uint32]process{5: {parent: 4}, 4: {parent: 20}, 7: {parent: 10}, 9: {parent: 8}}
	for self, want := range map[uint32]string{5: "x true", 7: " true", 9: " false"} {
		server, ok := popupServer(dir, "main", table, self)
		if got := server + " " + strconv.FormatBool(ok); got != want {
			t.Errorf("process %d: %q, want %q", self, got, want)
		}
	}
}
