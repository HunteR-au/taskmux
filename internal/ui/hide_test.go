package ui_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"taskmux/internal/agent/discover"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestHideKeepsItsTarget(t *testing.T) {
	a, b := testkit.Sess("alpha", session.Idle, 2*time.Minute), testkit.Sess("beta", session.Idle, time.Minute)
	m := newModel(t, a, b)
	first := m.Current()
	if first == nil {
		t.Fatal("nothing is selected")
	}
	press(m, "x")
	if line := ansi.Strip(m.Render()); !strings.Contains(line, "Hide "+first.Name+":") {
		t.Errorf("the question does not name it:\n%s", line)
	}
	for _, dir := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
		if m.Current() == first {
			m.Update(tea.MouseWheelMsg{Button: dir})
		}
	}
	if m.Current() == first {
		t.Fatal("the wheel did not move the selection")
	}
	press(m, "s")
	if len(m.Cfg.Rules) != 1 || m.Cfg.Rules[0].Session != first.Key() {
		t.Errorf("hid %+v, want %s", m.Cfg.Rules, first.Key())
	}
}

func TestHiddenSessionThatNeedsYouIsAlwaysSaid(t *testing.T) {
	a, b := testkit.Sess("alpha", session.NeedsYou, time.Minute), testkit.Sess("beta", session.Idle, time.Minute)
	m := newModel(t, a, b)
	for range 3 {
		if m.Current() != a {
			press(m, "up")
		}
	}
	if m.Current() != a {
		t.Fatal("cannot select it")
	}
	press(m, "x", "s")
	if m.Listing.HiddenNeeds != 1 {
		t.Fatalf("hidden: %+v", m.Listing)
	}
	// With the message that hiding leaves, and with a warning.
	if got := ansi.Strip(m.Render()); !strings.Contains(got, "(1 needs you)") {
		t.Errorf("with a message:\n%s", got)
	}
	press(m, "down")
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{a, b}, Warnings: []string{"psmux does not answer"}})
	if got := ansi.Strip(m.Render()); !strings.Contains(got, "(1 needs you)") || !strings.Contains(got, "psmux does not answer") {
		t.Errorf("with a warning:\n%s", got)
	}
}

func TestChosenWindowOnAnotherServerIsNotNamed(t *testing.T) {
	testkit.TestData(t)
	a := testkit.Sess("alpha", session.Idle, time.Minute)
	a.Pane = &psmux.Pane{Server: "dev", Session: "x"}
	m := newModel(t, a)
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{a}, Clients: []psmux.Client{
		{Server: "", Name: "c1", Session: "main", Activity: 5}, {Server: "dev", Name: "c2", Session: "there", Activity: 1},
	}})
	chosen := 0
	for range 3 {
		press(m, "t")
		got := ansi.Strip(m.Render())
		if strings.Contains(got, "main (chosen)") {
			t.Errorf("a window on another server is named as the one that Enter switches:\n%s", got)
		}
		if strings.Contains(got, "there (chosen)") {
			chosen++
		}
	}
	if chosen != 1 {
		t.Errorf("the window on its own server was named %d times", chosen)
	}
}
