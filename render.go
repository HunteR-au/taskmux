package main

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxWidth  = 140 // wider than this, the time column drifts too far away
	pipeWidth = 120
	minName   = 16
)

type statusLook struct {
	title, symbol string
	color         *color.Color
}

var statusLooks = map[Status]statusLook{
	NeedsYou: {"NEEDS YOU", "●", &colRed},
	Ready:    {"READY", "◆", &colReady},
	Idle:     {"IDLE", "○", &colBlue},
	Working:  {"WORKING", "◐", &colGreen},
	Unknown:  {"UNKNOWN", "?", &colGrey},
	NoAgent:  {"NO AGENT", "·", &colGrey},
}

// cell is a piece of a row with a fixed width.
type cell struct {
	text  string
	width int
	color color.Color
	bold  bool
	right bool
}

func (c cell) render(bg color.Color) string {
	text := ansi.Truncate(c.text, c.width, "…")
	pad := strings.Repeat(" ", max(0, c.width-ansi.StringWidth(text)))
	if c.right {
		text = pad + text
	} else {
		text += pad
	}
	st := lipgloss.NewStyle().Bold(c.bold)
	if c.color != nil {
		st = st.Foreground(c.color)
	}
	if bg != nil {
		st = st.Background(bg)
	}
	return st.Render(text)
}

func renderCells(cells []cell, bg color.Color) string {
	gap := " "
	if bg != nil {
		gap = lipgloss.NewStyle().Background(bg).Render(" ")
	}
	parts := make([]string, len(cells))
	for i, c := range cells {
		parts[i] = c.render(bg)
	}
	return strings.Join(parts, gap)
}

// columns says which optional columns fit.
type columns struct {
	pane, folder, reason, model bool
	extras
	name, branchWidth int
	tiny              bool // no room for the model at all
}

// extras are columns that are left out when no row has anything for them.
type extras struct{ branch, changes bool }

func extrasOf(rows []*Session) (e extras) {
	for _, s := range rows {
		e.branch = e.branch || s.Tree != nil
		e.changes = e.changes || s.Changes != lineCount{}
	}
	return e
}

const (
	wMark, wNum, wSym, wTime             = 1, 2, 1, 4
	wModel, wShort, wFolder, wPane, wWhy = 14, 8, 14, 14, 20
	wBranch, wBranchMost, wCount         = 16, 32, 5
)

