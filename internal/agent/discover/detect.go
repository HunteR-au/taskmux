package discover

import (
	"fmt"
	"sort"
	"strings"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/names"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// Agents that do not tell us anything are found by the program that runs in a
// pane. That says nothing about what they are doing, so their status is
// unknown.

// PanesByConsole lets the pane of any program be looked up by its console.
func PanesByConsole(panes []*psmux.Pane) map[uint32]*psmux.Pane {
	byHost := map[uint32]*psmux.Pane{}
	for _, p := range panes {
		if h := platform.ConsoleHost(p.PID); h != 0 {
			byHost[h] = p
		}
	}
	return byHost
}

// Running is a program found in a pane.
type Running struct {
	PID     uint32
	Name    string
	Started int64
	Pane    *psmux.Pane
}

// candidates are the programs in panes that could be an agent.
func candidates(table map[uint32]platform.Process, byHost map[uint32]*psmux.Pane) []Running {
	var out []Running
	for pid, proc := range table {
		name := platform.ProgramName(proc.Name)
		if names.Programs[name] == "" && !names.IsInterpreter(name) {
			continue
		}
		p := byHost[platform.ConsoleHost(pid)]
		if p == nil {
			continue
		}
		if started, ok := platform.ProcessStart(pid); ok {
			out = append(out, Running{pid, name, started, p})
		}
	}
	return out
}

// Detect picks the agent of each pane: the one that started first. Others in
// the same pane were started by it, as part of its work.
func Detect(programs []Running, args func(uint32) []string) []*session.Session {
	sort.Slice(programs, func(i, j int) bool { return programs[i].Started < programs[j].Started })
	seen := map[*psmux.Pane]bool{}
	var found []*session.Session
	for _, r := range programs {
		if seen[r.Pane] {
			continue
		}
		agent := names.Of(r.Name, func() []string { return args(r.PID) })
		if agent == "" {
			continue
		}
		seen[r.Pane] = true
		found = append(found, &session.Session{
			Agent: agent, PID: r.PID, Status: session.Unknown, Cwd: platform.Clean(r.Pane.Path), Pane: r.Pane, Found: true,
			// With the start time, so that hiding it cannot hide a later
			// process that gets the same number.
			ID: fmt.Sprintf("pid-%d-%x", r.PID, r.Started/1e6),
		})
	}
	return found
}

// Uncovered leaves out the found agents that a better source also lists.
func Uncovered(found, sessions []*session.Session, table map[uint32]platform.Process) []*session.Session {
	var out []*session.Session
	for _, f := range found {
		// In a distro of WSL, the last look at it says what runs.
		var distro *wsl.Snapshot
		if f.WSL != "" {
			st, _ := wsl.Latest(f.WSL)
			if distro = st.Snap; distro == nil || distro.Proc(f.PID) == nil {
				continue
			}
		} else if _, alive := table[f.PID]; !alive {
			continue
		}
		covered := false
		for _, s := range sessions {
			samePane := s.Pane != nil && s.Pane.Server == f.Pane.Server && s.Pane.PID == f.Pane.PID && s.Host != "background"
			// A session's process can be one that the found one started.
			under := false
			switch {
			case s.Agent != f.Agent || s.PID == 0 || s.WSL != f.WSL:
			case distro != nil:
				under = distro.Under(s.PID, f.PID)
			default:
				under = platform.IsUnder(table, s.PID, f.PID)
			}
			if samePane || under {
				covered = true
			}
		}
		if !covered {
			out = append(out, f)
		}
	}
	return out
}

// Explain says why the status of the found agents is unknown.
func Explain(found []*session.Session) {
	why := map[string]string{}
	for _, s := range found {
		c := connect.ConnectionOf(s.Agent)
		if c == nil {
			continue
		}
		if why[s.Agent] == "" {
			why[s.Agent] = names.NotConnected
			if strings.HasPrefix(c.Status(), "connected") {
				why[s.Agent] = names.NoReport
			}
		}
		s.Reason = why[s.Agent]
	}
}
