package connect_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/agent/connect"
	"taskmux/internal/testkit"
)

func TestPsmuxKeys(t *testing.T) {
	keys, err := connect.PsmuxKeys(`C:\my tools\taskmux.exe`)
	if err != nil || !strings.Contains(keys, `"& 'C:/my tools/taskmux.exe' pick"`) {
		t.Fatalf("%q %v", keys, err)
	}
	if _, err := connect.PsmuxKeys(`C:\o'brien\taskmux.exe`); err == nil {
		t.Error("a quote in the path would break the key")
	}
	for _, src := range []string{"", "set -g prefix C-p\n", "set -g a b\r\nbind x y\r\n"} {
		added, changed, err := connect.AddPsmuxKeys([]byte(src), keys)
		if err != nil || !changed {
			t.Fatal(err)
		}
		if _, again, _ := connect.AddPsmuxKeys(added, keys); again {
			t.Errorf("adding twice must do nothing: %q", added)
		}
		moved, changed, _ := connect.AddPsmuxKeys(added, strings.ReplaceAll(keys, "my tools", "new"))
		if !changed || strings.Count(string(moved), "taskmux.exe") != 2 || strings.Contains(string(moved), "my tools") {
			t.Errorf("moved: %q", moved)
		}
		if out, _, _ := connect.RemovePsmuxKeys(added); string(out) != src {
			t.Errorf("removed: %q, want %q", out, src)
		}
	}
	for _, taken := range []string{"bind g x\n", "bind-key -r G x\n", "  bind-key -T prefix g x\n"} {
		if _, _, err := connect.AddPsmuxKeys([]byte(taken), keys); err == nil {
			t.Errorf("%q: your own key would be replaced", taken)
		}
	}
	for _, free := range []string{"bind -n g x\n", "# bind g x\n", "bind-key C-g x\n"} {
		if _, _, err := connect.AddPsmuxKeys([]byte(free), keys); err != nil {
			t.Errorf("%q: %v", free, err)
		}
	}
	testkit.TestData(t)
	file := filepath.Join(t.TempDir(), "psmux.conf")
	t.Setenv("PSMUX_CONFIG_FILE", file)
	os.WriteFile(file, []byte("set -g a b"), 0o600) // no line break at the end
	for _, remove := range []bool{false, true} {
		p, err := connect.PsmuxSetup(remove)
		if err != nil || len(p.Steps) != 1 {
			t.Fatalf("%+v %v", p, err)
		}
		if err := p.Steps[0].Do(); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != "set -g a b" {
		t.Errorf("left %q", b)
	}
}
