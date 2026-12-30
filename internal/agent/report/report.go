// Package report stores what agents tell about themselves through hooks and plugins.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"taskmux/internal/platform"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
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

// Record is one file in the sessions folder: the last report of one agent
// process. It never holds prompts, commands or tool output.
type Record struct {
	reportInput
	Started int64            `json:"process_started"` // tells a reused PID apart
	Changed int64            `json:"changed_at"`      // when State last changed, in ms
	Pane    *session.PaneRef `json:"pane,omitempty"`

	Worked bool `json:"worked,omitempty"` // has done something in this session

	Screen *Part `json:"screen,omitempty"` // seen in its pane since, and not reported

	// Codex and other hooks.
	Shared   bool            `json:"shared_server,omitempty"` // the process serves several windows
	At       int64           `json:"event_at,omitempty"`      // when the last event of a hook happened, in ns
	Prompted int64           `json:"prompted_at,omitempty"`   // last prompt to the main agent, in ns
	Opened   int64           `json:"opened_at,omitempty"`     // when the session was last opened or resumed, in ns
	Parts    map[string]Part `json:"parts,omitempty"`
}

var stateStatus = map[string]session.Status{"working": session.Working, "idle": session.Idle, "waiting": session.NeedsYou}

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// RunReport never fails the caller: an agent must not notice if taskmux is
// broken. The last problem is kept in a file instead.
func RunReport(args []string, in io.Reader) error {
	send := Report
	if len(args) == 1 && args[0] == "codex" {
		send = ReportCodex
	} else if len(args) == 2 {
		if a, ok := hookAgents[args[0]]; ok {
			send = func(in io.Reader, now time.Time) error { return reportHook(args[0], args[1], in, now) }
			if a.answer != nil {
				defer fmt.Print(a.answer(args[1]))
			}
		}
	}
	if err := send(in, time.Now()); err != nil {
		if dir, derr := platform.DataDir(); derr == nil {
			line := time.Now().Format(time.RFC3339) + " " + platform.Clean(err.Error()) + "\n"
			_ = os.WriteFile(filepath.Join(dir, "last-report-error.txt"), []byte(line), 0o600)
		}
	}
	return nil
}

func Report(in io.Reader, now time.Time) error {
	b, err := io.ReadAll(io.LimitReader(in, 64<<10))
	if err != nil {
		return err
	}
	var r Record
	if err := json.Unmarshal(b, &r.reportInput); err != nil {
		return fmt.Errorf("report is not valid JSON: %w", err)
	}
	// A name such as codex-12 would give a file that a Codex hook also uses.
	if !agentName.MatchString(r.Agent) || strings.HasPrefix(r.Agent, "codex-") {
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
	if r.Started, alive = platform.ProcessStart(r.PID); !alive {
		return fmt.Errorf("process %d is not running", r.PID)
	}
	r.Changed = now.UnixMilli()
	old, err := ReadRecord(path)
	if err == nil && old.Started == r.Started && old.SessionID == r.SessionID && old.State == r.State {
		r.Changed = old.Changed
	}
	r.Worked = err == nil && old.Started == r.Started && old.SessionID == r.SessionID && old.Worked
	r.Pane = ownPane()
	return SaveRecord(path, r)
}

func sessionsDir() (string, error) {
	dir, err := platform.DataDir()
	return filepath.Join(dir, "sessions"), err
}

func SaveRecord(path string, r Record) error {
	r.Worked = r.Worked || r.State != "idle"
	out, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return platform.WriteFile(path, out)
}

func limit(s string, n int) string {
	s = platform.Clean(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

func ReadRecord(path string) (Record, error) {
	var r Record
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return r, err
}

// CollectReported reads every report whose agent is still running, and
// removes the rest: a crashed agent cannot say that it has ended.
//
// The agents in a distro of WSL report to a folder of their own. Whether
// those still run is known from the last look at the distro.
func CollectReported() []*session.Session {
	dir, err := sessionsDir()
	if err != nil {
		return nil
	}
	sessions := currentSessions(collectDir(dir, ""))
	for distro, data := range wsl.DataDirs() {
		sessions = append(sessions, currentSessions(collectDir(filepath.Join(data, "sessions"), distro))...)
	}
	return sessions
}

// collectDir reads the reports of Windows, or of one distro.
func collectDir(dir, distro string) []*session.Session {
	// A hook that was ended in the middle of a write leaves its unfinished
	// file, which nobody else removes.
	left, _ := filepath.Glob(filepath.Join(dir, ".taskmux-*.tmp"))
	for _, p := range left {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > time.Minute {
			_ = os.Remove(p)
		}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var sessions []*session.Session
	for _, p := range paths {
		r, err := ReadRecord(p)
		if err != nil {
			continue // being replaced right now, or not ours
		}
		r.CheckWaiting()
		status, ok := stateStatus[r.State]
		if !ok || !agentName.MatchString(r.Agent) {
			continue
		}
		if distro == "" {
			if started, alive := platform.ProcessStart(r.PID); !alive || started != r.Started {
				_ = os.Remove(p)
				continue
			}
		} else {
			var written time.Time
			if st, err := os.Stat(p); err == nil {
				written = st.ModTime()
			}
			if alive, known := wsl.Alive(distro, r.PID, r.Started, written); known && !alive {
				_ = os.Remove(p)
				continue
			}
			if st, ok := wsl.Latest(distro); ok && st.Snap != nil {
				r.Cwd = st.Snap.Windows(r.Cwd)
			}
		}
		since := r.Changed
		if r.Screen != nil {
			status, r.Reason, since = stateStatus[r.Screen.State], r.Screen.Reason, r.Screen.At/1e6
		}
		s := &session.Session{
			File: p, Seen: r.Screen != nil, Agent: r.Agent, ID: platform.Clean(r.SessionID), PID: r.PID, Status: status,
			Reason: platform.Clean(r.Reason), Name: platform.Clean(r.Name), Model: platform.Clean(r.Model), Cwd: platform.Clean(r.Cwd),
			Reported: r.Pane, Shared: r.Shared, Prompted: r.Prompted, Opened: r.Opened, Worked: r.Worked, WSL: distro,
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
	return sessions
}

// noteReport remembers when an agent last reported, also after it has closed.
func noteReport(agent string) {
	dir, err := platform.DataDir()
	if err != nil {
		return
	}
	path := filepath.Join(dir, "last", agent)
	now := time.Now()
	if os.Chtimes(path, now, now) == nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		_ = os.WriteFile(path, nil, 0o600)
	}
}

// LastReport is zero when the agent never reported.
func LastReport(agent string) time.Time {
	if dir, err := platform.DataDir(); err == nil {
		if info, err := os.Stat(filepath.Join(dir, "last", agent)); err == nil {
			return info.ModTime()
		}
	}
	return time.Time{}
}
