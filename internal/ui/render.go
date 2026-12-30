package ui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/agent/connect"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/session"
	"taskmux/internal/ui/style"
)

const (
	MaxWidth  = 140 // of the columns; wider, the time drifts too far away. Bars in the interface go on to the edge
	PipeWidth = 120
	minName   = 16
)

type statusLook struct {
	title, symbol string
	Color         *color.Color
}

var StatusLooks = map[session.Status]statusLook{
	session.NeedsYou: {"NEEDS YOU", "●", &style.Red},
	session.Ready:    {"READY", "◆", &style.Ready},
	session.Idle:     {"IDLE", "○", &style.Blue},
	session.Working:  {"WORKING", "◐", &style.Green},
	session.Unknown:  {"UNKNOWN", "?", &style.Grey},
	session.NoAgent:  {"NO AGENT", "·", &style.Grey},
}

// columns says which optional columns fit.
type columns struct {
	pane, folder, reason, model bool
	Extras
	name, branchWidth int
	tiny              bool // no room for the model at all
}

// Extras are columns that are left out when no row has anything for them.
type Extras struct{ Branch, Changes bool }

func ExtrasOf(rows []*session.Session) (e Extras) {
	for _, s := range rows {
		e.Branch = e.Branch || s.Tree != nil
		e.Changes = e.Changes || s.Changes != git.LineCount{}
	}
	return e
}

const (
	wMark, wNum, wSym, wTime             = 1, 2, 1, 4
	wModel, wShort, wFolder, wPane, wWhy = 14, 8, 14, 14, 20
	wBranch, wBranchMost, wCount         = 16, 32, 5
)

// fitColumns drops columns, least useful first, until the name has room.
func fitColumns(width int, show Extras) columns {
	c := columns{pane: true, folder: true, reason: true, model: true, Extras: show, branchWidth: wBranch}
	for _, drop := range []*bool{&c.pane, &c.folder, &c.Changes, &c.Branch, &c.reason, &c.model, nil} {
		used := wMark + wNum + wTime + 3 // each fixed column plus its gap
		for _, col := range []struct {
			on        bool
			full, alt int
		}{{c.model, wModel, wShort}, {c.folder, wFolder, -1}, {c.pane, wPane, -1}, {c.Branch, wBranch, -1}, {c.Changes, 2*wCount + 1, -1}, {c.reason, wWhy, wSym}} {
			if col.on {
				used += col.full + 1
			} else {
				used += col.alt + 1
			}
		}
		c.name = width - used
		if c.name >= minName || drop == nil {
			break
		}
		*drop = false
	}
	if more := min((c.name-minName)/3, wBranchMost-wBranch); c.Branch && more > 0 {
		c.name -= more
		c.branchWidth += more
	}
	if c.name < wShort {
		c.tiny = true
		c.name += wShort + 1
	}
	c.name = max(c.name, 1)
	return c
}

