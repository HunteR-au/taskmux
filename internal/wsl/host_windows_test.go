package wsl

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"
)

// wide is text as older versions of wsl.exe write it.
func wide(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func TestText(t *testing.T) {
	list := "  NAME      STATE           VERSION\r\n* Ubuntu    Running         2\r\n"
	for name, c := range map[string]struct {
		in   []byte
		want string
	}{
		"nothing":                  {nil, ""},
		"one byte a character":     {[]byte(list), list},
		"two bytes a character":    {wide(list), list},
		"with a mark at the start": {wide("\ufeff" + list), "\ufeff" + list},
		"not only ASCII":           {wide("Ubuntu-ü 日本 \U0001F600\n"), "Ubuntu-ü 日本 \U0001F600\n"},
		"UTF-8 that is not ASCII":  {[]byte("Ubuntu-ü 日本\n"), "Ubuntu-ü 日本\n"},
		"a byte too many":          {append(wide("ab"), 'c'), "ab"},
		"half a pair":              {[]byte{'a', 0, 0x3d, 0xd8}, "a\ufffd"},
	} {
		if got := string(text(c.in)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// What it gives can be read as the list of distros.
	got := ParseList(string(text(wide("\ufeff" + list))))
	if len(got) != 1 || got[0] != (Distro{"Ubuntu", true, true, 2}) {
		t.Errorf("list = %+v", got)
	}
}

func TestInstalledAndDataDirs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TASKMUX_DATA", dir)
	if got := Installed("Ubuntu"); got != "" {
		t.Errorf("nothing was installed, got %q", got)
	}
	if got := DataDirs(); len(got) != 0 {
		t.Errorf("no folders yet, got %v", got)
	}
	for _, d := range []string{"Ubuntu", "Ubuntu-24.04", "a b", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(dir, "wsl", d, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "wsl", "kali-linux"), nil, 0o600) // a file is no folder of a distro
	os.WriteFile(filepath.Join(dir, "wsl", "Ubuntu", "helper"), []byte("  0123abcd\r\n"), 0o600)
	if got := Installed("Ubuntu"); got != "0123abcd" {
		t.Errorf("Installed = %q", got)
	}
	if got := Installed("Ubuntu-24.04"); got != "" {
		t.Errorf("another distro's helper: %q", got)
	}
	got := DataDirs()
	if len(got) != 2 || got["Ubuntu"] != filepath.Join(dir, "wsl", "Ubuntu") || got["Ubuntu-24.04"] == "" {
		t.Errorf("DataDirs = %v", got)
	}
}

// Install refuses a name before it does anything with it.
func TestInstallRefusesBadNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TASKMUX_DATA", dir)
	for _, name := range []string{"", "..", `..\x`, "a b", "a/b", "-d"} {
		if err := Install(t.Context(), name); err == nil {
			t.Errorf("%q: want an error", name)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("nothing should be written, found %v", left)
	}
}

func TestAliveEdges(t *testing.T) {
	defer Forget()
	now := time.Now()
	Remember(State{Distro: "Ubuntu", At: now, Running: true, Snap: &Snapshot{Procs: []Proc{{PID: 5, Start: 100}}}})
	for name, c := range map[string]struct {
		distro       string
		pid          uint32
		start        int64
		written      time.Time
		alive, known bool
	}{
		"another distro, same process":        {"Ubuntu-24.04", 5, 100, now.Add(-time.Minute), false, false},
		"the name in other letters":           {"ubuntu", 5, 100, now.Add(-time.Minute), false, false},
		"written just before the look":        {"Ubuntu", 6, 100, now.Add(-time.Second), false, false},
		"written well before the look":        {"Ubuntu", 6, 100, now.Add(-3 * time.Second), false, true},
		"written after the look":              {"Ubuntu", 6, 100, now.Add(time.Hour), false, false},
		"a file whose time cannot be read":    {"Ubuntu", 6, 100, time.Time{}, false, true},
		"running, whenever it was written":    {"Ubuntu", 5, 100, time.Time{}, true, true},
		"its number went on, written lately":  {"Ubuntu", 5, 101, now, false, false},
		"its number went on, written earlier": {"Ubuntu", 5, 101, now.Add(-time.Minute), false, true},
	} {
		if a, k := Alive(c.distro, c.pid, c.start, c.written); a != c.alive || k != c.known {
			t.Errorf("%s: alive %v known %v, want %v %v", name, a, k, c.alive, c.known)
		}
	}
}

// Only the number and the start of a process are compared. After a restart of
// WSL both count from the beginning, so a record of before the restart whose
// two numbers come up again counts as running. That takes the same number and
// the same hundredth of a second after the start, so it is left as it is.
func TestAliveCannotTellARestart(t *testing.T) {
	defer Forget()
	now := time.Now()
	// The record is of a process of before the restart; this is another one.
	Remember(State{Distro: "Ubuntu", At: now, Running: true, Snap: &Snapshot{Procs: []Proc{{PID: 412, Start: 2077, Name: "bash"}}}})
	if alive, known := Alive("Ubuntu", 412, 2077, now.Add(-24*time.Hour)); !alive || !known {
		t.Errorf("alive %v known %v: this test describes what Alive does today", alive, known)
	}
}
