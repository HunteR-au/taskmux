package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/git"
	"taskmux/internal/session"
)

// ForkArgs starts a copy of a conversation in the current folder. The
// original stays as it is.
var ForkArgs = map[string]func(id string) []string{
	"claude": func(id string) []string { return []string{"--resume", id, "--fork-session"} },
	"codex":  func(id string) []string { return []string{"fork", "-C", ".", id} }, // without -C it asks which folder
	"pi":     func(id string) []string { return []string{"--fork", id} },
}

// pickFork finds out how to copy the conversation of the agent in the window
// that is copied.
func (w *NewWork) pickFork(agent string) ([]string, error) {
	if w.Window == nil {
		return nil, errors.New("--fork needs an agent that is open in the main checkout, in psmux")
	}
	s := w.Window.Agent
	args := ForkArgs[s.Agent]
	switch {
	case agent != "" && agent != s.Agent:
		return nil, fmt.Errorf("--fork copies the conversation of %s (%s), so it cannot start %s", s.Label(), s.Agent, agent)
	case args == nil:
		return nil, fmt.Errorf("taskmux cannot fork a conversation of %s, only of claude, codex and pi; leave out --fork", s.Agent)
	case s.Found || strings.HasPrefix(s.ID, "pid-") || !report.CodexSessionID.MatchString(s.ID):
		if s.Agent == "claude" {
			return nil, errors.New("claude does not say which conversation is open; leave out --fork")
		}
		return nil, fmt.Errorf("taskmux does not know which conversation is open in %s; run taskmux setup %s and start it again, or leave out --fork", s.Agent, s.Agent)
	case !hasConversation(s):
		return nil, fmt.Errorf("%s has no conversation to fork yet; leave out --fork", s.Label())
	}
	return args(s.ID), nil
}

// hasConversation is false when the agent would find nothing to copy. All
// three write a conversation down only once it has begun.
func hasConversation(s *session.Session) bool {
	var patterns []string
	switch s.Agent {
	// A folder with a [ in its name must not be read as a pattern.
	case "claude":
		patterns = []string{filepath.Join(git.GlobEscape(discover.ClaudeDir()), "projects", "*", s.ID+".jsonl")}
	case "codex":
		if dir, err := report.CodexDir(); err == nil {
			patterns = []string{filepath.Join(git.GlobEscape(dir), "sessions", "*", "*", "*", "rollout-*"+s.ID+".jsonl")}
		}
	case "pi":
		if dir, err := connect.PiDir(); err == nil {
			patterns = []string{filepath.Join(git.GlobEscape(dir), "sessions", "*", "*_"+s.ID+".jsonl")}
		}
		if dir := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); dir != "" {
			patterns = append(patterns, filepath.Join(git.GlobEscape(dir), "*_"+s.ID+".jsonl"))
		}
	}
	for _, pattern := range patterns {
		paths, _ := filepath.Glob(pattern)
		for _, p := range paths {
			// Claude Code also writes notes before the first prompt.
			if s.Agent != "claude" || FileHas(p, `"type":"user"`) {
				return true
			}
		}
	}
	// The others can keep their files elsewhere, by a setting of their own.
	return s.Agent != "claude" && (s.Worked || s.Prompted > 0)
}

// FileHas looks for text in a file that can be large.
func FileHas(path, text string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var kept []byte // the end of the last part, for text across two
	buf := make([]byte, 1<<16)
	for {
		n, err := io.ReadFull(f, buf)
		part := append(kept, buf[:n]...)
		if bytes.Contains(part, []byte(text)) {
			return true
		}
		if err != nil {
			return false
		}
		kept = bytes.Clone(part[len(part)-len(text):])
	}
}

// forkTask tells the copy that it has moved: the conversation so far is about
// files in the main checkout.
func (w *NewWork) forkTask(task string) string {
	note := fmt.Sprintf("This conversation continues in a separate git worktree, %s, on branch %s. Where it mentions files in %s, use the same files in the worktree, and do not change the ones in %s.", w.Root, w.Branch, w.Main.Root, w.Main.Root)
	if w.Dirty > 0 && !w.Move {
		note += " Changes that were not committed there are not in the worktree."
	}
	return note + "\n\n" + task
}
