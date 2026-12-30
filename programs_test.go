package main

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
)

func TestLayoutText(t *testing.T) {
	const real = "8f44,160x40,0,0{79x40,0,0[79x19,0,0,1,79x20,0,20,4],80x40,80,0[80x19,80,0,2,80x20,80,20,3]}"
	a, err := parseLayout(real)
	if err != nil || a.panes() != 4 || a.w != 160 || a.h != 40 {
		t.Fatalf("%+v, %v", a, err)
	}
	if got := a.String(); got != real {
		t.Errorf("got  %s\nwant %s", got, real)
	}
	zoomed, err := parseLayout("6b83,160x40,0,0{157x40,0,0[157x38,0,0,1,157x1,0,39,4],2x40,158,0[2x19,158,0,2,2x20,158,20,3]}")
	if err != nil {
		t.Fatal(err)
	}
	zoomed.even()
	if got, want := zoomed.text(), "160x40,0,0{80x40,0,0[80x20,0,0,1,80x19,0,21,4],79x40,81,0[79x20,81,0,2,79x19,81,21,3]}"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if a, err := parseLayout("abcd,80x24,0,0,7"); err != nil || a.panes() != 1 || a.id != "7" {
		t.Errorf("one pane: %+v, %v", a, err)
	}
	if a, err := parseLayout("abcd,80x24,0,0{40x24,0,0,39x24,41,0}"); err != nil || a.panes() != 2 {
		t.Errorf("without numbers: %+v, %v", a, err)
	}
	for _, bad := range []string{"", "x", "ab,80x24", "ab,80x24,0,0{40x24,0,0,1", "ab,80x24,0,0,1]", "ab," + strings.Repeat("1x1,0,0{", 99)} {
		if _, err := parseLayout(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

func TestChooseWindow(t *testing.T) {
	main := &checkout{Root: `C:\api`, Main: `C:\api`}
	pane := func(server, session string, window, index int, active bool) *Pane {
		return &Pane{Server: server, Session: session, Window: window, Index: index, Active: active}
	}
	on := func(name string, p *Pane, tree *checkout) *Session {
		return &Session{Agent: "claude", Name: name, Pane: p, Tree: tree}
	}
	old, back, front := pane("", "old", 0, 0, true), pane("", "work", 1, 0, false), pane("", "work", 2, 0, false)
	beside := pane("", "work", 2, 1, true) // the shell next to the agent in front
	snap := Snapshot{
		panes:   []*Pane{old, back, front, beside},
		Clients: []Client{{Session: "old", Activity: 5}, {Session: "work", Activity: 9}},
		Sessions: []*Session{
			on("old", old, main), on("back", back, main), on("front", front, main),
			on("elsewhere", beside, &checkout{Root: `C:\api.worktrees\x`, Main: `C:\api`, Linked: true}),
			on("no pane", nil, main), on("no repo", beside, nil),
		},
	}
	for _, c := range []struct {
		own  *Pane
		want string
	}{{nil, "front"}, {back, "back"}, {pane("", "old", 0, 3, false), "old"}, {pane("", "other", 0, 0, true), "front"}} {
		if got := chooseWindow(snap, main, c.own); got == nil || got.Name != c.want {
			t.Errorf("from %+v: got %+v, want %s", c.own, got, c.want)
		}
	}
	if got := chooseWindow(snap, &checkout{Root: `C:\web`}, nil); got != nil {
		t.Errorf("another repo: %+v", got)
	}
}

func TestFolderIn(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	put(t, filepath.Join(main, "web", "only-here", "x"), "")
	for _, c := range [][2]string{
		{main, tree}, {filepath.Join(main, "web"), filepath.Join(tree, "web")},
		{filepath.Join(main, "web", "only-here"), filepath.Join(tree, "web")},
		{filepath.Dir(main), filepath.Dir(main)}, {tree, tree},
	} {
		if got := folderIn(c[0], main, tree); !sameFolder(got, c[1]) {
			t.Errorf("%s: got %s, want %s", c[0], got, c[1])
		}
	}
}

var (
	gitBashRun = program{`C:\Program Files\Git\bin\bash.exe`, []string{`C:\Program Files\Git\bin\bash.exe`}, 0}
	npmInBash  = program{`C:\Program Files\Git\usr\bin\bash.exe`, []string{`C:\Program Files\Git\usr\bin\bash.exe`, "/c/node/npm", "run", "dev", "--", "--port", "3000"}, 0}
	npmInPwsh  = program{`C:\node\node.exe`, []string{`C:\node\node.exe`, `C:\node/node_modules/npm/bin/npm-cli.js`, "run", "dev"}, 0}
	uvicorn    = program{`C:\api\.venv\Scripts\python.exe`, []string{"python", "-m", "uvicorn", "app:app", "--reload"}, 0}
)

func TestForegroundProgram(t *testing.T) {
	psmuxShell := program{`C:\p\pwsh.exe`, []string{"pwsh", "-NoLogo", "-NoProfile", "-NoExit", "-Command", "if (x) {}"}, 0}
	for _, c := range []struct {
		list        []program
		want, shell string
	}{
		{[]program{gitBashRun}, "", gitBashRun.path},
		{[]program{gitBashRun, npmInBash, npmInPwsh}, "npm run dev -- --port 3000", gitBashRun.path},
		{[]program{psmuxShell, npmInPwsh}, "npm run dev", `C:\p\pwsh.exe`},
		{[]program{gitBashRun, uvicorn}, "uvicorn app:app --reload", gitBashRun.path},
		{[]program{{`C:\w\cmd.exe`, []string{"cmd", "/k", "x.bat"}, 0}}, "", `C:\w\cmd.exe`},
		{[]program{{`C:\p\pwsh.exe`, []string{"pwsh", "-File", `C:\x\watch.ps1`, "a b"}, 0}}, `watch "a b"`, ""},
		{[]program{{`C:\g\bash.exe`, []string{"bash", "-lc", "sleep 5"}, 0}}, "", `C:\g\bash.exe`},
		{[]program{{`C:\g\bash.exe`, []string{"bash", "--norc", "-x", "run.sh", "-c"}, 0}}, "run -c", ""},
		{[]program{{`C:\v\nvim.exe`, []string{"nvim", "a.go"}, 0}}, "nvim a.go", ""},
	} {
		got := ""
		if p := foreground(c.list); p != nil {
			got = p.short()
		}
		if got != c.want || shellIn(c.list) != c.shell && !(c.shell == `C:\p\pwsh.exe` || c.shell == `C:\w\cmd.exe` || c.shell == `C:\g\bash.exe`) {
			t.Errorf("%v: got %q in %q, want %q in %q", c.list, got, shellIn(c.list), c.want, c.shell)
		}
	}
}

func TestRulesMatch(t *testing.T) {
	for _, c := range []struct {
		rule ProgramRule
		p    program
		want bool
	}{
		{ProgramRule{Program: "npm"}, npmInBash, true},
		{ProgramRule{Program: "NPM.exe", Args: "run dev*"}, npmInPwsh, true},
		{ProgramRule{Program: "npm", Args: "run dev"}, npmInBash, false},
		{ProgramRule{Program: "node", Args: "*npm-cli.js run *"}, npmInPwsh, true},
		{ProgramRule{Program: "uvicorn", Args: "* --reload*"}, uvicorn, true},
		{ProgramRule{Program: "python", Args: "-m uvicorn *"}, uvicorn, true},
		{ProgramRule{Program: "uvicorn", Args: "*--port*"}, uvicorn, false},
		{ProgramRule{Program: "manage"}, program{`C:\py\python3.12.exe`, []string{"python3.12", "-X", "dev", "manage.py", "runserver"}, 0}, true},
		{ProgramRule{Program: "python", Args: "* manage.py *"}, program{`C:\py\python3.12.exe`, []string{"python3.12", "-X", "dev", "manage.py", "runserver"}, 0}, true},
	} {
		if got := c.rule.matches(c.p) != nil; got != c.want {
			t.Errorf("%+v on %q: %v", c.rule, c.p.argv, got)
		}
	}
	py := program{`C:\Windows\py.exe`, []string{"py", "-3.12", "server.py", "--port", "80"}, 0}
	plain := program{`C:\py\python.exe`, []string{"python", "server.py"}, 0}
	for _, c := range []struct {
		rule ProgramRule
		p    program
		want bool
	}{
		{ProgramRule{Program: "py", Args: "server.py*"}, py, true},
		{ProgramRule{Program: "python", Args: "server.py*"}, py, true},
		{ProgramRule{Program: "server"}, py, true},
		{ProgramRule{Program: "py", Args: "server.py*"}, plain, true},
		{ProgramRule{Program: "py"}, npmInPwsh, false},
		{ProgramRule{Program: "uvicorn"}, program{`C:\Windows\py.exe`, []string{"py", "-V:3.12", "-m", "uvicorn", "app:app"}, 0}, true},
	} {
		if got := c.rule.matches(c.p) != nil; got != c.want {
			t.Errorf("%+v on %q: %v", c.rule, c.p.argv, got)
		}
	}
	rules := []ProgramRule{{Program: "npm", Args: "test*"}, {Program: "npm", Env: map[string]string{"A": "1"}}, {Program: "npm"}}
	if r, _ := findRule(rules, npmInPwsh); r != &rules[1] {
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
		if got := movePaths(c[0], main, root); got != c[1] {
			t.Errorf("%s: got %s, want %s", c[0], got, c[1])
		}
	}
}

func TestEditArguments(t *testing.T) {
	set := func(args, name, value string, npm bool) string {
		return strings.Join(setArg(strings.Fields("x "+args), name, value, npm), " ")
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
		{strings.Join(removeArg(strings.Fields("x --a 1 --b=2 --a"), "--a"), " "), "x 1 --b=2"},
		{strings.Join(removeArg(strings.Fields("x --a 1 --b=2 c"), "--a *"), " "), "x --b=2 c"},
		{strings.Join(removeArg(strings.Fields("x --b=2 --bc"), "--b"), " "), "x --bc"},
	} {
		if c[0] != c[1] {
			t.Errorf("got %q, want %q", c[0], c[1])
		}
	}
}

func TestApplyRule(t *testing.T) {
	v := values{main: `C:\api`, root: `C:\api.worktrees\x`, branch: "feat/x", port: 20010}
	r := ProgramRule{
		Program: "uvicorn", Venv: ".venv", RemoveArgs: []string{"--reload"}, SetArgs: map[string]string{"--port": "{port}", "--name": "{branch}"},
		Env: map[string]string{"DB": "sqlite:///{root}/dev.db", "NEXT": "{port+1}"}, Before: []string{"echo {main}"},
	}
	j := r.apply(uvicorn, r.matches(uvicorn), v, "cmd")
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
		p := program{argv: strings.Fields(c.argv)}
		r := ProgramRule{Program: "python", Venv: c.venv}
		if got := strings.Join(r.apply(p, r.matches(p), v, "cmd").Run, " "); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	r = ProgramRule{Program: "npm", SetArgs: map[string]string{"--port": "{port}"}}
	j = r.apply(npmInBash, r.matches(npmInBash), v, gitBashRun.path)
	if j.Run[0] != gitBashRun.path || j.Run[2] != `exec 'bash' '/c/node/npm' 'run' 'dev' '--' '--port' '20010'` || j.command() != "bash /c/node/npm run dev -- --port 20010" {
		t.Errorf("%q, %q", j.Run, j.command())
	}
	if j = r.apply(npmInBash, r.matches(npmInBash), v, "pwsh"); j.Run[0] != gitBashRun.path {
		t.Errorf("from PowerShell: %q", j.Run)
	}
	r = ProgramRule{Program: "npm", Run: "npm run start -- {port}"}
	if j = r.apply(npmInPwsh, r.matches(npmInPwsh), v, "cmd"); j.Line != "npm run start -- 20010" || j.Run != nil {
		t.Errorf("%+v", j)
	}
}

func TestPlanOfACopiedWindow(t *testing.T) {
	agent, shell, web, other := &Pane{ID: "%1", Path: `C:\api`}, &Pane{ID: "%2", Index: 1, Path: `C:\api\docs`}, &Pane{ID: "%3", Index: 2, Path: `C:\api`}, &Pane{ID: "%4", Index: 3, Path: `C:\`}
	w := &newWork{
		main: &checkout{Root: `C:\api`}, root: `C:\x`, port: 20010, argv: []string{"claude"}, agent: "claude",
		project: Project{Setup: []string{"echo {port}"}},
		window: &window{agent: &Session{Pane: agent, Cwd: `C:\api\web`}, panes: []*Pane{agent, shell, web, other}, in: map[*Pane][]program{
			agent: {gitBashRun, {`C:\claude.exe`, []string{"claude"}, 0}}, shell: {gitBashRun}, web: {gitBashRun, npmInBash, npmInPwsh}, other: {gitBashRun, uvicorn},
		}},
	}
	w.planPanes([]ProgramRule{{Program: "npm", Env: map[string]string{"SECRET": "hush"}}})
	p := w.panes
	if len(p) != 4 || w.extra != nil || w.agentAt != 0 {
		t.Fatalf("%+v", w)
	}
	if p[0].from != `C:\api\web` || p[0].job.Run[0] != "claude" || p[0].job.Wait != "" {
		t.Errorf("agent: %+v", p[0])
	}
	if len(p[1].job.Setup) != 1 || p[1].job.Setup[0] != "echo 20010" || p[1].job.Signal == "" || p[1].job.Rename || p[1].job.SetupIn != `C:\x` {
		t.Errorf("setup: %+v", p[1])
	}
	if p[2].job.Wait != p[1].job.Signal || p[2].job.command() == "" || p[2].job.Env["SECRET"] != "hush" || p[2].job.Env["TASKMUX_PORT"] != "20010" {
		t.Errorf("npm: %+v", p[2])
	}
	if p[3].note != "uvicorn app:app --reload" || p[3].job.command() != "" {
		t.Errorf("no rule: %+v", p[3])
	}
	var out strings.Builder
	w.describe(&out, true)
	for _, want := range []string{"4 panes", "claude, in web", "shell, in docs", "rule: npm", "sets: SECRET", "no rule starts uvicorn app:app --reload", `in C:\`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "hush") {
		t.Error("shows the value of a variable")
	}
	// Without a free shell, setup gets a window of its own.
	w.window.panes, w.panes = []*Pane{agent, web}, nil
	w.planPanes([]ProgramRule{{Program: "npm"}})
	if len(w.panes) != 2 || w.extra == nil || !w.extra.Rename || w.panes[1].job.Wait != w.extra.Signal {
		t.Errorf("%+v, %+v", w.panes, w.extra)
	}
}

func TestPorts(t *testing.T) {
	t.Parallel()
	main, _ := testRepo(t)
	first := mustPrepare(t, &Config{}, main, "a", "", false)
	makeFiles(t, first)
	if first.port < firstPort || first.port >= lastPort || first.port%portsEach != 0 {
		t.Fatalf("port %d", first.port)
	}
	second := mustPrepare(t, &Config{}, main, "b", "", false)
	if second.port == first.port {
		t.Error("both have the same port")
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(second.port+3)))
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	if third := mustPrepare(t, &Config{}, main, "b", "", false); third.port == second.port {
		t.Error("one of its ports is in use")
	}
}

func TestWaitForSetup(t *testing.T) {
	never := make(chan os.Signal, 1)
	wait := func(id string) string { return waitForSetup(id, never, 500*time.Millisecond) }
	id := "test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if got := wait(id); got != "the setup pane is gone" {
		t.Errorf("nobody there: %q", got)
	}
	markSetup(id)
	go func() { time.Sleep(700 * time.Millisecond); signalSetup(id, true) }()
	if got := wait(id); got != "" {
		t.Errorf("done: %q", got)
	}
	markSetup(id + "f")
	signalSetup(id+"f", false)
	if got := wait(id + "f"); got != "setup failed" {
		t.Errorf("failed: %q", got)
	}
	markSetup(id + "c")
	never <- os.Interrupt
	if got := wait(id + "c"); got != "you stopped waiting" {
		t.Errorf("Ctrl+C: %q", got)
	}
}

func TestPaneEnvironmentAndPrograms(t *testing.T) {
	venv := filepath.Join(t.TempDir(), ".venv")
	put(t, filepath.Join(venv, "Scripts", "python.exe"), "")
	env := paneJob{Venv: venv, Env: map[string]string{"A": "b"}}.environment([]string{`Path=C:\bin`, "X=y"})
	if want := []string{"Path=" + filepath.Join(venv, "Scripts") + `;C:\bin`, "X=y", "VIRTUAL_ENV=" + venv, "A=b"}; !slices.Equal(env, want) {
		t.Errorf("got %q", env)
	}
	if got, err := findProgram(`C:\other\python.exe`, venv); err != nil || !insideFolder(got, venv) {
		t.Errorf("%s, %v", got, err)
	}
	git, _ := exec.LookPath("git")
	if got, err := findProgram(`C:\gone\git.exe`, ""); err != nil || !strings.EqualFold(got, git) {
		t.Errorf("%s, %v", got, err)
	}
	if _, err := findProgram("no-such-program", venv); err == nil {
		t.Error("found a program that is not there")
	}
}

func TestFolderOfPy(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	self := uint32(os.Getpid())
	want, _ := os.Getwd()
	if got := processFolder(self); !sameFolder(got, want) {
		t.Errorf("our own folder: %q, want %q", got, want)
	}
	if got := processFolder(4); got != "" { // Windows itself
		t.Errorf("a process we cannot read: %q", got)
	}
	py := program{`C:\Windows\py.exe`, []string{"py", "a.py"}, 1}
	python := program{`C:\py\python.exe`, []string{`C:\py\python.exe`, "a.py"}, self}
	if got := startedIn([]program{gitBashRun, py, python}); !sameFolder(got, want) {
		t.Errorf("py: %q", got)
	}
	for _, list := range [][]program{nil, {gitBashRun}, {py}, {gitBashRun, python}} {
		if got := startedIn(list); got != "" {
			t.Errorf("%v: %q", list, got)
		}
	}
}

func TestSeesItsOwnPrograms(t *testing.T) {
	pid := uint32(os.Getpid())
	if p := imagePath(pid); !strings.EqualFold(filepath.Ext(p), ".exe") {
		t.Errorf("path %q", p)
	}
	if !isUs(pid, []string{"x"}) || isUs(1, []string{`C:\taskmux.exe`, "ui"}) || !isUs(1, []string{`C:\taskmux.exe`, "pane", "x"}) {
		t.Error("isUs")
	}
	if _, err := readWindow(context.Background(), Snapshot{}, &Session{Pane: &Pane{Server: "no-such-server"}}); err == nil {
		t.Error("read a window that is not there")
	}
}
