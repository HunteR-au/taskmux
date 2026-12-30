package report_test

import (
	"os"
	"testing"

	"taskmux/internal/agent/report"
)

// TestHookAnswers starts this test program as taskmux. Without this it would run
// all the tests again, each run starting more, until memory runs out.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == "report" {
		_ = report.RunReport(os.Args[2:], os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
