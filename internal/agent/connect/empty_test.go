package connect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"taskmux/internal/testkit"
)

func TestRemoveFromAnEmptyFile(t *testing.T) {
	for _, src := range []string{"", " \n"} {
		out, changed, err := RemovePluginEntry([]byte(src), OpencodeEntry)
		if err != nil || changed || string(out) != src {
			t.Errorf("%q: %q, changed %v, %v", src, out, changed, err)
		}
	}
}

func TestHooksThatAreNotAListAreLeftAlone(t *testing.T) {
	f, err := GeminiFile(newExe)
	if err != nil {
		t.Fatal(err)
	}
	src := `{"hooks": {"` + f.sorted()[0] + `": {"mine": true}}}`
	if out, _, err := f.Add([]byte(src)); err == nil || !strings.Contains(err.Error(), "is not a list") {
		t.Errorf("err = %v, out = %s", err, out)
	}
}

func TestRemoveLeavesNoTraceAfterTheFileWasRewritten(t *testing.T) {
	data := testkit.TestData(t)
	path := filepath.Join(t.TempDir(), "hooks.json")
	f, err := CursorFile(newExe)
	if err != nil {
		t.Fatal(err)
	}
	run := func(remove bool) {
		t.Helper()
		p, err := PlanHooks(f, path, remove, "")
		applyPlan(t, p, err)
	}
	note := filepath.Join(data, "setup", "cursor.json")
	run(false)
	// The agent writes its file again, in its own layout.
	b, _ := os.ReadFile(path)
	var all any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	again, _ := json.MarshalIndent(all, "", "\t")
	os.WriteFile(path, again, 0o600)
	run(true)
	if _, err := os.Stat(path); err == nil {
		left, _ := os.ReadFile(path)
		t.Errorf("the file that setup made is still there: %s", left)
	}
	if _, err := os.Stat(note); err == nil {
		t.Error("the note of the setup is still there")
	}

	// You took the hooks out by hand and wrote something of your own.
	run(false)
	os.WriteFile(path, []byte(`{"version": 1, "mine": true}`), 0o600)
	run(true)
	if b, _ := os.ReadFile(path); string(b) != `{"version": 1, "mine": true}` {
		t.Errorf("your file was changed: %s", b)
	}
	if _, err := os.Stat(note); err == nil {
		t.Error("the note stays for good")
	}
}

func TestSetupInAFileWithAByteOrderMark(t *testing.T) {
	testkit.TestData(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	before := "\xef\xbb\xbf{\n  \"theme\": \"x\"\n}\n"
	os.WriteFile(path, []byte(before), 0o600)
	f, err := GeminiFile(newExe)
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanHooks(f, path, false, "")
	applyPlan(t, p, err)
	b, _ := os.ReadFile(path)
	if !bytes.HasPrefix(b, []byte("\xef\xbb\xbf{")) || !bytes.Contains(b, []byte("taskmux.exe report gemini")) {
		t.Fatalf("after setup: %q", b)
	}
	if _, events, _, err := f.Parse(b); err != nil || !f.UpToDate(events) {
		t.Errorf("status cannot read it: %v", err)
	}
	p, err = PlanHooks(f, path, true, "")
	applyPlan(t, p, err)
	if b, _ := os.ReadFile(path); string(b) != before {
		t.Errorf("after remove: %q", b)
	}
}
