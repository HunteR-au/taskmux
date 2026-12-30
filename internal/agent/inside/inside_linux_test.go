package inside

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// ownHome gives the test a home of its own, so that the helper that
// taskmux.exe keeps in this distro is not touched.
func ownHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TASKMUX_DATA", "")
	if file, err := platform.HostFile(); err != nil || !strings.HasPrefix(file, home) {
		t.Fatalf("the helper's own file must not be touched: %q, %v", file, err)
	}
	return home
}

// wslpath asks WSL for a name, or skips the test where there is no WSL.
func wslpath(t *testing.T, flag, path string) string {
	t.Helper()
	out, err := exec.Command("wslpath", flag, path).Output()
	if err != nil {
		t.Skip("wslpath does not answer: ", err)
	}
	return strings.TrimRight(string(out), "\r\n")
}

func TestSetHostRefusesWhatTaskmuxWouldNotSend(t *testing.T) {
	home := ownHome(t)
	for name, in := range map[string]string{
		"nothing":            ``,
		"not JSON":           `host`,
		"half of it":         `{"distro":"Ubuntu","data":"C:\\d"`,
		"a list":             `[]`,
		"empty":              `{}`,
		"no distro":          `{"data":"C:\\d","exe":"C:\\t\\taskmux.exe"}`,
		"no folder":          `{"distro":"Ubuntu","exe":"C:\\t\\taskmux.exe"}`,
		"no program":         `{"distro":"Ubuntu","data":"C:\\d"}`,
		"a distro with a \\": `{"distro":"..\\x","data":"C:\\d","exe":"C:\\t\\taskmux.exe"}`,
		"a distro with a /":  `{"distro":"a/b","data":"C:\\d","exe":"C:\\t\\taskmux.exe"}`,
		"a distro of spaces": `{"distro":" ","data":"C:\\d","exe":"C:\\t\\taskmux.exe"}`,
		"numbers for names":  `{"distro":1,"data":2,"exe":3}`,
	} {
		if err := SetHost(strings.NewReader(in)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, ok := platform.Host(); ok {
		t.Error("nothing was to be kept")
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Errorf("the home folder now has %v", left)
	}
}

func TestSetHostKeepsTheNamesOfThisDistro(t *testing.T) {
	home := ownHome(t)
	// Folders of this distro, as Windows names them, so that nothing of
	// Windows is written to.
	data := filepath.Join(t.TempDir(), "data folder")
	exe := filepath.Join(t.TempDir(), "taskmux.exe")
	os.MkdirAll(data, 0o700)
	os.WriteFile(exe, nil, 0o700)
	winData, winExe := wslpath(t, "-w", data), wslpath(t, "-w", exe)
	if wslpath(t, "-u", winData) != data {
		t.Skipf("WSL does not give %q back for %q", data, winData)
	}
	drive := wslpath(t, "-u", `C:\`)
	// taskmux.exe makes the helper's folder when it puts the helper there.
	// SetHost itself does not, and fails without it.
	os.MkdirAll(filepath.Join(home, filepath.Dir(wsl.HelperPath)), 0o700)
	in, _ := json.Marshal(wsl.HostSetup{Distro: "Ubuntu-24.04", Data: winData, Exe: winExe, Helper: "0123abcd"})
	if err := SetHost(strings.NewReader(string(in) + "\n")); err != nil {
		t.Fatal(err)
	}
	h, ok := platform.Host()
	want := platform.HostInfo{Distro: "Ubuntu-24.04", Data: data, Exe: exe, Mount: strings.TrimSuffix(strings.TrimSuffix(drive, "/"), "c"), Helper: "0123abcd"}
	if !ok || h != want {
		t.Fatalf("Host = %+v, want %+v", h, want)
	}
	if !strings.HasPrefix(h.Mount, "/") || !strings.HasSuffix(h.Mount, "/") {
		t.Errorf("mount = %q", h.Mount)
	}
	if got := wsl.ToWindows("Ubuntu", h.Mount, drive+"/Users"); got != `C:\Users` {
		t.Errorf("with the mount %q, %s is %q", h.Mount, drive+"/Users", got)
	}
	if st, err := os.Stat(filepath.Join(data, "sessions")); err != nil || !st.IsDir() {
		t.Errorf("the folder for reports: %v", err)
	}
	if dir, err := platform.DataDir(); err != nil || dir != data {
		t.Errorf("reports go to %q, %v", dir, err)
	}
	file, _ := platform.HostFile()
	if st, err := os.Stat(file); err != nil || !strings.HasPrefix(file, home) || st.Mode().Perm()&0o077 != 0 {
		t.Errorf("%s: %v, %v", file, st, err)
	}
	// Telling it again replaces what it knew.
	in, _ = json.Marshal(wsl.HostSetup{Distro: "Ubuntu", Data: winData, Exe: winExe, Helper: "ffff"})
	if err := SetHost(strings.NewReader(string(in))); err != nil {
		t.Fatal(err)
	}
	if h, _ := platform.Host(); h.Distro != "Ubuntu" || h.Helper != "ffff" {
		t.Errorf("Host = %+v", h)
	}
	// A folder that WSL has no name for changes nothing.
	for name, bad := range map[string]wsl.HostSetup{
		"a folder that is no path": {Distro: "Ubuntu", Data: "data", Exe: winExe},
		"a program that is none":   {Distro: "Ubuntu", Data: winData, Exe: "taskmux.exe"},
	} {
		in, _ = json.Marshal(bad)
		if err := SetHost(strings.NewReader(string(in))); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if h, _ := platform.Host(); h.Distro != "Ubuntu" || h.Helper != "ffff" || h.Data != data {
		t.Errorf("Host = %+v", h)
	}
}

func TestSnapshot(t *testing.T) {
	home := ownHome(t)
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu-test")
	sleep := exec.Command("sleep", "60")
	sleep.Dir = t.TempDir()
	if err := sleep.Start(); err != nil {
		t.Skip(err)
	}
	defer func() {
		sleep.Process.Kill()
		sleep.Wait()
	}()
	snap := Snapshot(t.Context())
	if snap.Distro != "Ubuntu-test" || snap.Home != home || snap.Helper != "" || snap.Mount != "" {
		t.Errorf("snapshot of %q, home %q, helper %q, mount %q", snap.Distro, snap.Home, snap.Helper, snap.Mount)
	}
	self, parent := uint32(os.Getpid()), uint32(os.Getppid())
	if snap.Proc(self) != nil {
		t.Error("the helper does not list itself")
	}
	if p := snap.Proc(parent); p == nil || p.Start == 0 {
		t.Errorf("the parent of this test: %+v", p)
	}
	p := snap.Proc(uint32(sleep.Process.Pid))
	if p == nil {
		t.Fatal("a program that this test started is missing")
	}
	started, _ := platform.ProcessStart(p.PID)
	if p.Parent != self || p.Name != "sleep" || p.Cwd != sleep.Dir || p.Start != started || !slices.Equal(p.Argv, []string{"sleep", "60"}) || p.TTY != platform.Terminal(self) {
		t.Errorf("sleep = %+v", p)
	}
	// Without taskmux.exe nobody knows the panes.
	for _, q := range snap.Procs {
		if q.Pane != nil {
			t.Errorf("%d is in %+v", q.PID, q.Pane)
		}
		if q.PID == 0 || q.Name == "" {
			t.Errorf("a process without a number or a name: %+v", q)
		}
	}
	if !snap.Under(p.PID, self) || snap.Under(parent, p.PID) {
		t.Error("the snapshot has the parents of its processes")
	}
	// It is sent as JSON, and read as the same.
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back wsl.Snapshot
	if err := json.Unmarshal(b, &back); err != nil || len(back.Procs) != len(snap.Procs) || back.Proc(p.PID).Cwd != p.Cwd {
		t.Errorf("read back %d of %d processes, %v", len(back.Procs), len(snap.Procs), err)
	}
	t.Logf("%d processes, %d bytes, Claude Code: %d bytes %q", len(snap.Procs), len(b), len(snap.Claude), snap.ClaudeErr)
}

// With taskmux.exe to ask, what has a terminal below a shell of WSL gets its pane.
func TestSnapshotNamesPanes(t *testing.T) {
	home := ownHome(t)
	if platform.Terminal(uint32(os.Getpid())) == 0 {
		t.Skip("this test has no terminal")
	}
	dir := t.TempDir()
	exe, calls := filepath.Join(dir, "taskmux.exe"), filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\necho '{\"server\":\"dev\",\"session\":\"work\",\"id\":\"%3\"}'\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(platform.HostInfo{Distro: "Ubuntu", Data: dir, Exe: exe, Mount: "/win/", Helper: "0123abcd"})
	file, _ := platform.HostFile()
	if !strings.HasPrefix(file, home) {
		t.Fatal(file)
	}
	os.MkdirAll(filepath.Dir(file), 0o700)
	os.WriteFile(file, b, 0o600)

	sleep := exec.Command("sleep", "60")
	if err := sleep.Start(); err != nil {
		t.Skip(err)
	}
	defer func() {
		sleep.Process.Kill()
		sleep.Wait()
	}()
	snap := Snapshot(t.Context())
	if snap.Helper != "0123abcd" || snap.Mount != "/win/" {
		t.Errorf("helper %q, mount %q", snap.Helper, snap.Mount)
	}
	p := snap.Proc(uint32(sleep.Process.Pid))
	if p == nil || p.Pane == nil || *p.Pane != (wsl.PaneRef{Server: "dev", Session: "work", ID: "%3"}) {
		t.Fatalf("sleep = %+v", p)
	}
	for _, q := range snap.Procs {
		if q.TTY == 0 && q.Pane != nil {
			t.Errorf("%d has no terminal, and is in %+v", q.PID, q.Pane)
		}
	}
	asked, _ := os.ReadFile(calls)
	for _, line := range strings.Split(strings.TrimSpace(string(asked)), "\n") {
		if line != "where" {
			t.Errorf("taskmux.exe was started with %q", line)
		}
	}
	t.Logf("taskmux.exe was asked %d times for %d processes", strings.Count(string(asked), "\n"), len(snap.Procs))
}

func TestToWindows(t *testing.T) {
	home := ownHome(t)
	err := ToWindows([]string{"list"})
	if err == nil || !strings.Contains(err.Error(), "helper") {
		t.Errorf("without taskmux.exe: %v", err)
	}
	dir := t.TempDir()
	exe, calls := filepath.Join(dir, "taskmux.exe"), filepath.Join(dir, "calls")
	os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> '"+calls+"'\n"), 0o755)
	file, _ := platform.HostFile()
	if !strings.HasPrefix(file, home) {
		t.Fatal(file)
	}
	os.MkdirAll(filepath.Dir(file), 0o700)
	// Without a folder to report to, this is no helper of anybody.
	b, _ := json.Marshal(platform.HostInfo{Exe: exe})
	os.WriteFile(file, b, 0o600)
	if err := ToWindows([]string{"list"}); err == nil {
		t.Error("want an error")
	}
	b, _ = json.Marshal(platform.HostInfo{Data: dir, Exe: exe})
	os.WriteFile(file, b, 0o600)
	if err := ToWindows([]string{"go", "my session", ""}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(calls); string(got) != "go|my session||" {
		t.Errorf("taskmux.exe was started with %q", got)
	}
}
