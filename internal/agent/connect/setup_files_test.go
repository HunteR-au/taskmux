package connect_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/agent/connect"
	"taskmux/internal/testkit"
)

func TestPluginEntryEditing(t *testing.T) {
	for _, src := range []string{
		"{\n  // my theme\n  \"theme\": \"x\", // keep\n  \"plugin\": [\"a\", [\"b\", {\"k\": 1}],],\n}\n",
		`{"theme":"x"}`, `{"plugin":[]}`, `{}`,
	} {
		added, changed, err := connect.AddPluginEntry([]byte(src), connect.OpencodeEntry)
		if err != nil || !changed {
			t.Fatalf("%s: changed=%v err=%v", src, changed, err)
		}
		if _, list, _, err := connect.PluginEntries(added); err != nil || connect.IndexOfEntry(list, connect.OpencodeEntry) < 0 {
			t.Errorf("not added: %s (%v)", added, err)
		}
		if strings.Contains(src, "// keep") && (!bytes.Contains(added, []byte("// keep")) || !bytes.Contains(added, []byte("// my theme"))) {
			t.Errorf("comments were lost: %s", added)
		}
		if _, again, _ := connect.AddPluginEntry(added, connect.OpencodeEntry); again {
			t.Error("adding twice must do nothing")
		}
		out, changed, err := connect.RemovePluginEntry(added, connect.OpencodeEntry)
		if err != nil || !changed || bytes.Contains(out, []byte("taskmux")) {
			t.Errorf("remove: %s (%v)", out, err)
		}
	}
	for _, bad := range []string{`{"plugin":"x"}`, `{"plugin":`, `[]`} {
		if _, _, err := connect.AddPluginEntry([]byte(bad), connect.OpencodeEntry); err == nil {
			t.Errorf("%s: want an error, not a changed file", bad)
		}
	}
}

func TestSetupAndRemoveLeaveNoTrace(t *testing.T) {
	apply := func(p connect.Plan, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range p.Steps {
			if err := s.Do(); err != nil {
				t.Fatalf("%s: %v", s.Text, err)
			}
		}
	}
	files := func(dir string) string {
		var out []string
		filepath.Walk(dir, func(p string, i os.FileInfo, _ error) error {
			if !i.IsDir() {
				b, _ := os.ReadFile(p)
				out = append(out, p+"="+string(b))
			} else {
				out = append(out, p)
			}
			return nil
		})
		return strings.Join(out, "\n")
	}
	original := "{ // mine\r\n\t\"theme\" :  \"x\" }"
	for name, major := range map[string]int{"existing": 1, "none": 1, "v2": 2} {
		t.Run(name, func(t *testing.T) {
			testkit.TestData(t)
			t.Setenv("OPENCODE_TUI_CONFIG", "")
			dir := t.TempDir()
			cfg := filepath.Join(dir, "tui.json")
			if name == "existing" {
				os.WriteFile(cfg, []byte(original), 0o600)
			}
			before := files(dir)
			apply(connect.PlanOpencode(dir, major))
			if _, err := os.Stat(cfg); (err == nil) != (major == 1) {
				t.Error("only version 1 needs tui.json")
			}
			if p, _ := connect.PlanOpencode(dir, major); len(p.Steps) != 0 {
				t.Errorf("setting up twice should do nothing: %v", p.Steps[0].Text)
			}
			apply(connect.PlanOpencodeRemove(dir))
			if after := files(dir); after != before {
				t.Errorf("before:\n%s\nafter:\n%s", before, after)
			}
		})
	}
	t.Run("edited since", func(t *testing.T) {
		testkit.TestData(t)
		t.Setenv("OPENCODE_TUI_CONFIG", "")
		dir := t.TempDir()
		cfg := filepath.Join(dir, "tui.json")
		apply(connect.PlanOpencode(dir, 1))
		b, _ := os.ReadFile(cfg)
		os.WriteFile(cfg, bytes.Replace(b, []byte("{"), []byte(`{"theme":"new",`), 1), 0o600)
		apply(connect.PlanOpencodeRemove(dir))
		b, _ = os.ReadFile(cfg)
		if !bytes.Contains(b, []byte(`"new"`)) || bytes.Contains(b, []byte("taskmux")) {
			t.Errorf("config = %s", b)
		}
	})
}