func RenderRow(s *session.Session, num, width int, selected bool, now time.Time, show Extras) string {
	c := fitColumns(width, show)
	look, agent := StatusLooks[s.Status], style.LookOf(s.Agent)
	mark, bg := "", color.Color(nil)
	if selected {
		mark, bg = ">", style.Select
	}
	numText := ""
	if num > 0 && num < 100 {
		numText = strconv.Itoa(num)
	}
	nameColor := color.Color(style.Bright)
	if s.Hidden != "" {
		nameColor = style.Dim
	}
	cells := []style.Cell{{Text: mark, Width: wMark, Color: style.Bright, Bold: true}, {Text: numText, Width: wNum, Color: style.Dim, Right: true}}
	if !c.reason {
		cells = append(cells, style.Cell{Text: look.symbol, Width: wSym, Color: *look.Color})
	}
	model := wShort
	if c.model {
		model = wModel
	}
	// The colour of the model says which agent is running it.
	cells = append(cells, style.Cell{Text: s.Label(), Width: c.name, Color: nameColor, Bold: s.Hidden == ""})
	if !c.tiny {
		cells = append(cells, style.Cell{Text: s.ModelName(), Width: model, Color: agent.Color})
	}
	if c.folder {
		cells = append(cells, style.Cell{Text: s.Folder(), Width: wFolder, Color: style.Dim})
	}
	if c.Branch {
		cells = append(cells, style.Cell{Text: s.Branch(), Width: c.branchWidth, Color: style.Branch})
	}
	if c.Changes {
		added, deleted := "", ""
		if s.Changes != (git.LineCount{}) {
			added, deleted = "+"+git.Short(s.Changes.Added), "-"+git.Short(s.Changes.Deleted)
		}
		cells = append(cells, style.Cell{Text: added, Width: wCount, Color: style.Green, Right: true}, style.Cell{Text: deleted, Width: wCount, Color: style.Red})
	}
	if c.pane {
		cells = append(cells, style.Cell{Text: s.Location(), Width: wPane, Color: style.Dim})
	}
	if c.reason {
		text := look.symbol + " " + s.StatusText()
		if s.Hidden != "" {
			text = look.symbol + " hidden"
		}
		cells = append(cells, style.Cell{Text: text, Width: wWhy, Color: *look.Color})
	}
	cells = append(cells, style.Cell{Text: style.Age(s.Since, now), Width: wTime, Color: ageColor(s, now), Right: true})
	return style.RenderCells(cells, bg)
}

func RenderHeader(g config.Group, width int, folded, selected bool) string {
	look := StatusLooks[g.Status]
	arrow, bg := "▾", color.Color(style.Band)
	if folded {
		arrow = "▸"
	}
	if selected {
		arrow, bg = ">", style.Select
	}
	text := fmt.Sprintf("%s %s (%d)", arrow, look.title, len(g.Rows))
	return style.Cell{Text: text, Width: width, Color: *look.Color, Bold: true}.Render(bg)
}

func hiddenText(l config.Listing) string {
	if l.Hidden == 0 {
		return ""
	}
	grey := lipgloss.NewStyle().Foreground(style.Dim)
	text := grey.Render(fmt.Sprintf("%d hidden", l.Hidden))
	if l.HiddenNeeds > 0 {
		verb := "need"
		if l.HiddenNeeds == 1 {
			verb = "needs"
		}
		text += " " + lipgloss.NewStyle().Foreground(style.Red).Bold(true).Render(fmt.Sprintf("(%d %s you)", l.HiddenNeeds, verb))
	}
	return text
}

// RenderList is the one-shot output of `taskmux`.
func RenderList(l config.Listing, width int, all bool, now time.Time) string {
	width = min(width, MaxWidth)
	var lines []string
	show := ExtrasOf(l.Rows())
	n := 0
	for _, g := range l.Groups {
		lines = append(lines, RenderHeader(g, width, false, false))
		for _, s := range g.Rows {
			n++
			lines = append(lines, RenderRow(s, n, width, false, now, show))
			if all && s.Hidden != "" {
				why := ansi.Truncate("     hidden by: "+s.Hidden, width, "…")
				lines = append(lines, lipgloss.NewStyle().Foreground(style.Dim).Render(why))
			}
		}
	}
	if n == 0 {
		lines = append(lines, "No agents to show.")
	}
	if hint := connect.SetupHint(l.Rows()...); hint != "" {
		lines = append(lines, "", ansi.Truncate(hint, width, "…"))
	}
	if h := hiddenText(l); h != "" && !all {
		lines = append(lines, "", h+lipgloss.NewStyle().Foreground(style.Dim).Render(" - taskmux --all"))
	}
	return strings.Join(lines, "\n")
}

// ageColor only draws attention to sessions that are waiting for you.
func ageColor(s *session.Session, now time.Time) color.Color {
	if s.Status != session.NeedsYou || s.Since.IsZero() {
		return style.Dim
	}
	switch d := now.Sub(s.Since); {
	case d < 5*time.Minute:
		return style.Green
	case d < 30*time.Minute:
		return style.Yellow
	}
	return style.Red
}
