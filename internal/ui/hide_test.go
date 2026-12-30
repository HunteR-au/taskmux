package ui_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"taskmux/internal/agent/discover"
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
