package connect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/agent/names"
	"taskmux/internal/testkit"
)

func applyPlan(t *testing.T, p Plan, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		if err := s.Do(); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	oldExe = `C:\a\taskmux.exe`
	newExe = `C:\b\taskmux.exe`
)

func TestHookFilesOfOtherAgents(t *testing.T) {
	const mine = `C:\\mine\\nottaskmux.exe report gemini`
	for _, c := range []struct {
		agent    string
		describe func(string) (HookFile, error)
		events   int
		src      string
	}{
		{"gemini", GeminiFile, len(GeminiHooks), "{\n  // mine\n  \"theme\": \"x\",\n  \"hooks\": {\n    \"AfterTool\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"" + mine + "\"}]}],\n  },\n}\n"},
		{"cursor", CursorFile, len(CursorHooks), "{\n  \"version\": 1,\n  \"hooks\": {\n    \"stop\": [{\"command\": \"" + mine + "\"}]\n  }\n}\n"},
	} {
		for _, src := range []string{c.src, "", "{}"} {
			testkit.TestData(t)
			path := filepath.Join(t.TempDir(), "settings.json")
			if src != "" {
				os.WriteFile(path, []byte(src), 0o600)
			}
			run := func(exe string, remove bool) []byte {
				t.Helper()
				f, err := c.describe(exe)
				if err != nil {
					t.Fatal(err)
				}
				p, err := PlanHooks(f, path, remove, "")
				applyPlan(t, p, err)
				b, _ := os.ReadFile(path)
				return b
			}
			run(oldExe, false)
			b := run(newExe, false)
			if n := strings.Count(string(b), `C:\\b\\taskmux.exe report `+c.agent); n != c.events || bytes.Contains(b, []byte(`C:\\a\\`)) {
				t.Errorf("%s: %d hooks in\n%s", c.agent, n, b)
			}
			if src == c.src && !bytes.Contains(b, []byte(mine)) {
				t.Errorf("%s: lost another program's hook\n%s", c.agent, b)
			}
			if src == "" && c.agent == "cursor" && !bytes.Contains(b, []byte(`"version": 1`)) {
				t.Errorf("a new file needs a version\n%s", b)
			}
			if b = run(newExe, true); string(b) != src {
				t.Errorf("%s: removing left %q, want %q", c.agent, b, src)
			}
		}
	}
}

func TestAntigravityFile(t *testing.T) {
	const other = "{\n  // mine\n  \"lint\": {\"Stop\": [{\"type\": \"command\", \"command\": \"x\"}]}\n}\n"
	for _, src := range []string{other, "", "{}"} {
		b, changed, err := AddAntigravity([]byte(src), oldExe)
		if err != nil || !changed {
			t.Fatal(err)
		}
		if _, again, _ := AddAntigravity(b, oldExe); again {
			t.Error("adding twice must do nothing")
		}
		moved, _, err := AddAntigravity(b, newExe)
		if err != nil || strings.Count(string(moved), `C:\\b\\taskmux.exe report antigravity`) != 4 || bytes.Contains(moved, []byte(`C:\\a\\`)) {
			t.Errorf("moved: %s (%v)", moved, err)
		}
		left, changed, err := RemoveAntigravity(moved)
		if err != nil || !changed || bytes.Contains(left, []byte("taskmux")) || strings.Contains(src, "lint") && !bytes.Contains(left, []byte(`"lint": {"Stop"`)) {
			t.Errorf("removed: %s (%v)", left, err)
		}
	}
	for _, bad := range []string{"[]", "{", `"x"`} {
		if _, _, err := AddAntigravity([]byte(bad), oldExe); err == nil {
			t.Errorf("%s: want an error, not a changed file", bad)
		}
	}
}

func TestOwnFiles(t *testing.T) {
	testkit.TestData(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks", "taskmux.json")
	var p Plan
	p.WriteFile(path, CopilotFile(oldExe))
	applyPlan(t, p, nil)
	b, err := os.ReadFile(path)
	if err != nil || !json.Valid(b) || strings.Count(string(b), `"exec"`) != len(CopilotHooks) || bytes.Contains(b, []byte("preToolUse")) {
		t.Errorf("%s (%v)", b, err)
	}
	if got := FileStatus("copilot", path, CopilotFile); !strings.HasPrefix(got, "connected to another") {
		t.Errorf("status of an old file = %q", got)
	}
	p = Plan{}
	p.DeleteFile(path)
	applyPlan(t, p, nil)
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Error("the folder that setup made should be gone")
	}
	if got := FileStatus("copilot", path, CopilotFile); got != names.NotConnected {
		t.Errorf("status = %q", got)
	}
}
