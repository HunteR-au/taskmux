package connect

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sort"
	"strings"

	"taskmux/internal/agent/names"
)

// Elsewhere is the status of an agent whose hooks run another taskmux than
// this one. In a distro of WSL the program is not called taskmux.exe.
var Elsewhere = elsewhereOn(runtime.GOOS)

func elsewhereOn(system string) string {
	if system == "windows" {
		return names.ConnectedElsewhere
	}
	return strings.Replace(names.ConnectedElsewhere, "taskmux.exe", "taskmux", 1)
}

// Connected tells whether a status is that of an agent with our hooks.
func Connected(status string) bool { return strings.HasPrefix(status, "connected") }

// Current tells whether those hooks run this taskmux.
func Current(status string) bool {
	other, _, _ := strings.Cut(names.ConnectedElsewhere, "taskmux")
	return Connected(status) && !strings.HasPrefix(status, other)
}

// AgentStatus is what setup knows about one agent on this machine.
type AgentStatus struct {
	Agent     string `json:"agent"`
	Program   string `json:"program"`
	Installed bool   `json:"installed"`
	Status    string `json:"status"`
}

// HostStatus is what the helper in a distro of WSL tells doctor.
type HostStatus struct {
	Helper string        `json:"helper,omitempty"` // which build answers
	Agents []AgentStatus `json:"agents"`
}

// Statuses lists every agent that has a program, Claude Code first.
func Statuses() []AgentStatus {
	list := []AgentStatus{{"claude", "claude", Installed("claude"), "always connected"}}
	for _, c := range Connections {
		if c.Program != "" {
			list = append(list, AgentStatus{c.Name, c.Program, Installed(c.Program), c.Status()})
		}
	}
	return list
}

// Installed tells whether a program is where a shell of the user finds it.
func Installed(program string) bool {
	_, err := findProgram(program)
	return err == nil
}

// ParseHostStatus reads the answer of `taskmux setup --json`. A login shell
// may have printed lines of its own before it.
func ParseHostStatus(out []byte) (HostStatus, error) {
	var h HostStatus
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	last := bytes.TrimSpace(lines[len(lines)-1])
	if len(last) == 0 || last[0] != '{' || json.Unmarshal(last, &h) != nil || h.Agents == nil {
		return HostStatus{}, errors.New("gave an answer that cannot be read")
	}
	return h, nil
}

// knownPrograms are the programs that setup and doctor look for.
func knownPrograms() []string {
	list := []string{"claude"}
	for _, p := range names.ConnectPrograms {
		list = append(list, p)
	}
	sort.Strings(list)
	return list
}

// onWindowsDrive tells whether a folder of a distro is on a drive of Windows,
// such as /mnt/c/Users. mount is where the distro has those drives.
func onWindowsDrive(dir, mount string) bool {
	rest, ok := strings.CutPrefix(dir, mount)
	if !ok || mount == "" || rest == "" {
		return false
	}
	letter := rest[0] >= 'a' && rest[0] <= 'z'
	return letter && (len(rest) == 1 || rest[1] == '/')
}

// ownFolders are the folders of PATH in a distro, without the ones that WSL
// adds from Windows. npm puts a script without an ending beside each .cmd
// there, which looks like a program of Linux and is none.
func ownFolders(path, mount string) []string {
	var dirs []string
	for _, dir := range strings.Split(path, ":") {
		if dir != "" && !onWindowsDrive(dir, mount) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// shellAnswer reads what `command -v` printed for the known programs: one
// full path for each that was found. Other lines are the shell's own.
func shellAnswer(out, mount string, known []string) map[string]string {
	found := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		at := strings.LastIndexByte(line, '/')
		if !strings.HasPrefix(line, "/") || onWindowsDrive(line, mount) {
			continue
		}
		if name := line[at+1:]; names.Contains(known, name) && found[name] == "" {
			found[name] = line
		}
	}
	return found
}

// isProgram tells whether a file can be run.
func isProgram(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}
