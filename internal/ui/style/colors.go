// Package style has the colours and table cells.
package style

import (
	"fmt"
	"image/color"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"taskmux/internal/agent/names"
)

// The colours of the interface. Each can be changed under "colors" in the
// settings.
var (
	Red    = lipgloss.Color("#ff7b72")
	Yellow = lipgloss.Color("#f2cc60")
	Green  = lipgloss.Color("#7ee787")
	Blue   = lipgloss.Color("#79b8ff")
	Grey   = lipgloss.Color("#9297a6")
	Dim    = lipgloss.Color("#9297a6")
	Ready  = lipgloss.Color("#f2cc60")
	Branch = lipgloss.Color("#a3b8d9")
	Bright = lipgloss.Color("#ffffff")
	Band   = lipgloss.Color("#20222b")
	Select = lipgloss.Color("#3a3560")
)

var colorParts = map[string]*color.Color{
	"needs_you": &Red,
	"ready":     &Ready,
	"idle":      &Blue,
	"working":   &Green,
	"unknown":   &Grey,
	"warning":   &Yellow,
	"text":      &Bright,
	"branch":    &Branch,
	"dim":       &Dim,
	"header":    &Band,
	"selected":  &Select,
}

type AgentLook struct {
	Color color.Color
}

var agentLooks = map[string]AgentLook{
	"claude":      {lipgloss.Color("#f0a078")},
	"opencode":    {lipgloss.Color("#5fd7c4")},
	"codex":       {lipgloss.Color("#c9a6ff")},
	"pi":          {lipgloss.Color("#f29ac2")},
	"gemini":      {lipgloss.Color("#8ab4f8")},
	"copilot":     {lipgloss.Color("#a5d6a7")},
	"cursor":      {lipgloss.Color("#e0e0a0")},
	"antigravity": {lipgloss.Color("#ffb74d")},
}

var (
	defaultParts = func() map[string]color.Color {
		m := map[string]color.Color{}
		for name, c := range colorParts {
			m[name] = *c
		}
		return m
	}()
	defaultLooks = maps.Clone(agentLooks)
)

func LookOf(agent string) AgentLook {
	if l, ok := agentLooks[agent]; ok {
		return l
	}
	return AgentLook{Bright}
}

var (
	hexColor   = regexp.MustCompile(`^#([0-9A-Fa-f]{3}|[0-9A-Fa-f]{6})$`)
	colorNames = []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
)

// Parse accepts #rrggbb, #rgb, a terminal colour number, the name of a
// terminal colour, or "none" for the terminal's own.
func Parse(v string) (color.Color, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "none" {
		return lipgloss.NoColor{}, nil
	}
	if hexColor.MatchString(v) {
		return lipgloss.Color(v), nil
	}
	if n, err := strconv.ParseUint(v, 10, 8); err == nil {
		return lipgloss.Color(strconv.FormatUint(n, 10)), nil
	}
	name, bright := strings.CutPrefix(v, "bright-")
	if i := slices.Index(colorNames, name); i >= 0 {
		if bright {
			i += 8
		}
		return lipgloss.Color(strconv.Itoa(i)), nil
	}
	return nil, fmt.Errorf("%q is not a colour like #ff7b72, 203, red, bright-red or none", v)
}

func knownAgent(name string) bool {
	if _, ok := defaultLooks[name]; ok {
		return true
	}
	for _, programs := range []map[string]string{names.Programs, names.Scripts} {
		for _, agent := range programs {
			if agent == name {
				return true
			}
		}
	}
	return false
}

func Check(set map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if colorParts[name] == nil && !knownAgent(name) {
			return fmt.Errorf("colors: %q is not an agent or one of %s", name, strings.Join(slices.Sorted(maps.Keys(colorParts)), ", "))
		}
		if _, err := Parse(set[name]); err != nil {
			return fmt.Errorf("colors: %s: %w", name, err)
		}
	}
	return nil
}

// Use applies checked settings over the defaults.
func Use(set map[string]string) {
	for name, c := range colorParts {
		*c = defaultParts[name]
	}
	agentLooks = maps.Clone(defaultLooks)
	for name, v := range set {
		c, err := Parse(v)
		if err != nil {
			continue
		}
		if part := colorParts[name]; part != nil {
			*part = c
		} else {
			look := LookOf(name)
			look.Color = c
			agentLooks[name] = look
		}
	}
}
