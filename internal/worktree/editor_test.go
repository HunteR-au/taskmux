package worktree

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/psmux"
	"taskmux/internal/testkit"
	"taskmux/internal/wsl"
)

func editorNamed(t *testing.T, name string) *config.Editor {
	t.Helper()
	e := config.EditorConfig{Name: name}.Editor()
	if e == nil {
		t.Fatal("no editor " + name)
	}
	return e
}

func TestPlaceEditor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		setting, root, agent, mount string
		want                        EditorPlace
	}{
		{"", `G:\x`, "", "", EditorPlace{}},
		{"", `\\wsl.localhost\Ubuntu\home\u\my proj`, "", "", EditorPlace{"Ubuntu", "/home/u/my proj"}},
		{"auto", `\\wsl$\Ubuntu\home\u\proj`, "", "", EditorPlace{"Ubuntu", "/home/u/proj"}},
		{"", `\\wsl.localhost\ubuntu\home\u\proj`, "Ubuntu", "", EditorPlace{"Ubuntu", "/home/u/proj"}},
		// The checkout's distro, not the one of an agent that cannot reach it.
		{"", `\\wsl.localhost\Ubuntu\home\u\proj`, "kali-linux", "", EditorPlace{"Ubuntu", "/home/u/proj"}},
		{"", `G:\work\x`, "Ubuntu", "", EditorPlace{"Ubuntu", "/mnt/g/work/x"}},
		{"", `G:\work\x`, "Ubuntu", "/drives", EditorPlace{"Ubuntu", "/drives/g/work/x"}},
		{"", `\\server\share\x`, "Ubuntu", "", EditorPlace{}},
		{"", `G:\x`, "not a name", "", EditorPlace{}},
		{"never", `\\wsl.localhost\Ubuntu\home\u\proj`, "Ubuntu", "", EditorPlace{}},
		{"never", `G:\x`, "Ubuntu", "", EditorPlace{}},
	} {
		got := PlaceEditor(config.EditorConfig{Name: "vim", WSL: c.setting}, &git.Checkout{Root: c.root}, c.agent, c.mount)
		if got != c.want {
			t.Errorf("%q %s, agent in %q: %+v, want %+v", c.setting, c.root, c.agent, got, c.want)
		}
	}
}

func TestTerminalEditorCommand(t *testing.T) {
	t.Setenv("SystemRoot", `C:\Windows`)
	helix, vim := editorNamed(t, "helix"), editorNamed(t, "vim")
	for _, c := range []struct {
		root  string
		e     *config.Editor
		place EditorPlace
		argv  []string
		dir   string
	}{
		{`G:\x`, helix, EditorPlace{}, []string{`C:\bin\hx.exe`, "."}, `G:\x`},
		{`G:\x`, vim, EditorPlace{"Ubuntu", "/mnt/g/x"},
			[]string{`C:\Windows\System32\wsl.exe`, "-d", "Ubuntu", "--cd", "/mnt/g/x", "--shell-type", "login", "--", "vim", "."}, `G:\x`},
		{`\\wsl.localhost\Ubuntu\home\u\a b&c`, helix, EditorPlace{"Ubuntu", "/home/u/a b&c"},
			[]string{`C:\Windows\System32\wsl.exe`, "-d", "Ubuntu", "--cd", "/home/u/a b&c", "--shell-type", "login", "--", "hx", "."}, ""},
		// The editor of Windows: no program can be started in that folder by psmux.
		{`\\wsl.localhost\Ubuntu\home\u\proj`, helix, EditorPlace{}, []string{`C:\bin\hx.exe`, `\\wsl.localhost\Ubuntu\home\u\proj`}, ""},
	} {
		argv, dir := terminalEditor(&git.Checkout{Root: c.root}, c.e, c.place, `C:\bin\hx.exe`)
		if !slices.Equal(argv, c.argv) || dir != c.dir {
			t.Errorf("%s in %s: %q in %q", c.root, c.place, argv, dir)
		}
	}
}

// codeInstall makes the files of VS Code that matter, and returns its code.cmd.
func codeInstall(t *testing.T, version, line string) string {
	t.Helper()
	dir := t.TempDir()
	testkit.Put(t, filepath.Join(dir, "Code.exe"), "")
	testkit.Put(t, filepath.Join(dir, version, "resources", "app", "out", "cli.js"), "")
	path := filepath.Join(dir, "bin", "code.cmd")
	testkit.Put(t, path, "@echo off\r\nsetlocal\r\nset VSCODE_DEV=\r\nset ELECTRON_RUN_AS_NODE=1\r\n"+line+"\r\nIF %ERRORLEVEL% NEQ 0 EXIT /b %ERRORLEVEL%\r\nendlocal\r\n")
	return path
}

