package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
)

// Gemini CLI, Copilot CLI, Cursor CLI and Antigravity CLI run
// `taskmux report <agent> <event>` as a hook. Such a process has one session
// open at a time, so there is one record for each process.

// hookInput has the fields that we use of all of them. Prompts, commands and
// output are in the input too, and are deliberately not read.
type hookInput struct {
	SessionID      string   `json:"session_id"`      // Gemini
	SessionIDCamel string   `json:"sessionId"`       // Copilot
	Conversation   string   `json:"conversation_id"` // Cursor
	ConversationID string   `json:"conversationId"`  // Antigravity
	Root           string   `json:"rootConversationId"`
	AgentID        string   `json:"agentId"` // Copilot, only from a subagent
	Cwd            string   `json:"cwd"`
	Model          string   `json:"model"` // Cursor
	Workspaces     []string `json:"workspace_roots"`
	Notification   string   `json:"notification_type"`
	Details        struct {
		Type string `json:"type"`
	} `json:"details"`
	ToolCall struct {
		Name string `json:"name"`
	} `json:"toolCall"`
}

func (in hookInput) session() string {
	for _, id := range []string{in.SessionID, in.SessionIDCamel, in.Conversation, in.Root, in.ConversationID} {
		if id != "" {
			return id
		}
	}
	return ""
}

func (in hookInput) subagent() bool {
	return in.AgentID != "" || in.Root != "" && in.ConversationID != "" && in.Root != in.ConversationID
}

const (
	PermissionPrompt = "permission prompt"
	Question         = "question"
)

// hookAgent is an agent that reports through this kind of hook.
type hookAgent struct {
	// state says what an event means. An empty state changes nothing.
	state  func(event string, in hookInput) (state, reason string)
	answer func(event string) string // what to print, for agents that want an answer
}

var hookAgents = map[string]hookAgent{
	"antigravity": {state: antigravityState, answer: func(event string) string {
		if event == "PreToolUse" {
			return `{"decision":"allow"}` // means "no opinion"; older versions refuse the tool without it
		}
		return "{}"
	}},
	"cursor":  {state: cursorState, answer: func(string) string { return "{}" }},
	"copilot": {state: copilotState},
	"gemini":  {state: geminiState},
}

func copilotState(event string, in hookInput) (string, string) {
	switch event {
	case "sessionStart", "agentStop", "errorOccurred":
		return "idle", ""
	case "userPromptSubmitted", "postToolUse", "postToolUseFailure":
		return "working", ""
	case "notification":
		switch in.Notification {
		case "permission_prompt":
			return "waiting", PermissionPrompt
		case "elicitation_dialog":
			return "waiting", Question
		}
	case "sessionEnd":
		return "ended", ""
	}
	return "", ""
}

func antigravityState(event string, in hookInput) (string, string) {
	switch event {
	case "SessionStart", "Stop":
		return "idle", ""
	case "PreInvocation":
		return "working", ""
	case "PreToolUse":
		if in.ToolCall.Name == "ask_question" {
			return "waiting", Question
		}
	}
	return "", ""
}

func cursorState(event string, in hookInput) (string, string) {
	switch event {
	case "sessionStart", "stop":
		return "idle", ""
	case "beforeSubmitPrompt":
		return "working", ""
	case "sessionEnd":
		return "ended", ""
	}
	return "", ""
}

func geminiState(event string, in hookInput) (string, string) {
	switch event {
	case "SessionStart", "AfterAgent":
		return "idle", ""
	case "BeforeAgent", "AfterTool":
		return "working", ""
	case "Notification":
		if in.Notification != "ToolPermission" {
			break
		}
		if in.Details.Type == "ask_user" {
			return "waiting", Question
		}
		return "waiting", PermissionPrompt
	case "SessionEnd":
		return "ended", ""
	}
	return "", ""
}

// reportHook handles one hook call.
func reportHook(agent, event string, in io.Reader, now time.Time) error {
	table, err := platform.Processes()
	if err != nil {
		return err
	}
	pid, child := agentAbove(table, uint32(os.Getpid()), agent)
	if pid == 0 {
		return nil // the same hooks also run in the maker's desktop app
	}
	return SaveHook(agent, event, in, pid, hookTime(child, now), now)
}

