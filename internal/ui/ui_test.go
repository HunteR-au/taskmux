package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestBarsReachTheEdge(t *testing.T) {
	testkit.TestData(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	waiting := func(name string) *session.Session {
		return &session.Session{Agent: "claude", ID: "id-" + name, Name: name, Status: session.NeedsYou, Cwd: `C:\src\` + name, Since: now.Add(-7 * time.Minute)}
	}
	m := &Model{Cfg: &config.Config{}, Now: func() time.Time { return now }, Width: 100, Height: 10}
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{waiting("first"), waiting("second")}})
	for _, w := range []int{80, MaxWidth, 250} {
		m.Width = w
		for _, selected := range []int{0, 1, 2} { // the group, then its rows
			m.selectIndex(selected)
			lines := strings.Split(m.Render(), "\n")
			for i, line := range lines[:3] {
				want := min(w, MaxWidth)
				if i == 0 || i == selected {
					want = w
				}
				if got := ansi.StringWidth(line); got != want {
					t.Errorf("window %d, line %d with %d selected: %d wide, want %d", w, i, selected, got, want)
				}
				if at := strings.Index(ansi.Strip(line), "7m"); i > 0 && at != strings.Index(ansi.Strip(lines[3-i]), "7m") {
					t.Errorf("window %d: the time is not in one column", w)
				}
			}
		}
	}
}
