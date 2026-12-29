package main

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
)

// noteReport remembers when an agent last reported, also after it has closed.
func noteReport(agent string) {
	dir, err := dataDir()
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

// lastReport is zero when the agent never reported.
func lastReport(agent string) time.Time {
	if dir, err := dataDir(); err == nil {
		if info, err := os.Stat(filepath.Join(dir, "last", agent)); err == nil {
			return info.ModTime()
		}
	}
	return time.Time{}
}

// checkup is what doctor found out about one agent.
type checkup struct {
	agent, program, status string
	installed              bool
	last                   time.Time
}

func (c checkup) connected() bool { return strings.HasPrefix(c.status, "connected") }
func (c checkup) current() bool {
	return c.connected() && !strings.HasPrefix(c.status, connectedElsewhere)
}

// advice is what to do about it, or "".
func (c checkup) advice() string {
	switch {
	case c.installed && !c.connected():
		if c.status != notConnected {
			return c.agent + ": " + c.status
		}
		return c.agent + " is not connected; run: taskmux setup " + c.agent
	case !c.installed && c.connected():
		return c.agent + " is connected, but " + c.program + " is not on PATH; to disconnect it, run: taskmux setup --remove " + c.agent
	case !c.connected():
		return ""
	case !c.current():
		return c.agent + " is " + c.status
	case c.last.IsZero() && c.agent == "codex":
		return "codex has not reported yet; trust the hooks with /hooks in Codex, then send a prompt"
	case c.last.IsZero():
		return c.agent + " has not reported yet; restart it if it is running, and send a prompt"
	}
	return ""
}

func examine(c connection) checkup {
	_, err := exec.LookPath(c.program)
	return checkup{agent: c.name, program: c.program, status: c.status(), installed: err == nil, last: lastReport(c.name)}
}

func runDoctor(args []string) error {
	if len(args) > 0 {
		return errors.New("doctor takes no arguments")
	}
	cfg, cfgErr := loadWithCutoff("")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snap := collect(ctx)
	now := time.Now()

	style := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	row := func(agent string, installed bool, connected string, good bool, last string) string {
		yes, col := "no", colDim
		if installed {
			yes, col = "yes", colGreen
		}
		ccol := colDim
		if good {
			ccol = colGreen
		} else if connected != "no" {
			ccol = colYellow
		}
		return renderCells([]cell{
			{text: agent, width: 12, color: lookOf(agent).color}, {text: yes, width: 10, color: col},
			{text: connected, width: 10, color: ccol}, {text: last, width: 24, color: colDim},
		}, nil)
	}
	lines := []string{style(colBright).Bold(true).Render(fmt.Sprintf("%-12s %-10s %-10s %s", "AGENT", "INSTALLED", "CONNECTED", "LAST REPORT"))}
	var todo []string

	_, err := exec.LookPath("claude")
	lines = append(lines, row("claude", err == nil, "always", true, "not needed"))
	for _, c := range connections {
		if c.program == "" {
			continue
		}
		e := examine(c)
		connected, last := "no", "never"
		if e.current() {
			connected = "yes"
		} else if e.connected() {
			connected = "old"
		}
		if !e.last.IsZero() {
			last = age(e.last, now) + " ago"
		}
		lines = append(lines, row(e.agent, e.installed, connected, e.current(), last))
		if a := e.advice(); a != "" {
			todo = append(todo, a)
		}
	}

	item := func(name, value string) { lines = append(lines, fmt.Sprintf("%-12s %s", name, value)) }
	lines = append(lines, "")
	if out, err := exec.LookPath("psmux"); err != nil {
		item("psmux", "not on PATH")
		todo = append(todo, "install psmux, or add it to PATH, to see panes and switch to them")
	} else if b, err := quietCommand(ctx, out, "-V").Output(); err != nil {
		item("psmux", "psmux -V: "+commandError(err))
	} else {
		keys := psmuxStatus()
		version := "version unknown"
		if v := versionNumber.Find(b); v != nil {
			version = string(v)
		}
		item("psmux", fmt.Sprintf("%s, %d panes, %s", version, len(snap.panes), keys))
	}
	if path, err := configPath(); err == nil {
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
	if dir, err := dataDir(); err == nil {
		item("reports", filepath.Join(dir, "sessions"))
		if b, err := os.ReadFile(filepath.Join(dir, "last-report-error.txt")); err == nil {
			item("last problem", strings.TrimSpace(clean(string(b))))
		}
	}
	todo = append(todo, snap.Warnings...)

	lines = append(lines, "")
	for _, t := range todo {
		lines = append(lines, style(colYellow).Render("! ")+t)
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
