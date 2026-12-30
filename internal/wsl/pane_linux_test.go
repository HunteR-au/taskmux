package wsl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/platform"
)

// ownShell is the process of WSL that this test runs below, with everything
// that runs now.
func ownShell(t *testing.T) (table map[uint32]platform.Process, top uint32) {
	t.Helper()
	table, err := platform.Processes()
	if err != nil {
		t.Fatal(err)
	}
	if top = sessionOf(table, uint32(os.Getpid())); top == 0 {
		t.Skip("this test was not started by wsl.exe")
	}
	return table, top
}

// fakeWindows stands in for taskmux.exe: a script that notes how it was
// started and prints what the file answer holds. Nothing of the real helper
// is touched: the home and the temporary folder are the test's own.
type fakeWindows struct {
	t                *testing.T
	calls, answer    string
	exe, home, cache string
}

func newFakeWindows(t *testing.T) *fakeWindows {
	t.Helper()
	dir := t.TempDir()
	f := &fakeWindows{t: t, calls: filepath.Join(dir, "calls"), answer: filepath.Join(dir, "answer"), exe: filepath.Join(dir, "taskmux.exe"), home: t.TempDir()}
	script := fmt.Sprintf("#!/bin/sh\necho \"$* $WSL_INTEROP $(pwd -P)\" >> '%s'\ncat '%s'\nexit $(cat '%s.code')\n", f.calls, f.answer, f.answer)
	if err := os.WriteFile(f.exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", f.home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TASKMUX_DATA", "")
	f.cache = filepath.Join(os.TempDir(), fmt.Sprintf("taskmux-%d", os.Getuid()))
	f.host(platform.HostInfo{Distro: "Ubuntu", Data: dir, Exe: f.exe, Mount: "/mnt/"})
	f.says(`{"server":"dev","session":"work","id":"%3"}`, 0)
	return f
}

func (f *fakeWindows) host(h platform.HostInfo) {
	f.t.Helper()
	file, err := platform.HostFile()
	if err != nil || !strings.HasPrefix(file, f.home) {
		f.t.Fatalf("the helper's own file must not be touched: %q, %v", file, err)
	}
	b, _ := json.Marshal(h)
	os.MkdirAll(filepath.Dir(file), 0o700)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeWindows) says(answer string, code int) {
	f.t.Helper()
	if err := os.WriteFile(f.answer, []byte(answer), 0o600); err != nil {
		f.t.Fatal(err)
	}
	os.WriteFile(f.answer+".code", []byte(fmt.Sprint(code)), 0o600)
}

// asked is how often taskmux.exe was started, and how the last time.
func (f *fakeWindows) asked() (int, string) {
	b, _ := os.ReadFile(f.calls)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] == "" {
		return 0, ""
	}
	return len(lines), lines[len(lines)-1]
}

func (f *fakeWindows) kept() []string {
	found, _ := filepath.Glob(filepath.Join(f.cache, "pane-*"))
	return found
}

