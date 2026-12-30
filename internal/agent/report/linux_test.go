package report

import (
	"errors"
	"strings"
	"testing"

	"taskmux/internal/agent/names"
)

// On Linux the agents are found in /proc, where they look different.
func TestAgentsOnLinux(t *testing.T) {
	links := map[string]string{
		"/home/me/.nvm/versions/node/v22.1.0/bin/gemini": "/home/me/.nvm/versions/node/v22.1.0/lib/node_modules/@google/gemini-cli/dist/index.js",
		"/usr/local/bin/copilot":                         "/usr/local/lib/node_modules/@github/copilot/index.js",
	}
	follow := func(p string) (string, error) {
		if real := links[p]; real != "" {
			return real, nil
		}
		return "", errors.New("not there")
	}
	for line, want := range map[string]string{
		// A script of npm is a link in a bin folder.
		"node|/home/me/.nvm/versions/node/v22.1.0/bin/gemini":     "gemini",
		"node|--no-warnings|/usr/local/bin/copilot|-p|hello":      "copilot",
		"node|/usr/lib/node_modules/@google/gemini-cli/dist/x.js": "gemini",
		"gemini":                                "gemini", // one that named itself
		"codex|--model|gpt-5":                   "codex",
		"cursor-agent":                          "cursor",
		"node|/home/me/server.js":               "",
		"node|server.js|/usr/local/bin/copilot": "",
		"bash|/usr/local/bin/copilot":           "",
		"codex|app-server":                      "",
	} {
		args := strings.Split(line, "|")
		if got := names.Of(args[0], func() []string { return realScripts(args, follow) }); got != want {
			t.Errorf("%s = %q, want %q", line, got, want)
		}
	}
	args := []string{"/usr/local/bin/copilot", "/usr/local/bin/copilot"}
	if got := realScripts(args, follow); got[0] != args[0] || got[1] != links[args[1]] || args[1] != "/usr/local/bin/copilot" {
		t.Errorf("only the arguments are followed, in a copy: %v", got)
	}
	if codexProgram("linux") != "codex" || codexProgram("windows") != CodexExe {
		t.Error("the name of Codex's process")
	}
}

func TestSinceBoot(t *testing.T) {
	stat := "cpu  1 2 3\nintr 5\nctxt 6\nbtime 1798617000\nprocesses 7\n"
	for ticks, want := range map[int64]int64{0: 1798617000e9, 150: 1798617001.5e9, 192635: 1798618926.35e9} {
		if got, ok := sinceBoot(ticks, stat); !ok || got != want {
			t.Errorf("%d ticks: %d (%v), want %d", ticks, got, ok, want)
		}
	}
	for _, bad := range []string{"", "cpu 1 2 3\n", "btime x\n", "btime 0\n"} {
		if _, ok := sinceBoot(100, bad); ok {
			t.Errorf("%q: want no time", bad)
		}
	}
}

func TestLocalFileOnLinux(t *testing.T) {
	for path, want := range map[string]string{
		"/root/.codex/sessions/a.jsonl":   "/root/.codex/sessions/a.jsonl",
		"/home/me/.codex/x/../sessions/a": "/home/me/.codex/sessions/a",
		"a.jsonl":                         "",
		"":                                "",
		"//host/share/a":                  "/host/share/a", // Linux has no other computers in a path
		`C:\Users\me\a.jsonl`:             "",
		"/" + strings.Repeat("x", 2000):   "",
	} {
		if got := localFileOn("linux", path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}
