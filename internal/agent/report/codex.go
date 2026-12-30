package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

// Codex runs `taskmux report codex` as a hook. One Codex process can hold
// several sessions, and a session can have subagents that ask on their own,
// so a record keeps the state of each of them.

const CodexExe = "codex.exe"

// codexProgram is what the process of Codex is called on a system.
func codexProgram(system string) string {
	if system == "windows" {
		return CodexExe
	}
	return "codex"
}

// CodexEvent is the part of a hook's input that we use. Prompts, commands
// and output are in there too, and are deliberately not read.
type CodexEvent struct {
	Event     string `json:"hook_event_name"`
	SessionID string `json:"session_id"` // subagents send their parent's
	AgentID   string `json:"agent_id"`   // empty for the main agent
	Cwd       string `json:"cwd"`
	File      string `json:"transcript_path"`
	Model     string `json:"model"`
	Source    string `json:"source"`    // SessionStart
	ToolName  string `json:"tool_name"` // PreToolUse
	Kind      string `json:"kind"`      // model requests
	Status    string `json:"status"`    // PostModelRequest
}

// Part is what the main agent (key "") or one subagent is doing.
type Part struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	At     int64  `json:"at"` // when its last event happened, in ns
	File   string `json:"file,omitempty"`
}

var CodexSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// codexState says what an event means for the agent that sent it. An empty
// state means that the event changes nothing.
func codexState(ev CodexEvent) (state, reason string) {
	switch ev.Event {
	case "UserPromptSubmit":
		return "working", ""
	case "PreModelRequest":
		if ev.Kind == "" || ev.Kind == "sampling" {
			return "working", "" // not /compact, which has no Stop
		}
	case "PermissionRequest":
		return "waiting", "permission prompt"
	case "PreToolUse":
		if ev.ToolName == "request_user_input" {
			return "waiting", "question"
		}
	case "PostModelRequest":
		if ev.Status == "failed" || ev.Status == "cancelled" {
			return "idle", "" // a failed turn has no Stop; a retry sets it back
		}
	case "Stop", "Interrupt", "SubagentStop":
		return "idle", ""
	}
	return "", ""
}

// Apply updates the record for one event. Hooks run in the background and can
// finish out of order, so an event older than the last one is ignored.
func (r *Record) Apply(ev CodexEvent, at int64) {
	if r.Parts == nil {
		r.Parts = map[string]Part{}
	}
	state, reason := codexState(ev)
	if ev.Event == "SessionStart" && ev.Source != "compact" {
		if _, seen := r.Parts[""]; !seen {
			state = "idle"
		}
	}
	old, seen := r.Parts[ev.AgentID]
	if state != "" && (!seen || at >= old.At) {
		r.Parts[ev.AgentID] = Part{State: state, Reason: reason, At: at, File: ev.File}
	}
	main := ev.AgentID == ""
	if main && ev.Event == "SessionStart" && ev.Source != "compact" && at > r.Opened {
		r.Opened = at
	}
	prompt := main && ev.Event == "UserPromptSubmit" && at > r.Prompted
	if prompt {
		r.Prompted = at
	}
	// After a prompt, subagents that are still busy will say so again. Esc
	// stops them with the main agent, and they do not all say so.
	if prompt || main && ev.Event == "Interrupt" {
		for id, p := range r.Parts {
			if id != "" && p.At < at {
				delete(r.Parts, id)
			}
		}
	}
	r.State, r.Reason = Overall(r.Parts)
}

// localFile is a transcript's path when taskmux may open it, or "". The path
// comes from inside another program and is opened at every refresh, so it has
// to be a file on a drive of this computer: not one on another computer,
// which Windows would sign in to, and not a device.
func localFile(path string) string { return localFileOn(runtime.GOOS, path) }