func TestSessionOf(t *testing.T) {
	table, top := ownShell(t)
	self := uint32(os.Getpid())
	if !platform.IsUnder(table, self, top) || top == self {
		t.Errorf("the process of WSL is %d, which is not above this test", top)
	}
	if socket := os.Getenv("WSL_INTEROP"); socket != "" && socket != interopSocket(top) {
		t.Errorf("found %s, and WSL says %s", interopSocket(top), socket)
	}
	if sessionOf(table, top) != top {
		t.Error("the process of WSL is its own")
	}
	// A table that somebody made up: only the parents count, and where WSL
	// has a socket.
	const a, b, far = 4000001, 4000002, 4000003
	for name, c := range map[string]struct {
		table map[uint32]platform.Process
		pid   uint32
		want  uint32
	}{
		"a child of it":            {map[uint32]platform.Process{a: {Parent: top}}, a, top},
		"far below it":             {map[uint32]platform.Process{a: {Parent: b}, b: {Parent: far}, far: {Parent: top}}, a, top},
		"below the first process":  {map[uint32]platform.Process{a: {Parent: 1}}, a, 0},
		"a process nobody knows":   {map[uint32]platform.Process{}, a, 0},
		"no process":               {map[uint32]platform.Process{0: {Parent: top}}, 0, 0},
		"the first process":        {map[uint32]platform.Process{1: {Parent: top}}, 1, 0},
		"two that name each other": {map[uint32]platform.Process{a: {Parent: b}, b: {Parent: a}}, a, 0},
		"its own parent":           {map[uint32]platform.Process{a: {Parent: a}}, a, 0},
		"an empty table":           {nil, self, 0},
	} {
		if got := sessionOf(c.table, c.pid); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	// Longer than any real chain: the search gives up.
	long := map[uint32]platform.Process{}
	for i := uint32(0); i < 100; i++ {
		long[a+i] = platform.Process{Parent: a + i + 1}
	}
	long[a+100] = platform.Process{Parent: top}
	if got := sessionOf(long, a); got != 0 {
		t.Errorf("a chain of 100 gave %d", got)
	}
	if got := sessionOf(long, a+60); got != top {
		t.Errorf("a chain of 40 gave %d", got)
	}
}

func TestPaneFinderAsksWindowsOnce(t *testing.T) {
	table, top := ownShell(t)
	self := uint32(os.Getpid())
	started, _ := platform.ProcessStart(top)
	win := newFakeWindows(t)
	want := PaneRef{Server: "dev", Session: "work", ID: "%3"}

	f := NewPaneFinder(table)
	if p := f.Of(self); p == nil || *p != want {
		t.Fatalf("pane = %+v", p)
	}
	// taskmux.exe was started through the socket of this shell, in a folder
	// that Windows knows.
	if n, how := win.asked(); n != 1 || how != "where "+interopSocket(top)+" /" {
		t.Fatalf("asked %d times, last as %q", n, how)
	}
	// Everything below the same shell is in the same pane.
	if p := f.Of(uint32(os.Getppid())); p == nil || *p != want {
		t.Errorf("the parent's pane = %+v", p)
	}
	if p := PaneOf(self); p == nil || *p != want {
		t.Errorf("PaneOf = %+v", p)
	}
	if p := NewPaneFinder(table).Of(self); p == nil || *p != want {
		t.Errorf("the next helper's pane = %+v", p)
	}
	if n, _ := win.asked(); n != 1 {
		t.Errorf("asked %d times for one shell", n)
	}
	cache := filepath.Join(win.cache, fmt.Sprintf("pane-%d-%d", top, started))
	if kept := win.kept(); len(kept) != 1 || kept[0] != cache {
		t.Errorf("kept %v, want %s", kept, cache)
	}
	if st, err := os.Stat(win.cache); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the answers are for this user alone: %v, %v", st, err)
	}
	// What runs below no shell of WSL is in no pane, and nobody is asked.
	for _, pid := range []uint32{0, 1, 4000001} {
		if p := f.Of(pid); p != nil {
			t.Errorf("process %d is in %+v", pid, p)
		}
	}
	if n, _ := win.asked(); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// A shell that wsl.exe opened outside psmux stays outside, so "no pane" is an
// answer to keep as well.
func TestPaneFinderKeepsNoPane(t *testing.T) {
	table, _ := ownShell(t)
	self := uint32(os.Getpid())
	win := newFakeWindows(t)
	win.says("null\n", 0)
	if p := NewPaneFinder(table).Of(self); p != nil {
		t.Fatalf("pane = %+v", p)
	}
	if p := NewPaneFinder(table).Of(self); p != nil {
		t.Fatalf("pane = %+v", p)
	}
	if n, _ := win.asked(); n != 1 || len(win.kept()) != 1 {
		t.Errorf("asked %d times, kept %v", n, win.kept())
	}
}

// When Windows does not answer, it is asked again by the next helper, and not
// again by the same one.
func TestPaneFinderDoesNotKeepFailures(t *testing.T) {
	table, _ := ownShell(t)
	self := uint32(os.Getpid())
	win := newFakeWindows(t)
	for name, c := range map[string]struct {
		answer string
		code   int
	}{
		"it failed":               {`{"server":"dev","session":"work","id":"%3"}`, 1},
		"it said nothing":         {"", 0},
		"it said something else":  {"taskmux: unknown command where\n", 0},
		"it failed with a notice": {"taskmux: not in psmux\n", 2},
	} {
		win.says(c.answer, c.code)
		before, _ := win.asked()
		f := NewPaneFinder(table)
		if p := f.Of(self); p != nil {
			t.Errorf("%s: pane = %+v", name, p)
		}
		if p := f.Of(uint32(os.Getppid())); p != nil {
			t.Errorf("%s: pane = %+v", name, p)
		}
		if n, _ := win.asked(); n != before+1 {
			t.Errorf("%s: one helper asked %d times", name, n-before)
		}
		if p := NewPaneFinder(table).Of(self); p != nil {
			t.Errorf("%s: pane = %+v", name, p)
		}
		if n, _ := win.asked(); n != before+2 || len(win.kept()) != 0 {
			t.Errorf("%s: asked %d times, kept %v", name, n-before, win.kept())
		}
	}
	// Then Windows answers, and that is kept.
	win.says(`{"server":"","session":"work","id":"%1"}`, 0)
	if p := NewPaneFinder(table).Of(self); p == nil || *p != (PaneRef{Session: "work", ID: "%1"}) || len(win.kept()) != 1 {
		t.Errorf("pane = %+v, kept %v", p, win.kept())
	}
}

func TestPaneFinderForgetsClosedShells(t *testing.T) {
	table, top := ownShell(t)
	self := uint32(os.Getpid())
	started, _ := platform.ProcessStart(top)
	win := newFakeWindows(t)
	os.MkdirAll(win.cache, 0o700)
	gone := filepath.Join(win.cache, "pane-4000001-5")
	reused := filepath.Join(win.cache, fmt.Sprintf("pane-%d-%d", top, started+1))
	other := filepath.Join(win.cache, "notes.txt")
	broken := filepath.Join(win.cache, fmt.Sprintf("pane-%d-%d", top, started))
	for _, file := range []string{gone, reused, other} {
		os.WriteFile(file, []byte(`{"server":"old","session":"old","id":"%9"}`), 0o600)
	}
	os.WriteFile(broken, []byte(`{"server":`), 0o600) // half an answer is none
	if p := NewPaneFinder(table).Of(self); p == nil || p.Server != "dev" {
		t.Fatalf("pane = %+v", p)
	}
	if n, _ := win.asked(); n != 1 {
		t.Errorf("asked %d times", n)
	}
	for file, want := range map[string]bool{gone: false, reused: false, other: true, broken: true} {
		if _, err := os.Stat(file); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", filepath.Base(file), err == nil, want)
		}
	}
}

func TestPaneFinderWithoutWindows(t *testing.T) {
	table, _ := ownShell(t)
	self := uint32(os.Getpid())
	win := newFakeWindows(t)
	// The helper was told about the folder, but not where taskmux.exe is.
	win.host(platform.HostInfo{Distro: "Ubuntu", Data: win.home})
	if p := NewPaneFinder(table).Of(self); p != nil {
		t.Errorf("pane = %+v", p)
	}
	// taskmux.exe has gone.
	win.host(platform.HostInfo{Distro: "Ubuntu", Data: win.home, Exe: filepath.Join(win.home, "taskmux.exe")})
	if p := NewPaneFinder(table).Of(self); p != nil {
		t.Errorf("pane = %+v", p)
	}
	// A plain Linux machine.
	t.Setenv("HOME", t.TempDir())
	if p := NewPaneFinder(table).Of(self); p != nil {
		t.Errorf("pane = %+v", p)
	}
	if p := PaneOf(self); p != nil {
		t.Errorf("pane = %+v", p)
	}
	if n, _ := win.asked(); n != 0 || len(win.kept()) != 0 {
		t.Errorf("asked %d times, kept %v", n, win.kept())
	}
}
