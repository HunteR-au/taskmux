package report_test

import (
	"testing"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/testkit"
)

func TestLastReportOutlivesTheSession(t *testing.T) {
	testkit.TestData(t)
	if !report.LastReport("gemini").IsZero() {
		t.Fatal("nothing has reported yet")
	}
	testkit.SendHook(t, "gemini", "SessionStart", `{"session_id":"a"}`, 1)
	testkit.SendHook(t, "gemini", "SessionEnd", `{"session_id":"a"}`, 2)
	if testkit.OnlyRow() != "none" || time.Since(report.LastReport("gemini")) > time.Minute {
		t.Errorf("row %q, last %v", testkit.OnlyRow(), report.LastReport("gemini"))
	}
}
