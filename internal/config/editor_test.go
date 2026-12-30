package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/config"
	"taskmux/internal/testkit"
)

func TestEditorSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	for _, c := range []struct {
		text, program string
		inline        bool
	}{
		{`{}`, "", false},
		{`{"editor": {"name": "helix"}}`, "hx", true},
		{`{"editor": {"name": "helix", "open": "window"}}`, "hx", false},
		{`{"editor": {"name": "vim", "open": "inline"}}`, "vim", true},
		{`{"editor": {"name": "vscode"}}`, "code", false},
		{`{"editor": {"name": "vscode", "open": "window"}}`, "code", false},
		{`{"editor": {"name": "vscode", "wsl": "auto"}}`, "code", false},
		{`{"editor": {"name": "vim", "wsl": "never"}}`, "vim", true},
		{`{"editor": {"wsl": "never"}}`, "", false},
	} {
		testkit.Put(t, path, c.text)
		cfg, err := config.UpdateConfig(func(*config.Config) {}) // it has to survive being written
		if err == nil {
			cfg, err = config.LoadConfig()
		}
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		program := ""
		if e := cfg.Editor.Editor(); e != nil {
			program = e.Program
		}
		if program != c.program || cfg.Editor.Inline() != c.inline {
			t.Errorf("%s: %q, inline %v", c.text, program, cfg.Editor.Inline())
		}
	}
	for setting, want := range map[string]bool{"": true, "auto": true, "never": false} {
		if got := (config.EditorConfig{Name: "vim", WSL: setting}).InWSL(); got != want {
			t.Errorf("wsl %q: %v", setting, got)
		}
	}
	for text, want := range map[string]string{
		`{"name": "emacs"}`:                    `one of helix, vim, vscode, not "emacs"`,
		`{"open": "inline"}`:                   "name must be",
		`{"name": "vim", "open": "tab"}`:       `not "tab"`,
		`{"name": "vscode", "open": "inline"}`: "window of its own",
		`{"name": "vim", "wsl": "always"}`:     `wsl must be auto or never, not "always"`,
		`{"wsl": "Ubuntu"}`:                    `not "Ubuntu"`,
	} {
		testkit.Put(t, path, `{"editor": `+text+`}`)
		if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestGitLabSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	testkit.Put(t, path, `{"gitlab": [{"host": "git.example.com"}, {"host": "Ssh.corp.test", "url": "https://code.corp.test/gitlab"}]}`)
	cfg, err := config.UpdateConfig(func(*config.Config) {}) // it has to survive being written
	if err == nil {
		cfg, err = config.LoadConfig()
	}
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := cfg.GitLabFor("ssh.CORP.test"); !ok || g.URL != "https://code.corp.test/gitlab" {
		t.Errorf("got %+v, %v", g, ok)
	}
	if _, ok := cfg.GitLabFor("gitlab.com"); !ok {
		t.Error("gitlab.com is not known")
	}
	if _, ok := cfg.GitLabFor("example.com"); ok {
		t.Error("example.com was taken for a GitLab")
	}
	for text, want := range map[string]string{
		`[{}]`:                                           "host 1: host is missing",
		`[{"host": "https://git.test"}]`:                 "host must be a name",
		`[{"host": "git.test:2222"}]`:                    "host must be a name",
		`[{"host": "a"}, {"host": "A"}]`:                 "A is there twice",
		`[{"host": "a", "url": "a.test"}]`:               "url must be an address",
		`[{"host": "a", "url": "ssh://a"}]`:              "url must be an address",
		`[{"host": "a", "url": "https://me:pw@a.test"}]`: "url must be an address",
		`[{"host": "a", "url": "https://a.test/?x=1"}]`:  "url must be an address",
	} {
		testkit.Put(t, path, `{"gitlab": `+text+`}`)
		if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}
