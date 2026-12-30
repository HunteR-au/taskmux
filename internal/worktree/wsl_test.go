package worktree

import (
	"strings"
	"testing"

	"taskmux/internal/agent/discover"
	"taskmux/internal/git"
	"taskmux/internal/psmux"
	"taskmux/internal/testkit"
	"taskmux/internal/wsl"
)

// Windows lets a folder be renamed and removed while programs of Linux are in
// it, so those have to be looked for.
func TestProgramsInWSLBlock(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	inTree := wsl.ToLinux("Ubuntu", "", tree)
	own := &psmux.Pane{Session: "s", ID: "%1", Path: tree}
	other := &psmux.Pane{Session: "work", ID: "%2", Path: main}
	ref := func(p *psmux.Pane) *wsl.PaneRef { return &wsl.PaneRef{Session: p.Session, ID: p.ID} }
	snap := func(procs ...wsl.Proc) discover.Snapshot {
		return discover.Snapshot{
			Panes:   []*psmux.Pane{own, other},
			Distros: []wsl.Distro{{Name: "Ubuntu", Running: true, Version: 2}, {Name: "kali-linux", Version: 2}},
			WSL:     map[string]*wsl.Snapshot{"Ubuntu": {Distro: "Ubuntu", Mount: "/mnt/", Procs: procs}},
		}
	}
	for _, c := range []struct {
		what     string
		proc     wsl.Proc
		finish   string // what stops finish; "" when nothing does
		dropping bool   // whether the same stops drop
	}{
		{"a shell in the session that ends", wsl.Proc{PID: 5, Name: "bash", Cwd: inTree, Pane: ref(own)}, "", false},
		{"a program elsewhere", wsl.Proc{PID: 5, Name: "sleep", Cwd: "/root"}, "", false},
		{"a folder whose name only starts the same", wsl.Proc{PID: 5, Name: "sleep", Cwd: inTree + "-2"}, "", false},
		{"a program outside psmux", wsl.Proc{PID: 5, Name: "sleep", Cwd: inTree + "/web"}, "sleep (process 5 in Ubuntu of WSL) is in this folder", true},
		{"a pane of another session", wsl.Proc{PID: 5, Name: "bash", Cwd: inTree, Pane: ref(other)}, "bash (process 5 in the psmux pane work:0.0) is in this folder", true},
		{"an editor in the session that ends", wsl.Proc{PID: 5, Name: "vim", Cwd: "/root", Pane: ref(own)}, "vim is open in the psmux pane s:0.0; save", false},
	} {
		w := looked(t, tree, snap(c.proc))
		err := w.Blocked(false)
		if c.finish == "" && err != nil || c.finish != "" && (err == nil || !strings.Contains(err.Error(), c.finish)) {
			t.Errorf("%s: finish: %v", c.what, err)
		}
		if err := w.Blocked(true); (err != nil) != c.dropping {
			t.Errorf("%s: drop: %v", c.what, err)
		}
	}
}

func TestUnseenPaneOfWSLBlocks(t *testing.T) {
	t.Parallel()
	_, tree := testkit.TestRepo(t)
	pane := &psmux.Pane{Session: "work", ID: "%2", Path: `C:\`}
	snap := discover.Snapshot{Panes: []*psmux.Pane{pane}, Unseen: []*psmux.Pane{pane}, PaneDistro: map[*psmux.Pane]string{pane: "Ubuntu"}}
	_, err := Inspect(t.Context(), snap, git.Open(tree))
	if err == nil || !strings.Contains(err.Error(), "shows Ubuntu of WSL, which taskmux cannot look into") {
		t.Errorf("got %v", err)
	}
}

func TestWSLIsAShell(t *testing.T) {
	idle := []Program{{`C:\Windows\System32\wsl.exe`, []string{"wsl.exe", "-d", "kali-linux"}, 1}}
	if Foreground(idle) != nil || ShellIn(idle) == "" || DistroIn(idle) != "kali-linux" {
		t.Errorf("an idle wsl.exe is the pane's shell: %v %q %q", Foreground(idle), ShellIn(idle), DistroIn(idle))
	}
	cmd := ShellCommand(`C:\Windows\System32\wsl.exe`, `echo "a b" && make`)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != `wsl.exe --shell-type login -- echo "a b" && make` {
		t.Errorf("got %+v", cmd.SysProcAttr)
	}
}
