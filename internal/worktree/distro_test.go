package worktree

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
	"taskmux/internal/wsl"
)

// inDistro makes the questions to a distro answer as if the helper of this
// build were there, with an agent to start.
func inDistro(t *testing.T, distro, home string, agents ...string) discover.Snapshot {
	t.Helper()
	oldHelper, oldAgents, oldUp := ownHelper, agentsIn, distroIsUp
	t.Cleanup(func() { ownHelper, agentsIn, distroIsUp = oldHelper, oldAgents, oldUp })
	ownHelper = func() (string, error) { return "build-1", nil }
	agentsIn = func(context.Context, string) []string { return agents }
	distroIsUp = func(d string) bool { return d == distro }
	return discover.Snapshot{WSL: map[string]*wsl.Snapshot{distro: {Distro: distro, Helper: "build-1", Home: home, Mount: "/mnt/"}}}
}

func TestSideOfNewWork(t *testing.T) {
	const share = `\\wsl.localhost\Ubuntu\home\me\api`
	agent := func(distro string) *Window {
		return &Window{Agent: &session.Session{Agent: "claude", Name: "fix", WSL: distro, Pane: &psmux.Pane{Session: "work"}}}
	}
	for _, c := range []struct {
		what       string
		main, root string
		window     *Window
		want       string // the distro, or a part of the error
	}{
		{"all on Windows", `G:\api`, `G:\api.worktrees\x`, nil, ""},
		{"an agent of Windows", `G:\api`, `G:\api.worktrees\x`, agent(""), ""},
		{"an agent in a distro, the repo on a drive", `G:\api`, `G:\api.worktrees\x`, agent("Ubuntu"), "Ubuntu"},
		{"the repo in a distro", share, share + `.worktrees\x`, nil, "Ubuntu"},
		{"the repo in a distro, an agent of Windows", share, share + `.worktrees\x`, agent(""), "Ubuntu"},
		{"the repo in one distro, the agent in another", share, share + `.worktrees\x`, agent("Debian"), "runs in Debian, which cannot reach it"},
		{"worktrees on a drive for a repo in a distro", share, `G:\wt\x`, nil, "its worktrees have to be there too"},
		{"worktrees in another distro", share, `\\wsl.localhost\Debian\wt\x`, nil, "its worktrees have to be there too"},
		{"worktrees in a distro for a repo on a drive", `G:\api`, share + `.worktrees\x`, agent("Ubuntu"), "and the repo is not"},
		{"a distro that does not run", `G:\api`, `G:\api.worktrees\x`, agent("Debian"), "Debian of WSL is not running"},
		{"a folder that the distro cannot reach", `\\server\share\api`, `\\server\share\api.worktrees\x`, agent("Ubuntu"), "Ubuntu of WSL cannot reach"},
	} {
		snap := inDistro(t, "Ubuntu", "/home/me")
		w := &NewWork{Main: &git.Checkout{Root: c.main}, Root: c.root, Window: c.window}
		w.Main.Distro, _, _ = wsl.FromShare(c.main)
		err := w.pickSide(snap)
		switch {
		case err != nil && (c.want == "" || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v", c.what, err)
		case err == nil && w.distro != c.want:
			t.Errorf("%s: the work is done in %q, want %q", c.what, w.distro, c.want)
		}
	}
}

// An agent in a distro is started by the helper there, and only by one that
// can do it.
func TestAgentInDistro(t *testing.T) {
	const share = `\\wsl.localhost\Ubuntu\home\me\api`
	ctx := context.Background()
	work := func(snap discover.Snapshot) *NewWork {
		w := &NewWork{Main: &git.Checkout{Root: share, Distro: "Ubuntu"}, Root: share + `.worktrees\x`, Branch: "x", Port: 20010}
		if err := w.pickSide(snap); err != nil {
			t.Fatal(err)
		}
		return w
	}
	// The PATH of Windows does not matter.
	t.Setenv("PATH", t.TempDir())
	task := "say \"hi\" to 100% of $HOME\n'now'"
	w := work(inDistro(t, "Ubuntu", "/home/me", "codex", "claude"))
	if err := w.PickAgent(ctx, &config.Config{}, "", task); err != nil || w.Agent != "codex" || !slices.Equal(w.Argv, []string{"codex", task}) {
		t.Fatalf("agent %q, command %q, %v", w.Agent, w.Argv, err)
	}
	w.PlanPanes(nil)
	job := w.Panes[0].Job
	if job.Inside != "Ubuntu" || job.Env["TASKMUX_ROOT"] != "/home/me/api.worktrees/x" || job.Env["TASKMUX_MAIN"] != "/home/me/api" || job.Env["TASKMUX_BRANCH"] != "x" || job.Env["TASKMUX_PORT"] != "20010" {
		t.Errorf("job = %+v", job)
	}
	args, err := w.paneArgs(`C:\taskmux.exe`, job, w.Root+`\web`)
	if err != nil || len(args) != 9 || strings.Join(args[1:8], " ") != "-d Ubuntu --cd ~ -e /home/me/.local/share/taskmux/taskmux pane" || !strings.HasSuffix(strings.ToLower(args[0]), `\wsl.exe`) {
		t.Fatalf("command = %q, %v", args, err)
	}
	var got PaneJob
	if b, err := base64.RawURLEncoding.DecodeString(args[8]); err != nil || json.Unmarshal(b, &got) != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Run, w.Argv) || got.Dir != "/home/me/api.worktrees/x/web" || got.Env["TASKMUX_ROOT"] != job.Env["TASKMUX_ROOT"] {
		t.Errorf("packed job = %+v", got)
	}
	// Without a window to copy, the shell of a repo in a distro is the distro.
	if w.Project.Setup = []string{"make -C {root}"}; true {
		w.Panes, w.Extra = nil, nil
		w.PlanPanes(nil)
	}
	if e := w.Extra; e == nil || platform.ProgramName(e.Shell) != "wsl" || e.Distro != "Ubuntu" || e.Setup[0] != "make -C /home/me/api.worktrees/x" || e.Inside != "" {
		t.Errorf("setup = %+v", w.Extra)
	}

	for _, c := range []struct {
		what   string
		change func(*discover.Snapshot)
		agent  string
		want   string
	}{
		{"an agent that the distro does not have", func(*discover.Snapshot) {}, "pi", "pi: not found in Ubuntu of WSL"},
		{"no helper", func(s *discover.Snapshot) { s.WSL = nil }, "claude", "no helper in Ubuntu of WSL that answers"},
		{"a helper of another build", func(s *discover.Snapshot) { s.WSL["Ubuntu"].Helper = "build-0" }, "claude", "another version of taskmux"},
		{"something that is not an agent", func(*discover.Snapshot) {}, "calc", "cannot start"},
	} {
		wsl.Forget()
		snap := inDistro(t, "Ubuntu", "/home/me", "codex", "claude")
		c.change(&snap)
		if err := work(snap).PickAgent(ctx, &config.Config{}, c.agent, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.what, err)
		}
	}
	// Only a shell needs no helper, and nothing is asked.
	agentsIn = func(context.Context, string) []string { t.Error("asked for agents"); return nil }
	if w := work(discover.Snapshot{}); w.PickAgent(ctx, &config.Config{}, "none", "") != nil || len(w.Argv) != 0 {
		t.Error("a shell alone should work without a helper")
	}
	agentsIn = func(context.Context, string) []string { return []string{} }
	if err := work(inDistro(t, "Ubuntu", "/home/me")).PickAgent(ctx, &config.Config{}, "", ""); err == nil || !strings.Contains(err.Error(), "no agent was found in Ubuntu of WSL") {
		t.Errorf("a distro without agents: %v", err)
	}
}

