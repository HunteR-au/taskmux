package connect

import (
	"strings"
	"testing"

	"taskmux/internal/wsl"
)

func TestDistrosToAsk(t *testing.T) {
	list := []wsl.Distro{
		{Name: "Ubuntu", Running: true, Version: 2, Default: true},
		{Name: "kali-linux", Running: true, Version: 2}, // has no helper
		{Name: "Debian", Version: 2},                    // stopped, and stays so
		{Name: "docker-desktop", Running: true, Version: 2},
		{Name: "old", Running: true, Version: 1},
	}
	installed := func(distro string) string {
		if distro == "kali-linux" {
			return ""
		}
		return "abc"
	}
	if got := strings.Join(withHelper(list, installed), " "); got != "Ubuntu" {
		t.Errorf("asked: %q", got)
	}
	for name, want := range map[string]string{
		"Ubuntu": "Ubuntu", "ubuntu": "Ubuntu", "Debian": "Debian",
		"docker-desktop": "", "old": "", "nope": "", "": "",
	} {
		d, err := findDistro(list, name)
		if d.Name != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q (%v)", name, d.Name, err)
		}
	}
	if _, err := findDistro(list, "nope"); !strings.Contains(err.Error(), "only Ubuntu, kali-linux, Debian") {
		t.Errorf("the error should name the distros: %v", err)
	}
	if _, err := findDistro(nil, "Ubuntu"); err == nil {
		t.Error("no distros")
	}
}
