package ui_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

// A stand-in for psmux: the test program under the name psmux.exe. It has one
// window, and like psmux 3.4.0 it says nothing when a switch goes to the
// server of a session that the window does not show.
var fakeSessions = []string{"a", "b", "c"}

func fakePsmux(args []string) {
	dir := os.Getenv("FAKE_PSMUX")
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}
	if len(args) > 1 && args[0] == "-L" {
		args = args[2:]
	}
	switch args[0] {
	case "list-panes":
		for i, s := range fakeSessions {
			fmt.Printf("0|0|%%1|@1|%d|11|C:\\src|%s\n", 100+i, s)
		}
	case "list-clients":
		fmt.Printf("tty|1|1|%s\n", read("shown"))
	case "switch-client": // -c <client> -t <session>
		if n, _ := strconv.Atoi(read("ignore")); n > 0 {
			_ = os.WriteFile(filepath.Join(dir, "ignore"), []byte(strconv.Itoa(n-1)), 0o600)
			return
		}
		asked := strings.Split(os.Getenv("TMUX"), ",")
		if len(asked) == 3 && asked[1] == fakePort(read("shown")) {
			_ = os.WriteFile(filepath.Join(dir, "shown"), []byte(args[4]), 0o600)
		}
	}
}

func fakePort(session string) string {
	return strconv.Itoa(5000 + slices.Index(fakeSessions, session))
}

// useFakePsmux puts it on PATH, with its window on session a. ignore makes it
// lose that many switches.
func useFakePsmux(t *testing.T, ignore int) (shown func() string, sessions []*session.Session) {
	t.Helper()
	testkit.TestData(t)
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"psmux.exe": b, "shown": []byte("a"), "ignore": []byte(strconv.Itoa(ignore))}
	for i, s := range fakeSessions {
		files[filepath.Join(".psmux", s+".port")] = []byte(fakePort(s))
		one := testkit.Sess(s, session.Idle, time.Duration(i)*time.Minute)
		one.Pane = &psmux.Pane{Session: s, ID: "%1", WindowID: "@1", PID: uint32(100 + i)}
		sessions = append(sessions, one)
	}
	if err := os.Mkdir(filepath.Join(dir, ".psmux"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_PSMUX", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "shown"))
		return string(b)
	}, sessions
}

// Every switch must work, also when the list has not been refreshed since the
// one before.
func TestSwitchesBetweenRefreshes(t *testing.T) {
	shown, ss := useFakePsmux(t, 0)
	m := newModel(t, ss...)
	m.Snap.Clients = []psmux.Client{{Name: "tty", Session: "a"}}
	for _, i := range []int{1, 2, 0, 2} {
		msg, ok := m.GoTo(ss[i])().(ui.WentMsg)
		if want := fakeSessions[i]; !ok || msg.Err != nil || shown() != want {
			t.Fatalf("to %s: shows %s, %+v", want, shown(), msg)
		}
	}
}

func TestLastChoiceWins(t *testing.T) {
	shown, ss := useFakePsmux(t, 0)
	m := newModel(t, ss...)
	m.Snap.Clients = []psmux.Client{{Name: "tty", Session: "a"}}
	first, last := m.GoTo(ss[1]), m.GoTo(ss[2])
	if msg := last(); msg.(ui.WentMsg).Err != nil || shown() != "c" {
		t.Fatalf("shows %s, %+v", shown(), msg)
	}
	if msg := first(); msg != nil || shown() != "c" {
		t.Errorf("an older choice still counts: shows %s, %+v", shown(), msg)
	}
}

func TestSwitchThatPsmuxLoses(t *testing.T) {
	for _, c := range []struct {
		lost  int
		err   error
		shown string
	}{{1, nil, "b"}, {2, ui.ErrNotSwitched, "a"}} {
		shown, ss := useFakePsmux(t, c.lost)
		_, err := ui.GoTo(context.Background(), ss[1], nil, "", false)
		if !errors.Is(err, c.err) || shown() != c.shown {
			t.Errorf("%d lost: shows %s, %v", c.lost, shown(), err)
		}
	}
}
