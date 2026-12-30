package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"

	"taskmux/internal/config"
	"taskmux/internal/testkit"
)

func TestSavingKeepsSettingsItDoesNotKnow(t *testing.T) {
	testkit.TestConfig(t)
	p, _ := config.ConfigPath()
	old := `{"$schema": "x", "idle_cutof": "2d", "Idle_Cutoff": "3h", "future": {"a": [1, "<b> && c"]}, "folded": ["idle"]}`
	os.WriteFile(p, []byte(old), 0o600)
	if _, err := config.UpdateConfig(func(c *config.Config) { c.Folded = nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	var all map[string]json.RawMessage
	if err := json.Unmarshal(got, &all); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	var future bytes.Buffer
	_ = json.Compact(&future, all["future"])
	if string(all["$schema"]) != `"x"` || string(all["idle_cutof"]) != `"2d"` || future.String() != `{"a":[1,"<b> && c"]}` {
		t.Errorf("settings of others were lost or changed: %s", got)
	}
	if _, ok := all["folded"]; ok {
		t.Errorf("a setting that was cleared came back: %s", got)
	}
	if _, ok := all["Idle_Cutoff"]; ok || string(all["idle_cutoff"]) != `"3h"` {
		t.Errorf("a known setting is there twice: %s", got)
	}
	if cfg, err := config.LoadConfig(); err != nil || cfg.IdleCutoff != "3h" {
		t.Errorf("it does not load again: %v", err)
	}
	// A second save changes nothing more.
	if _, err := config.UpdateConfig(func(*config.Config) {}); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(p); !bytes.Equal(again, got) {
		t.Errorf("first:\n%s\nsecond:\n%s", got, again)
	}
}

func TestSettingsWithAByteOrderMark(t *testing.T) {
	testkit.TestConfig(t)
	p, _ := config.ConfigPath()
	os.WriteFile(p, []byte("\xef\xbb\xbf{\"idle_cutoff\": \"2d\", \"mine\": 1}"), 0o600)
	if cfg, err := config.LoadConfig(); err != nil || cfg.IdleCutoff != "2d" {
		t.Fatalf("load: %v", err)
	}
	if _, err := config.UpdateConfig(func(c *config.Config) { c.Folded = []string{"idle"} }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if cfg, err := config.LoadConfig(); err != nil || cfg.IdleCutoff != "2d" || !bytes.Contains(b, []byte(`"mine": 1`)) {
		t.Errorf("after a save: %v, %s", err, b)
	}
}

func TestSavesAtTheSameMomentAllCount(t *testing.T) {
	testkit.TestConfig(t)
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(config.Rule{Name: fmt.Sprint("r", i)}) }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if cfg, err := config.LoadConfig(); err != nil || len(cfg.Rules) != n {
		t.Errorf("%d of %d rules are in the file (%v)", len(cfg.Rules), n, err)
	}
}
