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
	for text, want := range map[string]string{
		`{"name": "emacs"}`:                    `one of helix, vim, vscode, not "emacs"`,
		`{"open": "inline"}`:                   "name must be",
		`{"name": "vim", "open": "tab"}`:       `not "tab"`,
		`{"name": "vscode", "open": "inline"}`: "window of its own",
	} {
		testkit.Put(t, path, `{"editor": `+text+`}`)
		if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}
