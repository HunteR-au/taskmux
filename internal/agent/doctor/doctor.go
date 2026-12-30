// Package doctor checks whether the agents are connected.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/ui/style"
)

// Checkup is what doctor found out about one agent.
type Checkup struct {
	Agent, Program, Status string
	Installed              bool
	Last                   time.Time
	Distro                 string // of WSL; "" for Windows
}

func (c Checkup) connected() bool { return connect.Connected(c.Status) }
func (c Checkup) current() bool   { return connect.Current(c.Status) }

// Advice is what to do about it, or "". For an agent in a distro of WSL it
// names the distro, also in the command to run.
func (c Checkup) Advice() string {
	a := c.advice()
	if a == "" || c.Distro == "" {
		return a
	}
	return c.Distro + ": " + strings.ReplaceAll(a, "taskmux setup ", "taskmux setup --wsl "+c.Distro+" ")
}

func (c Checkup) advice() string {
	switch {
	case c.Agent == "claude":
		return "" // needs no setup
	case c.Installed && !c.connected():
		if c.Status != names.NotConnected {
			return c.Agent + ": " + c.Status
		}
		return c.Agent + " is not connected; run: taskmux setup " + c.Agent
	case !c.Installed && c.connected():
		return c.Agent + " is connected, but " + c.Program + " is not on PATH; to disconnect it, run: taskmux setup --remove " + c.Agent
	case !c.connected():
		return ""
	case !c.current():
		return c.Agent + " is " + c.Status
	case c.Last.IsZero() && c.Agent == "codex":
		return "codex has not reported yet; trust the hooks with /hooks in Codex, then send a prompt"
	case c.Last.IsZero():
		return c.Agent + " has not reported yet; restart it if it is running, and send a prompt"
	}
	return ""
}

func examine(c connect.Connection) Checkup {
	return Checkup{Agent: c.Name, Program: c.Program, Status: c.Status(), Installed: connect.Installed(c.Program), Last: report.LastReport(c.Name)}
}

// cells are what the table says about one agent.
func (c Checkup) cells(now time.Time) (connected string, good bool, last string) {
	connected, last = "no", "never"
	if c.Agent == "claude" {
		return "always", true, "not needed"
	}
	if c.current() {
		connected = "yes"
	} else if c.connected() {
		connected = "old"
	}
	if !c.Last.IsZero() {
		last = style.Age(c.Last, now) + " ago"
	}
	return connected, c.current(), last
}

// tableRow is one line of the table of agents.
func tableRow(agent string, installed bool, connected string, good bool, last string) string {
	yes, col := "no", style.Dim
	if installed {
		yes, col = "yes", style.Green
	}
	ccol := style.Dim
	if good {
		ccol = style.Green
	} else if connected != "no" {
		ccol = style.Yellow
	}
	return style.RenderCells([]style.Cell{
		{Text: agent, Width: 12, Color: style.LookOf(agent).Color}, {Text: yes, Width: 10, Color: col},
		{Text: connected, Width: 10, Color: ccol}, {Text: last, Width: 24, Color: style.Dim},
	}, nil)
}

func RunDoctor(args []string) error {
	if len(args) > 0 {
		return errors.New("doctor takes no arguments")
	}
	cfg, cfgErr := config.LoadWithCutoff("")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snap := discover.Collect(ctx)
	now := time.Now()

	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	row := tableRow
	lines := []string{fg(style.Bright).Bold(true).Render(fmt.Sprintf("%-12s %-10s %-10s %s", "AGENT", "INSTALLED", "CONNECTED", "LAST REPORT"))}
	var todo []string

	lines = append(lines, row("claude", connect.Installed("claude"), "always", true, "not needed"))
	for _, c := range connect.Connections {
		if c.Program == "" {
			continue
		}
		e := examine(c)
		connected, good, last := e.cells(now)
		lines = append(lines, row(e.Agent, e.Installed, connected, good, last))
		if a := e.Advice(); a != "" {
			todo = append(todo, a)
		}
	}

	item := func(name, value string) { lines = append(lines, fmt.Sprintf("%-12s %s", name, value)) }
	lines = append(lines, "")
	if out, err := exec.LookPath("psmux"); err != nil {
		item("psmux", "not on PATH")
		todo = append(todo, "install psmux, or add it to PATH, to see panes and switch to them")
	} else if b, err := platform.QuietCommand(ctx, out, "-V").Output(); err != nil {
		item("psmux", "psmux -V: "+platform.CommandError(err))
	} else {
		keys := connect.PsmuxStatus()
		version := "version unknown"
		if v := connect.VersionNumber.Find(b); v != nil {
			version = string(v)
		}
		item("psmux", fmt.Sprintf("%s, %d panes, %s", version, len(snap.Panes), keys))
	}
	if path, err := config.ConfigPath(); err == nil {
		var state string
		if cfgErr != nil {
			state = "has a mistake"
			todo = append(todo, "settings: "+cfgErr.Error())
		} else if _, err := os.Stat(path); err != nil {
			state = "not there, so defaults are used"
		} else {
			state = fmt.Sprintf("%d hide rules, %d colours", len(cfg.Rules), len(cfg.Colors))
		}
		item("settings", path+" ("+state+")")
	}
	if dir, err := platform.DataDir(); err == nil {
		item("reports", filepath.Join(dir, "sessions"))
		if b, err := os.ReadFile(filepath.Join(dir, "last-report-error.txt")); err == nil {
			item("last problem", strings.TrimSpace(platform.Clean(string(b))))
		}
	}
	if mode, distros := checkWSL(ctx); len(distros) > 0 {
		lines = append(lines, "")
		item("WSL", NetworkingLine(mode))
		block := false // a distro with lines of its own stands apart
		for _, d := range distros {
			if d.Asked || block {
				lines = append(lines, "")
			}
			block = d.Asked
			lines = append(lines, fg(style.Bright).Bold(true).Render(fmt.Sprintf("%-12s", d.Name))+" "+d.Summary())
			for _, c := range d.Agents {
				connected, good, last := c.cells(now)
				lines = append(lines, row(c.Agent, c.Installed, connected, good, last))
			}
			if d.Asked && d.Err == nil && len(d.Agents) == 0 {
				item("agents", "none installed or connected")
			}
			if d.Problem != "" {
				item("last problem", d.Problem)
			}
			todo = append(todo, d.Advice()...)
		}
	}
	todo = append(todo, snap.Warnings...)

	lines = append(lines, "")
	for _, t := range todo {
		lines = append(lines, fg(style.Yellow).Render("! ")+t)
	}
	if len(todo) == 0 {
		lines = append(lines, "No problems found.")
	}
	width := 0 // piped output is not cut
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil {
		width = w
	}
	text := strings.Join(lines, "\n")
	if width > 1 {
		text = lipgloss.NewStyle().Width(width - 1).Render(text) // long lines wrap
	}
	_, err := lipgloss.Println(text)
	return err
}