func TestCodeProgram(t *testing.T) {
	t.Parallel()
	old := codeInstall(t, "", `"%~dp0..\Code.exe" "%~dp0..\resources\app\out\cli.js" %*`)
	versioned := codeInstall(t, "5333c1dd67", `"%~dp0..\Code.exe" "%~dp0..\5333c1dd67\resources\app\out\cli.js" %*`)
	for path, version := range map[string]string{old: "", versioned: "5333c1dd67"} {
		top := filepath.Dir(filepath.Dir(path))
		want := []string{filepath.Join(top, "Code.exe"), filepath.Join(top, version, "resources", "app", "out", "cli.js")}
		if got, ok := codeProgram(path); !ok || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v", path, got, ok)
		}
	}
	gone := codeInstall(t, "", `"%~dp0..\Code.exe" "%~dp0..\1234\resources\app\out\cli.js" %*`)
	other := codeInstall(t, "", `node "%~dp0\node_modules\code\cli.js" %*`)
	for _, path := range []string{gone, other, filepath.Join(t.TempDir(), "none.cmd")} {
		if got, ok := codeProgram(path); ok {
			t.Errorf("%s: %q", path, got)
		}
	}
}

func TestRemoteURI(t *testing.T) {
	t.Parallel()
	for dir, want := range map[string]string{
		"/home/u/proj":         "vscode-remote://wsl+Ubuntu/home/u/proj",
		"/":                    "vscode-remote://wsl+Ubuntu/",
		"/root/a b&c%d/my.pro": "vscode-remote://wsl+Ubuntu/root/a%20b&c%25d/my.pro",
		"/srv/what?/#1/é":      "vscode-remote://wsl+Ubuntu/srv/what%3F/%231/%C3%A9",
	} {
		if got := RemoteURI(EditorPlace{"Ubuntu", dir}); got != want {
			t.Errorf("%s: %s", dir, got)
		}
	}
	if got := RemoteURI(EditorPlace{"Ubuntu-24.04", "/x"}); got != "vscode-remote://wsl+Ubuntu-24.04/x" {
		t.Error(got)
	}
}

func TestCodeCommand(t *testing.T) {
	t.Parallel()
	code := editorNamed(t, "vscode")
	launcher := codeInstall(t, "5333c1dd67", `"%~dp0..\Code.exe" "%~dp0..\5333c1dd67\resources\app\out\cli.js" %*`)
	direct, _ := codeProgram(launcher)
	other := filepath.Join(t.TempDir(), "code.cmd")
	testkit.Put(t, other, "@echo off\r\ncode-server %*\r\n")
	inUbuntu := EditorPlace{"Ubuntu", "/home/u/a&b"}
	plain := EditorPlace{"Ubuntu", "/home/u/proj"}
	for _, c := range []struct {
		what, path, root string
		place            EditorPlace
		argv             []string
		dir              string
		node             bool
		fails            string
	}{
		{"a drive", launcher, `G:\a & b%`, EditorPlace{}, slices.Concat(direct, []string{"-n", `G:\a & b%`}), "", true, ""},
		{"a share, in Windows", launcher, `\\wsl.localhost\Ubuntu\home\u\a&b`, EditorPlace{}, slices.Concat(direct, []string{"-n", `\\wsl.localhost\Ubuntu\home\u\a&b`}), "", true, ""},
		{"a share", launcher, `\\wsl.localhost\Ubuntu\home\u\a&b`, inUbuntu, slices.Concat(direct, []string{"-n", "--folder-uri", "vscode-remote://wsl+Ubuntu/home/u/a&b"}), "", true, ""},
		{"an agent's distro", launcher, `G:\x`, EditorPlace{"Ubuntu", "/mnt/g/x"}, slices.Concat(direct, []string{"-n", "--folder-uri", "vscode-remote://wsl+Ubuntu/mnt/g/x"}), "", true, ""},
		{"Code.exe on PATH", `C:\vs\Code.exe`, `G:\x`, EditorPlace{}, []string{`C:\vs\Code.exe`, "-n", `G:\x`}, "", false, ""},
		// Another launcher runs under cmd.exe.
		{"old way", other, `G:\a & b%`, EditorPlace{}, []string{other, "-n", "."}, `G:\a & b%`, false, ""},
		{"old way, a share", other, `\\wsl.localhost\Ubuntu\home\u\proj`, EditorPlace{}, []string{other, "-n", `\\wsl.localhost\Ubuntu\home\u\proj`}, "", false, ""},
		{"old way, a distro", other, `\\wsl.localhost\Ubuntu\home\u\proj`, plain, []string{other, "-n", "--folder-uri", "vscode-remote://wsl+Ubuntu/home/u/proj"}, "", false, ""},
		{"old way, a share with &", other, `\\wsl.localhost\Ubuntu\home\u\a&b`, EditorPlace{}, nil, "", false, "would not survive"},
		{"old way, a distro with &", other, `\\wsl.localhost\Ubuntu\home\u\a&b`, inUbuntu, nil, "", false, "would not survive"},
	} {
		argv, dir, node, err := codeCommand(&git.Checkout{Root: c.root}, code, c.place, c.path)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%s: %v", c.what, err)
			}
			continue
		}
		if err != nil || !slices.Equal(argv, c.argv) || dir != c.dir || node != c.node {
			t.Errorf("%s: %q in %q, %v, %v", c.what, argv, dir, node, err)
		}
	}
}

