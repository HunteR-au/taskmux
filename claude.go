package main

import (
	"bytes"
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
	StartedAt       int64  `json:"startedAt"`
	PromptedAt      int64  `json:"promptedAt"` // missing until the first prompt, and in older versions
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
	sessions, err := parseClaude(out, readClaudeFiles())
	dir := claudeDir()
	for _, s := range sessions {
		s.Model = claudeModel(dir, s.ID)
	}
	return sessions, err
}

// claudeModel is the model that last answered in a session, from its
// transcript. The format is not documented, so it can come up empty.
func claudeModel(dir, id string) string {
	if dir == "" || !codexSessionID.MatchString(id) {
		return ""
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	model := ""
	for _, p := range paths {
		for _, line := range tailLines(p) {
			if !bytes.Contains(line, []byte(`"model"`)) {
				continue
			}
			var e struct {
				Type      string `json:"type"`
				Sidechain bool   `json:"isSidechain"` // a subagent's
				Message   struct {
					Model string `json:"model"`
				} `json:"message"`
			}
			// Claude Code writes its own notices as "<synthetic>".
			if json.Unmarshal(line, &e) == nil && e.Type == "assistant" && !e.Sidechain && !strings.HasPrefix(e.Message.Model, "<") && e.Message.Model != "" {
				model = clean(e.Message.Model)
			}
		}
	}
	return model
}

// claudeDir is where Claude Code keeps its files.
func claudeDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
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
				// Without a prompt, the last change is within a second of the start.
				s.worked = f.PromptedAt > 0 || f.StartedAt > 0 && f.StatusUpdatedAt-f.StartedAt > 5000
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
	dir := claudeDir()
	if dir == "" {
		return nil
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