func TestForkInDistro(t *testing.T) {
	const id = "0a1b2c3d-1111-2222-3333-444455556666"
	home := t.TempDir()
	linuxHome := wsl.ToLinux("Ubuntu", "", home)
	if linuxHome == "" {
		t.Skip("the folder for tests is not on a drive")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir()) // the one of Windows has nothing
	testkit.Put(t, filepath.Join(home, ".claude", "projects", "-mnt-g-api", id+".jsonl"), `{"type":"user"}`+"\n")
	snap := inDistro(t, "Ubuntu", linuxHome, "claude")
	wsl.Remember(wsl.State{Distro: "Ubuntu", At: time.Now(), Running: true, Snap: snap.WSL["Ubuntu"]})
	defer wsl.Forget()
	try := func(main string, s *session.Session) (*NewWork, error) {
		s.Pane = &psmux.Pane{Session: "work"}
		w := &NewWork{Main: &git.Checkout{Root: main}, Root: main + `.worktrees\x`, Branch: "x", Fork: true, Window: &Window{Agent: s}}
		w.Main.Distro, _, _ = wsl.FromShare(main)
		if err := w.pickSide(snap); err != nil {
			t.Fatal(err)
		}
		return w, w.PickAgent(context.Background(), &config.Config{}, "", "go on")
	}
	w, err := try(`G:\api`, &session.Session{Agent: "claude", ID: id, WSL: "Ubuntu"})
	if err != nil || strings.Join(w.Argv[:4], " ") != "claude --resume "+id+" --fork-session" {
		t.Fatalf("command = %q, %v", w.Argv, err)
	}
	if task := w.Argv[4]; !strings.Contains(task, "git worktree, /mnt/g/api.worktrees/x, on branch x") || !strings.Contains(task, "files in /mnt/g/api,") || !strings.HasSuffix(task, "\n\ngo on") {
		t.Errorf("task = %q", task)
	}
	if _, err := try(`G:\api`, &session.Session{Agent: "claude", ID: strings.Replace(id, "0a", "0b", 1), WSL: "Ubuntu"}); err == nil || !strings.Contains(err.Error(), "no conversation to fork yet") {
		t.Errorf("a conversation that the distro does not have: %v", err)
	}
	// The conversation of an agent of Windows is not in the distro.
	if _, err := try(`\\wsl.localhost\Ubuntu\home\me\api`, &session.Session{Agent: "claude", ID: id}); err == nil || !strings.Contains(err.Error(), "is kept on Windows") {
		t.Errorf("a conversation on Windows for a repo in a distro: %v", err)
	}
}

