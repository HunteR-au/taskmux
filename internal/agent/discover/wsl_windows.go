package discover

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/wsl"
)

// Agents in a distro of WSL are Linux programs, which Windows cannot see. A
// helper in the distro tells about them. See SPEC.md, "WSL".

// wslInUse tells whether any distro can be running, without asking WSL.
func wslInUse(table map[uint32]platform.Process) bool {
	for _, p := range table {
		switch platform.ProgramName(p.Name) {
		case "wsl", "wslhost", "wslrelay":
			return true
		}
	}
	return false
}

// askWSL asks every running distro that has the helper. It starts none.
func (s *Snapshot) askWSL(ctx context.Context) (problems []error) {
	distros, err := wsl.List(ctx)
	if err != nil {
		return []error{err}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	s.Distros = distros
	s.WSL = map[string]*wsl.Snapshot{}
	for _, d := range distros {
		if !d.Usable() {
			continue
		}
		if !d.Running {
			wsl.Remember(wsl.State{Distro: d.Name, At: time.Now()})
			continue
		}
		if wsl.Installed(d.Name) == "" {
			// addWSL decides whether it gets a helper. Until then nothing is
			// known, which is not the same as stopped.
			wsl.Remember(wsl.State{Distro: d.Name, At: time.Now(), Running: true})
			continue
		}
		wg.Go(func() {
			began := time.Now()
			snap, err := wsl.Ask(ctx, d.Name)
			mu.Lock()
			defer mu.Unlock()
			s.rememberWSL(d.Name, began, snap, err)
			if err != nil {
				problems = append(problems, err)
			}
		})
	}
	wg.Wait()
	return problems
}

// rememberWSL keeps an answer. began is when the distro was asked: an agent
// that started while it answered is not in the answer, and still runs.
func (s *Snapshot) rememberWSL(distro string, began time.Time, snap *wsl.Snapshot, err error) {
	wsl.Remember(wsl.State{Distro: distro, At: began, Running: true, Snap: snap, Err: err})
	if snap != nil {
		s.WSL[distro] = snap
	}
}

// PaneDistros finds the panes that show a distro, by the wsl.exe in them.
func PaneDistros(table map[uint32]platform.Process, byHost map[uint32]*psmux.Pane, distros []wsl.Distro) map[*psmux.Pane]string {
	usual := ""
	listed := map[string]string{} // WSL takes a name in any case
	for _, d := range distros {
		listed[strings.ToLower(d.Name)] = d.Name
		if d.Default {
			usual = d.Name
		}
	}
	type launcher struct {
		distro  string
		started int64
	}
	first := map[*psmux.Pane]launcher{}
	for pid, proc := range table {
		name := platform.ProgramName(proc.Name)
		if name != "wsl" && name != "bash" {
			continue
		}
		p := byHost[platform.ConsoleHost(pid)]
		if p == nil || !wsl.Launcher(name, platform.ImagePath(pid)) {
			continue
		}
		started, ok := platform.ProcessStart(pid)
		if old, seen := first[p]; !ok || seen && old.started <= started {
			continue
		}
		distro := usual
		if argv, err := platform.CommandLine(pid); err == nil && name == "wsl" {
			if d := wsl.DistroIn(argv); d != "" {
				distro = cmp.Or(listed[strings.ToLower(d)], d)
			}
		}
		first[p] = launcher{distro, started}
	}
	out := map[*psmux.Pane]string{}
	for p, l := range first {
		out[p] = l.distro
	}
	return out
}

// addWSL turns what the distros said into sessions and folders. A distro that
// a pane shows gets the helper first, when it has none or an older one.
func (s *Snapshot) addWSL(ctx context.Context, table map[uint32]platform.Process) (problems []error) {
	s.PaneDistro = PaneDistros(table, s.byHost, s.Distros)
	wanted := map[string]bool{}
	for _, d := range s.PaneDistro {
		wanted[d] = true
	}
	var cfg config.WSLConfig
	if c, err := config.LoadConfig(); err == nil {
		cfg = c.WSL
	}
	for _, d := range s.Distros {
		if !d.Usable() || !d.Running || !wanted[d.Name] {
			continue
		}
		if why := installHelper(ctx, d.Name, s.WSL[d.Name], cfg); why != nil {
			problems = append(problems, why)
			continue
		} else if s.WSL[d.Name] != nil && !staleHelper(d.Name, s.WSL[d.Name]) {
			continue
		}
		began := time.Now()
		snap, err := wsl.Ask(ctx, d.Name)
		if err != nil && wsl.Installed(d.Name) != "" {
			// The helper is gone from the distro, for example because the
			// distro was made again under the same name.
			wsl.Forgotten(d.Name)
			if err = installHelper(ctx, d.Name, nil, cfg); err == nil {
				began = time.Now()
				snap, err = wsl.Ask(ctx, d.Name)
			}
		}
		s.rememberWSL(d.Name, began, snap, err)
		if err != nil {
			problems = append(problems, err)
		}
	}
	// A pane whose distro did not answer can hold anything.
	for p, d := range s.PaneDistro {
		if s.WSL[d] == nil {
			s.Unseen = append(s.Unseen, p)
		}
	}
	distros := make([]string, 0, len(s.WSL))
	for d := range s.WSL {
		distros = append(distros, d)
	}
	sort.Strings(distros)
	for _, d := range distros {
		s.addDistro(s.WSL[d])
	}
	return problems
}

// staleHelper tells whether the helper that answered is another build than
// ours, and ours is the newer file. Two taskmux.exe would otherwise replace
// each other's helper for ever.
func staleHelper(distro string, snap *wsl.Snapshot) bool {
	_, hash, err := wsl.Helper()
	if err != nil || snap.Helper == hash {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	mine, err := os.Stat(exe)
	if err != nil {
		return false
	}
	dir, _ := platform.DataDir()
	theirs, err := os.Stat(filepath.Join(dir, "wsl", distro, "helper"))
	return err != nil || mine.ModTime().After(theirs.ModTime())
}

// installHelper puts the helper into a distro that needs it, or says why the
// distro stays unseen.
func installHelper(ctx context.Context, distro string, snap *wsl.Snapshot, cfg config.WSLConfig) error {
	if snap != nil && !staleHelper(distro, snap) {
		return nil
	}
	if !cfg.Allows(distro) {
		if snap != nil {
			return nil // an older helper is better than none
		}
		return fmt.Errorf("WSL: %s has no helper, and the settings say not to install one, so its agents are not shown", distro)
	}
	if _, _, err := wsl.Helper(); err != nil {
		if snap != nil {
			return nil
		}
		return fmt.Errorf("WSL: %s is not shown: %w", distro, err)
	}
	if err := wsl.Install(ctx, distro); err != nil {
		return fmt.Errorf("WSL: %w", err)
	}
	return nil
}

// paneOf finds the pane that a program in a distro named.
func paneOf(panes []*psmux.Pane, ref *wsl.PaneRef) *psmux.Pane {
	if ref == nil || ref.ID == "" {
		return nil
	}
	for _, p := range panes {
		if p.Server == ref.Server && p.Session == ref.Session && p.ID == ref.ID {
			return p
		}
	}
	return nil
}

// addDistro adds the sessions of one distro, and says where its panes are.
func (s *Snapshot) addDistro(snap *wsl.Snapshot) {
	var programs []Running
	args := map[uint32][]string{}
	shell := map[*psmux.Pane]*wsl.Proc{}
	for i := range snap.Procs {
		q := &snap.Procs[i]
		p := paneOf(s.Panes, q.Pane)
		if p == nil {
			continue
		}
		// The first program in a pane is its shell, whose folder is the
		// pane's: psmux only knows where wsl.exe was started.
		if old := shell[p]; q.Cwd != "" && (old == nil || q.Start < old.Start) {
			shell[p] = q
		}
		name := platform.ProgramName(q.Name)
		if names.Programs[name] != "" || names.IsInterpreter(name) {
			programs = append(programs, Running{q.PID, name, q.Start, p})
			args[q.PID] = q.Argv
		}
	}
	for p, q := range shell {
		p.Path = snap.Windows(q.Cwd)
	}
	found := Detect(programs, func(pid uint32) []string { return args[pid] })
	for _, f := range found {
		f.WSL = snap.Distro
		q := snap.Proc(f.PID)
		f.Reported = q.Pane
		// Linux counts the start in ticks, which Detect would round to nothing.
		f.ID = fmt.Sprintf("%s-pid-%d-%x", wsl.Host(snap.Distro), f.PID, q.Start)
		if q.Cwd != "" {
			f.Cwd = platform.Clean(snap.Windows(q.Cwd))
		}
		if c := connect.ConnectionOf(f.Agent); c != nil {
			f.Reason = names.NotConnected
			if dir, err := platform.DataDir(); err == nil {
				if _, err := os.Stat(filepath.Join(dir, "wsl", snap.Distro, "last", f.Agent)); err == nil {
					f.Reason = names.NoReport
				}
			}
		}
	}
	s.Found = append(s.Found, found...)
	if len(snap.Claude) == 0 {
		if snap.ClaudeErr != "" {
			s.Warnings = append(s.Warnings, platform.Clean("WSL: "+snap.Distro+": "+snap.ClaudeErr))
		}
		return
	}
	var answer ClaudeAnswer
	if err := json.Unmarshal(snap.Claude, &answer); err != nil {
		return
	}
	sessions, _ := answer.Sessions()
	for _, c := range sessions {
		c.WSL = snap.Distro
		c.PaneRef = "" // names a pane, but not the psmux server
		if q := snap.Proc(c.PID); q != nil {
			c.Reported = q.Pane
		}
		c.Cwd = platform.Clean(snap.Windows(c.Cwd))
		c.Pane = paneOf(s.Panes, c.Reported)
		s.Sessions = append(s.Sessions, c)
	}
}
