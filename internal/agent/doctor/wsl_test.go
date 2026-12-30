package doctor_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/doctor"
	"taskmux/internal/agent/names"
)

func TestDistroSummary(t *testing.T) {
	for _, c := range []struct {
		check doctor.DistroCheck
		want  string
	}{
		{doctor.DistroCheck{Ours: "aa"}, "stopped, no helper yet"},
		{doctor.DistroCheck{Running: true, Ours: "aa"}, "running, no helper yet"},
		{doctor.DistroCheck{Put: "aa", Ours: "aa"}, "stopped, has the helper of this taskmux.exe"},
		{doctor.DistroCheck{Running: true, Put: "aa", Ours: "aa", Answer: "aa"}, "running, has the helper of this taskmux.exe"},
		{doctor.DistroCheck{Running: true, Put: "bb", Ours: "aa"}, "running, has the helper of another build"},
		// Another taskmux.exe has put its own there since.
		{doctor.DistroCheck{Running: true, Put: "aa", Ours: "aa", Answer: "bb"}, "running, has the helper of another build"},
		// A taskmux.exe that was built without the helper cannot compare.
		{doctor.DistroCheck{Running: true, Put: "bb"}, "running, has a helper"},
	} {
		if got := c.check.Summary(); !strings.HasPrefix(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.check, got, c.want)
		}
	}
}

func TestDistroAdvice(t *testing.T) {
	seen := time.Now()
	agent := func(status string, installed bool, last time.Time) doctor.Checkup {
		return doctor.Checkup{Agent: "x", Program: "xx", Status: status, Installed: installed, Last: last, Distro: "Ubuntu"}
	}
	for _, c := range []struct {
		check doctor.DistroCheck
		want  string
	}{
		{doctor.DistroCheck{}, ""},
		{doctor.DistroCheck{Agents: []doctor.Checkup{agent("connected", true, seen)}}, ""},
		{doctor.DistroCheck{Err: errors.New("the helper in Ubuntu: \x1b[31mgone")}, "WSL: the helper in Ubuntu: [31mgone"},
		{doctor.DistroCheck{Agents: []doctor.Checkup{agent(names.NotConnected, true, seen)}}, "Ubuntu: x is not connected; run: taskmux setup --wsl Ubuntu x"},
		{doctor.DistroCheck{Agents: []doctor.Checkup{agent("connected", false, seen)}}, "Ubuntu: x is connected, but xx is not on PATH; to disconnect it, run: taskmux setup --wsl Ubuntu --remove x"},
		// What the helper in a distro says of hooks that run another taskmux.
		{doctor.DistroCheck{Agents: []doctor.Checkup{agent("connected to another taskmux or an older version; run: taskmux setup x", true, seen)}}, "Ubuntu: x is connected to another taskmux or an older version; run: taskmux setup --wsl Ubuntu x"},
		{doctor.DistroCheck{Agents: []doctor.Checkup{agent("connected", true, time.Time{})}}, "Ubuntu: x has not reported yet"},
	} {
		got := strings.Join(c.check.Advice(), "\n")
		if !strings.HasPrefix(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%+v: %q, want %q", c.check, got, c.want)
		}
	}
}

func TestConfiguredNetworking(t *testing.T) {
	for config, want := range map[string]string{
		"":                                      "nat",
		"[wsl2]\nmemory=8GB\n":                  "nat",
		"[wsl2]\r\nnetworkingMode=mirrored\r\n": "mirrored",
		"\ufeff[WSL2]\n  NetworkingMode = Mirrored  # for work\n":              "mirrored",
		"[wsl2]\n# networkingMode=mirrored\n":                                  "nat",
		"[experimental]\nnetworkingMode=mirrored\n":                            "nat",
		"[wsl2]\nnetworkingMode=\n":                                            "nat",
		"[experimental]\nsparseVhd=true\n[wsl2]\nnetworkingMode=virtioproxy\n": "virtioproxy",
	} {
		if got := doctor.ConfiguredNetworking(config); got != want {
			t.Errorf("%q: %q, want %q", config, got, want)
		}
	}
	if line := doctor.NetworkingLine("nat"); !strings.Contains(line, "cannot reach a server on Windows through localhost") {
		t.Errorf("nat: %q", line)
	}
	if line := doctor.NetworkingLine("mirrored"); line != "networking mode mirrored" {
		t.Errorf("mirrored: %q", line)
	}
}

func TestClaudeInADistroNeedsNothing(t *testing.T) {
	c := doctor.Checkup{Agent: "claude", Program: "claude", Status: "always connected", Installed: true, Distro: "Ubuntu"}
	if a := c.Advice(); a != "" {
		t.Errorf("got %q", a)
	}
}