// fitColumns drops columns, least useful first, until the name has room.
func fitColumns(width int, show extras) columns {
	c := columns{pane: true, folder: true, reason: true, model: true, extras: show, branchWidth: wBranch}
	for _, drop := range []*bool{&c.pane, &c.folder, &c.changes, &c.branch, &c.reason, &c.model, nil} {
		used := wMark + wNum + wTime + 3 // each fixed column plus its gap
		for _, col := range []struct {
			on        bool
			full, alt int
		}{{c.model, wModel, wShort}, {c.folder, wFolder, -1}, {c.pane, wPane, -1}, {c.branch, wBranch, -1}, {c.changes, 2*wCount + 1, -1}, {c.reason, wWhy, wSym}} {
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
	if more := min((c.name-minName)/3, wBranchMost-wBranch); c.branch && more > 0 {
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

func renderRow(s *Session, num, width int, selected bool, now time.Time, show extras) string {
	c := fitColumns(width, show)
	look, agent := statusLooks[s.Status], lookOf(s.Agent)
	mark, bg := "", color.Color(nil)
	if selected {
		mark, bg = ">", colSelect
	}
	numText := ""
	if num > 0 && num < 100 {
		numText = strconv.Itoa(num)
	}
	nameColor := color.Color(colBright)
	if s.Hidden != "" {
		nameColor = colDim
	}
	cells := []cell{{text: mark, width: wMark, color: colBright, bold: true}, {text: numText, width: wNum, color: colDim, right: true}}
	if !c.reason {
		cells = append(cells, cell{text: look.symbol, width: wSym, color: *look.color})
	}
	model := wShort
	if c.model {
		model = wModel
	}
	// The colour of the model says which agent is running it.
	cells = append(cells, cell{text: s.Label(), width: c.name, color: nameColor, bold: s.Hidden == ""})
	if !c.tiny {
		cells = append(cells, cell{text: s.ModelName(), width: model, color: agent.color})
	}
	if c.folder {
		cells = append(cells, cell{text: s.Folder(), width: wFolder, color: colDim})
	}
	if c.branch {
		cells = append(cells, cell{text: s.Branch(), width: c.branchWidth, color: colBranch})
	}
	if c.changes {
		added, deleted := "", ""
		if s.Changes != (lineCount{}) {
			added, deleted = "+"+short(s.Changes.added), "-"+short(s.Changes.deleted)
		}
		cells = append(cells, cell{text: added, width: wCount, color: colGreen, right: true}, cell{text: deleted, width: wCount, color: colRed})
	}
	if c.pane {
		cells = append(cells, cell{text: s.Location(), width: wPane, color: colDim})
	}
	if c.reason {
		text := look.symbol + " " + s.StatusText()
		if s.Hidden != "" {
			text = look.symbol + " hidden"
		}
		cells = append(cells, cell{text: text, width: wWhy, color: *look.color})
	}
	cells = append(cells, cell{text: age(s.Since, now), width: wTime, color: ageColor(s, now), right: true})
	return renderCells(cells, bg)
}

func renderHeader(g Group, width int, folded, selected bool) string {
	look := statusLooks[g.Status]
	arrow, bg := "▾", color.Color(colBand)
	if folded {
		arrow = "▸"
	}
	if selected {
		arrow, bg = ">", colSelect
	}
	text := fmt.Sprintf("%s %s (%d)", arrow, look.title, len(g.Rows))
	return cell{text: text, width: width, color: *look.color, bold: true}.render(bg)
}

func hiddenText(l Listing) string {
	if l.Hidden == 0 {
		return ""
	}
	grey := lipgloss.NewStyle().Foreground(colDim)
	text := grey.Render(fmt.Sprintf("%d hidden", l.Hidden))
	if l.HiddenNeeds > 0 {
		verb := "need"
		if l.HiddenNeeds == 1 {
			verb = "needs"
		}
		text += " " + lipgloss.NewStyle().Foreground(colRed).Bold(true).Render(fmt.Sprintf("(%d %s you)", l.HiddenNeeds, verb))
	}
	return text
}

// renderList is the one-shot output of `taskmux`.
func renderList(l Listing, width int, all bool, now time.Time) string {
	width = min(width, maxWidth)
	var lines []string
	show := extrasOf(l.Rows())
	n := 0
	for _, g := range l.Groups {
		lines = append(lines, renderHeader(g, width, false, false))
		for _, s := range g.Rows {
			n++
			lines = append(lines, renderRow(s, n, width, false, now, show))
			if all && s.Hidden != "" {
				why := ansi.Truncate("     hidden by: "+s.Hidden, width, "…")
				lines = append(lines, lipgloss.NewStyle().Foreground(colDim).Render(why))
			}
		}
	}
	if n == 0 {
		lines = append(lines, "No agents to show.")
	}
	if hint := setupHint(l.Rows()...); hint != "" {
		lines = append(lines, "", ansi.Truncate(hint, width, "…"))
	}
	if h := hiddenText(l); h != "" && !all {
		lines = append(lines, "", h+lipgloss.NewStyle().Foreground(colDim).Render(" - taskmux --all"))
	}
	return strings.Join(lines, "\n")
}

func age(since, now time.Time) string {
	if since.IsZero() {
		return "-"
	}
	d := max(now.Sub(since), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", min(int(d.Hours()/24), 999))
}

// ageColor only draws attention to sessions that are waiting for you.
func ageColor(s *Session, now time.Time) color.Color {
	if s.Status != NeedsYou || s.Since.IsZero() {
		return colDim
	}
	switch d := now.Sub(s.Since); {
	case d < 5*time.Minute:
		return colGreen
	case d < 30*time.Minute:
		return colYellow
	}
	return colRed
}
