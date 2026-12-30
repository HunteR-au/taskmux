package style

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Cell is a piece of a row with a fixed width.
type Cell struct {
	Text  string
	Width int
	Color color.Color
	Bold  bool
	Right bool
}

func (c Cell) Render(bg color.Color) string {
	text := ansi.Truncate(c.Text, c.Width, "…")
	pad := strings.Repeat(" ", max(0, c.Width-ansi.StringWidth(text)))
	if c.Right {
		text = pad + text
	} else {
		text += pad
	}
	st := lipgloss.NewStyle().Bold(c.Bold)
	if c.Color != nil {
		st = st.Foreground(c.Color)
	}
	if bg != nil {
		st = st.Background(bg)
	}
	return st.Render(text)
}

func RenderCells(cells []Cell, bg color.Color) string {
	gap := " "
	if bg != nil {
		gap = lipgloss.NewStyle().Background(bg).Render(" ")
	}
	parts := make([]string, len(cells))
	for i, c := range cells {
		parts[i] = c.Render(bg)
	}
	return strings.Join(parts, gap)
}

func Age(since, now time.Time) string {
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
