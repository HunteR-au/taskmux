package doctor

import (
	"strings"

	"taskmux/internal/platform"
)

// DistroCheck is what doctor found out about one distro of WSL.
type DistroCheck struct {
	Name    string
	Running bool
	Put     string // the build of the helper that this taskmux.exe last put there, or ""
	Ours    string // the build that this taskmux.exe carries, or ""
	Asked   bool   // only a running distro that has the helper is asked
	Answer  string // the build that answered
	Err     error  // why it did not answer
	Agents  []Checkup
	Problem string // the last report that failed there
}

// Summary says in a few words how the distro is.
func (d DistroCheck) Summary() string {
	state := "stopped"
	if d.Running {
		state = "running"
	}
	have := d.Put
	if d.Answer != "" {
		have = d.Answer
	}
	switch {
	case d.Put == "":
		return state + ", no helper yet; it is put there when a psmux pane shows this distro"
	case d.Ours == "":
		return state + ", has a helper"
	case have != d.Ours:
		return state + ", has the helper of another build of taskmux.exe"
	}
	return state + ", has the helper of this taskmux.exe"
}

// Advice is what to do about it.
func (d DistroCheck) Advice() []string {
	var todo []string
	if d.Err != nil {
		todo = append(todo, "WSL: "+platform.Clean(d.Err.Error()))
	}
	for _, c := range d.Agents {
		if a := c.Advice(); a != "" {
			todo = append(todo, a)
		}
	}
	return todo
}

// NetworkingLine says how the distros reach Windows, and what that means.
func NetworkingLine(mode string) string {
	switch mode {
	case "":
		return "networking mode unknown"
	case "nat":
		return "networking mode nat: a program in WSL cannot reach a server on Windows through localhost; mirrored mode lets it"
	}
	return "networking mode " + mode
}

// ConfiguredNetworking reads the mode from the text of .wslconfig. Without
// the setting, WSL uses nat.
func ConfiguredNetworking(config string) string {
	section := ""
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.TrimSpace(strings.Trim(line, "[]")))
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && section == "wsl2" && strings.EqualFold(strings.TrimSpace(key), "networkingMode") {
			if v, _, _ := strings.Cut(value, "#"); strings.TrimSpace(v) != "" {
				return strings.ToLower(platform.Clean(v))
			}
		}
	}
	return "nat"
}
