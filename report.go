package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"
)

// reportInput is what an agent's hook or plugin sends to `taskmux report` on
// standard input. It arrives from inside another program, so none of it is
// trusted.
type reportInput struct {
	Agent     string `json:"agent"`
	SessionID string `json:"session_id"` // empty when no session is open yet
	PID       uint32 `json:"pid"`        // the agent's own process
	State     string `json:"state"`      // working, idle, waiting or ended
	Reason    string `json:"reason"`     // for waiting: a short fixed phrase
	Name      string `json:"name"`
	Model     string `json:"model"`
	Cwd       string `json:"cwd"`
}

// record is one file in the sessions folder: the last report of one agent
// process. It never holds prompts, commands or tool output.
type record struct {
	reportInput
	Started int64    `json:"process_started"` // tells a reused PID apart
	Changed int64    `json:"changed_at"`      // when State last changed, in ms
	Pane    *paneRef `json:"pane,omitempty"`

	Worked bool `json:"worked,omitempty"` // has done something in this session

	Screen *part `json:"screen,omitempty"` // seen in its pane since, and not reported

	// Codex and other hooks.
	Shared   bool            `json:"shared_server,omitempty"` // the process serves several windows
	At       int64           `json:"event_at,omitempty"`      // when the last event of a hook happened, in ns
	Prompted int64           `json:"prompted_at,omitempty"`   // last prompt to the main agent, in ns
	Parts    map[string]part `json:"parts,omitempty"`
}

// paneRef is where the agent said it runs.
type paneRef struct {
	Server  string `json:"server"`
	Session string `json:"session"`
	ID      string `json:"id"`
}

var stateStatus = map[string]Status{"working": Working, "idle": Idle, "waiting": NeedsYou}

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// dataDir is in the home folder rather than %LOCALAPPDATA%, because Windows
// gives programs started by some packaged apps a private copy of that one.
func dataDir() (string, error) {
	if d := os.Getenv("TASKMUX_DATA"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".taskmux"), nil
}

// runReport never fails the caller: an agent must not notice if taskmux is
// broken. The last problem is kept in a file instead.
func runReport(args []string, in io.Reader) error {
	send := report
	if len(args) == 1 && args[0] == "codex" {
		send = reportCodex
	} else if len(args) == 2 {
		if a, ok := hookAgents[args[0]]; ok {
			send = func(in io.Reader, now time.Time) error { return reportHook(args[0], args[1], in, now) }
			if a.answer != nil {
				defer fmt.Print(a.answer(args[1]))
			}
		}
	}
	if err := send(in, time.Now()); err != nil {
		if dir, derr := dataDir(); derr == nil {
			line := time.Now().Format(time.RFC3339) + " " + clean(err.Error()) + "\n"
			_ = os.WriteFile(filepath.Join(dir, "last-report-error.txt"), []byte(line), 0o600)
		}
	}
	return nil
}

func report(in io.Reader, now time.Time) error {
	b, err := io.ReadAll(io.LimitReader(in, 64<<10))
	if err != nil {
		return err
	}
	var r record
	if err := json.Unmarshal(b, &r.reportInput); err != nil {
		return fmt.Errorf("report is not valid JSON: %w", err)
	}
	if !agentName.MatchString(r.Agent) {
		return fmt.Errorf("bad agent name %q", r.Agent)
	}
	if r.PID == 0 {
		return errors.New("report has no pid")
	}
	dir, err := sessionsDir()
	if err != nil {
		return err
	}
	defer noteReport(r.Agent)
	// Built from a checked name and a number only, so it stays in the folder.
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.json", r.Agent, r.PID))
	if r.State == "ended" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if _, ok := stateStatus[r.State]; !ok {
		return fmt.Errorf("bad state %q", r.State)
	}
	if r.State != "waiting" {
		r.Reason = ""
	}
	r.SessionID, r.Reason = limit(r.SessionID, 128), limit(r.Reason, 80)
	r.Name, r.Cwd = limit(r.Name, 200), limit(r.Cwd, 1024)
	r.Model = limit(r.Model, 100)

	var alive bool
	if r.Started, alive = processStart(r.PID); !alive {
		return fmt.Errorf("process %d is not running", r.PID)
	}
	r.Changed = now.UnixMilli()
	old, err := readRecord(path)
	if err == nil && old.Started == r.Started && old.SessionID == r.SessionID && old.State == r.State {
		r.Changed = old.Changed
	}
	r.Worked = err == nil && old.Started == r.Started && old.SessionID == r.SessionID && old.Worked
	r.Pane = ownPane()
	return saveRecord(path, r)
}

func sessionsDir() (string, error) {
	dir, err := dataDir()
	return filepath.Join(dir, "sessions"), err
}

func ownPane() *paneRef {
	server, session, ok := ownClient()
	if !ok {
		return nil
	}
	return &paneRef{Server: limit(server, 128), Session: limit(session, 128), ID: limit(os.Getenv("TMUX_PANE"), 16)}
}

func saveRecord(path string, r record) error {
	r.Worked = r.Worked || r.State != "idle"
	out, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFile(path, out)
}

func limit(s string, n int) string {
	s = clean(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

func readRecord(path string) (record, error) {
	var r record
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return r, err
}

// collectReported reads every report whose agent is still running, and
// removes the rest: a crashed agent cannot say that it has ended.
func collectReported() []*Session {
	dir, err := sessionsDir()
	if err != nil {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var sessions []*Session
	for _, p := range paths {
		r, err := readRecord(p)
		if err != nil {
			continue // being replaced right now, or not ours
		}
		r.checkWaiting()
		status, ok := stateStatus[r.State]
		if !ok || !agentName.MatchString(r.Agent) {
			continue
		}
		if started, alive := processStart(r.PID); !alive || started != r.Started {
			_ = os.Remove(p)
			continue
		}
		since := r.Changed
		if r.Screen != nil {
			status, r.Reason, since = stateStatus[r.Screen.State], r.Screen.Reason, r.Screen.At/1e6
		}
		s := &Session{
			file: p, seen: r.Screen != nil, Agent: r.Agent, ID: clean(r.SessionID), PID: r.PID, Status: status,
			Reason: clean(r.Reason), Name: clean(r.Name), Model: clean(r.Model), Cwd: clean(r.Cwd),
			reported: r.Pane, shared: r.Shared, prompted: r.Prompted, worked: r.Worked,
		}
		if r.Shared {
			s.Host = "shared server"
		}
		if since > 0 {
			s.Since = time.UnixMilli(since)
		}
		if s.ID == "" {
			s.ID = fmt.Sprintf("pid-%d", r.PID)
			s.Name = "(no session open)"
		}
		sessions = append(sessions, s)
	}
	return currentSessions(sessions)
}

// writeFile replaces a file in one step, so that readers never see half of it.
func writeFile(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".taskmux-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	// Windows refuses while another program has the old file open.
	for try := 0; err == nil; try++ {
		if err = os.Rename(tmp.Name(), path); err == nil || try == 10 {
			return err
		}
		err = nil
		time.Sleep(20 * time.Millisecond)
	}
	return err
}
