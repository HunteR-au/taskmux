package connect_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/testkit"
)

func TestPiPlugin(t *testing.T) {
	runPluginTest(t, connect.PiPlugin, "plugins/pi_test.mjs", 9)
}

func runPluginTest(t *testing.T, plugin, script string, want int) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	data := testkit.TestData(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "plugin.mjs")
	if err := os.WriteFile(file, []byte(connect.PluginFor(plugin, exe)), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, script, file, data)
	time.AfterFunc(50*time.Second, func() { _ = cmd.Process.Kill() })
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "FAIL") || strings.Count(string(out), "ok ") != want {
		t.Errorf("want %s checks: %v\n%s", strconv.Itoa(want), err, out)
	}
}

func TestOpencodePlugin(t *testing.T) {
	runPluginTest(t, connect.OpencodePlugin, "plugins/opencode_test.mjs", 17)
}
