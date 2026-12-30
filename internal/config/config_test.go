package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/config"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

func TestGroupingAndOrder(t *testing.T) {
	cfg := testkit.TestConfig(t)
	noTime := testkit.Sess("w3", session.NeedsYou, 0)
	noTime.Since = time.Time{}
	l := config.BuildListing([]*session.Session{
		testkit.Sess("busy", session.Working, time.Minute), noTime, testkit.Sess("w1", session.NeedsYou, time.Minute),
		testkit.Sess("idle", session.Idle, time.Minute), testkit.Sess("w2", session.NeedsYou, time.Hour),
	}, cfg, config.Filter{}, testkit.T0)
	if got := testkit.RowNames(l); got != "w2 w1 w3 idle busy" {
		t.Errorf("order = %q", got)
	}
	if len(l.Groups) != 3 {
		t.Errorf("empty groups must be left out, got %d groups", len(l.Groups))
	}
}

func TestCutoffHidesOnlyIdle(t *testing.T) {
	cfg := testkit.TestConfig(t)
	old := 20 * time.Hour
	unknown := testkit.Sess("untimed", session.Idle, 0)
	unknown.Since = time.Time{}
	l := config.BuildListing([]*session.Session{
		testkit.Sess("oldidle", session.Idle, old), testkit.Sess("newidle", session.Idle, time.Hour), testkit.Sess("oldwait", session.NeedsYou, old),
		testkit.Sess("oldbusy", session.Working, old), testkit.Sess("oldunknown", session.Unknown, old), unknown,
	}, cfg, config.Filter{}, testkit.T0)
	if got := testkit.RowNames(l); got != "oldwait newidle untimed oldbusy oldunknown" {
		t.Errorf("visible = %q", got)
	}
	if l.Hidden != 1 {
		t.Errorf("hidden = %d", l.Hidden)
	}
}

func TestRulesHideAnyStatusAndAreCounted(t *testing.T) {
	cfg := testkit.TestConfig(t)
	a, b, c := testkit.Sess("Docs pass", session.NeedsYou, time.Minute), testkit.Sess("api", session.Working, time.Minute), testkit.Sess("web", session.Idle, time.Minute)
	b.Cwd, c.Cwd = `C:\src\api\sub`, `C:\src\api2`
	cfg.AddRule(config.Rule{Name: "docs*"})
	cfg.AddRule(config.Rule{Cwd: `c:\SRC\api\`})
	l := config.BuildListing([]*session.Session{a, b, c}, cfg, config.Filter{}, testkit.T0)
	if testkit.RowNames(l) != "web" || l.Hidden != 2 || l.HiddenNeeds != 1 {
		t.Errorf("got %q hidden=%d needs=%d", testkit.RowNames(l), l.Hidden, l.HiddenNeeds)
	}
	l = config.BuildListing([]*session.Session{a, b, c}, cfg, config.Filter{All: true}, testkit.T0)
	if len(l.Rows()) != 3 {
		t.Error("--all must include hidden sessions")
	}
	if !strings.Contains(ansi.Strip(ui.RenderList(config.BuildListing([]*session.Session{a}, cfg, config.Filter{}, testkit.T0), 80, false, testkit.T0)), "1 hidden (1 needs you)") {
		t.Error("footer must report a hidden session that needs you")
	}
}

func TestConfigSurvivesAndIsNeverClobbered(t *testing.T) {
	testkit.TestConfig(t)
	r := config.Rule{Session: "claude/abc", Label: "x"}
	if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(r); c.AddRule(r) }); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig()
	if err != nil || len(cfg.Rules) != 1 || cfg.Rules[0] != r {
		t.Fatalf("rules = %v, err = %v", cfg, err)
	}
	p, _ := config.ConfigPath()
	for _, bad := range []string{`{"rules": [`, `{"rules":[{}]}`, `{"idle_cutoff":"soon"}`} {
		os.WriteFile(p, []byte(bad), 0o600)
		if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(r) }); err == nil {
			t.Errorf("%s: want an error", bad)
		}
		if got, _ := os.ReadFile(p); string(got) != bad {
			t.Errorf("a broken config was overwritten: %s", got)
		}
	}
}

func TestFoldersInSettings(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\src\api`:                         true,
		`c:/src/api`:                         true,
		`\\wsl.localhost\Ubuntu\home\me\api`: true,
		`//wsl.localhost/Ubuntu/home/me/api`: true,
		`\\wsl$\Ubuntu\home\me`:              true,
		`\\server\share`:                     true,
		`src\api`:                            false,
		`\src\api`:                           false,
		`/home/me/api`:                       false,
		`C:api`:                              false,
		`\\wsl.localhost`:                    false,
		`\\\Ubuntu`:                          false,
		``:                                   false,
	} {
		if got := config.FullPath(p); got != want {
			t.Errorf("FullPath(%q) = %v", p, got)
		}
	}
	testkit.TestConfig(t)
	p, _ := config.ConfigPath()
	write := func(text string) (*config.Config, error) {
		os.WriteFile(p, []byte(text), 0o600)
		return config.LoadConfig()
	}
	cfg, err := write(`{"worktrees": "//wsl.localhost/Ubuntu/home/me/wt/{repo}", "projects": {"\\\\wsl$\\Ubuntu\\home\\me\\api": {"agent": "codex"}, "//wsl.localhost/Ubuntu/mnt/g/web/": {"agent": "pi"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	// Both names of the share are one folder, and so is a drive behind it.
	for main, agent := range map[string]string{`\\wsl.localhost\Ubuntu\home\me\api`: "codex", `G:\web`: "pi", `\\wsl.localhost\Debian\home\me\api`: ""} {
		if got := cfg.Project(main).Agent; got != agent {
			t.Errorf("project of %s has agent %q, want %q", main, got, agent)
		}
	}
	for _, bad := range []string{`{"worktrees": "wt"}`, `{"worktrees": "/home/me/wt"}`, `{"projects": {"api": {}}}`, `{"projects": {"/home/me/api": {}}}`} {
		if _, err := write(bad); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	if _, err := write(`{"worktrees": "{main}.wt"}`); err != nil {
		t.Error(err)
	}
}
