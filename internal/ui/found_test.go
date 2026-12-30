package ui_test

import (
	"os"
	"strings"
	"testing"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/ui"
)

func TestFoundRowsGiveWay(t *testing.T) {
	self := uint32(os.Getpid())
	f := &session.Session{Agent: "codex", ID: "pid-1-1", PID: self, Status: session.Unknown, Found: true, Reason: names.NotConnected, Pane: &psmux.Pane{PID: 1}}
	m := newModel(t)
	m.ApplySnapshot(discover.Snapshot{Found: []*session.Session{f}, Sessions: []*session.Session{f}})
	if got := m.Current(); got != f || !strings.Contains(m.Render(), "taskmux setup codex") {
		t.Fatalf("the row should show how to connect:\n%s", m.Render())
	}
	m.Update(ui.ReportedMsg{{Agent: "codex", ID: "real", PID: self, Status: session.Working}})
	if rows := m.Listing.Rows(); len(rows) != 1 || rows[0].ID != "real" {
		t.Errorf("a report should replace the row at once: %d rows", len(rows))
	}
	m.Update(ui.ReportedMsg{})
	if rows := m.Listing.Rows(); len(rows) != 1 || rows[0] != f {
		t.Error("without a report the process is still there")
	}
	// Claude Code failing must neither lose nor double its rows.
	old := &session.Session{Agent: "claude", ID: "c", PID: self, Status: session.Idle}
	cf := &session.Session{Agent: "claude", ID: "pid-2-1", PID: self, Status: session.Unknown, Found: true, Pane: &psmux.Pane{PID: 1}}
	m = newModel(t, old)
	m.ApplySnapshot(discover.Snapshot{ClaudeFailed: true, Found: []*session.Session{cf}, Sessions: []*session.Session{cf}})
	if rows := m.Listing.Rows(); len(rows) != 1 || rows[0] != old {
		t.Errorf("got %d rows", len(rows))
	}
}
