package main

import (
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

func TestAdvice(t *testing.T) {
	seen := time.Now()
	for _, c := range []struct {
		installed bool
		status    string
		last      time.Time
		want      string
	}{
		{false, notConnected, time.Time{}, ""},
		{true, notConnected, time.Time{}, "x is not connected; run: taskmux setup x"},
		{true, "C:\\f: bad file", time.Time{}, "x: C:\\f: bad file"},
		{true, "connected", time.Time{}, "x has not reported yet"},
		{true, "connected, once you have trusted the hooks in Codex", seen, ""},
		{true, "connected", seen, ""},
		{true, connectedElsewhere + "; run: taskmux setup x", seen, "x is connected to another"},
		{false, "connected", seen, "x is connected, but xx is not on PATH"},
	} {
		got := checkup{agent: "x", program: "xx", status: c.status, installed: c.installed, last: c.last}.advice()
		if !strings.HasPrefix(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestLastReportOutlivesTheSession(t *testing.T) {
	testData(t)
	if !lastReport("gemini").IsZero() {
		t.Fatal("nothing has reported yet")
	}
	sendHook(t, "gemini", "SessionStart", `{"session_id":"a"}`, 1)
	sendHook(t, "gemini", "SessionEnd", `{"session_id":"a"}`, 2)
	if onlyRow() != "none" || time.Since(lastReport("gemini")) > time.Minute {
		t.Errorf("row %q, last %v", onlyRow(), lastReport("gemini"))
	}
}

func TestColors(t *testing.T) {
	t.Cleanup(func() { useColors(nil) })
	for in, want := range map[string]color.Color{
		"#FF7b72": lipgloss.Color("#ff7b72"), "#abc": lipgloss.Color("#abc"), "203": lipgloss.Color("203"),
		"red": lipgloss.Color("1"), "Bright-Red": lipgloss.Color("9"), "none": lipgloss.NoColor{},
	} {
		if got, err := parseColor(in); err != nil || got != want {
			t.Errorf("%s = %v (%v)", in, got, err)
		}
	}
	for _, bad := range []string{"", "#12", "#1234567", "256", "-1", "redd", "bright-", "\x1b[31m"} {
		if c, err := parseColor(bad); err == nil {
			t.Errorf("%q gave %v", bad, c)
		}
	}

	testConfig(t)
	path, _ := configPath()
	os.WriteFile(path, []byte(`{"colors":{"needs_you":"magenta","claude":"#010203","goose":"5","header":"none"}}`), 0o600)
	if _, err := updateConfig(func(c *Config) { c.addRule(Rule{Agent: "x"}) }); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadWithCutoff("")
	if err != nil || len(cfg.Colors) != 4 || len(cfg.Rules) != 1 {
		t.Fatalf("%+v (%v)", cfg, err)
	}
	if *statusLooks[NeedsYou].color != lipgloss.Color("5") || lookOf("claude") != (agentLook{"cl", lipgloss.Color("#010203")}) || lookOf("goose").short != "go" || lookOf("goose").color != lipgloss.Color("5") {
		t.Error("colours not used")
	}
	header := renderHeader(Group{Status: NeedsYou}, 30, false, false)
	if !strings.Contains(header, "\x1b[1;35m") || strings.Contains(header, "48;") {
		t.Errorf("header = %q", header)
	}
	os.WriteFile(path, []byte(`{}`), 0o600)
	if _, err := loadWithCutoff(""); err != nil || *statusLooks[NeedsYou].color != lipgloss.Color("#ff7b72") || lookOf("goose").color != colBright {
		t.Error("taking a colour out must bring back the default")
	}
	for _, bad := range []string{`{"colors":{"needsyou":"red"}}`, `{"colors":{"idle":"rde"}}`} {
		os.WriteFile(path, []byte(bad), 0o600)
		if _, err := loadConfig(); err == nil {
			t.Errorf("%s: want an error", bad)
		}
		if _, err := updateConfig(func(*Config) {}); err == nil {
			t.Error("a file with a mistake must not be overwritten")
		}
	}
}
