package discover_test

import (
	"os"
	"slices"
	"testing"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestDetect(t *testing.T) {
	a, b, c := &psmux.Pane{ID: "a", Path: `C:\src\app`}, &psmux.Pane{ID: "b"}, &psmux.Pane{ID: "c"}
	args := map[uint32][]string{11: {"node", `C:\n\node_modules\@github\copilot\npm-loader.js`}, 9: {"node", "web.js"}}
	found := discover.Detect([]discover.Running{
		{PID: 12, Name: "copilot", Started: 12e6, Pane: a}, {PID: 13, Name: "claude", Started: 13e6, Pane: a}, {PID: 11, Name: "node", Started: 11e6, Pane: a}, {PID: 9, Name: "node", Started: 9e6, Pane: a}, // an agent, what it started, and a server
		{PID: 20, Name: "goose", Started: 20e6, Pane: b},
		{PID: 30, Name: "node", Started: 30e6, Pane: c},
	}, func(pid uint32) []string { return args[pid] })
	var got []string
	for _, s := range found {
		got = append(got, s.Agent+"@"+s.Pane.ID+" "+s.ID)
	}
	if want := []string{"copilot@a pid-11-b", "goose@b pid-20-14"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if s := found[0]; s.Status != session.Unknown || s.Cwd != `C:\src\app` || s.Label() != "pid-11" || s.StatusText() != "status unknown" {
		t.Errorf("row = %+v", s)
	}
}

func TestUncovered(t *testing.T) {
	p := &psmux.Pane{ID: "a"}
	table := map[uint32]platform.Process{10: {Parent: 1, Name: "node.exe"}, 11: {Parent: 10, Name: "codex.exe"}, 12: {Parent: 11, Name: "claude.exe"}}
	row := func(agent string, pid uint32) *session.Session {
		return &session.Session{Agent: agent, PID: pid, Pane: p, Found: true}
	}
	for name, c := range map[string]struct {
		found, other *session.Session
		left         int
	}{
		"nothing else known":      {row("codex", 11), &session.Session{Agent: "codex", PID: 99}, 1},
		"another pane":            {row("codex", 11), &session.Session{Agent: "codex", PID: 99, Pane: &psmux.Pane{PID: 5}}, 1},
		"other agent on screen":   {row("pi", 10), &session.Session{Agent: "codex", PID: 99, Pane: &psmux.Pane{ID: "a"}}, 0},
		"background, same pane":   {row("pi", 10), &session.Session{Agent: "claude", PID: 99, Pane: p, Host: "background"}, 1},
		"reports itself":          {row("codex", 11), &session.Session{Agent: "codex", PID: 11}, 0},
		"reports, via a script":   {row("codex", 10), &session.Session{Agent: "codex", PID: 11}, 0},
		"its helper is known":     {row("codex", 11), &session.Session{Agent: "claude", PID: 12}, 1},
		"window on shared server": {row("codex", 11), &session.Session{Agent: "codex", PID: 99, Shared: true, Pane: p}, 0},
		"has ended":               {row("codex", 77), &session.Session{Agent: "codex", PID: 99}, 0},
	} {
		if got := discover.Uncovered([]*session.Session{c.found}, []*session.Session{c.other}, table); len(got) != c.left {
			t.Errorf("%s: %d rows, want %d", name, len(got), c.left)
		}
	}
}

func TestExplain(t *testing.T) {
	testkit.TestData(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	cx, goose := &session.Session{Agent: "codex", Status: session.Unknown}, &session.Session{Agent: "goose", Status: session.Unknown}
	discover.Explain([]*session.Session{cx, goose})
	if cx.StatusText() != "not connected" || goose.StatusText() != "status unknown" || connect.SetupHint(goose) != "" || connect.SetupHint(goose, cx) == "" {
		t.Errorf("%q %q", cx.StatusText(), goose.StatusText())
	}
	f, _ := connect.CodexFile(`C:\a\taskmux.exe`)
	b, _, err := f.Add(nil)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(os.Getenv("CODEX_HOME")+`\hooks.json`, b, 0o600)
	if discover.Explain([]*session.Session{cx}); cx.StatusText() != "no report yet" || connect.SetupHint(cx) != "" {
		t.Errorf("connected: %q", cx.StatusText())
	}
}
