package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// claudeEntry is one element of `claude agents --json`.
type claudeEntry struct {
	PID        uint32 `json:"pid"`
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	Name       string `json:"name"`
	Cwd        string `json:"cwd"`
	Kind       string `json:"kind"`
	State      string `json:"state"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
}

// claudeFile holds the extra fields in ~/.claude/sessions/<pid>.json. The
// format is not documented, so everything read from it is optional.
type claudeFile struct {
	SessionID       string `json:"sessionId"`
	Entrypoint      string `json:"entrypoint"`
	Tmux            string `json:"tmux"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
}

var errNoClaude = errors.New("claude: not found on PATH")

func collectClaude(ctx context.Context) ([]*Session, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return nil, errNoClaude
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := quietCommand(ctx, bin, "agents", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("claude agents --json: %s", commandError(err))
	}
	return parseClaude(out, readClaudeFiles())
}

func parseClaude(out []byte, files map[string]claudeFile) ([]*Session, error) {
	var entries []claudeEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("claude agents --json: unexpected output: %w", err)
	}
	var sessions []*Session
	for _, e := range entries {
		id := e.SessionID
		if id == "" {
			id = e.ID
		}
		if id == "" {
			id = fmt.Sprintf("pid-%d", e.PID)
		}
		s := &Session{
			Agent:  "claude",
			ID:     clean(id),
			PID:    e.PID,
			Status: claudeStatus(e),
			Name:   clean(e.Name),
			Cwd:    clean(e.Cwd),
		}
		if s.Status == NeedsYou {
			s.Reason = clean(e.WaitingFor)
		}
		if e.Kind == "background" {
			s.Host = "background"
		}
		if f, ok := files[e.SessionID]; ok && e.SessionID != "" {
			s.paneRef = f.Tmux
			if f.StatusUpdatedAt > 0 {
				s.Since = time.UnixMilli(f.StatusUpdatedAt)
			}
			if f.Entrypoint == "claude-desktop" {
				s.Host = "desktop"
			}
		}
		sessions = append(sessions, s)
	}
	return sessions, nil
}

func claudeStatus(e claudeEntry) Status {
	// A background session can be blocked while its process looks idle.
	if e.State == "blocked" {
		return NeedsYou
	}
	switch e.Status {
	case "waiting":
		return NeedsYou
	case "busy":
		return Working
	case "idle":
		if e.State == "working" {
			return Working // between steps of its own work
		}
		return Idle
	}
	switch e.State {
	case "working":
		return Working
	case "done", "failed", "stopped":
		return Idle
	}
	return Unknown
}

func readClaudeFiles() map[string]claudeFile {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".claude")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	files := map[string]claudeFile{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var f claudeFile
		if json.Unmarshal(b, &f) != nil || f.SessionID == "" {
			continue
		}
		// A crash can leave an old file for the same session behind.
		if old, ok := files[f.SessionID]; !ok || f.StatusUpdatedAt > old.StatusUpdatedAt {
			files[f.SessionID] = f
		}
	}
	return files
}

// commandError prefers what the command printed over "exit status 1".
func commandError(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if msg := clean(string(ee.Stderr)); msg != "" {
			return msg
		}
	}
	return strings.TrimSpace(err.Error())
}