func TestListeningPorts(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 3500007F:0035 00000000:0000 0A 00000000:00000000 00:00000000 00000000   991        0 39515 1 ffff 100 0 0 10 5
   1: 0100007F:4E2B 0100007F:D431 01 00000000:00000000 00:00000000 00000000     0        0 1 1 ffff 20 4 30 10 -1
   2: 00000000:4E2A 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 5256 1 ffff 100 0 0 10 0
  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:4E34 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  0 0 1 1 ffff 100 0 0 10 0
`
	got := ListeningPorts(table)
	if len(got) != 3 || !got[53] || !got[20010] || !got[20020] || got[20011] {
		t.Errorf("ports = %v", got)
	}
	free := freeGroup(got)
	if free(20010) || free(20020-config.PortsEach+1) {
		t.Error("a group with a port that something in WSL listens on counts as free")
	}
	if len(ListeningPorts("")) != 0 {
		t.Error("ports of nothing")
	}
}

func TestShellOfADistro(t *testing.T) {
	cmd := ShellCommandIn(`C:\Windows\System32\wsl.exe`, "kali-linux", `echo "a b" && make`)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != `wsl.exe -d kali-linux --shell-type login -- echo "a b" && make` {
		t.Errorf("got %+v", cmd.SysProcAttr)
	}
	// The variables of a new worktree reach a shell in a distro.
	j := PaneJob{Shell: `C:\Windows\System32\wsl.exe`, Env: map[string]string{"TASKMUX_ROOT": `G:\x`}}
	env := j.Environment([]string{"A=1", "WSLENV=USERPROFILE/p"})
	if !slices.Contains(env, "WSLENV=USERPROFILE/p:TASKMUX_MAIN/p:TASKMUX_ROOT/p:TASKMUX_BRANCH:TASKMUX_PORT") || !slices.Contains(env, `TASKMUX_ROOT=G:\x`) {
		t.Errorf("environment = %q", env)
	}
	j.Shell = "pwsh.exe"
	if env := j.Environment([]string{"A=1"}); slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "WSLENV=") }) {
		t.Errorf("environment = %q", env)
	}
}

// linuxHelper builds the helper as it is now, and puts it where a distro
// keeps it, below home.
func linuxHelper(t *testing.T, distro, home string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "taskmux")
	cmd := exec.Command("go", "build", "-o", out, "taskmux")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the helper: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	at := wsl.ToWindows(distro, "", home+"/"+filepath.ToSlash(wsl.HelperPath))
	testkit.Put(t, at, "")
	if err := os.WriteFile(at, b, 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.InDistro(t, distro, "/", `chmod 755 "$1"`, home+"/"+filepath.ToSlash(wsl.HelperPath))
}

// fakeAgent is a program called claude that writes down how it was started.
func fakeAgent(t *testing.T, distro, dir string) (bin, note string) {
	t.Helper()
	bin, note = dir+"/bin", dir+"/started.txt"
	testkit.InDistro(t, distro, "/", `mkdir -p "$1" && cat > "$1/claude" <<'EOF' && chmod 755 "$1/claude"
#!/bin/sh
{ pwd; echo "$TASKMUX_MAIN|$TASKMUX_ROOT|$TASKMUX_BRANCH|$TASKMUX_PORT"; printf '[%s]' "$@"; } > "$(dirname "$0")/../started.txt"
EOF`, bin)
	return bin, note
}

// startPane runs the command of a pane as psmux would, without a terminal:
// the shell that follows the agent ends at once.
func startPane(t *testing.T, args []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdin = strings.NewReader("")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the pane: %v\n%s", err, out)
	}
}

// A repo in a distro: its git makes and removes the worktree, files are
// copied there, and the agent starts there with its task as it was written.
func TestNewAndFinishInDistro(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the helper")
	}
	distro, main, _ := testkit.DistroRepo(t)
	t.Setenv("TASKMUX_DATA", t.TempDir())
	ctx := context.Background()
	side := git.Side{Distro: distro}
	linuxMain := side.Path(main)
	home := linuxMain + "-home"
	bin, note := fakeAgent(t, distro, home)
	linuxHelper(t, distro, home)
	testkit.InDistro(t, distro, linuxMain, `echo k > tool.log && chmod 750 tool.log && mkdir -p deep/er && echo d > deep/er/d.log && mkdir ../outside && echo o > ../outside/o.log && ln -s ../outside out && echo 'tool.log' > .worktreeinclude && git add .worktreeinclude && git commit -qm include`)

	snap := inDistro(t, distro, home, "claude")
	distroIsUp = wsl.IsRunning
	cfg := &config.Config{Projects: map[string]config.Project{strings.Replace(filepath.ToSlash(main), "wsl.localhost", "wsl$", 1): {Copy: []string{"deep/"}, Setup: []string{"echo {root}"}}}}
	task := "Fix \"quotes\", 100% of $HOME and `ticks`\nsecond line; 'single' \\back\\ & | < > ü"
	w := &NewWork{Look: func(context.Context) discover.Snapshot { return snap }}
	if err := w.Prepare(ctx, cfg, main+`\web`, "fix/it", "", "", task); err != nil {
		t.Fatal(err)
	}
	root := main + `.worktrees\fix-it`
	if w.distro != distro || !platform.SameFolder(w.Root, root) || w.Agent != "claude" || !slices.Equal(w.Copies, []string{"deep/er/d.log", "tool.log"}) || w.Base != "main" {
		t.Fatalf("work = %+v", w)
	}
	var said strings.Builder
	w.Describe(&said, true)
	if !strings.Contains(said.String(), "WSL      "+distro) || !strings.Contains(said.String(), "Setup    echo "+side.Path(root)) {
		t.Errorf("described as:\n%s", said.String())
	}
	if err := w.AddWorktree(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.copyFiles(ctx); err != nil {
		t.Fatal(err)
	}
	tree := git.Open(root)
	if tree == nil || !tree.Linked || tree.Branch != "fix/it" || tree.Distro != distro || !platform.SameFolder(tree.Main, main) {
		t.Fatalf("worktree = %+v", tree)
	}
	if out, err := git.Run(ctx, root, "status", "--porcelain"); err != nil || out != "" {
		t.Errorf("status = %q, %v", out, err)
	}
	if got := testkit.InDistro(t, distro, side.Path(root), `stat -c %a tool.log deep/er/d.log | tr '\n' ' '; cat tool.log`); got != "750 644 k" {
		t.Errorf("copied files: %s", got)
	}
	// Nothing is overwritten, and a link does not lead out of the folder.
	outside := linuxMain[:strings.LastIndex(linuxMain, "/")] + "/outside"
	testkit.InDistro(t, distro, side.Path(root), `echo mine > tool.log && ln -s "$1" out`, outside)
	if err := copyInDistro(ctx, distro, linuxMain, side.Path(root), []string{"tool.log", "gone.log"}); err != nil || read(t, root, "tool.log") != "mine\n" {
		t.Errorf("%v, %q", err, read(t, root, "tool.log"))
	}
	if err := copyInDistro(ctx, distro, linuxMain, side.Path(root), []string{"out/o.log"}); err == nil {
		t.Error("followed a link out of the repo")
	}
	testkit.InDistro(t, distro, linuxMain, `rm out && mkdir out && echo o > out/o.log`)
	if err := copyInDistro(ctx, distro, linuxMain, side.Path(root), []string{"out/o.log"}); err == nil {
		t.Error("followed a link out of the worktree")
	}
	testkit.InDistro(t, distro, linuxMain, `rm -r out && echo k > "$1/tool.log"`, side.Path(root))

	// The pane, as psmux starts it.
	w.PlanPanes(nil)
	job := w.Panes[0].Job
	job.Env["PATH"] = bin + ":/usr/local/bin:/usr/bin:/bin"
	args, err := w.paneArgs(`C:\taskmux.exe`, job, root+`\web`)
	if err != nil {
		t.Fatal(err)
	}
	startPane(t, args)
	want := side.Path(root) + "/web\n" + linuxMain + "|" + side.Path(root) + "|fix/it|" + job.Env["TASKMUX_PORT"] + "\n[" + task + "]"
	if got := testkit.InDistro(t, distro, "/", `cat "$1"`, note); got != want {
		t.Errorf("the agent was started as\n%s\nwant\n%s", got, want)
	}

	// Finishing: merged and removed by the distro's git.
	t.Chdir(t.TempDir())
	// The worktree still has its link to another folder, which has to stay.
	testkit.InDistro(t, distro, side.Path(root), `echo new > new.txt && git add new.txt && git commit -qm new`)
	old := looked(t, root, discover.Snapshot{})
	if err := old.Merge(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "new.txt") != "new\n" {
		t.Error("the main checkout did not get the change")
	}
	if later, err := old.Remove(ctx); later || err != nil {
		t.Fatal(later, err)
	}
	if _, err := os.Stat(root); err == nil {
		t.Error("the folder is still there")
	}
	if got := testkit.InDistro(t, distro, linuxMain, `git branch --format='%(refname:short)' | tr '\n' ' '; git worktree list | wc -l; cat ../outside/o.log`); got != "feat/login main 2\no" {
		t.Errorf("after finishing: %s", got)
	}
}

// A repo on a drive of Windows whose agent runs in a distro: the worktree is
// made by the distro's git, and stays that git's.
func TestNewAndFinishForAgentInDistro(t *testing.T) {
	distro, _, _ := testkit.Distro(t)
	t.Setenv("TASKMUX_DATA", t.TempDir())
	main, _ := testkit.TestRepo(t)
	ctx := context.Background()
	side := git.Side{Distro: distro}
	if side.Path(main) == "" {
		t.Skip("the distro cannot reach the folder for tests")
	}
	snap := inDistro(t, distro, "/home/me", "claude")
	distroIsUp = wsl.IsRunning
	wsl.Remember(wsl.State{Distro: distro, At: time.Now(), Running: true, Snap: snap.WSL[distro]})
	defer wsl.Forget()
	pane := &psmux.Pane{Server: "s", Session: "work", ID: "%1"}
	agent := &session.Session{Agent: "claude", ID: "a", WSL: distro, Cwd: main, Pane: pane}
	w := &NewWork{Window: &Window{Agent: agent, Panes: []*psmux.Pane{pane}}}
	if err := w.Prepare(ctx, &config.Config{}, main, "lin", "", "", "do it"); err != nil {
		t.Fatal(err)
	}
	if w.distro != distro || !slices.Equal(w.Argv, []string{"claude", "do it"}) {
		t.Fatalf("work = %+v", w)
	}
	if err := w.AddWorktree(ctx); err != nil {
		t.Fatal(err)
	}
	root := main + `.worktrees\lin`
	if dot := read(t, root, ".git"); !strings.HasPrefix(dot, "gitdir: "+side.Path(main)+"/.git/worktrees/lin") {
		t.Fatalf("the worktree is not one of the distro's git: %q", dot)
	}
	tree := git.Open(root)
	if tree == nil || tree.Distro != distro || tree.Branch != "lin" || !platform.SameFolder(tree.Main, main) || read(t, tree.GitDir, "taskmux-distro") != distro+"\n" {
		t.Fatalf("worktree = %+v", tree)
	}
	if out, err := git.Run(ctx, root, "status", "--porcelain"); err != nil || out != "" {
		t.Errorf("status = %q, %v", out, err)
	}
	if got := testkit.GitDo(t, main, "config", "--get", git.BaseConfig("lin")); got != "main" {
		t.Errorf("base = %q", got)
	}
	w.PlanPanes(nil)
	if job := w.Panes[0].Job; job.Inside != distro || job.Env["TASKMUX_ROOT"] != side.Path(root) || job.Env["TASKMUX_MAIN"] != side.Path(main) {
		t.Errorf("job = %+v", job)
	}

	// The agent commits with its git; taskmux counts, merges and removes.
	testkit.Put(t, filepath.Join(root, "new.txt"), "a\nb\n")
	if n, err := tree.Count(ctx); err != nil || n != (git.LineCount{Added: 2}) {
		t.Errorf("count = %+v, %v", n, err)
	}
	testkit.InDistro(t, distro, side.Path(root), `git add new.txt && git -c user.name=t -c user.email=t@example.invalid commit -qm new`)
	t.Chdir(main)
	old := looked(t, root, discover.Snapshot{})
	if err := old.Merge(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "new.txt") == "missing" {
		t.Error("the main checkout did not get the change")
	}
	if later, err := old.Remove(ctx); later || err != nil {
		t.Fatal(later, err)
	}
	if left, _ := filepath.Glob(root + "*"); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
	if got := testkit.GitDo(t, main, "worktree", "list", "--porcelain"); strings.Contains(got, "lin") {
		t.Errorf("git still knows the worktree:\n%s", got)
	}
	if got := testkit.GitDo(t, main, "branch", "--format=%(refname:short)"); strings.Contains(got, "lin") {
		t.Errorf("branches: %s", got)
	}
}

// Ports that something in WSL listens on are found from a distro.
func TestPortsOfWSL(t *testing.T) {
	distro, _, _ := testkit.Distro(t)
	if askAgents(context.Background(), distro) == nil {
		t.Error("the distro did not say which agents it has")
	}
	ports := listening(context.Background(), distro)
	if ports == nil {
		t.Fatal("the distro did not say what listens")
	}
	for p := range ports {
		if p <= 0 || p > 65535 {
			t.Errorf("port %d", p)
		}
	}
}
