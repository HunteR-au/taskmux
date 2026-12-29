package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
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
		if got := agentOf(args[0], func() []string { return args }); got != want {
			t.Errorf("%s = %q, want %q", line, got, want)
		}
	}
	if agentOf("codex.exe", func() []string { return nil }) != "codex" {
		t.Error("unreadable arguments should not hide a native program")
	}
}

func TestDetect(t *testing.T) {
	a, b, c := &Pane{ID: "a", Path: `C:\src\app`}, &Pane{ID: "b"}, &Pane{ID: "c"}
	args := map[uint32][]string{11: {"node", `C:\n\node_modules\@github\copilot\npm-loader.js`}, 9: {"node", "web.js"}}
	found := detect([]running{
		{12, "copilot", 12e6, a}, {13, "claude", 13e6, a}, {11, "node", 11e6, a}, {9, "node", 9e6, a}, // an agent, what it started, and a server
		{20, "goose", 20e6, b},
		{30, "node", 30e6, c},
	}, func(pid uint32) []string { return args[pid] })
	var got []string
	for _, s := range found {
		got = append(got, s.Agent+"@"+s.Pane.ID+" "+s.ID)
	}
	if want := []string{"copilot@a pid-11-b", "goose@b pid-20-14"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if s := found[0]; s.Status != Unknown || s.Cwd != `C:\src\app` || s.Label() != "pid-11" || s.StatusText() != "status unknown" {
		t.Errorf("row = %+v", s)
	}
}

func TestConsoleHost(t *testing.T) {
	// A child in our console has the same host; one without a window does not.
	run := func(quiet bool) uint32 {
		cmd := exec.Command("ping", "-n", "3", "127.0.0.1")
		if quiet {
			cmd = quietCommand(t.Context(), "ping", "-n", "3", "127.0.0.1")
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Wait()
		defer cmd.Process.Kill()
		time.Sleep(200 * time.Millisecond)
		return consoleHost(uint32(cmd.Process.Pid))
	}
	own := consoleHost(uint32(os.Getpid()))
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
	p := &Pane{ID: "a"}
	table := map[uint32]process{10: {1, "node.exe"}, 11: {10, "codex.exe"}, 12: {11, "claude.exe"}}
	row := func(agent string, pid uint32) *Session { return &Session{Agent: agent, PID: pid, Pane: p, found: true} }
	for name, c := range map[string]struct {
		found, other *Session
		left         int
	}{
		"nothing else known":      {row("codex", 11), &Session{Agent: "codex", PID: 99}, 1},
		"another pane":            {row("codex", 11), &Session{Agent: "codex", PID: 99, Pane: &Pane{PID: 5}}, 1},
		"other agent on screen":   {row("pi", 10), &Session{Agent: "codex", PID: 99, Pane: &Pane{ID: "a"}}, 0},
		"background, same pane":   {row("pi", 10), &Session{Agent: "claude", PID: 99, Pane: p, Host: "background"}, 1},
		"reports itself":          {row("codex", 11), &Session{Agent: "codex", PID: 11}, 0},
		"reports, via a script":   {row("codex", 10), &Session{Agent: "codex", PID: 11}, 0},
		"its helper is known":     {row("codex", 11), &Session{Agent: "claude", PID: 12}, 1},
		"window on shared server": {row("codex", 11), &Session{Agent: "codex", PID: 99, shared: true, Pane: p}, 0},
		"has ended":               {row("codex", 77), &Session{Agent: "codex", PID: 99}, 0},
	} {
		if got := uncovered([]*Session{c.found}, []*Session{c.other}, table); len(got) != c.left {
			t.Errorf("%s: %d rows, want %d", name, len(got), c.left)
		}
	}
}

func TestFoundRowsGiveWay(t *testing.T) {
	self := uint32(os.Getpid())
	f := &Session{Agent: "codex", ID: "pid-1-1", PID: self, Status: Unknown, found: true, Reason: notConnected, Pane: &Pane{PID: 1}}
	m := newModel(t)
	m.applySnapshot(Snapshot{found: []*Session{f}, Sessions: []*Session{f}})
	if got := m.current(); got != f || !strings.Contains(m.render(), "taskmux setup codex") {
		t.Fatalf("the row should show how to connect:\n%s", m.render())
	}
	m.Update(reportedMsg{{Agent: "codex", ID: "real", PID: self, Status: Working}})
	if rows := m.listing.Rows(); len(rows) != 1 || rows[0].ID != "real" {
		t.Errorf("a report should replace the row at once: %d rows", len(rows))
	}
	m.Update(reportedMsg{})
	if rows := m.listing.Rows(); len(rows) != 1 || rows[0] != f {
		t.Error("without a report the process is still there")
	}
	// Claude Code failing must neither lose nor double its rows.
	old := &Session{Agent: "claude", ID: "c", PID: self, Status: Idle}
	cf := &Session{Agent: "claude", ID: "pid-2-1", PID: self, Status: Unknown, found: true, Pane: &Pane{PID: 1}}
	m = newModel(t, old)
	m.applySnapshot(Snapshot{ClaudeFailed: true, found: []*Session{cf}, Sessions: []*Session{cf}})
	if rows := m.listing.Rows(); len(rows) != 1 || rows[0] != old {
		t.Errorf("got %d rows", len(rows))
	}
}

func TestExplain(t *testing.T) {
	testData(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	cx, goose := &Session{Agent: "codex", Status: Unknown}, &Session{Agent: "goose", Status: Unknown}
	explain([]*Session{cx, goose})
	if cx.StatusText() != "not connected" || goose.StatusText() != "status unknown" || setupHint(goose) != "" || setupHint(goose, cx) == "" {
		t.Errorf("%q %q", cx.StatusText(), goose.StatusText())
	}
	f, _ := codexFile(`C:\a\taskmux.exe`)
	b, _, err := f.add(nil)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(os.Getenv("CODEX_HOME")+`\hooks.json`, b, 0o600)
	if explain([]*Session{cx}); cx.StatusText() != "no report yet" || setupHint(cx) != "" {
		t.Errorf("connected: %q", cx.StatusText())
	}
}