func TestCodeEnv(t *testing.T) {
	t.Parallel()
	env := []string{"PATH=x", "VSCODE_DEV=1", "electron_run_as_node=0"}
	if got := codeEnv(env, true); !slices.Equal(got, []string{"PATH=x", "ELECTRON_RUN_AS_NODE=1"}) {
		t.Errorf("got %q", got)
	}
	if got := codeEnv(env, false); !slices.Equal(got, env) {
		t.Errorf("got %q", got)
	}
}

func TestWSLExtension(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if lacksWSLExtension(filepath.Join(dir, "none")) {
		t.Error("a folder that is not there tells nothing")
	}
	if err := os.Mkdir(filepath.Join(dir, "ms-python.python-2026.14.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !lacksWSLExtension(dir) {
		t.Error("it is not there")
	}
	if err := os.Mkdir(filepath.Join(dir, "ms-vscode-remote.remote-wsl-0.99.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if lacksWSLExtension(dir) {
		t.Error("it is there")
	}
}

// An editor in a distro is not a program that Windows sees.
func TestEditorPaneInWSL(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	shell := &psmux.Pane{Server: "s", Session: "work", ID: "%1"}
	editor := &psmux.Pane{Server: "s", Session: "work", ID: "%2"}
	panes := []*psmux.Pane{shell, editor}
	ref := func(p *psmux.Pane) *wsl.PaneRef { return &wsl.PaneRef{Server: p.Server, Session: p.Session, ID: p.ID} }
	in := func(dir string) string { return wsl.ToLinux("Ubuntu", "", dir) }
	vim, helix := editorNamed(t, "vim"), editorNamed(t, "helix")
	for _, c := range []struct {
		what string
		proc wsl.Proc
		root string
		e    *config.Editor
		want *psmux.Pane
	}{
		{"vim in the worktree", wsl.Proc{Name: "vim", Cwd: in(tree), Pane: ref(editor)}, tree, vim, editor},
		{"vim in a folder of it", wsl.Proc{Name: "vim", Cwd: in(filepath.Join(tree, "web")), Pane: ref(editor)}, tree, vim, editor},
		{"a folder whose name only starts the same", wsl.Proc{Name: "vim", Cwd: in(tree) + "-2", Pane: ref(editor)}, tree, vim, nil},
		{"another editor", wsl.Proc{Name: "vim", Cwd: in(tree), Pane: ref(editor)}, tree, helix, nil},
		{"helix", wsl.Proc{Name: "hx", Cwd: in(tree), Pane: ref(editor)}, tree, helix, editor},
		{"another checkout", wsl.Proc{Name: "vim", Cwd: in(tree), Pane: ref(editor)}, main, vim, nil},
		{"outside psmux", wsl.Proc{Name: "vim", Cwd: in(tree)}, tree, vim, nil},
		{"another psmux server", wsl.Proc{Name: "vim", Cwd: in(tree), Pane: &wsl.PaneRef{Server: "t", Session: "work", ID: "%2"}}, tree, vim, nil},
		{"a shell", wsl.Proc{Name: "bash", Cwd: in(tree), Pane: ref(shell)}, tree, vim, nil},
	} {
		distros := map[string]*wsl.Snapshot{
			"Ubuntu": {Distro: "Ubuntu", Mount: "/mnt/", Procs: []wsl.Proc{{Name: "bash", Cwd: "/root", Pane: ref(shell)}, c.proc}},
			"kali":   {Distro: "kali", Mount: "/mnt/"},
		}
		if got := editorPaneInWSL(panes, distros, git.Open(c.root), c.e); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
	// A distro that has the drives elsewhere calls the folder something else.
	moved := map[string]*wsl.Snapshot{"Ubuntu": {Distro: "Ubuntu", Mount: "/drives/", Procs: []wsl.Proc{{Name: "vim", Cwd: in(tree), Pane: ref(editor)}}}}
	if got := editorPaneInWSL(panes, moved, git.Open(tree), vim); got != nil {
		t.Errorf("found %v", got)
	}
	if got := editorPaneInWSL(panes, nil, git.Open(tree), vim); got != nil {
		t.Errorf("found %v", got)
	}
}
