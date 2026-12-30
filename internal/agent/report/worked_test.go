package report_test

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/session"
)

func TestWorkedSurvivesReports(t *testing.T) {
	t.Setenv("TASKMUX_DATA", t.TempDir())
	last := func() *session.Session {
		t.Helper()
		all := report.CollectReported()
		if len(all) != 1 {
			t.Fatalf("sessions = %v", all)
		}
		return all[0]
	}
	say := func(id, state string) {
		t.Helper()
		in := `{"agent":"pi","session_id":"` + id + `","pid":` + strconv.Itoa(os.Getpid()) + `,"state":"` + state + `"}`
		if err := report.Report(strings.NewReader(in), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	say("a", "idle")
	if last().Worked {
		t.Error("only started")
	}
	say("a", "working")
	say("a", "idle")
	if !last().Worked {
		t.Error("it has worked")
	}
	say("b", "idle")
	if last().Worked {
		t.Error("a new session has not")
	}
}
