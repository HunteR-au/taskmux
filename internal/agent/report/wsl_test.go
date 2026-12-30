package report_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
	"taskmux/internal/wsl"
)

// distroData is an empty data folder, in which nothing is known about any distro.
func distroData(t *testing.T) string {
	t.Helper()
	dir := testkit.TestData(t)
	wsl.Forget()
	t.Cleanup(wsl.Forget)
	return dir
}

// distroRecord writes what the helper in a distro writes for an agent there,
// as if that had happened some time ago.
func distroRecord(t *testing.T, data, distro, agent string, pid uint32, started int64, ago time.Duration, extra string) string {
	t.Helper()
	path := filepath.Join(data, "wsl", distro, "sessions", fmt.Sprintf("%s-%d.json", agent, pid))
	testkit.Put(t, path, fmt.Sprintf(`{"agent":%q,"session_id":"s-%d","pid":%d,"state":"working","process_started":%d,"changed_at":%d%s}`,
		agent, pid, pid, started, testkit.T0.UnixMilli(), extra))
	at := time.Now().Add(-ago)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

// looked says what a look at a distro gave, some time ago.
func looked(distro string, ago time.Duration, procs ...wsl.Proc) {
	wsl.Remember(wsl.State{Distro: distro, At: time.Now().Add(-ago), Running: true, Snap: &wsl.Snapshot{Distro: distro, Mount: "/mnt/", Procs: procs}})
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestDistroReports(t *testing.T) {
	data := distroData(t)
	const old, fresh = time.Minute, 0
	for _, c := range []struct {
		name  string
		look  func()
		age   time.Duration // of the record
		shown bool
		kept  bool
	}{
		{"nobody looked at the distro", func() {}, old, true, true},
		{"another distro was looked at", func() { looked("Ubuntu-24.04", 0) }, old, true, true},
		{"its process runs", func() { looked("Ubuntu", 0, wsl.Proc{PID: 77, Start: 500}) }, old, true, true},
		{"its process runs, and reported since", func() { looked("Ubuntu", 10*time.Second, wsl.Proc{PID: 77, Start: 500}) }, fresh, true, true},
		{"its process has ended", func() { looked("Ubuntu", 0, wsl.Proc{PID: 78, Start: 500}) }, old, false, false},
		{"its number went to another process", func() { looked("Ubuntu", 0, wsl.Proc{PID: 77, Start: 501}) }, old, false, false},
		{"it started after the look", func() { looked("Ubuntu", 10*time.Second) }, fresh, true, true},
		{"it reported while the distro was asked", func() { looked("Ubuntu", 0) }, time.Second, true, true},
		{"the helper did not answer", func() { wsl.Remember(wsl.State{Distro: "Ubuntu", At: time.Now(), Running: true}) }, old, true, true},
		{"the distro has stopped", func() { wsl.Remember(wsl.State{Distro: "Ubuntu", At: time.Now()}) }, old, false, false},
	} {
		wsl.Forget()
		path := distroRecord(t, data, "Ubuntu", "opencode", 77, 500, c.age, "")
		c.look()
		got := report.CollectReported()
		if (len(got) == 1) != c.shown || exists(path) != c.kept {
			t.Errorf("%s: %d sessions, file there %v", c.name, len(got), exists(path))
		}
		os.Remove(path)
	}
}

func TestDistroReportBecomesASession(t *testing.T) {
	data := distroData(t)
	pane := `,"pane":{"server":"dev","session":"work","id":"%3"}`
	distroRecord(t, data, "Ubuntu", "opencode", 77, 500, time.Minute, `,"cwd":"/mnt/g/work/api","name":"a\u001b[2Jb","model":"m","reason":"left over"`+pane)
	distroRecord(t, data, "Ubuntu", "pi", 78, 600, time.Minute, `,"cwd":"/home/u/my repo"`)
	distroRecord(t, data, "Ubuntu-24.04", "opencode", 77, 500, time.Minute, `,"cwd":"/home/u/x"`)
	// A folder that is not a distro's, and files that are not records.
	distroRecord(t, data, "a b", "opencode", 77, 500, time.Minute, "")
	testkit.Put(t, filepath.Join(data, "wsl", "Ubuntu", "sessions", "junk.json"), "{")
	testkit.Put(t, filepath.Join(data, "wsl", "Ubuntu", "sessions", "bad-1.json"), `{"agent":"../x","pid":1,"state":"working"}`)
	testkit.Put(t, filepath.Join(data, "wsl", "Ubuntu", "helper"), "0123\n")
	looked("Ubuntu", 0, wsl.Proc{PID: 77, Start: 500}, wsl.Proc{PID: 78, Start: 600})

	rows := map[string]*session.Session{}
	for _, s := range report.CollectReported() {
		rows[s.Key()] = s
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %v", rows)
	}
	s := rows["opencode/wsl:Ubuntu/s-77"]
	if s == nil || s.WSL != "Ubuntu" || s.PID != 77 || s.Status != session.Working || s.Cwd != `G:\work\api` || s.Name != "a[2Jb" || s.Model != "m" {
		t.Fatalf("session = %+v", s)
	}
	if s.Reported == nil || *s.Reported != (session.PaneRef{Server: "dev", Session: "work", ID: "%3"}) || s.File == "" || s.Location() != "wsl:Ubuntu" {
		t.Errorf("session = %+v", s)
	}
	if s := rows["pi/wsl:Ubuntu/s-78"]; s == nil || s.Cwd != `\\wsl.localhost\Ubuntu\home\u\my repo` || s.Reported != nil {
		t.Errorf("session = %+v", s)
	}
	// A distro that was not looked at has no name for its folders yet.
	if s := rows["opencode/wsl:Ubuntu-24.04/s-77"]; s == nil || s.Cwd != "/home/u/x" || s.WSL != "Ubuntu-24.04" {
		t.Errorf("session = %+v", s)
	}
}

// A process of Windows and one of a distro can have the same number.
func TestDistroAndWindowsDoNotClash(t *testing.T) {
	data := distroData(t)
	pid := uint32(os.Getpid())
	in := fmt.Sprintf(`{"agent":"opencode","pid":%d,"session_id":"s-%d","state":"idle","cwd":"C:\\x"}`, pid, pid)
	if err := report.Report(strings.NewReader(in), testkit.T0); err != nil {
		t.Fatal(err)
	}
	inDistro := distroRecord(t, data, "Ubuntu", "opencode", pid, 500, time.Minute, `,"cwd":"/home/u"`)
	looked("Ubuntu", 0, wsl.Proc{PID: pid, Start: 500})

	got := report.CollectReported()
	if len(got) != 2 {
		t.Fatalf("got %d sessions", len(got))
	}
	win, lin := got[0], got[1]
	if win.WSL != "" || lin.WSL != "Ubuntu" || win.PID != lin.PID || win.ID != lin.ID {
		t.Fatalf("sessions = %+v %+v", win, lin)
	}
	if win.Key() == lin.Key() || win.RowKey() == lin.RowKey() || win.File == lin.File {
		t.Errorf("the two must be told apart: %q %q", win.RowKey(), lin.RowKey())
	}
	if win.Status != session.Idle || win.Cwd != `C:\x` || lin.Status != session.Working || lin.Cwd != `\\wsl.localhost\Ubuntu\home\u` {
		t.Errorf("sessions = %+v %+v", win, lin)
	}
	// The one of the distro ends. The one of Windows stays.
	looked("Ubuntu", 0)
	got = report.CollectReported()
	if len(got) != 1 || got[0].WSL != "" || exists(inDistro) || !exists(win.File) {
		t.Errorf("after the end in the distro: %+v", got)
	}
}

// Of the sessions that one Codex process had open, the last one counts. Two
// processes with the same number in two distros are two.
func TestDistroCodexSessionsStayApart(t *testing.T) {
	data := distroData(t)
	record := func(distro, id string, prompted int64) {
		path := filepath.Join(data, "wsl", distro, "sessions", "codex-"+id+".json")
		testkit.Put(t, path, fmt.Sprintf(`{"agent":"codex","session_id":%q,"pid":77,"state":"idle","process_started":500,"prompted_at":%d}`, id, prompted))
	}
	record("Ubuntu", "old", 1)
	record("Ubuntu", "new", 2)
	record("Ubuntu-24.04", "other", 1)
	looked("Ubuntu", 0, wsl.Proc{PID: 77, Start: 500})
	looked("Ubuntu-24.04", 0, wsl.Proc{PID: 77, Start: 500})
	var got []string
	for _, s := range report.CollectReported() {
		got = append(got, s.Key())
	}
	slices.Sort(got)
	if want := []string{"codex/wsl:Ubuntu-24.04/other", "codex/wsl:Ubuntu/new"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDistroUnfinishedFilesAreRemoved(t *testing.T) {
	data := distroData(t)
	dir := filepath.Join(data, "wsl", "Ubuntu", "sessions")
	left, fresh := filepath.Join(dir, ".taskmux-1.tmp"), filepath.Join(dir, ".taskmux-2.tmp")
	testkit.Put(t, left, "")
	testkit.Put(t, fresh, "")
	before := time.Now().Add(-2 * time.Minute)
	os.Chtimes(left, before, before)
	report.CollectReported()
	if exists(left) || !exists(fresh) {
		t.Errorf("left behind there %v, being written there %v", exists(left), exists(fresh))
	}
}
