package connect_test

import (
	"os"
	"testing"

	"taskmux/internal/agent/report"
)

// The plugin runs `<exe> report`; in tests that is this test program.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == "report" {
		_ = report.RunReport(os.Args[2:], os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