// hookTime is when a hook was started, in ns: the start of the process just
// below the agent. Hooks can finish out of order, and this puts them right.
func hookTime(child uint32, now time.Time) int64 {
	at, ok := platform.ProcessStart(child)
	if !ok {
		return now.UnixNano()
	}
	if runtime.GOOS != "linux" {
		return at
	}
	stat, _ := os.ReadFile("/proc/stat")
	if at, ok = sinceBoot(at, string(stat)); !ok {
		return now.UnixNano()
	}
	return at
}

// sinceBoot turns the start of a Linux process, which is counted in hundredths
// of a second since the kernel started, into a time. stat is /proc/stat, which
// says when that was.
func sinceBoot(ticks int64, stat string) (int64, bool) {
	for _, line := range strings.Split(stat, "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			return boot*1e9 + ticks*1e7, err == nil && boot > 0
		}
	}
	return 0, false
}

// agentOf names the agent that a process is, or "".
func agentOf(name string, pid uint32) string {
	return names.Of(name, func() []string {
		args, _ := platform.CommandLine(pid)
		if runtime.GOOS == "windows" {
			return args
		}
		return realScripts(args, filepath.EvalSymlinks)
	})
}

// realScripts follows the links among the files of a command line. On Linux,
// npm installs an agent as a link in a bin folder, and only what the link
// points to says which package the script is from.
func realScripts(args []string, follow func(string) (string, error)) []string {
	out := slices.Clone(args)
	for i := 1; i < len(out) && i < 16; i++ {
		if strings.HasPrefix(out[i], "/") {
			if real, err := follow(out[i]); err == nil {
				out[i] = real
			}
		}
	}
	return out
}

// agentAbove finds the nearest process above pid that is this agent, and the
// process just below it.
func agentAbove(table map[uint32]platform.Process, pid uint32, agent string) (found, child uint32) {
	for depth := 0; depth < 32; depth++ {
		parent := platform.ParentOf(table, pid)
		if parent == 0 {
			break
		}
		if agentOf(table[parent].Name, parent) == agent {
			return parent, pid
		}
		pid = parent
	}
	return 0, 0
}

func SaveHook(agent, event string, in io.Reader, pid uint32, at int64, now time.Time) error {
	var ev hookInput
	// Tool output is included, so this can be large.
	if err := json.NewDecoder(io.LimitReader(in, 64<<20)).Decode(&ev); err != nil {
		return fmt.Errorf("%s hook input is not valid JSON: %w", agent, err)
	}
	state, reason := hookAgents[agent].state(event, ev)
	if state == "" || ev.subagent() && (state == "idle" || state == "ended") {
		return nil // a subagent that stops does not stop the session
	}
	id := ev.session()
	if id != "" && !CodexSessionID.MatchString(id) {
		return fmt.Errorf("%s hook input has a bad session ID", agent)
	}
	dir, err := sessionsDir()
	if err != nil {
		return err
	}
	defer noteReport(agent)
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.json", agent, pid))
	unlock := platform.LockReports()
	defer unlock()
	started, alive := platform.ProcessStart(pid)
	if !alive {
		return fmt.Errorf("process %d is not running", pid)
	}
	r, err := ReadRecord(path)
	known := err == nil && r.Started == started
	if !known {
		r = Record{}
	}
	if state == "ended" {
		// Clearing the screen ends one session after the next has begun.
		if !known || r.SessionID != id {
			return nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if known && r.SessionID == id && strings.EqualFold(event, "SessionStart") {
		return nil // some agents say so only after the first prompt
	}
	if at < r.At {
		return nil // hooks can finish out of order
	}
	before, was := r.State, r.Reason
	if r.Screen != nil {
		// What was seen on screen is what the list showed, and since when.
		before, was, r.Changed = r.Screen.State, r.Screen.Reason, r.Screen.At/1e6
	}
	if before != state || was != reason || r.SessionID != id {
		r.Changed = now.UnixMilli()
	}
	r.Worked = r.Worked && r.SessionID == id
	r.Agent, r.SessionID, r.PID, r.Started, r.At = agent, id, pid, started, at
	r.State, r.Reason, r.Screen = state, reason, nil
	if !ev.subagent() {
		cwd := ev.Cwd
		if len(ev.Workspaces) > 0 {
			cwd = ev.Workspaces[0]
		}
		if cwd != "" {
			r.Cwd = limit(cwd, 1024)
		}
		if ev.Model != "" {
			r.Model = limit(ev.Model, 100)
		}
	}
	r.Pane = ownPane()
	return SaveRecord(path, r)
}
