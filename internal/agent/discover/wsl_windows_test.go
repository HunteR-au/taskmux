package discover

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// wslData points taskmux at an empty data folder, and forgets the distros.
func wslData(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TASKMUX_DATA", dir)
	wsl.Forget()
	t.Cleanup(wsl.Forget)
	return dir
}

func ref(p *psmux.Pane) *wsl.PaneRef {
	return &wsl.PaneRef{Server: p.Server, Session: p.Session, ID: p.ID}
}

func TestPaneOf(t *testing.T) {
	panes := []*psmux.Pane{
		{Session: "work", ID: "%1", PID: 1},
		{Session: "work", ID: "%2", PID: 2},
		{Server: "dev", Session: "work", ID: "%1", PID: 3},
		{Session: "play", ID: "%1", PID: 4},
	}
	for name, c := range map[string]struct {
		ref  *wsl.PaneRef
		want *psmux.Pane
	}{
		"nothing said":               {nil, nil},
		"no pane named":              {&wsl.PaneRef{Session: "work"}, nil},
		"the usual server":           {&wsl.PaneRef{Session: "work", ID: "%1"}, panes[0]},
		"another pane of it":         {&wsl.PaneRef{Session: "work", ID: "%2"}, panes[1]},
		"another server":             {&wsl.PaneRef{Server: "dev", Session: "work", ID: "%1"}, panes[2]},
		"another session":            {&wsl.PaneRef{Session: "play", ID: "%1"}, panes[3]},
		"a server that is not there": {&wsl.PaneRef{Server: "gone", Session: "work", ID: "%1"}, nil},
		"a pane that has closed":     {&wsl.PaneRef{Session: "work", ID: "%9"}, nil},
		"the name in other letters":  {&wsl.PaneRef{Session: "WORK", ID: "%1"}, nil},
	} {
		if got := paneOf(panes, c.ref); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if paneOf(nil, &wsl.PaneRef{Session: "work", ID: "%1"}) != nil {
		t.Error("without panes there is none to find")
	}
}

func TestAddDistroFindsAgents(t *testing.T) {
	data := wslData(t)
	shell := &psmux.Pane{Session: "work", ID: "%1", PID: 1, Path: `C:\Users\a`}
	node := &psmux.Pane{Server: "dev", Session: "work", ID: "%1", PID: 2, Path: `C:\Users\a`}
	empty := &psmux.Pane{Session: "work", ID: "%3", PID: 3, Path: `C:\Users\a`}
	windows := &psmux.Pane{Session: "win", ID: "%1", PID: 4, Path: `C:\src`}
	s := Snapshot{Panes: []*psmux.Pane{shell, node, empty, windows}}
	s.addDistro(&wsl.Snapshot{Distro: "Ubuntu", Mount: "/mnt/", Procs: []wsl.Proc{
		// A shell, an agent that it started, and what the agent started.
		{PID: 120, Parent: 100, Start: 8000, Name: "goose", Argv: []string{"goose", "session"}, Cwd: "/mnt/g/work/api", TTY: 1, Pane: ref(shell)},
		{PID: 100, Parent: 90, Start: 5000, Name: "bash", Argv: []string{"-bash"}, Cwd: "/home/u/api", TTY: 1, Pane: ref(shell)},
		{PID: 121, Parent: 120, Start: 8100, Name: "claude", Argv: []string{"claude", "-p", "x"}, Cwd: "/tmp", TTY: 1, Pane: ref(shell)},
		// An agent that node runs, in a pane of another server.
		{PID: 200, Parent: 90, Start: 6000, Name: "zsh", Cwd: "/home/u", TTY: 2, Pane: ref(node)},
		{PID: 210, Parent: 200, Start: 6100, Name: "node", Argv: []string{"node", "server.js"}, Cwd: "/srv/web", TTY: 2, Pane: ref(node)},
		{PID: 220, Parent: 200, Start: 7000, Name: "node", Argv: []string{"node", "/x/node_modules/@google/gemini-cli/bundle/gemini.js"}, Cwd: "/home/u/my repo", TTY: 2, Pane: ref(node)},
		// A shell that is in no folder that can be read.
		{PID: 300, Parent: 90, Start: 7500, Name: "bash", TTY: 3, Pane: ref(empty)},
		// Agents that no pane shows: a service, and a pane that has closed.
		{PID: 400, Parent: 1, Start: 100, Name: "codex", Argv: []string{"codex"}, Cwd: "/home/u"},
		{PID: 410, Parent: 1, Start: 100, Name: "goose", Argv: []string{"goose"}, Cwd: "/home/u", TTY: 4, Pane: &wsl.PaneRef{Session: "gone", ID: "%1"}},
	}})
	var got []string
	for _, f := range s.Found {
		got = append(got, strings.Join([]string{f.Agent, f.Pane.Session + f.Pane.ID + "@" + f.Pane.Server, f.WSL, f.Cwd, f.Label(), f.Reason}, " "))
		if !f.Found || f.Status != session.Unknown || f.Reported == nil || paneOf(s.Panes, f.Reported) != f.Pane {
			t.Errorf("row = %+v", f)
		}
		if !strings.HasPrefix(f.ID, "wsl:Ubuntu-pid-") {
			t.Errorf("ID = %q: one of Windows starts with pid-, which this must not", f.ID)
		}
	}
	slices.Sort(got)
	want := []string{
		`gemini work%1@dev Ubuntu \\wsl.localhost\Ubuntu\home\u\my repo pid-220 ` + names.NotConnected,
		`goose work%1@ Ubuntu G:\work\api pid-120 `,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// The pane is where its shell is, not where wsl.exe was started.
	if shell.Path != `\\wsl.localhost\Ubuntu\home\u\api` || node.Path != `\\wsl.localhost\Ubuntu\home\u` {
		t.Errorf("paths = %q %q", shell.Path, node.Path)
	}
	if empty.Path != `C:\Users\a` || windows.Path != `C:\src` {
		t.Errorf("a pane that nothing is known about keeps its folder: %q %q", empty.Path, windows.Path)
	}
	if len(s.Sessions) != 0 || len(s.Warnings) != 0 {
		t.Errorf("sessions %v, warnings %v", s.Sessions, s.Warnings)
	}

	// An agent that has reported before, from this distro, is connected.
	last := filepath.Join(data, "wsl", "Ubuntu", "last", "gemini")
	os.MkdirAll(filepath.Dir(last), 0o700)
	os.WriteFile(last, nil, 0o600)
	os.MkdirAll(filepath.Join(data, "last"), 0o700)
	os.WriteFile(filepath.Join(data, "last", "codex"), nil, 0o600) // one of Windows says nothing here
	s = Snapshot{Panes: []*psmux.Pane{node, shell}}
	s.addDistro(&wsl.Snapshot{Distro: "Ubuntu", Procs: []wsl.Proc{
		{PID: 220, Start: 7000, Name: "node", Argv: []string{"node", "/x/node_modules/@google/gemini-cli/bundle/gemini.js"}, Pane: ref(node)},
		{PID: 230, Start: 7000, Name: "codex", Argv: []string{"codex"}, Pane: ref(shell)},
	}})
	if len(s.Found) != 2 {
		t.Fatalf("found %d", len(s.Found))
	}
	for _, f := range s.Found {
		if want := map[string]string{"gemini": names.NoReport, "codex": names.NotConnected}[f.Agent]; f.Reason != want {
			t.Errorf("%s: %q, want %q", f.Agent, f.Reason, want)
		}
	}
	// Without a folder of its own, the agent is where its pane is.
	if f := s.Found[0]; f.Cwd != s.Found[0].Pane.Path || f.Cwd == "" {
		t.Errorf("cwd = %q", f.Cwd)
	}
}

func TestAddDistroReadsClaude(t *testing.T) {
	wslData(t)
	pane := &psmux.Pane{Server: "dev", Session: "work", ID: "%1", WindowID: "@1", PID: 1}
	other := &psmux.Pane{Session: "work", ID: "%1", WindowID: "@1", PID: 2}
	answer := ClaudeAnswer{
		Agents: json.RawMessage(`[
		 {"pid":130,"sessionId":"aaaa","name":"fix\u001b[2J it","status":"waiting","waitingFor":"permission prompt","cwd":"/mnt/g/work/api"},
		 {"pid":140,"sessionId":"bbbb","status":"busy","cwd":"/home/u/web"},
		 {"sessionId":"cccc","kind":"background","state":"working","cwd":""}]`),
		Files:  map[string]ClaudeFile{"aaaa": {Tmux: "work:@1.%1", StatusUpdatedAt: 1000}},
		Models: map[string]string{"aaaa": "claude-opus-4-5\u001b[31m", "zzzz": "x"},
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Panes: []*psmux.Pane{other, pane}}
	s.addDistro(&wsl.Snapshot{Distro: "Ubuntu-24.04", Mount: "/mnt/", Claude: raw, ClaudeErr: "ignored when there is an answer", Procs: []wsl.Proc{
		{PID: 100, Start: 50, Name: "bash", Cwd: "/home/u", Pane: ref(pane)},
		{PID: 130, Parent: 100, Start: 80, Name: "claude", Argv: []string{"claude"}, Cwd: "/mnt/g/work/api", Pane: ref(pane)},
		{PID: 140, Parent: 1, Start: 90, Name: "claude", Argv: []string{"claude"}, Cwd: "/home/u/web"}, // in no pane
	}})
	if len(s.Sessions) != 3 || len(s.Warnings) != 0 {
		t.Fatalf("sessions %+v, warnings %v", s.Sessions, s.Warnings)
	}
	a, b, c := s.Sessions[0], s.Sessions[1], s.Sessions[2]
	if a.Agent != "claude" || a.ID != "aaaa" || a.PID != 130 || a.WSL != "Ubuntu-24.04" || a.Status != session.NeedsYou || a.Reason != "permission prompt" || a.Name != "fix[2J it" || a.Model != "claude-opus-4-5[31m" {
		t.Errorf("a = %+v", a)
	}
	// Claude Code names a pane without its server. The helper's answer has both.
	if a.Pane != pane || a.PaneRef != "" || a.Reported == nil || a.Reported.Server != "dev" || a.Cwd != `G:\work\api` || a.Location() != "work:0.0" {
		t.Errorf("a is in %+v, %q, %q", a.Pane, a.PaneRef, a.Cwd)
	}
	if b.Pane != nil || b.Reported != nil || b.Cwd != `\\wsl.localhost\Ubuntu-24.04\home\u\web` || b.Status != session.Working || b.Location() != "wsl:Ubuntu-24.04" {
		t.Errorf("b = %+v", b)
	}
	if c.Pane != nil || c.Host != "background" || c.Cwd != "" || c.WSL != "Ubuntu-24.04" || c.Location() != "background" {
		t.Errorf("c = %+v", c)
	}
	if a.Key() != "claude/wsl:Ubuntu-24.04/aaaa" || a.RowKey() != "claude/wsl:Ubuntu-24.04/aaaa#130" {
		t.Errorf("keys = %q %q", a.Key(), a.RowKey())
	}
	// FindPane, which runs for every session later, agrees.
	if FindPane(a, s.Panes, nil, nil) != pane || FindPane(b, s.Panes, nil, nil) != nil {
		t.Error("FindPane must give the pane that the helper named")
	}
	// The process is also found as a program in the pane, and then left out.
	wsl.Remember(wsl.State{Distro: "Ubuntu-24.04", At: time.Now(), Running: true, Snap: &wsl.Snapshot{Distro: "Ubuntu-24.04", Procs: []wsl.Proc{{PID: 130}}}})
	if len(s.Found) != 1 || s.Found[0].PID != 130 {
		t.Fatalf("found %+v", s.Found)
	}
	if left := Uncovered(s.Found, s.Sessions, nil); len(left) != 0 {
		t.Errorf("%d rows for a session that Claude Code tells about", len(left))
	}
}

func TestAddDistroWarnings(t *testing.T) {
	wslData(t)
	for name, c := range map[string]struct {
		snap     wsl.Snapshot
		warnings []string
	}{
		"nothing to say":            {wsl.Snapshot{Distro: "Ubuntu"}, nil},
		"Claude Code did not say":   {wsl.Snapshot{Distro: "Ubuntu", ClaudeErr: "claude agents --json: Login\x1b[31m expired"}, []string{"WSL: Ubuntu: claude agents --json: Login[31m expired"}},
		"an answer of another kind": {wsl.Snapshot{Distro: "Ubuntu", Claude: json.RawMessage(`[1]`)}, nil},
		"an answer without a list":  {wsl.Snapshot{Distro: "Ubuntu", Claude: json.RawMessage(`{"agents":"Login expired"}`)}, nil},
	} {
		var s Snapshot
		s.addDistro(&c.snap)
		if !slices.Equal(s.Warnings, c.warnings) || len(s.Sessions) != 0 || len(s.Found) != 0 {
			t.Errorf("%s: warnings %q, sessions %v", name, s.Warnings, s.Sessions)
		}
	}
}

// Two distros count their processes from 1, and so does Windows from 4.
func TestSamePIDInTwoDistros(t *testing.T) {
	wslData(t)
	one := &psmux.Pane{Session: "work", ID: "%1", PID: 1}
	two := &psmux.Pane{Session: "work", ID: "%2", PID: 2}
	three := &psmux.Pane{Session: "work", ID: "%3", PID: 3}
	s := Snapshot{Panes: []*psmux.Pane{one, two, three}}
	for distro, p := range map[string]*psmux.Pane{"Ubuntu": one, "Ubuntu-24.04": two} {
		s.addDistro(&wsl.Snapshot{Distro: distro, Procs: []wsl.Proc{{PID: 120, Start: 8000, Name: "goose", Argv: []string{"goose"}, Cwd: "/home/u", Pane: ref(p)}}})
	}
	local := Detect([]Running{{PID: 120, Name: "goose", Started: 8000, Pane: three}}, func(uint32) []string { return []string{"goose"} })
	rows := append(local, s.Found...)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	ids, keys, rowKeys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		ids[r.ID], keys[r.Key()], rowKeys[r.RowKey()] = true, true, true
	}
	if len(ids) != 3 || len(keys) != 3 || len(rowKeys) != 3 {
		t.Errorf("ids %v, keys %v, row keys %v", ids, keys, rowKeys)
	}
	if s.Found[0].Pane == s.Found[1].Pane || s.Found[0].WSL == s.Found[1].WSL {
		t.Errorf("each distro has its own row: %+v %+v", s.Found[0], s.Found[1])
	}
}

// A hidden row stays hidden by its ID. A later process with the same number
// must not get that ID, which happens soon in a distro: after a restart of WSL
// the numbers start from the beginning.
func TestFoundIDTellsTwoProcessesApart(t *testing.T) {
	wslData(t)
	pane := &psmux.Pane{Session: "work", ID: "%1", PID: 1}
	id := func(start int64) string {
		s := Snapshot{Panes: []*psmux.Pane{pane}}
		s.addDistro(&wsl.Snapshot{Distro: "Ubuntu", Procs: []wsl.Proc{{PID: 412, Start: start, Name: "goose", Argv: []string{"goose"}, Pane: ref(pane)}}})
		if len(s.Found) != 1 {
			t.Fatalf("found %+v", s.Found)
		}
		return s.Found[0].ID
	}
	// Linux counts the start in hundredths of a second since the kernel started.
	first, again, later := id(2077), id(2077), id(9001)
	if first != again {
		t.Errorf("the same process got %q and %q", first, again)
	}
	if first == later {
		t.Errorf("two processes with the number 412 both got %q", first)
	}
}

func TestUncoveredInWSL(t *testing.T) {
	wslData(t)
	pane, elsewhere := &psmux.Pane{ID: "a", PID: 1}, &psmux.Pane{ID: "b", PID: 2}
	// Windows has processes with the same numbers, in another order.
	table := map[uint32]platform.Process{120: {Parent: 1, Name: "goose.exe"}, 121: {Parent: 120, Name: "goose.exe"}, 122: {Parent: 121, Name: "goose.exe"}}
	ubuntu := &wsl.Snapshot{Distro: "Ubuntu", Procs: []wsl.Proc{{PID: 100, Parent: 1}, {PID: 120, Parent: 100}, {PID: 121, Parent: 120}, {PID: 122, Parent: 100}}}
	kali := &wsl.Snapshot{Distro: "kali-linux", Procs: []wsl.Proc{{PID: 120, Parent: 1}, {PID: 121, Parent: 120}}}
	found := func(distro string, pid uint32) *session.Session {
		return &session.Session{Agent: "goose", PID: pid, Pane: pane, Found: true, WSL: distro}
	}
	for name, c := range map[string]struct {
		found, other *session.Session
		left         int
	}{
		"nothing else known":             {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 999, WSL: "Ubuntu"}, 1},
		"reports itself":                 {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 120, WSL: "Ubuntu"}, 0},
		"reports, via a script":          {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 121, WSL: "Ubuntu"}, 0},
		"beside it, not below":           {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 122, WSL: "Ubuntu"}, 1},
		"another agent below it":         {found("Ubuntu", 120), &session.Session{Agent: "codex", PID: 121, WSL: "Ubuntu"}, 1},
		"the same number in Windows":     {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 120}, 1},
		"a child of that in Windows":     {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 121}, 1},
		"the same number in a distro":    {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 120, WSL: "kali-linux"}, 1},
		"a child of that in a distro":    {found("Ubuntu", 120), &session.Session{Agent: "goose", PID: 121, WSL: "kali-linux"}, 1},
		"a session in the same pane":     {found("Ubuntu", 120), &session.Session{Agent: "codex", PID: 999, WSL: "Ubuntu", Pane: &psmux.Pane{ID: "x", PID: 1}}, 0},
		"one of Windows in that pane":    {found("Ubuntu", 120), &session.Session{Agent: "codex", PID: 999, Pane: pane}, 0},
		"a session in another pane":      {found("Ubuntu", 120), &session.Session{Agent: "codex", PID: 999, WSL: "Ubuntu", Pane: elsewhere}, 1},
		"background, same pane":          {found("Ubuntu", 120), &session.Session{Agent: "claude", PID: 999, WSL: "Ubuntu", Pane: pane, Host: "background"}, 1},
		"has ended":                      {found("Ubuntu", 777), &session.Session{Agent: "goose", PID: 999, WSL: "Ubuntu"}, 0},
		"ended there, runs in Windows":   {found("kali-linux", 122), &session.Session{Agent: "goose", PID: 999}, 0},
		"a distro nobody looked at":      {found("Debian", 120), &session.Session{Agent: "goose", PID: 999}, 0},
		"a distro that did not answer":   {found("Ubuntu-24.04", 120), &session.Session{Agent: "goose", PID: 999}, 0},
		"Windows, covered from a distro": {&session.Session{Agent: "goose", PID: 120, Pane: pane, Found: true}, &session.Session{Agent: "goose", PID: 121, WSL: "Ubuntu"}, 1},
		"Windows, covered from Windows":  {&session.Session{Agent: "goose", PID: 120, Pane: pane, Found: true}, &session.Session{Agent: "goose", PID: 121}, 0},
	} {
		wsl.Forget()
		wsl.Remember(wsl.State{Distro: "Ubuntu", Running: true, Snap: ubuntu})
		wsl.Remember(wsl.State{Distro: "kali-linux", Running: true, Snap: kali})
		wsl.Remember(wsl.State{Distro: "Ubuntu-24.04", Running: true})
		if got := Uncovered([]*session.Session{c.found}, []*session.Session{c.other}, table); len(got) != c.left {
			t.Errorf("%s: %d rows, want %d", name, len(got), c.left)
		}
	}
}

