package wsl

import (
	"strconv"
	"strings"
)

// Distro is a Linux that WSL has.
type Distro struct {
	Name    string
	Default bool
	Running bool
	Version int // of WSL: 1 or 2
}

// Usable tells whether sessions can be in a distro. The ones that Docker
// Desktop keeps for itself have no user to work in.
func (d Distro) Usable() bool {
	return d.Version == 2 && ValidName(d.Name) && !strings.HasPrefix(d.Name, "docker-desktop")
}

// ParseList reads lines such as "* Ubuntu   Running   2".
func ParseList(out string) []Distro {
	var list []Distro
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\ufeff"))
		first := strings.HasPrefix(line, "*")
		f := strings.Fields(strings.TrimPrefix(line, "*"))
		if len(f) != 3 {
			continue
		}
		v, err := strconv.Atoi(f[2])
		if err != nil {
			continue // the heading
		}
		list = append(list, Distro{Name: f[0], Default: first, Running: strings.EqualFold(f[1], "Running"), Version: v})
	}
	return list
}
