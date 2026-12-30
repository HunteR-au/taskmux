package config

import (
	"slices"
)

var DockEdges = []string{"left", "top", "right", "bottom"}

// DockConfig is how the dock was left.
type DockConfig struct {
	Edge    string `json:"edge,omitempty"`
	Columns int    `json:"columns,omitempty"` // on the left or right
	Rows    int    `json:"rows,omitempty"`    // at the top or bottom
}

func (c DockConfig) WithDefaults() DockConfig {
	if !slices.Contains(DockEdges, c.Edge) {
		c.Edge = "left"
	}
	if c.Columns <= 0 {
		c.Columns = 40
	}
	if c.Rows <= 0 {
		c.Rows = 10
	}
	return c
}
