package session_test

import (
	"testing"

	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

func TestKeysOfSessionsInWSL(t *testing.T) {
	for _, c := range []struct {
		s           session.Session
		key, rowKey string
	}{
		{session.Session{Agent: "codex", ID: "abc", PID: 7}, "codex/abc", "codex/abc#7"},
		{session.Session{Agent: "codex", ID: "abc", PID: 7, WSL: "Ubuntu"}, "codex/wsl:Ubuntu/abc", "codex/wsl:Ubuntu/abc#7"},
		{session.Session{Agent: "codex", ID: "abc", PID: 7, WSL: "Ubuntu-24.04"}, "codex/wsl:Ubuntu-24.04/abc", "codex/wsl:Ubuntu-24.04/abc#7"},
		{session.Session{Agent: "codex", ID: "abc", PID: 8, WSL: "Ubuntu"}, "codex/wsl:Ubuntu/abc", "codex/wsl:Ubuntu/abc#8"},
		// A worktree is a folder of Windows, wherever it was last used from.
		{session.Session{Status: session.NoAgent, ID: `C:\src\api`, WSL: "Ubuntu"}, `worktree/C:\src\api`, `worktree/C:\src\api#0`},
	} {
		if got := c.s.Key(); got != c.key {
			t.Errorf("Key of %+v = %q, want %q", c.s, got, c.key)
		}
		if got := c.s.RowKey(); got != c.rowKey {
			t.Errorf("RowKey of %+v = %q, want %q", c.s, got, c.rowKey)
		}
	}
}

func TestKeysInWSLDoNotCollide(t *testing.T) {
	rows := []session.Session{
		{Agent: "claude", ID: "abc", PID: 7},
		{Agent: "claude", ID: "abc", PID: 7, WSL: "Ubuntu"},
		{Agent: "claude", ID: "abc", PID: 7, WSL: "Ubuntu-24.04"},
		{Agent: "claude", ID: "abc", PID: 7, WSL: "ubuntu-24.04"}, // WSL has no two that differ only so, and it would not matter
		{Agent: "claude", ID: "pid-7", PID: 7, WSL: "Ubuntu"},
	}
	keys := map[string]bool{}
	for i := range rows {
		keys[rows[i].Key()] = true
	}
	if len(keys) != len(rows) {
		t.Errorf("keys = %v", keys)
	}
}

func TestLocationInWSL(t *testing.T) {
	pane := &psmux.Pane{Session: "work", Window: 1, Index: 2}
	for name, c := range map[string]struct {
		s    session.Session
		want string
	}{
		"in a pane":              {session.Session{WSL: "Ubuntu", Pane: pane}, "work:1.2"},
		"in a pane, with a host": {session.Session{WSL: "Ubuntu", Pane: pane, Host: "background"}, "work:1.2"},
		"in the background":      {session.Session{WSL: "Ubuntu", Host: "background"}, "background"},
		"in no pane":             {session.Session{WSL: "Ubuntu-24.04"}, "wsl:Ubuntu-24.04"},
		"a name to be afraid of": {session.Session{WSL: "a\x1b[31mb\x07"}, "wsl:a[31mb"},
		"in Windows":             {session.Session{}, "-"},
	} {
		if got := c.s.Location(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
