package config_test

import (
	"image/color"
	"os"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"taskmux/internal/config"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
	"taskmux/internal/ui/style"
)

func TestColors(t *testing.T) {
	t.Cleanup(func() { style.Use(nil) })
	for in, want := range map[string]color.Color{
		"#FF7b72": lipgloss.Color("#ff7b72"), "#abc": lipgloss.Color("#abc"), "203": lipgloss.Color("203"),
		"red": lipgloss.Color("1"), "Bright-Red": lipgloss.Color("9"), "none": lipgloss.NoColor{},
	} {
		if got, err := style.Parse(in); err != nil || got != want {
			t.Errorf("%s = %v (%v)", in, got, err)
		}
	}
	for _, bad := range []string{"", "#12", "#1234567", "256", "-1", "redd", "bright-", "\x1b[31m"} {
		if c, err := style.Parse(bad); err == nil {
			t.Errorf("%q gave %v", bad, c)
		}
	}

	testkit.TestConfig(t)
	path, _ := config.ConfigPath()
	os.WriteFile(path, []byte(`{"colors":{"needs_you":"magenta","claude":"#010203","goose":"5","header":"none"}}`), 0o600)
	if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(config.Rule{Agent: "x"}) }); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithCutoff("")
	if err != nil || len(cfg.Colors) != 4 || len(cfg.Rules) != 1 {
		t.Fatalf("%+v (%v)", cfg, err)
	}
	if *ui.StatusLooks[session.NeedsYou].Color != lipgloss.Color("5") || style.LookOf("claude") != (style.AgentLook{Color: lipgloss.Color("#010203")}) || style.LookOf("goose").Color != lipgloss.Color("5") {
		t.Error("colours not used")
	}
	header := ui.RenderHeader(config.Group{Status: session.NeedsYou}, 30, false, false)
	if !strings.Contains(header, "\x1b[1;35m") || strings.Contains(header, "48;") {
		t.Errorf("header = %q", header)
	}
	os.WriteFile(path, []byte(`{}`), 0o600)
	if _, err := config.LoadWithCutoff(""); err != nil || *ui.StatusLooks[session.NeedsYou].Color != lipgloss.Color("#ff7b72") || style.LookOf("goose").Color != style.Bright {
		t.Error("taking a colour out must bring back the default")
	}
	for _, bad := range []string{`{"colors":{"needsyou":"red"}}`, `{"colors":{"idle":"rde"}}`} {
		os.WriteFile(path, []byte(bad), 0o600)
		if _, err := config.LoadConfig(); err == nil {
			t.Errorf("%s: want an error", bad)
		}
		if _, err := config.UpdateConfig(func(*config.Config) {}); err == nil {
			t.Error("a file with a mistake must not be overwritten")
		}
	}
}
