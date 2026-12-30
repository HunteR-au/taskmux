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
}

func (c Checkup) connected() bool { return strings.HasPrefix(c.Status, "connected") }
func (c Checkup) current() bool {
	return c.connected() && !strings.HasPrefix(c.Status, names.ConnectedElsewhere)
}

// Advice is what to do about it, or "".
func (c Checkup) Advice() string {
	switch {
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
	_, err := exec.LookPath(c.Program)
	return Checkup{Agent: c.Name, Program: c.Program, Status: c.Status(), Installed: err == nil, Last: report.LastReport(c.Name)}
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
	row := func(agent string, installed bool, connected string, good bool, last string) string {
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
	lines := []string{fg(style.Bright).Bold(true).Render(fmt.Sprintf("%-12s %-10s %-10s %s", "AGENT", "INSTALLED", "CONNECTED", "LAST REPORT"))}
	var todo []string

	_, err := exec.LookPath("claude")
	lines = append(lines, row("claude", err == nil, "always", true, "not needed"))
	for _, c := range connect.Connections {
		if c.Program == "" {
			continue
		}
		e := examine(c)
		connected, last := "no", "never"
		if e.current() {
			connected = "yes"
		} else if e.connected() {
			connected = "old"
		}
		if !e.Last.IsZero() {
			last = style.Age(e.Last, now) + " ago"
		}
		lines = append(lines, row(e.Agent, e.Installed, connected, e.current(), last))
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
	_, err = lipgloss.Println(text)
	return err
}
