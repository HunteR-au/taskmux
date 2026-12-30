package report_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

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
	s := send(testkit.T0, "waiting", `,"reason":"question","name":"a\u001b[2Jb","cwd":"C:\\x"`)
	if s.Status != session.NeedsYou || s.Reason != "question" || s.Name != "a[2Jb" || s.Cwd != `C:\x` {
		t.Errorf("session = %+v", s)
	}
	if s = send(testkit.T0.Add(time.Minute), "waiting", ""); !s.Since.Equal(testkit.T0) {
		t.Error("repeating a status must not restart its clock")
	}
	if s = send(testkit.T0.Add(2*time.Minute), "idle", `,"reason":"left over"`); !s.Since.Equal(testkit.T0.Add(2*time.Minute)) || s.Reason != "" {
		t.Errorf("changed status: %+v", s)
	}
	panes := []*psmux.Pane{{Session: "work", ID: "%3", PID: 1}, {Server: "dev", Session: "work", ID: "%3", PID: 2}}
	if p := discover.FindPane(s, panes, nil, nil); p != panes[1] {
		t.Errorf("pane = %+v", p)
	}
	if err := report.Report(strings.NewReader(reportJSON("ended", "")), testkit.T0); err != nil || len(report.CollectReported()) != 0 {
		t.Error("ended must remove the row")
	}
}

func TestReportRejectsBadInput(t *testing.T) {
	dir := testkit.TestData(t)
	for _, in := range []string{
		``, `[]`, `{"agent":"../../x","pid":1,"state":"idle"}`, `{"agent":"opencode","state":"idle"}`,
		reportJSON("approved", ""), `{"agent":"opencode","pid":4294967290,"state":"idle"}`,
	} {
		if err := report.Report(strings.NewReader(in), testkit.T0); err == nil {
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
	if err := report.Report(strings.NewReader(reportJSON("working", "")), testkit.T0); err != nil {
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

func TestUnfinishedFilesAreRemoved(t *testing.T) {
	dir := filepath.Join(testkit.TestData(t), "sessions")
	os.MkdirAll(dir, 0o700)
	old, fresh := filepath.Join(dir, ".taskmux-1.tmp"), filepath.Join(dir, ".taskmux-2.tmp")
	os.WriteFile(old, nil, 0o600)
	os.WriteFile(fresh, nil, 0o600)
	before := time.Now().Add(-2 * time.Minute)
	os.Chtimes(old, before, before)
	report.CollectReported()
	if _, err := os.Stat(old); err == nil {
		t.Error("one that a hook left behind is still there")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("one that is being written was removed")
	}
}

func TestReportCannotTakeACodexFile(t *testing.T) {
	testkit.TestData(t)
	in := fmt.Sprintf(`{"agent":"codex-12","pid":%d,"session_id":"s1","state":"idle"}`, os.Getpid())
	if err := report.Report(strings.NewReader(in), testkit.T0); err == nil {
		t.Error("want an error")
	}
}
