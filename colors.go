package main

import (
	"fmt"
	"image/color"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The colours of the interface. Each can be changed under "colors" in the
// settings.
var (
	colRed    = lipgloss.Color("#ff7b72")
	colYellow = lipgloss.Color("#f2cc60")
	colGreen  = lipgloss.Color("#7ee787")
	colBlue   = lipgloss.Color("#79b8ff")
	colGrey   = lipgloss.Color("#9297a6")
	colDim    = lipgloss.Color("#9297a6")
	colBright = lipgloss.Color("#ffffff")
	colBand   = lipgloss.Color("#20222b")
	colSelect = lipgloss.Color("#3a3560")
)

var colorParts = map[string]*color.Color{
	"needs_you": &colRed,
	"idle":      &colBlue,
	"working":   &colGreen,
	"unknown":   &colGrey,
	"warning":   &colYellow,
	"text":      &colBright,
	"dim":       &colDim,
	"header":    &colBand,
	"selected":  &colSelect,
}

type agentLook struct {
	short string
	color color.Color
}

var agentLooks = map[string]agentLook{
	"claude":      {"cl", lipgloss.Color("#f0a078")},
	"opencode":    {"oc", lipgloss.Color("#5fd7c4")},
	"codex":       {"cx", lipgloss.Color("#c9a6ff")},
	"pi":          {"pi", lipgloss.Color("#f29ac2")},
	"gemini":      {"ge", lipgloss.Color("#8ab4f8")},
	"copilot":     {"co", lipgloss.Color("#a5d6a7")},
	"cursor":      {"cu", lipgloss.Color("#e0e0a0")},
	"antigravity": {"ag", lipgloss.Color("#ffb74d")},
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

func lookOf(agent string) agentLook {
	if l, ok := agentLooks[agent]; ok {
		return l
	}
	return agentLook{ansi.Truncate(agent, 2, ""), colBright}
}

var (
	hexColor   = regexp.MustCompile(`^#([0-9A-Fa-f]{3}|[0-9A-Fa-f]{6})$`)
	colorNames = []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
)

// parseColor accepts #rrggbb, #rgb, a terminal colour number, the name of a
// terminal colour, or "none" for the terminal's own.
func parseColor(v string) (color.Color, error) {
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
	for _, programs := range []map[string]string{agentPrograms, agentScripts} {
		for _, agent := range programs {
			if agent == name {
				return true
			}
		}
	}
	return false
}

func checkColors(set map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if colorParts[name] == nil && !knownAgent(name) {
			return fmt.Errorf("colors: %q is not an agent or one of %s", name, strings.Join(slices.Sorted(maps.Keys(colorParts)), ", "))
		}
		if _, err := parseColor(set[name]); err != nil {
			return fmt.Errorf("colors: %s: %w", name, err)
		}
	}
	return nil
}

// useColors applies checked settings over the defaults.
func useColors(set map[string]string) {
	for name, c := range colorParts {
		*c = defaultParts[name]
	}
	agentLooks = maps.Clone(defaultLooks)
	for name, v := range set {
		c, err := parseColor(v)
		if err != nil {
			continue
		}
		if part := colorParts[name]; part != nil {
			*part = c
		} else {
			look := lookOf(name)
			look.color = c
			agentLooks[name] = look
		}
	}
}