// On Linux, where the helper in a distro of WSL takes the reports, such a
// file is any full path. taskmux.exe does not open it under that name.
func localFileOn(system, path string) string {
	if path == "" || len(path) > 1024 {
		return ""
	}
	if system != "windows" {
		if p := pathpkg.Clean(path); strings.HasPrefix(p, "/") && !strings.ContainsRune(p, 0) {
			return p
		}
		return ""
	}
	// Codex is written in Rust, which likes to put \\?\ before a full path.
	p := filepath.Clean(strings.TrimPrefix(path, `\\?\`))
	drive := filepath.VolumeName(p)
	if len(drive) != 2 || drive[1] != ':' || len(p) < 4 || !os.IsPathSeparator(p[2]) || !filepath.IsLocal(p[3:]) {
		return ""
	}
	return p
}

// Overall combines the main agent and its subagents: waiting beats working,
// and working beats idle.
func Overall(parts map[string]Part) (state, reason string) {
	state = "idle"
	ids := make([]string, 0, len(parts))
	for id := range parts {
		ids = append(ids, id)
	}
	sort.Strings(ids) // the main agent first
	for _, id := range ids {
		switch p := parts[id]; {
		case p.State == "waiting":
			return "waiting", p.Reason
		case p.State == "working":
			state = "working"
		}
	}
	return state, ""
}

// ReportCodex handles one hook call.
func ReportCodex(in io.Reader, now time.Time) error {
	table, err := platform.Processes()
	if err != nil {
		return err
	}
	pid, child := platform.Ancestor(table, uint32(os.Getpid()), codexProgram(runtime.GOOS))
	if pid == 0 {
		return errors.New("this hook was not started by Codex")
	}
	return SaveCodex(in, pid, hookTime(child, now), platform.IsCodexServer(pid), now)
}

func SaveCodex(in io.Reader, pid uint32, at int64, shared bool, now time.Time) error {
	var ev CodexEvent
	// Tool input is included, so this can be much larger than our own reports.
	if err := json.NewDecoder(io.LimitReader(in, 64<<20)).Decode(&ev); err != nil {
		return fmt.Errorf("hook input is not valid JSON: %w", err)
	}
	if !CodexSessionID.MatchString(ev.SessionID) || (ev.AgentID != "" && !CodexSessionID.MatchString(ev.AgentID)) {
		return errors.New("hook input has a bad session or agent ID")
	}
	ev.File = localFile(ev.File)
	dir, err := sessionsDir()
	if err != nil {
		return err
	}
	defer noteReport("codex")
	path := filepath.Join(dir, fmt.Sprintf("codex-%d-%s.json", pid, ev.SessionID))
	unlock := platform.LockReports()
	defer unlock()
	if ev.Event == "SessionEnd" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	started, alive := platform.ProcessStart(pid)
	if !alive {
		return fmt.Errorf("process %d is not running", pid)
	}
	r, err := ReadRecord(path)
	if err != nil || r.Started != started {
		r = Record{}
	}
	before, reason := r.State, r.Reason
	if r.Screen != nil {
		// What was seen on screen is what the list showed, and since when.
		before, reason, r.Changed = r.Screen.State, r.Screen.Reason, r.Screen.At/1e6
	}
	r.Screen = nil
	r.Apply(ev, at)
	if before != r.State || reason != r.Reason {
		r.Changed = now.UnixMilli()
	}
	r.Agent, r.SessionID, r.PID, r.Started, r.Shared = "codex", ev.SessionID, pid, started, shared
	if ev.AgentID == "" {
		r.Cwd = limit(ev.Cwd, 1024)
		if ev.Model != "" {
			r.Model = limit(ev.Model, 100)
		}
	}
	if title := codexTitle(ev.SessionID); title != "" {
		r.Name = limit(title, 200)
	}
	r.Pane = nil
	if !shared {
		r.Pane = ownPane() // a shared server has the variables of another pane
	}
	return SaveRecord(path, r)
}

func CodexDir() (string, error) {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}

// codexTitle looks up a session's title. Codex adds a line for every change.
func codexTitle(id string) string {
	dir, err := CodexDir()
	if err != nil {
		return ""
	}
	title := ""
	for _, line := range TailLines(filepath.Join(dir, "session_index.jsonl")) {
		var e struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if bytes.Contains(line, []byte(id)) && json.Unmarshal(line, &e) == nil && e.ID == id {
			title = e.Name
		}
	}
	return title
}

// turnAborted reports whether Codex noted, after the given time, that a turn
// was broken off. Refusing a subagent's command runs no hook, so this is the
// only sign of it. Codex does not promise to keep this format; if it changes,
// such a row stays on "waiting" until the next prompt. The file's own time is
// no help: Windows does not update it while Codex has the file open.
func turnAborted(file string, after int64) (at time.Time, aborted bool) {
	for _, line := range TailLines(file) {
		if !bytes.Contains(line, []byte(`"turn_aborted"`)) {
			continue
		}
		var e struct {
			Time    time.Time `json:"timestamp"`
			Payload struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) == nil && e.Payload.Type == "turn_aborted" && e.Time.UnixNano() > after {
			return e.Time, true
		}
	}
	return at, false
}

// TailLines returns the complete lines in the last part of a file.
func TailLines(path string) [][]byte {
	const most = 128 << 10
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	from := max(0, st.Size()-most)
	b, err := io.ReadAll(io.NewSectionReader(f, from, st.Size()-from))
	if err != nil {
		return nil
	}
	lines := bytes.Split(b, []byte("\n"))
	if from > 0 {
		lines = lines[1:]
	}
	return lines
}

// CheckWaiting corrects a record whose question has already gone away.
func (r *Record) CheckWaiting() {
	for id, p := range r.Parts {
		file := localFile(p.File) // the record is a file that others can write
		if p.State != "waiting" || file == "" {
			continue
		}
		if at, aborted := turnAborted(file, p.At); aborted {
			p.State, p.Reason = "idle", ""
			r.Parts[id] = p
			if r.State, r.Reason = Overall(r.Parts); r.State != "waiting" {
				r.Changed = at.UnixMilli()
			}
		}
	}
}

// currentSessions leaves out sessions that a Codex window has moved on from,
// for example with /new. They stay in the process, but not on screen. One that
// is working or needs you is always kept.
func currentSessions(sessions []*session.Session) []*session.Session {
	// A session that was just opened has no prompt yet, and is still the one
	// on screen.
	used := func(s *session.Session) int64 { return max(s.Prompted, s.Opened) }
	newest := map[uint32]*session.Session{}
	for _, s := range sessions {
		if s.Agent == "codex" && !s.Shared && (newest[s.PID] == nil || used(s) > used(newest[s.PID])) {
			newest[s.PID] = s
		}
	}
	var out []*session.Session
	for _, s := range sessions {
		if n := newest[s.PID]; s.Agent == "codex" && !s.Shared && s.Status == session.Idle && n != s {
			continue
		}
		out = append(out, s)
	}
	return out
}

// CodexWindow is a Codex process that draws a window in a pane.
type CodexWindow struct {
	Pane    *psmux.Pane
	Started int64
}

func CodexWindows(byHost map[uint32]*psmux.Pane, table map[uint32]platform.Process) []CodexWindow {
	var out []CodexWindow
	for pid, proc := range table {
		if !strings.EqualFold(proc.Name, CodexExe) {
			continue
		}
		p := byHost[platform.ConsoleHost(pid)]
		if p == nil {
			continue
		}
		if started, ok := platform.ProcessStart(pid); ok && !platform.IsCodexServer(pid) {
			out = append(out, CodexWindow{p, started})
		}
	}
	return out
}

// PlaceShared finds the panes of sessions that run in a shared server. The
// server does not say which window shows which session, so this goes by folder,
// and only when a single window can be meant: better no pane than the wrong one.
func PlaceShared(sessions []*session.Session, windows []CodexWindow) {
	taken := map[*psmux.Pane]bool{}
	for _, s := range sessions {
		if s.Pane != nil {
			taken[s.Pane] = true
		}
	}
	for _, s := range sessions {
		if !s.Shared {
			continue
		}
		var found *CodexWindow
		count := 0
		for i, w := range windows {
			if !taken[w.Pane] && platform.SameFolder(w.Pane.Path, s.Cwd) {
				found = &windows[i]
				count++
			}
		}
		if count != 1 || s.Prompted < found.Started {
			continue // the window was opened after this session was last used
		}
		newest := true
		for _, o := range sessions {
			if o.Shared && o != s && platform.SameFolder(o.Cwd, s.Cwd) && o.Prompted > s.Prompted {
				newest = false
			}
		}
		if newest {
			s.Pane = found.Pane
		}
	}
}
