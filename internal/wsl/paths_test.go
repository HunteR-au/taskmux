package wsl

import "testing"

func TestToWindows(t *testing.T) {
	for _, c := range []struct{ distro, mount, in, want string }{
		{"Ubuntu", "", "/mnt/g/work/api", `G:\work\api`},
		{"Ubuntu", "", "/mnt/g", `G:\`},
		{"Ubuntu", "", "/mnt/g/", `G:\`},
		{"Ubuntu", "", "/home/u/api", `\\wsl.localhost\Ubuntu\home\u\api`},
		{"Ubuntu", "", "/", `\\wsl.localhost\Ubuntu`},
		{"Ubuntu", "", "/mnt/wsl/x", `\\wsl.localhost\Ubuntu\mnt\wsl\x`}, // not a drive
		{"Ubuntu", "", "/mnt/gg/x", `\\wsl.localhost\Ubuntu\mnt\gg\x`},
		{"Ubuntu", "/", "/c/Users/a", `C:\Users\a`}, // root = / in wsl.conf
		{"Ubuntu", "/win", "/win/d/x", `D:\x`},
		{"Ubuntu", "", "relative/x", ""},
		{`evil\share`, "", "/home", ""},
		{"", "", "/home", ""},
	} {
		if got := ToWindows(c.distro, c.mount, c.in); got != c.want {
			t.Errorf("ToWindows(%q, %q, %q) = %q, want %q", c.distro, c.mount, c.in, got, c.want)
		}
	}
}

func TestToLinux(t *testing.T) {
	for _, c := range []struct{ distro, mount, in, want string }{
		{"Ubuntu", "", `G:\work\api`, "/mnt/g/work/api"},
		{"Ubuntu", "", `G:/work/api/`, "/mnt/g/work/api"},
		{"Ubuntu", "", `g:\`, "/mnt/g"},
		{"Ubuntu", "/", `C:\Users`, "/c/Users"},
		{"Ubuntu", "", `\\wsl.localhost\Ubuntu\home\u`, "/home/u"},
		{"Ubuntu", "", `\\wsl$\ubuntu\home\u`, "/home/u"},
		{"Ubuntu", "", `//wsl.localhost/Ubuntu/home/u`, "/home/u"},
		{"Ubuntu", "", `\\wsl.localhost\Ubuntu`, "/"},
		{"Ubuntu", "", `\\wsl.localhost\kali-linux\home\u`, ""}, // another distro
		{"Ubuntu", "", `\\server\share\x`, ""},
		{"Ubuntu", "", `relative`, ""},
	} {
		if got := ToLinux(c.distro, c.mount, c.in); got != c.want {
			t.Errorf("ToLinux(%q, %q, %q) = %q, want %q", c.distro, c.mount, c.in, got, c.want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, p := range []string{"/home/u/my repo", "/mnt/c/Users/a b", "/opt/x.y/z"} {
		if got := ToLinux("Ubuntu-24.04", "", ToWindows("Ubuntu-24.04", "", p)); got != p {
			t.Errorf("%q came back as %q", p, got)
		}
	}
}

func TestDistroIn(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"wsl.exe"}, ""},
		{[]string{"wsl.exe", "-d", "Ubuntu"}, "Ubuntu"},
		{[]string{"wsl.exe", "--distribution", "kali-linux", "--cd", "~"}, "kali-linux"},
		{[]string{"wsl.exe", "--distribution=Ubuntu"}, "Ubuntu"},
		{[]string{"wsl.exe", "--cd", "/tmp", "-u", "root", "-d", "Ubuntu"}, "Ubuntu"},
		{[]string{"wsl.exe", "~", "-d", "Ubuntu"}, "Ubuntu"},
		{[]string{"wsl.exe", "ls", "-d", "Ubuntu"}, ""},    // -d belongs to ls
		{[]string{"wsl.exe", "-e", "bash", "-d", "x"}, ""}, // -d belongs to bash
		{[]string{"wsl.exe", "--", "ssh", "-d", "x"}, ""},
	} {
		if got := DistroIn(c.argv); got != c.want {
			t.Errorf("DistroIn(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
}

func TestLauncher(t *testing.T) {
	for _, c := range []struct {
		name, path string
		want       bool
	}{
		{"wsl", `C:\Windows\System32\wsl.exe`, true},
		{"wsl", `C:\Program Files\WSL\wsl.exe`, true},
		{"bash", `C:\Windows\System32\bash.exe`, true},
		{"bash", `C:\Program Files\Git\usr\bin\bash.exe`, false},
		{"pwsh", `C:\Program Files\PowerShell\7\pwsh.exe`, false},
	} {
		if got := Launcher(c.name, c.path); got != c.want {
			t.Errorf("Launcher(%q, %q) = %v", c.name, c.path, got)
		}
	}
}
