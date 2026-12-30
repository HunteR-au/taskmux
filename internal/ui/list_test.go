package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/agent/discover"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func TestRowsFitEveryWidth(t *testing.T) {
	s := testkit.Sess("a fairly long session name 漢字漢字 with wide text", session.NeedsYou, 7*time.Minute)
	s.Reason = "permission prompt"
	s.Pane = &psmux.Pane{Session: "a-long-session-name", Window: 10, Index: 2}
	for w := 24; w <= ui.MaxWidth; w++ {
		row := ui.RenderRow(s, 12, w, w%2 == 0, testkit.T0, ui.Extras{Branch: w%3 > 0, Changes: w%3 > 1})
		if got := ansi.StringWidth(row); got != w {
			t.Fatalf("width %d: row is %d wide: %q", w, got, ansi.Strip(row))
		}
		plain := ansi.Strip(row)
		if !strings.Contains(plain, "●") || !strings.Contains(plain, "7m") || !strings.Contains(plain, "a f") {
			t.Fatalf("width %d lost the symbol, name or time: %q", w, plain)
		}
	}
	if !strings.Contains(ansi.Strip(ui.RenderRow(s, 1, ui.MaxWidth, false, testkit.T0, ui.Extras{Branch: true, Changes: true})), "permission prompt") {
		t.Error("a wide row should show the reason")
	}
}

func TestSelectionFollowsTheSession(t *testing.T) {
	a, b, c := testkit.Sess("a", session.Idle, 3*time.Minute), testkit.Sess("b", session.Idle, 2*time.Minute), testkit.Sess("c", session.Idle, time.Minute)
	m := newModel(t, a, b, c)
	press(m, "down")
	if m.Current() != b {
		t.Fatalf("selected %v", m.Selected)
	}
	c2 := testkit.Sess("c", session.NeedsYou, 0)
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{c2, a, b}})
	if m.Current() != b {
		t.Errorf("a refresh moved the selection to %s", m.Selected)
	}
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{c2, a}})
	if m.Current() == nil {
		t.Error("something should stay selected when the session ends")
	}
	m.ApplySnapshot(discover.Snapshot{})
	if m.Current() != nil || !strings.Contains(m.Render(), "No agents to show") {
		t.Error("empty list")
	}
	press(m, "down", "tab", "enter", "x", "space", "n", "end", "3")
}

func TestFailedRefreshKeepsTheList(t *testing.T) {
	m := newModel(t, testkit.Sess("a", session.Idle, time.Minute))
	m.ApplySnapshot(discover.Snapshot{ClaudeFailed: true, Warnings: []string{"claude broke"}})
	if m.Current() == nil || !strings.Contains(ansi.Strip(m.Render()), "claude broke") {
		t.Error("a failed refresh must keep the list and show the error")
	}
}

func TestFoldHideUndoAndFilterKeys(t *testing.T) {
	a, b, c := testkit.Sess("alpha", session.NeedsYou, time.Minute), testkit.Sess("beta", session.Idle, 2*time.Minute), testkit.Sess("gamma", session.Idle, time.Minute)
	m := newModel(t, a, b, c)
	press(m, "tab")
	if m.Current() != b {
		t.Fatalf("tab selected %s", m.Selected)
	}
	press(m, "space")
	if m.Selected != "g/idle" || strings.Contains(m.Render(), "beta") {
		t.Errorf("fold: selected %s", m.Selected)
	}
	press(m, "enter")
	if !strings.Contains(m.Render(), "beta") || m.Current() != b {
		t.Errorf("unfold: selected %s", m.Selected)
	}
	press(m, "x", "s")
	if strings.Contains(m.Render(), "beta  ") || m.Listing.Hidden != 1 {
		t.Error("hide did not hide")
	}
	press(m, "u")
	if m.Listing.Hidden != 0 {
		t.Error("undo did not bring it back")
	}
	press(m, "x", "esc")
	if m.Listing.Hidden != 0 || m.Mode != ui.ModeList {
		t.Error("cancelling the hide menu must do nothing")
	}
	press(m, "/", "g", "a", "m", "q")
	if len(m.Listing.Rows()) != 0 || m.Mode != ui.ModeFilter {
		t.Error("letters should go to the filter")
	}
	press(m, "backspace", "enter")
	if testkit.RowNames(m.Listing) != "gamma" {
		t.Errorf("filtered = %q", testkit.RowNames(m.Listing))
	}
	press(m, "esc", "a", "?", "q")
	if len(m.Listing.Rows()) != 3 {
		t.Error("esc should clear the filter")
	}
}

func TestScrollKeepsSelectionVisible(t *testing.T) {
	var ss []*session.Session
	for i := range 40 {
		ss = append(ss, testkit.Sess(fmt.Sprintf("s%02d", i), session.Idle, time.Duration(60-i)*time.Minute))
	}
	m := newModel(t, ss...)
	for i := range 39 {
		press(m, "down")
		if !strings.Contains(m.Render(), fmt.Sprintf("s%02d", i+1)) {
			t.Fatalf("row %d scrolled out of view", i+1)
		}
		if got := strings.Count(m.Render(), "\n") + 1; got != m.Height {
			t.Fatalf("drew %d lines in a %d line window", got, m.Height)
		}
	}
	for _, size := range [][2]int{{20, 1}, {30, 2}, {1, 1}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if got := strings.Count(m.Render(), "\n") + 1; got != max(1, size[1]) {
			t.Errorf("%v: drew %d lines", size, got)
		}
	}
}

func TestGoOutsidePsmuxExplains(t *testing.T) {
	s := testkit.Sess("app", session.Idle, time.Minute)
	s.Host = "desktop"
	m := newModel(t, s)
	m.Update(press(m, "enter")())
	if !m.IsError || !strings.Contains(m.Message, "desktop session") {
		t.Errorf("message = %q", m.Message)
	}
}
