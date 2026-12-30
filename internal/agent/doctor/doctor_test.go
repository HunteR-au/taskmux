package doctor_test

import (
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/doctor"
	"taskmux/internal/agent/names"
)

func TestAdvice(t *testing.T) {
	seen := time.Now()
	for _, c := range []struct {
		installed bool
		status    string
		last      time.Time
		want      string
	}{
		{false, names.NotConnected, time.Time{}, ""},
		{true, names.NotConnected, time.Time{}, "x is not connected; run: taskmux setup x"},
		{true, "C:\\f: bad file", time.Time{}, "x: C:\\f: bad file"},
		{true, "connected", time.Time{}, "x has not reported yet"},
		{true, "connected, once you have trusted the hooks in Codex", seen, ""},
		{true, "connected", seen, ""},
		{true, names.ConnectedElsewhere + "; run: taskmux setup x", seen, "x is connected to another"},
		{false, "connected", seen, "x is connected, but xx is not on PATH"},
	} {
		got := doctor.Checkup{Agent: "x", Program: "xx", Status: c.status, Installed: c.installed, Last: c.last}.Advice()
		if !strings.HasPrefix(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
