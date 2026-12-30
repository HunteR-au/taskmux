package wsl

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"Ubuntu": true, "Ubuntu-24.04": true, "kali-linux": true, "my.distro_1": true, "9front": true,
		strings.Repeat("a", 64): true, strings.Repeat("a", 65): false,
		"": false, ".": false, "..": false, ".hidden": false, "-d": false, "_x": false,
		`a\b`: false, "a/b": false, "a b": false, " Ubuntu": false, "Ubuntu\n": false, "a\x00b": false,
		"a:b": false, "a$": false, "über": false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v", name, got)
		}
	}
}

func TestToWindowsEdges(t *testing.T) {
	for _, c := range []struct{ distro, mount, in, want string }{
		// Slashes at the end, and more than one.
		{"Ubuntu", "", "/home/u/api/", `\\wsl.localhost\Ubuntu\home\u\api`},
		{"Ubuntu", "", "/home/u/api///", `\\wsl.localhost\Ubuntu\home\u\api`},
		{"Ubuntu", "", "/mnt/c/Users/a/", `C:\Users\a`},
		{"Ubuntu", "", "/mnt/c//x", `C:\x`},
		{"Ubuntu", "", "///", `\\wsl.localhost\Ubuntu`},
		// What only looks like a drive.
		{"Ubuntu", "", "/mnt/c2/x", `\\wsl.localhost\Ubuntu\mnt\c2\x`},
		{"Ubuntu", "", "/mnt/1/x", `\\wsl.localhost\Ubuntu\mnt\1\x`},
		{"Ubuntu", "", "/mnt/c.x", `\\wsl.localhost\Ubuntu\mnt\c.x`},
		{"Ubuntu", "", "/mnt/", `\\wsl.localhost\Ubuntu\mnt`},
		{"Ubuntu", "", "/mnt", `\\wsl.localhost\Ubuntu\mnt`},
		{"Ubuntu", "", "/mntc/x", `\\wsl.localhost\Ubuntu\mntc\x`},
		{"Ubuntu", "", "/home/mnt/c/x", `\\wsl.localhost\Ubuntu\home\mnt\c\x`},
		// The mount with and without its last slash, and another one.
		{"Ubuntu", "/mnt", "/mnt/g/work", `G:\work`},
		{"Ubuntu", "/mnt/", "/mnt/g/work", `G:\work`},
		{"Ubuntu", "/win/", "/win/d", `D:\`},
		{"Ubuntu", "/win", "/mnt/d/x", `\\wsl.localhost\Ubuntu\mnt\d\x`},
		{"Ubuntu", "/win", "/window/d/x", `\\wsl.localhost\Ubuntu\window\d\x`},
		{"Ubuntu", "/", "/home/u", `\\wsl.localhost\Ubuntu\home\u`},
		// Names of distros.
		{"Ubuntu-24.04", "", "/home/u", `\\wsl.localhost\Ubuntu-24.04\home\u`},
		{"my.distro_1", "", "/", `\\wsl.localhost\my.distro_1`},
		// ".." stays as it is written: it cannot leave the drive or the share.
		{"Ubuntu", "", "/home/u/../v", `\\wsl.localhost\Ubuntu\home\u\..\v`},
		{"Ubuntu", "", "/mnt/c/Users/../x", `C:\Users\..\x`},
		// Spaces and other characters that Linux allows.
		{"Ubuntu", "", "/home/u/my repo (1)", `\\wsl.localhost\Ubuntu\home\u\my repo (1)`},
		// Not a full path, or a name that cannot be a distro's.
		{"Ubuntu", "", "", ""},
		{"Ubuntu", "", "~/x", ""},
		{"Ubuntu", "", `C:\x`, ""},
		{"Ubuntu", "", "/home/\x00/x", ""},
		{"..", "", "/home", ""},
		{"a/b", "", "/home", ""},
		{"a b", "", "/home", ""},
		{`..\..\server\share`, "", "/home", ""},
		{"Ubuntu\\", "", "/home", ""},
	} {
		if got := ToWindows(c.distro, c.mount, c.in); got != c.want {
			t.Errorf("ToWindows(%q, %q, %q) = %q, want %q", c.distro, c.mount, c.in, got, c.want)
		}
	}
}

func TestFromShare(t *testing.T) {
	for _, c := range []struct {
		in, distro, linux string
		ok                bool
	}{
		{`\\wsl.localhost\Ubuntu\home\u`, "Ubuntu", "/home/u", true},
		{`\\WSL.LOCALHOST\Ubuntu\home\u`, "Ubuntu", "/home/u", true},
		{`\\Wsl$\Ubuntu\home\u`, "Ubuntu", "/home/u", true},
		{`//wsl$/Ubuntu/home/u/`, "Ubuntu", "/home/u", true},
		{`\\wsl.localhost/Ubuntu\home/u`, "Ubuntu", "/home/u", true},
		{`\\wsl.localhost\Ubuntu-24.04\opt\x.y`, "Ubuntu-24.04", "/opt/x.y", true},
		{`\\wsl.localhost\Ubuntu`, "Ubuntu", "/", true},
		{`\\wsl.localhost\Ubuntu\`, "Ubuntu", "/", true},
		{`\\wsl.localhost\Ubuntu\\\`, "Ubuntu", "/", true},
		{`\\wsl.localhost\Ubuntu\home\..\etc`, "Ubuntu", "/home/../etc", true}, // Linux follows it, and stays in the distro
		// The name is kept as it is written: the caller compares it.
		{`\\wsl.localhost\UBUNTU\x`, "UBUNTU", "/x", true},
		// Not a share of WSL.
		{`\\wsl.localhost\`, "", "", false},
		{`\\wsl.localhost`, "", "", false},
		{`\\wsl$`, "", "", false},
		{`\\wsl.localhost\\Ubuntu\x`, "", "", false},
		{`\\wsl.localhost\..\x`, "", "", false},
		{`\\wsl.localhost\a b\x`, "", "", false},
		{`\\wsl.localhost.example.com\Ubuntu\x`, "", "", false},
		{`\\wsl$x\Ubuntu\x`, "", "", false},
		{`\wsl.localhost\Ubuntu\x`, "", "", false},
		{`\\server\share\wsl.localhost\Ubuntu`, "", "", false},
		{`C:\wsl.localhost\Ubuntu`, "", "", false},
		{`/home/u`, "", "", false},
		{``, "", "", false},
	} {
		distro, linux, ok := FromShare(c.in)
		if distro != c.distro || linux != c.linux || ok != c.ok {
			t.Errorf("FromShare(%q) = %q %q %v, want %q %q %v", c.in, distro, linux, ok, c.distro, c.linux, c.ok)
		}
	}
}

func TestToLinuxEdges(t *testing.T) {
	for _, c := range []struct{ distro, mount, in, want string }{
		{"Ubuntu", "", `C:`, "/mnt/c"},
		{"Ubuntu", "", `C:\`, "/mnt/c"},
		{"Ubuntu", "", `C:/`, "/mnt/c"},
		{"Ubuntu", "", `C:\Users\a\\`, "/mnt/c/Users/a"},
		{"Ubuntu", "", `Z:\My Folder\x (1)`, "/mnt/z/My Folder/x (1)"},
		{"Ubuntu", "", `C:\Users\..\x`, "/mnt/c/Users/../x"},
		{"Ubuntu", "/mnt", `G:\work`, "/mnt/g/work"},
		{"Ubuntu", "/win", `G:\work`, "/win/g/work"},
		{"Ubuntu", "/", `G:\`, "/g"},
		// The share, in every spelling, and only this distro's.
		{"Ubuntu", "", `\\WSL.LOCALHOST\UBUNTU\home\u`, "/home/u"},
		{"ubuntu", "", `\\wsl$\Ubuntu\home\u\`, "/home/u"},
		{"Ubuntu-24.04", "", `\\wsl.localhost\Ubuntu-24.04\`, "/"},
		{"Ubuntu", "", `\\wsl.localhost\Ubuntu-24.04\home`, ""},
		{"Ubuntu-24.04", "", `\\wsl.localhost\Ubuntu\home`, ""},
		{"Ubuntu", "/win", `\\wsl.localhost\Ubuntu\mnt\c`, "/mnt/c"}, // the mount says nothing about the share
		// Nothing that a distro can reach.
		{"Ubuntu", "", ``, ""},
		{"Ubuntu", "", `C`, ""},
		{"Ubuntu", "", `1:\x`, ""},
		{"Ubuntu", "", `\x`, ""},
		{"Ubuntu", "", `/mnt/c/x`, ""},
		{"Ubuntu", "", `\\wsl.localhost\..\x`, ""},
		{"Ubuntu", "", `\\?\C:\x`, ""},
	} {
		if got := ToLinux(c.distro, c.mount, c.in); got != c.want {
			t.Errorf("ToLinux(%q, %q, %q) = %q, want %q", c.distro, c.mount, c.in, got, c.want)
		}
	}
}

// What one side makes, the other reads back.
func TestRoundTripEdges(t *testing.T) {
	for _, c := range []struct{ distro, mount, linux string }{
		{"Ubuntu", "", "/"},
		{"Ubuntu", "", "/mnt/c"},
		{"Ubuntu", "", "/mnt/c2/x"},
		{"Ubuntu", "/win", "/win/d/a b"},
		{"Ubuntu", "/", "/c/Users"},
		{"my.distro_1", "", "/srv/x-y/z.d"},
	} {
		w := ToWindows(c.distro, c.mount, c.linux)
		if got := ToLinux(c.distro, c.mount, w); got != c.linux {
			t.Errorf("%q became %q, and came back as %q", c.linux, w, got)
		}
	}
}

func TestHostNames(t *testing.T) {
	for _, d := range []string{"Ubuntu", "Ubuntu-24.04", "wsl:x"} {
		if got := DistroOf(Host(d)); got != d {
			t.Errorf("%q came back as %q", d, got)
		}
	}
	for _, h := range []string{"", "desktop", "background", "WSL:Ubuntu", "shared server"} {
		if got := DistroOf(h); got != "" {
			t.Errorf("DistroOf(%q) = %q", h, got)
		}
	}
	if DistroOf("wsl:") != "" {
		t.Error("a host without a name is no distro")
	}
}

func TestDistroInEdges(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{nil, ""},
		{[]string{}, ""},
		{[]string{"-d", "Ubuntu"}, ""}, // the first one is the program, whatever it says
		{[]string{"wsl.exe", "-d"}, ""},
		{[]string{"wsl.exe", "--distribution"}, ""},
		{[]string{"wsl.exe", "--distribution="}, ""},
		{[]string{"wsl.exe", "--cd"}, ""},
		{[]string{"wsl.exe", "~"}, ""},
		{[]string{"wsl.exe", "-d", "Ubuntu-24.04", "-d", "kali-linux"}, "Ubuntu-24.04"},
		{[]string{"wsl.exe", "--shell-type", "login", "--user", "root", "--distribution=my.distro_1"}, "my.distro_1"},
		{[]string{"wsl.exe", "--cd", "-d", "-d", "Ubuntu"}, "Ubuntu"}, // the folder is called -d
		{[]string{"wsl.exe", "-u", "-d", "x"}, ""},                    // the user is called -d, and x is the command
		{[]string{"wsl.exe", "--exec", "wsl.exe", "-d", "x"}, ""},
		{[]string{"wsl.exe", "--system", "-d", "Ubuntu"}, "Ubuntu"},
		{[]string{"wsl.exe", "--distribution-id", "{a-b}", "-d", "Ubuntu"}, "Ubuntu"},
		{[]string{`C:\Program Files\WSL\wsl.exe`, "-d", "Ubuntu", "--", "bash", "-lc", "goose"}, "Ubuntu"},
		// The name is whatever was typed. Nothing here says that it is safe.
		{[]string{"wsl.exe", "-d", `..\..\x`}, `..\..\x`},
		{[]string{"wsl.exe", "-d", "my distro"}, "my distro"},
		{[]string{"wsl.exe", "--distribution=a/b"}, "a/b"},
	} {
		got := DistroIn(c.argv)
		if got != c.want {
			t.Errorf("DistroIn(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
	for _, hostile := range []string{`..\..\x`, "my distro", "a/b"} {
		if ValidName(hostile) {
			t.Errorf("%q must not pass as the name of a distro", hostile)
		}
	}
}

func TestLauncherEdges(t *testing.T) {
	for _, c := range []struct {
		name, path string
		want       bool
	}{
		{"wsl", "", true}, // a process that cannot be read
		{"bash", "", false},
		{"bash", `C:/Windows/System32/bash.exe`, true},
		{"bash", `C:\WINDOWS\SYSTEM32\BASH.EXE`, true},
		{"bash", `C:\Users\a\AppData\Local\Microsoft\WindowsApps\bash.exe`, true},
		{"bash", `C:\Windows\System32\bash.exe.bak`, false},
		{"bash", `C:\msys64\usr\bin\bash.exe`, false},
		{"bash", `C:\Windows\System32x\bash.exe`, false},
		{"bash", `\\wsl.localhost\Ubuntu\usr\bin\bash`, false},
		{"sh", `C:\Windows\System32\bash.exe`, false},
		{"WSL", `C:\Windows\System32\wsl.exe`, false}, // names come here in lower case
		{"wslhost", `C:\Windows\System32\wslhost.exe`, false},
	} {
		if got := Launcher(c.name, c.path); got != c.want {
			t.Errorf("Launcher(%q, %q) = %v", c.name, c.path, got)
		}
	}
}

func TestParseListEdges(t *testing.T) {
	for in, want := range map[string]int{
		"":                                    0,
		"  NAME      STATE           VERSION": 0,
		"Windows Subsystem for Linux has no installed distributions.\r\n": 0,
		"* Ubuntu-24.04    Running    2\n  my.distro_1  Stopped  2":       2,
		"*Ubuntu Running 2":                           1,
		"  Ubuntu    Installing      2":               1,
		"  Ubuntu    Running":                         0,
		"  Ubuntu    Running    two":                  0,
		"  Ubuntu (Default)    Running    2":          0, // four words: not the list that was asked for
		"\ufeff* Ubuntu Running 2\r\n\r\n\ufeff \r\n": 1,
	} {
		if got := ParseList(in); len(got) != want {
			t.Errorf("%q: %v", in, got)
		}
	}
	got := ParseList("* Ubuntu-24.04    running    2\n  my.distro_1  Stopped  2\n  evil/../x Running 2")
	if len(got) != 3 || !got[0].Default || !got[0].Running || got[0].Name != "Ubuntu-24.04" || got[1].Default || got[1].Running {
		t.Fatalf("got %+v", got)
	}
	if !got[0].Usable() || !got[1].Usable() || got[2].Usable() {
		t.Error("a name that cannot be part of a path is not used")
	}
	if (Distro{Name: "docker-desktop", Version: 2}).Usable() || (Distro{Name: "Ubuntu", Version: 0}).Usable() {
		t.Error("Docker's own distro and one without a version hold no sessions")
	}
}

func TestSnapshotLookups(t *testing.T) {
	s := &Snapshot{Distro: "Ubuntu", Mount: "/win/", Procs: []Proc{{PID: 1}, {PID: 10, Parent: 1}, {PID: 20, Parent: 30}, {PID: 30, Parent: 20}, {PID: 40, Parent: 99}}}
	if s.Proc(10) != &s.Procs[1] || s.Proc(11) != nil || s.Proc(0) != nil {
		t.Error("Proc finds the process by its number")
	}
	for _, c := range []struct {
		pid, top uint32
		want     bool
	}{
		{10, 1, true}, {1, 10, false},
		{20, 1, false}, // two that name each other as parent end the search
		{20, 30, true},
		{40, 99, true},  // the top is not listed, but is named as parent
		{40, 1, false},  // the parent is not listed
		{0, 0, false},   // no process
		{77, 77, true},  // itself, listed or not
		{77, 10, false}, // not listed
	} {
		if got := s.Under(c.pid, c.top); got != c.want {
			t.Errorf("Under(%d, %d) = %v", c.pid, c.top, got)
		}
	}
	if got := s.Windows("/win/c/x"); got != `C:\x` {
		t.Errorf("the snapshot's own mount is used: %q", got)
	}
	if got := s.Windows(""); got != "" {
		t.Errorf("no folder stays none: %q", got)
	}
	if got := (&Snapshot{Distro: "a b"}).Windows("/home/u"); got != "/home/u" {
		t.Errorf("without a name for Windows the folder stays as it is: %q", got)
	}
}
