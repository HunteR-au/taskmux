package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The plugin runs `<exe> report`; in tests that is this test program.
func TestMain(m *testing.M) {
	if exe, _ := os.Executable(); filepath.Base(exe) == "psmux.exe" {
		fakePsmux(os.Args[1:])
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == "report" {
		_ = runReport(os.Args[2:], os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func testData(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TASKMUX_DATA", dir)
	for _, v := range []string{"TMUX", "TMUX_PANE", "PSMUX_SESSION"} {
		t.Setenv(v, "")
	}
	return dir
}

func reportJSON(state, extra string) string {
	return fmt.Sprintf(`{"agent":"opencode","pid":%d,"session_id":"s1","state":%q%s}`, os.Getpid(), state, extra)
}

func TestReportRoundTrip(t *testing.T) {
	testData(t)
	t.Setenv("TMUX", "/tmp/psmux-1/dev,1,0")
	t.Setenv("PSMUX_SESSION", "work")
	t.Setenv("TMUX_PANE", "%3")
	send := func(at time.Time, state, extra string) *Session {
		t.Helper()
		if err := report(strings.NewReader(reportJSON(state, extra)), at); err != nil {
			t.Fatal(err)
		}
		got := collectReported()
		if len(got) != 1 {
			t.Fatalf("%s: %d sessions", state, len(got))
		}
		return got[0]
	}
	s := send(t0, "waiting", `,"reason":"question","name":"a\u001b[2Jb","cwd":"C:\\x"`)
	if s.Status != NeedsYou || s.Reason != "question" || s.Name != "a[2Jb" || s.Cwd != `C:\x` {
		t.Errorf("session = %+v", s)
	}
	if s = send(t0.Add(time.Minute), "waiting", ""); !s.Since.Equal(t0) {
		t.Error("repeating a status must not restart its clock")
	}
	if s = send(t0.Add(2*time.Minute), "idle", `,"reason":"left over"`); !s.Since.Equal(t0.Add(2*time.Minute)) || s.Reason != "" {
		t.Errorf("changed status: %+v", s)
	}
	panes := []*Pane{{Session: "work", ID: "%3", PID: 1}, {Server: "dev", Session: "work", ID: "%3", PID: 2}}
	if p := findPane(s, panes, nil, nil); p != panes[1] {
		t.Errorf("pane = %+v", p)
	}
	if err := report(strings.NewReader(reportJSON("ended", "")), t0); err != nil || len(collectReported()) != 0 {
		t.Error("ended must remove the row")
	}
}

func TestReportRejectsBadInput(t *testing.T) {
	dir := testData(t)
	for _, in := range []string{
		``, `[]`, `{"agent":"../../x","pid":1,"state":"idle"}`, `{"agent":"opencode","state":"idle"}`,
		reportJSON("approved", ""), `{"agent":"opencode","pid":4294967290,"state":"idle"}`,
	} {
		if err := report(strings.NewReader(in), t0); err == nil {
			t.Errorf("%s: want an error", in)
		}
		if err := runReport(nil, strings.NewReader(in)); err != nil {
			t.Errorf("%s: the calling agent must not see a failure", in)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*")); len(files) != 0 {
		t.Errorf("files = %v", files)
	}
	if _, err := os.Stat(filepath.Join(dir, "last-report-error.txt")); err != nil {
		t.Error("the problem should be kept for troubleshooting")
	}
}

func TestDeadAndReusedProcessesAreDropped(t *testing.T) {
	dir := filepath.Join(testData(t), "sessions")
	if err := report(strings.NewReader(reportJSON("working", "")), t0); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, fmt.Sprintf("opencode-%d.json", os.Getpid()))
	r, err := readRecord(p)
	if err != nil {
		t.Fatal(err)
	}
	r.Started-- // as if another process had this PID before
	b, _ := json.Marshal(r)
	os.WriteFile(p, b, 0o600)
	os.WriteFile(filepath.Join(dir, "junk.json"), []byte("{"), 0o600)
	if got := collectReported(); len(got) != 0 {
		t.Errorf("got %+v", got[0])
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("the old file should be gone")
	}
}

func TestReportedRowsJoinTheList(t *testing.T) {
	testData(t)
	m := newModel(t, sess("c", Idle, time.Minute))
	a := &Session{Agent: "opencode", ID: "x", PID: 1, Name: "oc1", Status: Working}
	b := &Session{Agent: "opencode", ID: "x", PID: 2, Name: "oc2", Status: Working}
	m.Update(reportedMsg{a, b})
	if names(m.listing) != "c oc1 oc2" {
		t.Fatalf("list = %q", names(m.listing))
	}
	press(m, "end")
	if m.current() != b {
		t.Error("two windows on one session must be separate rows")
	}
	m.Update(reportedMsg{})
	if names(m.listing) != "c" {
		t.Errorf("list = %q", names(m.listing))
	}
}

func TestPluginEntryEditing(t *testing.T) {
	for _, src := range []string{
		"{\n  // my theme\n  \"theme\": \"x\", // keep\n  \"plugin\": [\"a\", [\"b\", {\"k\": 1}],],\n}\n",
		`{"theme":"x"}`, `{"plugin":[]}`, `{}`,
	} {
		added, changed, err := addPluginEntry([]byte(src), opencodeEntry)
		if err != nil || !changed {
			t.Fatalf("%s: changed=%v err=%v", src, changed, err)
		}
		if _, list, _, err := pluginEntries(added); err != nil || indexOfEntry(list, opencodeEntry) < 0 {
			t.Errorf("not added: %s (%v)", added, err)
		}
		if strings.Contains(src, "// keep") && (!bytes.Contains(added, []byte("// keep")) || !bytes.Contains(added, []byte("// my theme"))) {
			t.Errorf("comments were lost: %s", added)
		}
		if _, again, _ := addPluginEntry(added, opencodeEntry); again {
			t.Error("adding twice must do nothing")
		}
		out, changed, err := removePluginEntry(added, opencodeEntry)
		if err != nil || !changed || bytes.Contains(out, []byte("taskmux")) {
			t.Errorf("remove: %s (%v)", out, err)
		}
	}
	for _, bad := range []string{`{"plugin":"x"}`, `{"plugin":`, `[]`} {
		if _, _, err := addPluginEntry([]byte(bad), opencodeEntry); err == nil {
			t.Errorf("%s: want an error, not a changed file", bad)
		}
	}
}

func TestSetupAndRemoveLeaveNoTrace(t *testing.T) {
	apply := func(p plan, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range p.steps {
			if err := s.do(); err != nil {
				t.Fatalf("%s: %v", s.text, err)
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
			testData(t)
			t.Setenv("OPENCODE_TUI_CONFIG", "")
			dir := t.TempDir()
			cfg := filepath.Join(dir, "tui.json")
			if name == "existing" {
				os.WriteFile(cfg, []byte(original), 0o600)
			}
			before := files(dir)
			apply(planOpencode(dir, major))
			if _, err := os.Stat(cfg); (err == nil) != (major == 1) {
				t.Error("only version 1 needs tui.json")
			}
			if p, _ := planOpencode(dir, major); len(p.steps) != 0 {
				t.Errorf("setting up twice should do nothing: %v", p.steps[0].text)
			}
			apply(planOpencodeRemove(dir))
			if after := files(dir); after != before {
				t.Errorf("before:\n%s\nafter:\n%s", before, after)
			}
		})
	}
	t.Run("edited since", func(t *testing.T) {
		testData(t)
		t.Setenv("OPENCODE_TUI_CONFIG", "")
		dir := t.TempDir()
		cfg := filepath.Join(dir, "tui.json")
		apply(planOpencode(dir, 1))
		b, _ := os.ReadFile(cfg)
		os.WriteFile(cfg, bytes.Replace(b, []byte("{"), []byte(`{"theme":"new",`), 1), 0o600)
		apply(planOpencodeRemove(dir))
		b, _ = os.ReadFile(cfg)
		if !bytes.Contains(b, []byte(`"new"`)) || bytes.Contains(b, []byte("taskmux")) {
			t.Errorf("config = %s", b)
		}
	})
}

func TestOpencodePlugin(t *testing.T) {
	runPluginTest(t, opencodePlugin, "plugins/opencode_test.mjs", 17)
}
