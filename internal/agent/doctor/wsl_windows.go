package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// checkWSL looks at every distro that agents can run in. It starts none: a
// stopped distro is only named.
func checkWSL(ctx context.Context) (mode string, distros []DistroCheck) {
	list, err := wsl.List(ctx)
	if err != nil {
		return "", nil // no WSL
	}
	_, ours, _ := wsl.Helper()
	data := wsl.DataDirs()
	for _, d := range list {
		if !d.Usable() {
			continue
		}
		if d.Running && mode == "" {
			mode = askNetworking(ctx, d.Name)
		}
		c := DistroCheck{Name: d.Name, Running: d.Running, Put: wsl.Installed(d.Name), Ours: ours}
		if dir := data[d.Name]; dir != "" {
			if b, err := os.ReadFile(filepath.Join(dir, "last-report-error.txt")); err == nil {
				c.Problem = strings.TrimSpace(platform.Clean(string(b)))
			}
		}
		if d.Running && c.Put != "" {
			c.Asked = true
			var answer connect.HostStatus
			if answer, c.Err = connect.AskDistro(ctx, d.Name); c.Err == nil {
				c.Answer = answer.Helper
				c.Agents = distroAgents(d.Name, data[d.Name], answer.Agents)
			}
		}
		distros = append(distros, c)
	}
	if mode == "" && len(distros) > 0 {
		home, _ := os.UserHomeDir()
		b, _ := os.ReadFile(filepath.Join(home, ".wslconfig"))
		mode = ConfiguredNetworking(string(b))
	}
	return mode, distros
}

// distroAgents keeps the agents that are installed or connected in a distro.
// When each last reported is in the folder of Windows that the distro
// reports to.
func distroAgents(distro, data string, agents []connect.AgentStatus) []Checkup {
	var list []Checkup
	for _, a := range agents {
		c := Checkup{Agent: platform.Clean(a.Agent), Program: platform.Clean(a.Program), Status: platform.Clean(a.Status), Installed: a.Installed, Distro: distro}
		if !c.Installed && !c.connected() || c.Agent == "claude" && !c.Installed {
			continue
		}
		if st, err := os.Stat(filepath.Join(data, "last", filepath.Base(c.Agent))); err == nil && data != "" {
			c.Last = st.ModTime()
		}
		list = append(list, c)
	}
	return list
}

// askNetworking asks a running distro how WSL reaches Windows. All distros
// share one network, so one answer is for all.
func askNetworking(ctx context.Context, distro string) string {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	out, err := platform.QuietCommand(ctx, bin, "-d", distro, "--cd", "/", "-e", "wslinfo", "--networking-mode").Output()
	if err != nil {
		return ""
	}
	return strings.ToLower(platform.Clean(string(out)))
}
