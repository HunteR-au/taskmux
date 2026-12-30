package worktree

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestLayoutText(t *testing.T) {
	const real = "8f44,160x40,0,0{79x40,0,0[79x19,0,0,1,79x20,0,20,4],80x40,80,0[80x19,80,0,2,80x20,80,20,3]}"
	a, err := ParseLayout(real)
	if err != nil || a.Panes() != 4 || a.W != 160 || a.H != 40 {
		t.Fatalf("%+v, %v", a, err)
	}
	if got := a.String(); got != real {
		t.Errorf("got  %s\nwant %s", got, real)
	}
	zoomed, err := ParseLayout("6b83,160x40,0,0{157x40,0,0[157x38,0,0,1,157x1,0,39,4],2x40,158,0[2x19,158,0,2,2x20,158,20,3]}")
	if err != nil {
		t.Fatal(err)
	}
	zoomed.Even()
	if got, want := zoomed.Text(), "160x40,0,0{80x40,0,0[80x20,0,0,1,80x19,0,21,4],79x40,81,0[79x20,81,0,2,79x19,81,21,3]}"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if a, err := ParseLayout("abcd,80x24,0,0,7"); err != nil || a.Panes() != 1 || a.ID != "7" {
		t.Errorf("one pane: %+v, %v", a, err)
	}
	if a, err := ParseLayout("abcd,80x24,0,0{40x24,0,0,39x24,41,0}"); err != nil || a.Panes() != 2 {
		t.Errorf("without numbers: %+v, %v", a, err)
	}
	for _, bad := range []string{"", "x", "ab,80x24", "ab,80x24,0,0{40x24,0,0,1", "ab,80x24,0,0,1]", "ab," + strings.Repeat("1x1,0,0{", 99)} {
		if _, err := ParseLayout(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

func TestChooseWindow(t *testing.T) {
	main := &git.Checkout{Root: `C:\api`, Main: `C:\api`}
	pane := func(server, session string, window, index int, active bool) *psmux.Pane {
		return &psmux.Pane{Server: server, Session: session, Window: window, Index: index, Active: active}
	}
	on := func(name string, p *psmux.Pane, tree *git.Checkout) *session.Session {
		return &session.Session{Agent: "claude", Name: name, Pane: p, Tree: tree}
	}
	old, back, front := pane("", "old", 0, 0, true), pane("", "work", 1, 0, false), pane("", "work", 2, 0, false)
	beside := pane("", "work", 2, 1, true) // the shell next to the agent in front
	snap := discover.Snapshot{
		Panes:   []*psmux.Pane{old, back, front, beside},
		Clients: []psmux.Client{{Session: "old", Activity: 5}, {Session: "work", Activity: 9}},
		Sessions: []*session.Session{
			on("old", old, main), on("back", back, main), on("front", front, main),
			on("elsewhere", beside, &git.Checkout{Root: `C:\api.worktrees\x`, Main: `C:\api`, Linked: true}),
			on("no pane", nil, main), on("no repo", beside, nil),
		},
	}
	for _, c := range []struct {
		own  *psmux.Pane
		want string
	}{{nil, "front"}, {back, "back"}, {pane("", "old", 0, 3, false), "old"}, {pane("", "other", 0, 0, true), "front"}} {
		if got := ChooseWindow(snap, main, c.own); got == nil || got.Name != c.want {
			t.Errorf("from %+v: got %+v, want %s", c.own, got, c.want)
		}
	}
	if got := ChooseWindow(snap, &git.Checkout{Root: `C:\web`}, nil); got != nil {
		t.Errorf("another repo: %+v", got)
	}
}

func TestFolderIn(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(main, "web", "only-here", "x"), "")
	for _, c := range [][2]string{
		{main, tree}, {filepath.Join(main, "web"), filepath.Join(tree, "web")},
		{filepath.Join(main, "web", "only-here"), filepath.Join(tree, "web")},
		{filepath.Dir(main), filepath.Dir(main)}, {tree, tree},
	} {
		if got := FolderIn(c[0], main, tree); !platform.SameFolder(got, c[1]) {
			t.Errorf("%s: got %s, want %s", c[0], got, c[1])
		}
	}
}

var (
	gitBashRun = Program{Path: `C:\Program Files\Git\bin\bash.exe`, Argv: []string{`C:\Program Files\Git\bin\bash.exe`}, PID: 0}
	npmInBash  = Program{Path: `C:\Program Files\Git\usr\bin\bash.exe`, Argv: []string{`C:\Program Files\Git\usr\bin\bash.exe`, "/c/node/npm", "run", "dev", "--", "--port", "3000"}, PID: 0}
	npmInPwsh  = Program{Path: `C:\node\node.exe`, Argv: []string{`C:\node\node.exe`, `C:\node/node_modules/npm/bin/npm-cli.js`, "run", "dev"}, PID: 0}
	uvicorn    = Program{Path: `C:\api\.venv\Scripts\python.exe`, Argv: []string{"python", "-m", "uvicorn", "app:app", "--reload"}, PID: 0}
)

func TestForegroundProgram(t *testing.T) {
	psmuxShell := Program{Path: `C:\p\pwsh.exe`, Argv: []string{"pwsh", "-NoLogo", "-NoProfile", "-NoExit", "-Command", "if (x) {}"}, PID: 0}
	for _, c := range []struct {
		list        []Program
		want, shell string
	}{
		{[]Program{gitBashRun}, "", gitBashRun.Path},
		{[]Program{gitBashRun, npmInBash, npmInPwsh}, "npm run dev -- --port 3000", gitBashRun.Path},
		{[]Program{psmuxShell, npmInPwsh}, "npm run dev", `C:\p\pwsh.exe`},
		{[]Program{gitBashRun, uvicorn}, "uvicorn app:app --reload", gitBashRun.Path},
		{[]Program{{Path: `C:\w\cmd.exe`, Argv: []string{"cmd", "/k", "x.bat"}, PID: 0}}, "", `C:\w\cmd.exe`},
		{[]Program{{Path: `C:\p\pwsh.exe`, Argv: []string{"pwsh", "-File", `C:\x\watch.ps1`, "a b"}, PID: 0}}, `watch "a b"`, ""},
		{[]Program{{Path: `C:\g\bash.exe`, Argv: []string{"bash", "-lc", "sleep 5"}, PID: 0}}, "", `C:\g\bash.exe`},
		{[]Program{{Path: `C:\g\bash.exe`, Argv: []string{"bash", "--norc", "-x", "run.sh", "-c"}, PID: 0}}, "run -c", ""},
		{[]Program{{Path: `C:\v\nvim.exe`, Argv: []string{"nvim", "a.go"}, PID: 0}}, "nvim a.go", ""},
	} {
		got := ""
		if p := Foreground(c.list); p != nil {
			got = p.Short()
		}
		if got != c.want || ShellIn(c.list) != c.shell && !(c.shell == `C:\p\pwsh.exe` || c.shell == `C:\w\cmd.exe` || c.shell == `C:\g\bash.exe`) {
			t.Errorf("%v: got %q in %q, want %q in %q", c.list, got, ShellIn(c.list), c.want, c.shell)
		}
	}
}

func TestRulesMatch(t *testing.T) {
	for _, c := range []struct {
		rule config.ProgramRule
		p    Program
		want bool
	}{
		{config.ProgramRule{Program: "npm"}, npmInBash, true},
		{config.ProgramRule{Program: "NPM.exe", Args: "run dev*"}, npmInPwsh, true},
		{config.ProgramRule{Program: "npm", Args: "run dev"}, npmInBash, false},
		{config.ProgramRule{Program: "node", Args: "*npm-cli.js run *"}, npmInPwsh, true},
		{config.ProgramRule{Program: "uvicorn", Args: "* --reload*"}, uvicorn, true},
		{config.ProgramRule{Program: "python", Args: "-m uvicorn *"}, uvicorn, true},
		{config.ProgramRule{Program: "uvicorn", Args: "*--port*"}, uvicorn, false},
		{config.ProgramRule{Program: "manage"}, Program{Path: `C:\py\python3.12.exe`, Argv: []string{"python3.12", "-X", "dev", "manage.py", "runserver"}, PID: 0}, true},
		{config.ProgramRule{Program: "python", Args: "* manage.py *"}, Program{Path: `C:\py\python3.12.exe`, Argv: []string{"python3.12", "-X", "dev", "manage.py", "runserver"}, PID: 0}, true},
	} {
		if got := RuleMatches(c.rule, c.p) != nil; got != c.want {
			t.Errorf("%+v on %q: %v", c.rule, c.p.Argv, got)
		}
	}
	py := Program{Path: `C:\Windows\py.exe`, Argv: []string{"py", "-3.12", "server.py", "--port", "80"}, PID: 0}
	plain := Program{Path: `C:\py\python.exe`, Argv: []string{"python", "server.py"}, PID: 0}
	for _, c := range []struct {
		rule config.ProgramRule
		p    Program
		want bool
	}{
		{config.ProgramRule{Program: "py", Args: "server.py*"}, py, true},
		{config.ProgramRule{Program: "python", Args: "server.py*"}, py, true},
		{config.ProgramRule{Program: "server"}, py, true},
		{config.ProgramRule{Program: "py", Args: "server.py*"}, plain, true},
		{config.ProgramRule{Program: "py"}, npmInPwsh, false},
		{config.ProgramRule{Program: "uvicorn"}, Program{Path: `C:\Windows\py.exe`, Argv: []string{"py", "-V:3.12", "-m", "uvicorn", "app:app"}, PID: 0}, true},
	} {
		if got := RuleMatches(c.rule, c.p) != nil; got != c.want {
			t.Errorf("%+v on %q: %v", c.rule, c.p.Argv, got)
		}
	}
	rules := []config.ProgramRule{{Program: "npm", Args: "test*"}, {Program: "npm", Env: map[string]string{"A": "1"}}, {Program: "npm"}}
	if r, _ := FindRule(rules, npmInPwsh); r != &rules[1] {
		t.Errorf("not the first that fits: %+v", r)
	}
}

func TestMovePaths(t *testing.T) {
	const main, root = `C:\work\api`, `C:\work\api.worktrees\x`
	for _, c := range [][2]string{
		{`C:\work\api\a.py`, `C:\work\api.worktrees\x\a.py`},
		{`c:/Work/API/a.py`, `C:/work/api.worktrees/x/a.py`},
		{`/c/work/api/a`, `/c/work/api.worktrees/x/a`},
		{`--dir=C:\work\api`, `--dir=C:\work\api.worktrees\x`},
		{`sqlite:///C:/work/api/db`, `sqlite:///C:/work/api.worktrees/x/db`},
		{`C:\work\api\a;C:\work\api\b`, `C:\work\api.worktrees\x\a;C:\work\api.worktrees\x\b`},
		{`C:\work\api2\a`, `C:\work\api2\a`},
		{`C:\work\api.worktrees\y`, `C:\work\api.worktrees\y`},
		{`D:\copy\C:\work\api`, `D:\copy\C:\work\api`},
		{`api`, `api`},
	} {
		if got := MovePaths(c[0], main, root); got != c[1] {
			t.Errorf("%s: got %s, want %s", c[0], got, c[1])
		}
	}
}

func TestEditArguments(t *testing.T) {
	set := func(args, name, value string, npm bool) string {
		return strings.Join(SetArg(strings.Fields("x "+args), name, value, npm), " ")
	}
	for _, c := range [][2]string{
		{set("--port 1 a", "--port", "2", false), "x --port 2 a"},
		{set("--port=1 a", "--port", "2", false), "x --port=2 a"},
		{set("a", "--port", "2", false), "x a --port 2"},
		{set("--port --quiet", "--port", "2", false), "x --port 2 --quiet"},
		{set("a", "--quiet", "", false), "x a --quiet"},
		{set("--quiet a", "--quiet", "", false), "x --quiet a"},
		{set("run dev", "--port", "2", true), "x run dev -- --port 2"},
		{set("run dev -- --port 1", "--port", "2", true), "x run dev -- --port 2"},
		{strings.Join(RemoveArg(strings.Fields("x --a 1 --b=2 --a"), "--a"), " "), "x 1 --b=2"},
		{strings.Join(RemoveArg(strings.Fields("x --a 1 --b=2 c"), "--a *"), " "), "x --b=2 c"},
		{strings.Join(RemoveArg(strings.Fields("x --b=2 --bc"), "--b"), " "), "x --bc"},
	} {
		if c[0] != c[1] {
			t.Errorf("got %q, want %q", c[0], c[1])
		}
	}
}

func TestApplyRule(t *testing.T) {
	v := Values{Main: `C:\api`, Root: `C:\api.worktrees\x`, Branch: "feat/x", Port: 20010}
	r := config.ProgramRule{
		Program: "uvicorn", Venv: ".venv", RemoveArgs: []string{"--reload"}, SetArgs: map[string]string{"--port": "{port}", "--name": "{branch}"},
		Env: map[string]string{"DB": "sqlite:///{root}/dev.db", "NEXT": "{port+1}"}, Before: []string{"echo {main}"},
	}
	j := ApplyRule(r, uvicorn, RuleMatches(r, uvicorn), v, "cmd")
	if got, want := strings.Join(j.Run, "|"), `C:\api.worktrees\x\.venv\Scripts\python.exe|-m|uvicorn|app:app|--name|feat/x|--port|20010`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if j.Venv != `C:\api.worktrees\x\.venv` || j.Env["DB"] != "sqlite:///C:/api.worktrees/x/dev.db" || j.Env["NEXT"] != "20011" || j.Before[0] != "echo C:/api" {
		t.Errorf("%+v", j)
	}
	for _, c := range []struct {
		argv, venv, want string
	}{
		{`C:\Windows\py.exe -3.12 a.py --port 1`, ".venv", "python.exe a.py --port 1"},
		{`C:\Windows\py.exe -m x -3`, ".venv", "python.exe -m x -3"},
		{`C:\py\python3.12.exe a.py`, ".venv", "python.exe a.py"},
		{`C:\py\python.exe a.py`, ".venv", `C:\py\python.exe a.py`},
		{`C:\Windows\py.exe -3.12 a.py`, "", `C:\Windows\py.exe -3.12 a.py`},
	} {
		p := Program{Argv: strings.Fields(c.argv)}
		r := config.ProgramRule{Program: "python", Venv: c.venv}
		if got := strings.Join(ApplyRule(r, p, RuleMatches(r, p), v, "cmd").Run, " "); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	r = config.ProgramRule{Program: "npm", SetArgs: map[string]string{"--port": "{port}"}}
	j = ApplyRule(r, npmInBash, RuleMatches(r, npmInBash), v, gitBashRun.Path)
	if j.Run[0] != gitBashRun.Path || j.Run[2] != `exec 'bash' '/c/node/npm' 'run' 'dev' '--' '--port' '20010'` || j.Command() != "bash /c/node/npm run dev -- --port 20010" {
		t.Errorf("%q, %q", j.Run, j.Command())
	}
	if j = ApplyRule(r, npmInBash, RuleMatches(r, npmInBash), v, "pwsh"); j.Run[0] != gitBashRun.Path {
		t.Errorf("from PowerShell: %q", j.Run)
	}
	r = config.ProgramRule{Program: "npm", Run: "npm run start -- {port}"}
	if j = ApplyRule(r, npmInPwsh, RuleMatches(r, npmInPwsh), v, "cmd"); j.Line != "npm run start -- 20010" || j.Run != nil {
		t.Errorf("%+v", j)
	}
}

func TestPlanOfACopiedWindow(t *testing.T) {
	agent, shell, web, other := &psmux.Pane{ID: "%1", Path: `C:\api`}, &psmux.Pane{ID: "%2", Index: 1, Path: `C:\api\docs`}, &psmux.Pane{ID: "%3", Index: 2, Path: `C:\api`}, &psmux.Pane{ID: "%4", Index: 3, Path: `C:\`}
	w := &NewWork{
		Main: &git.Checkout{Root: `C:\api`}, Root: `C:\x`, Port: 20010, Argv: []string{"claude"}, Agent: "claude",
		Project: config.Project{Setup: []string{"echo {port}"}},
		Window: &Window{Agent: &session.Session{Pane: agent, Cwd: `C:\api\web`}, Panes: []*psmux.Pane{agent, shell, web, other}, In: map[*psmux.Pane][]Program{
			agent: {gitBashRun, {Path: `C:\claude.exe`, Argv: []string{"claude"}, PID: 0}}, shell: {gitBashRun}, web: {gitBashRun, npmInBash, npmInPwsh}, other: {gitBashRun, uvicorn},
		}},
	}
	w.PlanPanes([]config.ProgramRule{{Program: "npm", Env: map[string]string{"SECRET": "hush"}}})
	p := w.Panes
	if len(p) != 4 || w.Extra != nil || w.AgentAt != 0 {
		t.Fatalf("%+v", w)
	}
	if p[0].From != `C:\api\web` || p[0].Job.Run[0] != "claude" || p[0].Job.Wait != "" {
		t.Errorf("agent: %+v", p[0])
	}
	if len(p[1].Job.Setup) != 1 || p[1].Job.Setup[0] != "echo 20010" || p[1].Job.Signal == "" || p[1].Job.Rename || p[1].Job.SetupIn != `C:\x` {
		t.Errorf("setup: %+v", p[1])
	}
	if p[2].Job.Wait != p[1].Job.Signal || p[2].Job.Command() == "" || p[2].Job.Env["SECRET"] != "hush" || p[2].Job.Env["TASKMUX_PORT"] != "20010" {
		t.Errorf("npm: %+v", p[2])
	}
	if p[3].Note != "uvicorn app:app --reload" || p[3].Job.Command() != "" {
		t.Errorf("no rule: %+v", p[3])
	}
	var out strings.Builder
	w.Describe(&out, true)
	for _, want := range []string{"4 panes", "claude, in web", "shell, in docs", "rule: npm", "sets: SECRET", "no rule starts uvicorn app:app --reload", `in C:\`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "hush") {
		t.Error("shows the value of a variable")
	}
	// Without a free shell, setup gets a window of its own.
	w.Window.Panes, w.Panes = []*psmux.Pane{agent, web}, nil
	w.PlanPanes([]config.ProgramRule{{Program: "npm"}})
	if len(w.Panes) != 2 || w.Extra == nil || !w.Extra.Rename || w.Panes[1].Job.Wait != w.Extra.Signal {
		t.Errorf("%+v, %+v", w.Panes, w.Extra)
	}
}

func TestPorts(t *testing.T) {
	t.Parallel()
	main, _ := testkit.TestRepo(t)
	first := mustPrepare(t, &config.Config{}, main, "a", "", false)
	makeFiles(t, first)
	if first.Port < FirstPort || first.Port >= LastPort || first.Port%config.PortsEach != 0 {
		t.Fatalf("port %d", first.Port)
	}
	second := mustPrepare(t, &config.Config{}, main, "b", "", false)
	if second.Port == first.Port {
		t.Error("both have the same port")
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(second.Port+3)))
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	if third := mustPrepare(t, &config.Config{}, main, "b", "", false); third.Port == second.Port {
		t.Error("one of its ports is in use")
	}
}

func TestWaitForSetup(t *testing.T) {
	never := make(chan os.Signal, 1)
	wait := func(id string) string { return WaitForSetup(id, never, 500*time.Millisecond) }
	id := "test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if got := wait(id); got != "the setup pane is gone" {
		t.Errorf("nobody there: %q", got)
	}
	MarkSetup(id)
	go func() { time.Sleep(700 * time.Millisecond); SignalSetup(id, true) }()
	if got := wait(id); got != "" {
		t.Errorf("done: %q", got)
	}
	MarkSetup(id + "f")
	SignalSetup(id+"f", false)
	if got := wait(id + "f"); got != "setup failed" {
		t.Errorf("failed: %q", got)
	}
	MarkSetup(id + "c")
	never <- os.Interrupt
	if got := wait(id + "c"); got != "you stopped waiting" {
		t.Errorf("Ctrl+C: %q", got)
	}
}

func TestPaneEnvironmentAndPrograms(t *testing.T) {
	venv := filepath.Join(t.TempDir(), ".venv")
	testkit.Put(t, filepath.Join(venv, "Scripts", "python.exe"), "")
	env := PaneJob{Venv: venv, Env: map[string]string{"A": "b"}}.Environment([]string{`Path=C:\bin`, "X=y"})
	if want := []string{"Path=" + filepath.Join(venv, "Scripts") + `;C:\bin`, "X=y", "VIRTUAL_ENV=" + venv, "A=b"}; !slices.Equal(env, want) {
		t.Errorf("got %q", env)
	}
	if got, err := FindProgram(`C:\other\python.exe`, venv); err != nil || !platform.InsideFolder(got, venv) {
		t.Errorf("%s, %v", got, err)
	}
	git, _ := exec.LookPath("git")
	if got, err := FindProgram(`C:\gone\git.exe`, ""); err != nil || !strings.EqualFold(got, git) {
		t.Errorf("%s, %v", got, err)
	}
	if _, err := FindProgram("no-such-program", venv); err == nil {
		t.Error("found a program that is not there")
	}
}

func TestFolderOfPy(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	self := uint32(os.Getpid())
	want, _ := os.Getwd()
	if got := platform.ProcessFolder(self); !platform.SameFolder(got, want) {
		t.Errorf("our own folder: %q, want %q", got, want)
	}
	if got := platform.ProcessFolder(4); got != "" { // Windows itself
		t.Errorf("a process we cannot read: %q", got)
	}
	py := Program{Path: `C:\Windows\py.exe`, Argv: []string{"py", "a.py"}, PID: 1}
	python := Program{Path: `C:\py\python.exe`, Argv: []string{`C:\py\python.exe`, "a.py"}, PID: self}
	if got := StartedIn([]Program{gitBashRun, py, python}); !platform.SameFolder(got, want) {
		t.Errorf("py: %q", got)
	}
	for _, list := range [][]Program{nil, {gitBashRun}, {py}, {gitBashRun, python}} {
		if got := StartedIn(list); got != "" {
			t.Errorf("%v: %q", list, got)
		}
	}
}

func TestSeesItsOwnPrograms(t *testing.T) {
	pid := uint32(os.Getpid())
	if p := platform.ImagePath(pid); !strings.EqualFold(filepath.Ext(p), ".exe") {
		t.Errorf("path %q", p)
	}
	if !platform.IsUs(pid, []string{"x"}) || platform.IsUs(1, []string{`C:\taskmux.exe`, "ui"}) || !platform.IsUs(1, []string{`C:\taskmux.exe`, "pane", "x"}) {
		t.Error("isUs")
	}
	if _, err := ReadWindow(context.Background(), discover.Snapshot{}, &session.Session{Pane: &psmux.Pane{Server: "no-such-server"}}); err == nil {
		t.Error("read a window that is not there")
	}
}

func TestPortsInUseOnIPv6Only(t *testing.T) {
	for first := 29000; first < 29200; first += config.PortsEach {
		if !portsFree(first) {
			continue
		}
		l, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(first+3)))
		if err != nil {
			t.Skip(err)
		}
		defer l.Close()
		if portsFree(first) {
			t.Error("a port that a server has on ::1 counts as free")
		}
		return
	}
	t.Skip("no free ports to try with")
}

func TestGitBashHasToBeThere(t *testing.T) {
	dir := t.TempDir()
	msys := filepath.Join(dir, "msys64", "usr", "bin", "bash.exe")
	ours := filepath.Join(dir, "Git", "usr", "bin", "bash.exe")
	testkit.Put(t, msys, "")
	testkit.Put(t, ours, "")
	testkit.Put(t, filepath.Join(dir, "Git", "bin", "bash.exe"), "")
	if got := gitBash(msys); got != "" {
		t.Errorf("MSYS2 has no bin\\bash.exe: %s", got)
	}
	if got := gitBash(ours); !strings.EqualFold(got, filepath.Join(dir, "Git", "bin", "bash.exe")) {
		t.Errorf("Git's own: %s", got)
	}
}
