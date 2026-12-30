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

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/ui"
)

// The plugin runs `<exe> report`; in tests that is this test program.
func TestMain(m *testing.M) {
	if exe, _ := os.Executable(); filepath.Base(exe) == "psmux.exe" {
		fakePsmux(os.Args[1:])
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == "report" {
		_ = report.RunReport(os.Args[2:], os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func reportJSON(state, extra string) string {
	return fmt.Sprintf(`{"agent":"opencode","pid":%d,"session_id":"s1","state":%q%s}`, os.Getpid(), state, extra)
}

func TestReportRoundTrip(t *testing.T) {
	testkit.TestData(t)
	t.Setenv("TMUX", "/tmp/psmux-1/dev,1,0")
	t.Setenv("PSMUX_SESSION", "work")
	t.Setenv("TMUX_PANE", "%3")
	send := func(at time.Time, state, extra string) *session.Session {
		t.Helper()
		if err := report.Report(strings.NewReader(reportJSON(state, extra)), at); err != nil {
			t.Fatal(err)
		}
		got := report.CollectReported()
		if len(got) != 1 {
			t.Fatalf("%s: %d sessions", state, len(got))
		}
		return got[0]
	}
	s := send(t0, "waiting", `,"reason":"question","name":"a\u001b[2Jb","cwd":"C:\\x"`)
	if s.Status != session.NeedsYou || s.Reason != "question" || s.Name != "a[2Jb" || s.Cwd != `C:\x` {
		t.Errorf("session = %+v", s)
	}
	if s = send(t0.Add(time.Minute), "waiting", ""); !s.Since.Equal(t0) {
		t.Error("repeating a status must not restart its clock")
	}
	if s = send(t0.Add(2*time.Minute), "idle", `,"reason":"left over"`); !s.Since.Equal(t0.Add(2*time.Minute)) || s.Reason != "" {
		t.Errorf("changed status: %+v", s)
	}
	panes := []*psmux.Pane{{Session: "work", ID: "%3", PID: 1}, {Server: "dev", Session: "work", ID: "%3", PID: 2}}
	if p := discover.FindPane(s, panes, nil, nil); p != panes[1] {
		t.Errorf("pane = %+v", p)
	}
	if err := report.Report(strings.NewReader(reportJSON("ended", "")), t0); err != nil || len(report.CollectReported()) != 0 {
		t.Error("ended must remove the row")
	}
}

func TestReportRejectsBadInput(t *testing.T) {
	dir := testkit.TestData(t)
	for _, in := range []string{
		``, `[]`, `{"agent":"../../x","pid":1,"state":"idle"}`, `{"agent":"opencode","state":"idle"}`,
		reportJSON("approved", ""), `{"agent":"opencode","pid":4294967290,"state":"idle"}`,
	} {
		if err := report.Report(strings.NewReader(in), t0); err == nil {
			t.Errorf("%s: want an error", in)
		}
		if err := report.RunReport(nil, strings.NewReader(in)); err != nil {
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
	dir := filepath.Join(testkit.TestData(t), "sessions")
	if err := report.Report(strings.NewReader(reportJSON("working", "")), t0); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, fmt.Sprintf("opencode-%d.json", os.Getpid()))
	r, err := report.ReadRecord(p)
	if err != nil {
		t.Fatal(err)
	}
	r.Started-- // as if another process had this PID before
	b, _ := json.Marshal(r)
	os.WriteFile(p, b, 0o600)
	os.WriteFile(filepath.Join(dir, "junk.json"), []byte("{"), 0o600)
	if got := report.CollectReported(); len(got) != 0 {
		t.Errorf("got %+v", got[0])
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("the old file should be gone")
	}
}

func TestReportedRowsJoinTheList(t *testing.T) {
	testkit.TestData(t)
	m := newModel(t, sess("c", session.Idle, time.Minute))
	a := &session.Session{Agent: "opencode", ID: "x", PID: 1, Name: "oc1", Status: session.Working}
	b := &session.Session{Agent: "opencode", ID: "x", PID: 2, Name: "oc2", Status: session.Working}
	m.Update(ui.ReportedMsg{a, b})
	if rowNames(m.Listing) != "c oc1 oc2" {
		t.Fatalf("list = %q", rowNames(m.Listing))
	}
	press(m, "end")
	if m.Current() != b {
		t.Error("two windows on one session must be separate rows")
	}
	m.Update(ui.ReportedMsg{})
	if rowNames(m.Listing) != "c" {
		t.Errorf("list = %q", rowNames(m.Listing))
	}
}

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

func TestOpencodePlugin(t *testing.T) {
	runPluginTest(t, connect.OpencodePlugin, "internal/agent/connect/plugins/opencode_test.mjs", 17)
}
