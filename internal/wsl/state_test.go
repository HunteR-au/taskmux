package wsl

import (
	"testing"
	"time"
)

func TestParseList(t *testing.T) {
	got := ParseList("\ufeff  NAME                   STATE           VERSION\r\n* docker-desktop-data    Stopped         2\r\n  Ubuntu                 Running         2\r\n  old                    Running         1\r\n")
	want := []Distro{{"docker-desktop-data", true, false, 2}, {"Ubuntu", false, true, 2}, {"old", false, true, 1}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %v, want %v", i, got[i], want[i])
		}
	}
	if got[0].Usable() || !got[1].Usable() || got[2].Usable() {
		t.Error("only a distro of WSL 2 that is not Docker's can hold sessions")
	}
}

func TestAlive(t *testing.T) {
	defer Forget()
	now := time.Now()
	old, fresh := now.Add(-time.Minute), now
	check := func(what string, distro string, pid uint32, start int64, written time.Time, alive, known bool) {
		t.Helper()
		if a, k := Alive(distro, pid, start, written); a != alive || k != known {
			t.Errorf("%s: alive %v known %v, want %v %v", what, a, k, alive, known)
		}
	}
	check("a distro nobody looked at", "Ubuntu", 5, 100, old, false, false)

	Remember(State{Distro: "Ubuntu", At: now, Running: true, Snap: &Snapshot{Procs: []Proc{{PID: 5, Start: 100}}}})
	check("running", "Ubuntu", 5, 100, old, true, true)
	check("its number went to another process", "Ubuntu", 5, 999, old, false, true)
	check("gone", "Ubuntu", 6, 100, old, false, true)
	check("reported after the last look", "Ubuntu", 6, 100, fresh, false, false)

	Remember(State{Distro: "Ubuntu", At: now, Running: true})
	check("the helper did not answer", "Ubuntu", 5, 100, old, false, false)

	Remember(State{Distro: "Ubuntu", At: now})
	check("the distro has stopped", "Ubuntu", 5, 100, old, false, true)
	check("started again since the last look", "Ubuntu", 5, 100, fresh, false, false)
}

func TestUnder(t *testing.T) {
	s := &Snapshot{Distro: "Ubuntu", Procs: []Proc{{PID: 10, Parent: 1}, {PID: 20, Parent: 10}, {PID: 30, Parent: 20}, {PID: 40, Parent: 1}}}
	if !s.Under(30, 10) || !s.Under(10, 10) || s.Under(40, 10) || s.Under(10, 30) {
		t.Error("Under follows parents upwards only")
	}
	if got := s.Windows("/home/u/x"); got != `\\wsl.localhost\Ubuntu\home\u\x` {
		t.Error(got)
	}
	if got := s.Windows("not/full"); got != "not/full" {
		t.Error(got)
	}
}
