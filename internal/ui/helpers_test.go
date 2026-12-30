package ui_test

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"taskmux/internal/agent/discover"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func newModel(t *testing.T, ss ...*session.Session) *ui.Model {
	m := &ui.Model{Cfg: testkit.TestConfig(t), Now: func() time.Time { return testkit.T0 }, Width: 100, Height: 10}
	m.ApplySnapshot(discover.Snapshot{Sessions: ss})
	return m
}

func press(m *ui.Model, keys ...string) (last tea.Cmd) {
	special := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "down": tea.KeyDown, "up": tea.KeyUp, "tab": tea.KeyTab, "backspace": tea.KeyBackspace, "end": tea.KeyEnd}
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		if c, ok := special[k]; ok {
			msg = tea.KeyPressMsg{Code: c}
		} else if k == "space" {
			msg = tea.KeyPressMsg{Text: " ", Code: ' '}
		}
		_, last = m.Update(msg)
	}
	return last
}
