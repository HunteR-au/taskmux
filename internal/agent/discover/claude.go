package discover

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

	"taskmux/internal/agent/report"
	"taskmux/internal/platform"
	"taskmux/internal/session"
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

// ClaudeFile holds the extra fields in ~/.claude/sessions/<pid>.json. The
// format is not documented, so everything read from it is optional.
type ClaudeFile struct {
	SessionID       string `json:"sessionId"`
	Entrypoint      string `json:"entrypoint"`
	Tmux            string `json:"tmux"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	StartedAt       int64  `json:"startedAt"`
	PromptedAt      int64  `json:"promptedAt"` // missing until the first prompt, and in older versions
}

var errNoClaude = errors.New("claude: not found on PATH")

func collectClaude(ctx context.Context) ([]*session.Session, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return nil, errNoClaude
	}
	a, err := AskClaude(ctx, bin)
	if err != nil {
		return nil, err
	}
	return a.Sessions()
}

// ClaudeAnswer is what Claude Code says about its sessions, in a form that can
// be sent from a distro of WSL to taskmux.exe.
type ClaudeAnswer struct {
	Agents json.RawMessage       `json:"agents"`           // of `claude agents --json`
	Files  map[string]ClaudeFile `json:"files,omitempty"`  // its session files, by session
	Models map[string]string     `json:"models,omitempty"` // by session
}

// AskClaude runs Claude Code and reads its files.
func AskClaude(ctx context.Context, bin string) (ClaudeAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := platform.QuietCommand(ctx, bin, "agents", "--json").Output()
	if err != nil {
		return ClaudeAnswer{}, fmt.Errorf("claude agents --json: %s", platform.CommandError(err))
	}
	a := ClaudeAnswer{Agents: out, Files: readClaudeFiles(), Models: map[string]string{}}
	sessions, err := ParseClaude(out, a.Files)
	dir := ClaudeDir()
	for _, s := range sessions {
		if m := ClaudeModel(dir, s.ID); m != "" {
			a.Models[s.ID] = m
		}
	}
	return a, err
}

// Sessions are the sessions in an answer.
func (a ClaudeAnswer) Sessions() ([]*session.Session, error) {
	sessions, err := ParseClaude(a.Agents, a.Files)
	for _, s := range sessions {
		s.Model = platform.Clean(a.Models[s.ID])
	}
	return sessions, err
}

// ClaudeModel is the model that last answered in a session, from its
// transcript. The format is not documented, so it can come up empty.
func ClaudeModel(dir, id string) string {
	if dir == "" || !report.CodexSessionID.MatchString(id) {
		return ""
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	model := ""
	for _, p := range paths {
		for _, line := range report.TailLines(p) {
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
				model = platform.Clean(e.Message.Model)
			}
		}
	}
	return model
}

// ClaudeDir is where Claude Code keeps its files.
func ClaudeDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func ParseClaude(out []byte, files map[string]ClaudeFile) ([]*session.Session, error) {
	var entries []claudeEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("claude agents --json: unexpected output: %w", err)
	}
	var sessions []*session.Session
	for _, e := range entries {
		id := e.SessionID
		if id == "" {
			id = e.ID
		}
		if id == "" {
			id = fmt.Sprintf("pid-%d", e.PID)
		}
		s := &session.Session{
			Agent:  "claude",
			ID:     platform.Clean(id),
			PID:    e.PID,
			Status: claudeStatus(e),
			Name:   platform.Clean(e.Name),
			Cwd:    platform.Clean(e.Cwd),
		}
		if s.Status == session.NeedsYou {
			s.Reason = platform.Clean(e.WaitingFor)
		}
		if e.Kind == "background" {
			s.Host = "background"
		}
		if f, ok := files[e.SessionID]; ok && e.SessionID != "" {
			s.PaneRef = f.Tmux
			if f.StatusUpdatedAt > 0 {
				s.Since = time.UnixMilli(f.StatusUpdatedAt)
				// Without a prompt, the last change is within a second of the start.
				s.Worked = f.PromptedAt > 0 || f.StartedAt > 0 && f.StatusUpdatedAt-f.StartedAt > 5000
			}
			if f.Entrypoint == "claude-desktop" {
				s.Host = "desktop"
			}
		}
		sessions = append(sessions, s)
	}
	return sessions, nil
}

func claudeStatus(e claudeEntry) session.Status {
	// A background session can be blocked while its process looks idle.
	if e.State == "blocked" {
		return session.NeedsYou
	}
	switch e.Status {
	case "waiting":
		return session.NeedsYou
	case "busy":
		return session.Working
	case "idle":
		if e.State == "working" {
			return session.Working // between steps of its own work
		}
		return session.Idle
	}
	switch e.State {
	case "working":
		return session.Working
	case "done", "failed", "stopped":
		return session.Idle
	}
	return session.Unknown
}

func readClaudeFiles() map[string]ClaudeFile {
	dir := ClaudeDir()
	if dir == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	files := map[string]ClaudeFile{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var f ClaudeFile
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
