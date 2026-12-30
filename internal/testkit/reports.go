package testkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/session"
)

// T0 is the time that the tests take for now.
var T0 = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// Sess is a Claude Code session that has had its status for a while.
func Sess(name string, st session.Status, ago time.Duration) *session.Session {
	return &session.Session{Agent: "claude", ID: "id-" + name, Name: name, Status: st, Cwd: `C:\src\` + name, Since: T0.Add(-ago)}
}

// TestConfig loads the settings from an empty folder.
func TestConfig(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("TASKMUX_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// RowNames lists the names in the order of the rows.
func RowNames(l config.Listing) string {
	var out []string
	for _, s := range l.Rows() {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

// SendHook passes one hook call to SaveHook, as if this test were the agent.
func SendHook(t *testing.T, agent, event, input string, at int64) {
	t.Helper()
	if err := report.SaveHook(agent, event, strings.NewReader(input), uint32(os.Getpid()), at, T0.Add(time.Duration(at)*time.Second)); err != nil {
		t.Fatalf("%s %s: %v", agent, event, err)
	}
}

// OnlyRow is the one session that reports, in a few words.
func OnlyRow() string {
	got := report.CollectReported()
	if len(got) == 0 {
		return "none"
	}
	return strings.TrimSpace(got[0].ID + " " + got[0].Status.String() + " " + got[0].Reason)
}
