package psmux_test

import (
	"fmt"
	"testing"

	"taskmux/internal/psmux"
)

func TestServersFromFiles(t *testing.T) {
	got := psmux.ServersFromFiles([]string{`C:\h\.psmux\work.port`, `C:\h\.psmux\__warm__.port`, `C:\h\.psmux\dev__a.port`, `C:\h\.psmux\dev____warm__.port`, `C:\h\.psmux\taskmux-dock-12__dock.port`})
	if fmt.Sprintf("%q", got) != `["" "dev"]` {
		t.Errorf("servers = %q", got)
	}
}

func TestChooseClient(t *testing.T) {
	cs := []psmux.Client{{Server: "", Name: "c1", Session: "main", Activity: 10, PID: 0}, {Server: "", Name: "c2", Session: "mine", Activity: 99, PID: 0}, {Server: "", Name: "c3", Session: "side", Activity: 5, PID: 0}, {Server: "dev", Name: "c1", Session: "d", Activity: 100, PID: 0}}
	check := func(want string, got psmux.Client, ok bool) {
		t.Helper()
		if !ok || got.Name != want {
			t.Errorf("got %q ok=%v, want %q", got.Name, ok, want)
		}
	}
	c, ok := psmux.ChooseClient(cs, "", "", "", "mine", true)
	check("c1", c, ok) // not the window we are in, though it is newest
	c, ok = psmux.ChooseClient(cs, "", cs[2].ID(), "", "mine", true)
	check("c3", c, ok)
	c, ok = psmux.ChooseClient(cs[1:2], "", "", "", "mine", true)
	check("c2", c, ok) // ours is the only one
	if _, ok = psmux.ChooseClient(cs, "other", "", "", "", false); ok {
		t.Error("a client of another server cannot be switched")
	}
}
