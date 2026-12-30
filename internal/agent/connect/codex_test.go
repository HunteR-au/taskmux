package connect_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/agent/connect"
	"taskmux/internal/testkit"
)

func TestCodexHooksFile(t *testing.T) {
	file, err := connect.CodexFile(`C:\tools\taskmux.exe`)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`C:\no such dir\taskmux.exe`, `C:\a&b\taskmux.exe`, `C:\a$(b)\taskmux.exe`, `C:\tools\other.exe`} {
		if c, err := connect.PlainExe(bad); err == nil {
			t.Errorf("%s gave %q", bad, c)
		}
	}
	elsewhere, _ := connect.CodexFile(`D:\new\taskmux.exe`)
	const other = `{"type":"command","command":"C:\\x\\nottaskmux.exe report codexx","timeout":5}`
	for _, src := range []string{
		"", "{}", `{"hooks":{}}`,
		"{\n  \"description\": \"mine\",\n  \"hooks\": {\n    \"Stop\": [ { \"hooks\": [ " + other + " ] } ],\n    \"PostToolUse\": [ { \"matcher\": \"Bash\", \"hooks\": [ " + other + " ] } ]\n  }\n}\n",
	} {
		added, changed, err := file.Add([]byte(src))
		if err != nil || !changed || !json.Valid(added) {
			t.Fatalf("%s: %s (%v)", src, added, err)
		}
		_, events, _, _ := file.Parse(added)
		if !file.UpToDate(events) || strings.Count(string(added), "nottaskmux") != strings.Count(src, "nottaskmux") {
			t.Errorf("added: %s", added)
		}
		if _, again, _ := file.Add(added); again {
			t.Error("adding twice must do nothing")
		}
		moved, changed, err := elsewhere.Add(added)
		if err != nil || !changed || bytes.Contains(moved, []byte(`tools`)) || strings.Count(string(moved), `D:\\new`) != len(connect.CodexHooks) {
			t.Errorf("moved: %s (%v)", moved, err)
		}
		removed, changed, err := file.Remove(moved)
		if err != nil || !changed || bytes.Contains(removed, []byte(`taskmux.exe report codex"`)) || strings.Count(string(removed), "nottaskmux") != strings.Count(src, "nottaskmux") {
			t.Errorf("removed: %s (%v)", removed, err)
		}
	}
	// Ours in one group with somebody else's.
	mixed := `{"hooks":{"Stop":[{"hooks":[` + other + `,{"type":"command","command":"C:\\t\\taskmux.exe report codex"}]}]}}`
	if out, _, err := file.Remove([]byte(mixed)); err != nil || string(out) != `{"hooks":{"Stop":[{"hooks":[`+other+`]}]}}` {
		t.Errorf("mixed: %s (%v)", out, err)
	}
	for _, bad := range []string{`{"hooks":[]}`, `{`, `[]`} {
		if _, _, err := file.Add([]byte(bad)); err == nil {
			t.Errorf("%s: want an error, not a changed file", bad)
		}
	}
}

func TestCodexSetupAfterMoving(t *testing.T) {
	apply := func(p connect.Plan, err error) {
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
	original := "{ \"hooks\" : {\r\n } }"
	for _, existing := range []bool{true, false} {
		testkit.TestData(t)
		dir := t.TempDir()
		file := filepath.Join(dir, "hooks.json")
		if existing {
			os.WriteFile(file, []byte(original), 0o600)
		}
		apply(connect.PlanCodex(dir, `C:\a\taskmux.exe`, false))
		apply(connect.PlanCodex(dir, `C:\b\taskmux.exe`, false))
		apply(connect.PlanCodex(dir, `C:\b\taskmux.exe`, true))
		b, err := os.ReadFile(file)
		if existing && string(b) != original || !existing && err == nil {
			t.Errorf("existing=%v: left %q", existing, b)
		}
	}
}
