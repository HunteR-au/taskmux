package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func TestAgentOf(t *testing.T) {
	for line, want := range map[string]string{
		// Native programs.
		`codex.exe`: "codex", `C:\x\Grok.EXE`: "grok", `kiro-cli.exe|chat`: "kiro", `agy.exe`: "antigravity",
		`copilot.exe|-p|hello`: "copilot", `goose.exe|session`: "goose", `aider.exe`: "aider",
		// npm and other node installs.
		`node.exe|C:\n/node_modules/@google/gemini-cli/bundle/gemini.js`:                                 "gemini",
		`node|--no-warnings|-r|C:\hook.js|C:\n\node_modules\@earendil-works\pi-coding-agent\dist\cli.js`: "pi",
		`node.exe|C:\Users\me\AppData\Local\cursor-agent\versions\2026.1\index.js`:                       "cursor",
		`bun.exe|run|C:\n\node_modules\@oh-my-pi\pi-coding-agent\dist\cli.js`:                            "omp",
		`node|C:\n\node_modules\.pnpm\x\node_modules\@qwen-code\qwen-code\cli-entry.js`:                  "qwen",
		// Python.
		`python.exe|C:\uv\tools\aider-chat\Scripts\aider.exe`: "aider", `python3.12.exe|-X|utf8|-m|kimi_cli`: "kimi", `python|C:\s\vibe-script.py`: "vibe",
		// Not agents.
		`node.exe|server.js|C:\n\node_modules\@google\gemini-cli\bundle\gemini.js`: "",
		`node.exe|C:\n\node_modules\@google\gemini-cli-core\x.js`:                  "",
		`node.exe`: "", `node.exe|-e|1`: "", `python.exe|-m|http.server`: "", `bash.exe`: "", `agent.exe`: "", `taskmux.exe`: "",
		// Agents that serve other programs.
		`codex.exe|-c|a=b|app-server|--listen|unix://`: "", `opencode.exe|serve`: "", `claude.exe|mcp|serve`: "",
		`opencode.exe|--print-logs|serve`: "", `claude.exe|fix the web page`: "claude",
	} {
		args := strings.Split(line, "|")
		if got := names.Of(args[0], func() []string { return args }); got != want {
			t.Errorf("%s = %q, want %q", line, got, want)
		}
	}
	if names.Of("codex.exe", func() []string { return nil }) != "codex" {
		t.Error("unreadable arguments should not hide a native program")
	}
}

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

func TestConsoleHost(t *testing.T) {
	// A child in our console has the same host; one without a window does not.
	run := func(quiet bool) uint32 {
		cmd := exec.Command("ping", "-n", "3", "127.0.0.1")
		if quiet {
			cmd = platform.QuietCommand(t.Context(), "ping", "-n", "3", "127.0.0.1")
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Wait()
		defer cmd.Process.Kill()
		time.Sleep(200 * time.Millisecond)
		return platform.ConsoleHost(uint32(cmd.Process.Pid))
	}
	own := platform.ConsoleHost(uint32(os.Getpid()))
	if own == 0 {
		t.Skip("no console here")
	}
	if got := run(false); got != own {
		t.Errorf("shared console: %d, want %d", got, own)
	}
	if got := run(true); got == own {
		t.Error("a program without a window is not in our pane")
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
