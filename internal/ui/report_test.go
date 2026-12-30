package ui_test

import (
	"testing"
	"time"

	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func TestReportedRowsJoinTheList(t *testing.T) {
	testkit.TestData(t)
	m := newModel(t, testkit.Sess("c", session.Idle, time.Minute))
	a := &session.Session{Agent: "opencode", ID: "x", PID: 1, Name: "oc1", Status: session.Working}
	b := &session.Session{Agent: "opencode", ID: "x", PID: 2, Name: "oc2", Status: session.Working}
	m.Update(ui.ReportedMsg{a, b})
	if testkit.RowNames(m.Listing) != "c oc1 oc2" {
		t.Fatalf("list = %q", testkit.RowNames(m.Listing))
	}
	press(m, "end")
	if m.Current() != b {
		t.Error("two windows on one session must be separate rows")
	}
	m.Update(ui.ReportedMsg{})
	if testkit.RowNames(m.Listing) != "c" {
		t.Errorf("list = %q", testkit.RowNames(m.Listing))
	}
}