func TestFindPaneInWSL(t *testing.T) {
	panes := []*psmux.Pane{{Session: "work", ID: "%1", WindowID: "@1", PID: 300}, {Server: "dev", Session: "work", ID: "%1", WindowID: "@1", PID: 301}}
	table := map[uint32]platform.Process{7: {Parent: 301}}
	for name, c := range map[string]struct {
		s    session.Session
		want *psmux.Pane
	}{
		"the pane it named":              {session.Session{WSL: "Ubuntu", PID: 7, Reported: &session.PaneRef{Server: "dev", Session: "work", ID: "%1"}}, panes[1]},
		"its number is a pane's":         {session.Session{WSL: "Ubuntu", PID: 300}, nil},
		"its number is below a pane's":   {session.Session{WSL: "Ubuntu", PID: 7}, nil},
		"only a name without the server": {session.Session{WSL: "Ubuntu", PID: 7, PaneRef: "work:@1.%1"}, nil},
		"a pane that has closed":         {session.Session{WSL: "Ubuntu", PID: 7, Reported: &session.PaneRef{Session: "work", ID: "%9"}}, nil},
		"no pane named":                  {session.Session{WSL: "Ubuntu", PID: 7, Reported: &session.PaneRef{Session: "work"}}, nil},
		"the same in Windows":            {session.Session{PID: 7}, panes[1]},
	} {
		if got := FindPane(&c.s, panes, nil, table); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWSLInUse(t *testing.T) {
	for name, c := range map[string]struct {
		table map[uint32]platform.Process
		want  bool
	}{
		"nothing runs":         {nil, false},
		"only Windows":         {map[uint32]platform.Process{4: {Name: "System"}, 8: {Name: "pwsh.exe"}, 9: {Name: "bash.exe"}}, false},
		"a shell in a distro":  {map[uint32]platform.Process{8: {Name: "wsl.exe"}}, true},
		"a distro without one": {map[uint32]platform.Process{8: {Name: "WSLHOST.EXE"}}, true},
		"its network":          {map[uint32]platform.Process{8: {Name: "wslrelay.exe"}}, true},
		"a name that is close": {map[uint32]platform.Process{8: {Name: "wslservice.exe"}, 9: {Name: "wsl2.exe"}}, false},
	} {
		if got := wslInUse(c.table); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A helper beside this test, so that taskmux has a build to compare with.
// Nothing here puts it anywhere.
func ownHelper(t *testing.T) (hash string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	file := filepath.Join(filepath.Dir(exe), "taskmux-linux-"+runtime.GOARCH)
	if _, err := os.Stat(file); err != nil {
		if err := os.WriteFile(file, []byte("not a program: the helper of a test"), 0o600); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { os.Remove(file) })
	}
	_, hash, err = wsl.Helper()
	if err != nil {
		t.Skip("this build has no helper to compare with: ", err)
	}
	return hash
}

func TestHelperDecisions(t *testing.T) {
	data := wslData(t)
	hash := ownHelper(t)
	exe, _ := os.Executable()
	built, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	const distro = "taskmux-test-no-such-distro"
	marker := filepath.Join(data, "wsl", distro, "helper")
	os.MkdirAll(filepath.Dir(marker), 0o700)
	mark := func(at time.Time) {
		t.Helper()
		if err := os.WriteFile(marker, []byte("other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(marker, at, at); err != nil {
			t.Fatal(err)
		}
	}
	ours, theirs := &wsl.Snapshot{Distro: distro, Helper: hash}, &wsl.Snapshot{Distro: distro, Helper: "another build"}

	if staleHelper(distro, ours) {
		t.Error("our own build answered")
	}
	if !staleHelper(distro, theirs) {
		t.Error("another build answered, and nobody knows who put it there")
	}
	mark(built.ModTime().Add(-time.Hour))
	if staleHelper(distro, ours) || !staleHelper(distro, theirs) {
		t.Error("a helper that was put there before this taskmux.exe was made is the older one")
	}
	// Right after any taskmux.exe has put its helper there, every other one
	// leaves it alone: or two of them would replace it in turns.
	mark(time.Now())
	if staleHelper(distro, theirs) {
		t.Error("a helper that was put there after this taskmux.exe was made is the newer one")
	}
	mark(built.ModTime())
	if staleHelper(distro, theirs) {
		t.Error("at the same moment, the one that is there stays")
	}

	// installHelper: only the answers that put nothing anywhere.
	no := false
	never, others := config.WSLConfig{Install: &no}, config.WSLConfig{Distros: []string{"Ubuntu"}}
	for _, c := range []struct {
		name  string
		snap  *wsl.Snapshot
		older bool // the helper that is there was put there before this taskmux.exe was made
		cfg   config.WSLConfig
		why   string
	}{
		{"ours answered", ours, true, config.WSLConfig{}, ""},
		{"ours answered, and none is wanted", ours, true, never, ""},
		{"a newer one answered", theirs, false, config.WSLConfig{}, ""},
		{"a newer one answered, and none is wanted", theirs, false, never, ""},
		{"none answered, and none is wanted", nil, false, never, "the settings say not to install one"},
		{"none answered, others are wanted", nil, false, others, "the settings say not to install one"},
		{"an older one answered, none is wanted", theirs, true, never, ""}, // better than none
		{"an older one answered, others are wanted", theirs, true, others, ""},
	} {
		mark(time.Now())
		if c.older {
			mark(built.ModTime().Add(-time.Hour))
		}
		err := installHelper(t.Context(), distro, c.snap, c.cfg)
		if c.why == "" && err != nil || c.why != "" && (err == nil || !strings.Contains(err.Error(), c.why) || !strings.Contains(err.Error(), distro)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(marker)); len(left) != 1 {
		t.Errorf("nothing was to be installed, found %v", left)
	}
}

func TestWSLConfigAllows(t *testing.T) {
	yes, no := true, false
	for name, c := range map[string]struct {
		cfg  config.WSLConfig
		want bool
	}{
		"nothing said":         {config.WSLConfig{}, true},
		"install":              {config.WSLConfig{Install: &yes}, true},
		"never":                {config.WSLConfig{Install: &no}, false},
		"never, but listed":    {config.WSLConfig{Install: &no, Distros: []string{"Ubuntu"}}, false},
		"listed":               {config.WSLConfig{Distros: []string{"kali-linux", "ubuntu"}}, true},
		"not listed":           {config.WSLConfig{Distros: []string{"kali-linux"}}, false},
		"a longer name listed": {config.WSLConfig{Distros: []string{"Ubuntu-24.04"}}, false},
	} {
		if got := c.cfg.Allows("Ubuntu"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
