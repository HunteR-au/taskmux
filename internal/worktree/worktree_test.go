package worktree

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/testkit"
)

// prepared is a newWork for the repo in dir, ready to be made.
func prepared(t *testing.T, cfg *config.Config, dir, branch, from string, move bool) (*NewWork, error) {
	t.Helper()
	w := &NewWork{Move: move}
	return w, w.Prepare(context.Background(), cfg, dir, branch, from, names.NoAgent, "")
}

func mustPrepare(t *testing.T, cfg *config.Config, dir, branch, from string, move bool) *NewWork {
	t.Helper()
	w, err := prepared(t, cfg, dir, branch, from, move)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// makeFiles does everything but the psmux session.
func makeFiles(t *testing.T, w *NewWork) {
	t.Helper()
	ctx := context.Background()
	if err := w.AddWorktree(ctx); err != nil {
		t.Fatal(err)
	}
	if w.Move {
		if err := w.MoveChanges(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := CopyFiles(w.Main.Root, w.Root, w.Copies); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		return "missing"
	}
	return string(b)
}

func TestNewBranch(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	// From a worktree it still starts from the main checkout.
	w := mustPrepare(t, &config.Config{}, tree, "fix/x", "", false)
	want := filepath.Join(main+".worktrees", "fix-x")
	if !platform.SameFolder(w.Root, want) || w.Base != "main" {
		t.Fatalf("root %s, base %s", w.Root, w.Base)
	}
	makeFiles(t, w)
	if c := git.Open(want); c == nil || c.Branch != "fix/x" || !platform.SameFolder(c.Main, main) {
		t.Fatalf("got %+v", c)
	}
	if got := testkit.GitDo(t, main, "config", "branch.fix/x.taskmuxbase"); got != "main" {
		t.Errorf("base = %q", got)
	}
	// From another branch, by name.
	testkit.GitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "second")
	w = mustPrepare(t, &config.Config{}, main, "more", "feat/login", false)
	if w.Base != "feat/login" || w.Start != testkit.GitDo(t, tree, "rev-parse", "HEAD") {
		t.Errorf("base %s, start %s", w.Base, w.Start)
	}
	// A branch that is there already keeps its commits.
	testkit.GitDo(t, main, "branch", "old", "feat/login")
	w = mustPrepare(t, &config.Config{}, main, "old", "", false)
	makeFiles(t, w)
	if testkit.GitDo(t, w.Root, "rev-parse", "HEAD") != testkit.GitDo(t, tree, "rev-parse", "HEAD") {
		t.Error("the branch was moved")
	}
}

func TestNewContinuesABranchOnOrigin(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	testkit.GitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "second")
	clone := filepath.Join(filepath.Dir(main), "clone")
	testkit.GitDo(t, main, "clone", "-q", main, clone)
	w := mustPrepare(t, &config.Config{}, clone, "feat/login", "", false)
	makeFiles(t, w)
	if testkit.GitDo(t, w.Root, "rev-parse", "HEAD") != testkit.GitDo(t, tree, "rev-parse", "HEAD") {
		t.Error("not at origin's commit")
	}
	if got := testkit.GitDo(t, w.Root, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/feat/login" {
		t.Errorf("upstream = %q", got)
	}
}

func TestNewRefuses(t *testing.T) {
	t.Parallel()
	main, _ := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(main+".worktrees", "taken", "x"), "x")
	testkit.GitDo(t, main, "branch", "old")
	empty := filepath.Join(filepath.Dir(main), "empty")
	testkit.Put(t, filepath.Join(empty, "x"), "")
	testkit.GitDo(t, empty, "init", "-q", "-b", "main")
	for _, tt := range []struct{ dir, branch, from, want string }{
		{main, "main", "", "already checked out"},
		{main, "Feat/Login", "", "already checked out"},
		{main, "a b", "", "cannot be the name of a branch"},
		{main, "-x", "", "cannot be the name of a branch"},
		{main, "@{-1}", "", "cannot be the name of a branch"},
		{main, "NUL", "", "cannot be the name of a folder"},
		{main, "taken", "", "exists already"},
		{main, "old", "main", "--from cannot be used"},
		{main, "x", "nothing", `no branch or commit "nothing"`},
		{main, "x", "--all", "no branch or commit"},
		{empty, "x", "", "no commits yet"},
		{filepath.Dir(main), "x", "", "not in a git repo"},
	} {
		if _, err := prepared(t, &config.Config{}, tt.dir, tt.branch, tt.from, false); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.branch, err, tt.want)
		}
	}
}

func TestWorktreesFolder(t *testing.T) {
	t.Parallel()
	main, _ := testkit.TestRepo(t)
	for _, tt := range []struct{ setting, want string }{
		{"", filepath.Join(main+".worktrees", "a-b")},
		{"{main}/.trees", filepath.Join(main, ".trees", "a-b")},
		{`D:\w\{repo}`, filepath.Join(`D:\w`, filepath.Base(main), "a-b")},
	} {
		w := mustPrepare(t, &config.Config{Worktrees: tt.setting}, main, "a/b", "", false)
		if !platform.SameFolder(w.Root, tt.want) {
			t.Errorf("%q: %s, want %s", tt.setting, w.Root, tt.want)
		}
	}
}

func TestCopiedFiles(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(main, ".gitignore"), "*.log\n.env\nsecret/\nnode_modules/\n")
	testkit.Put(t, filepath.Join(main, ".worktreeinclude"), "secret/\nnot-ignored.txt\n")
	testkit.GitDo(t, main, "add", ".")
	testkit.GitDo(t, main, "commit", "-qm", "ignore")
	testkit.Put(t, filepath.Join(main, ".env"), "A=1")
	testkit.Put(t, filepath.Join(main, "web", ".env"), "B=2")
	testkit.Put(t, filepath.Join(main, "x.log"), "log")
	testkit.Put(t, filepath.Join(main, "secret", "k ü.txt"), "k")
	testkit.Put(t, filepath.Join(main, "not-ignored.txt"), "n")
	testkit.Put(t, filepath.Join(main, "node_modules", "m.js"), "m")
	outside := filepath.Join(filepath.Dir(main), "outside")
	testkit.Put(t, filepath.Join(outside, "o.txt"), "o")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(main, "secret", "link"), outside).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cfg := &config.Config{Projects: map[string]config.Project{filepath.ToSlash(strings.ToLower(main)): {Copy: []string{".env"}}}}
	w := mustPrepare(t, cfg, tree, "x", "", false)
	want := []string{".env", "secret/k ü.txt", "web/.env"}
	// git can list what is behind a junction; copying must not follow it.
	got := slices.DeleteFunc(slices.Clone(w.Copies), func(f string) bool { return strings.HasPrefix(f, "secret/link") })
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", w.Copies, want)
	}
	w.Copies = got
	makeFiles(t, w)
	if read(t, w.Root, ".env") != "A=1" || read(t, w.Root, "web", ".env") != "B=2" || read(t, w.Root, "secret", "k ü.txt") != "k" {
		t.Error("files are missing")
	}
	// Nothing is overwritten, and a link does not lead out of the folder.
	testkit.Put(t, filepath.Join(w.Root, ".env"), "mine")
	if err := CopyFiles(main, w.Root, []string{".env"}); err != nil || read(t, w.Root, ".env") != "mine" {
		t.Errorf("%v, %s", err, read(t, w.Root, ".env"))
	}
	if err := CopyFiles(main, w.Root, []string{"secret/link/o.txt"}); err == nil && read(t, w.Root, "secret", "link", "o.txt") != "missing" {
		t.Error("followed a link out of the repo")
	}
}

func TestWithChanges(t *testing.T) {
	t.Parallel()
	main, _ := testkit.TestRepo(t)
	change := func() {
		testkit.Put(t, filepath.Join(main, "a.txt"), "changed\n")
		testkit.Put(t, filepath.Join(main, "new.txt"), "new\n")
		testkit.Put(t, filepath.Join(main, "web", "b.txt"), "staged\n")
		testkit.GitDo(t, main, "add", "web/b.txt")
	}
	testkit.Put(t, filepath.Join(main, "a.txt"), "older stash\n")
	testkit.GitDo(t, main, "stash", "-q")
	change()
	before := testkit.GitDo(t, main, "status", "--porcelain")

	w := mustPrepare(t, &config.Config{}, main, "stay", "", false)
	if w.Dirty != 3 {
		t.Errorf("dirty = %d", w.Dirty)
	}
	var out bytes.Buffer
	w.Describe(&out, true)
	if !strings.Contains(out.String(), "3 files with uncommitted changes stay") {
		t.Error(out.String())
	}
	makeFiles(t, w)
	if testkit.GitDo(t, main, "status", "--porcelain") != before || testkit.GitDo(t, w.Root, "status", "--porcelain") != "" {
		t.Error("changes did not stay")
	}

	w = mustPrepare(t, &config.Config{}, main, "move", "", true)
	makeFiles(t, w)
	if testkit.GitDo(t, main, "status", "--porcelain") != "" {
		t.Error("main is not clean")
	}
	if got := testkit.GitDo(t, w.Root, "status", "--porcelain"); got != before {
		t.Errorf("got %q, want %q", got, before)
	}
	if err := w.DropStash(context.Background(), w.Stash); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(testkit.GitDo(t, main, "stash", "list", "--format=%H"))); n != 1 {
		t.Errorf("%d stashes, want the older one", n)
	}
	change()
	if _, err := prepared(t, &config.Config{}, main, "x", "stay", true); err != nil {
		t.Errorf("the same commit under another name: %v", err)
	}
	testkit.GitDo(t, w.Root, "commit", "-qam", "more")
	if _, err := prepared(t, &config.Config{}, main, "x", "move", true); err == nil {
		t.Error("moved changes to another commit")
	}
}

func TestFailureLeavesNothingBehind(t *testing.T) {
	main, _ := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(main, "a.txt"), "changed\n")
	testkit.Put(t, filepath.Join(main, "new.txt"), "new\n")
	testkit.Put(t, filepath.Join(main, "x.log"), "log\n")
	before := testkit.GitDo(t, main, "status", "--porcelain") + testkit.GitDo(t, main, "worktree", "list") + testkit.GitDo(t, main, "branch", "-v")
	cfg := &config.Config{Projects: map[string]config.Project{main: {Copy: []string{"*.log"}}}}
	w := mustPrepare(t, cfg, main, "x", "", true)
	w.Session = "x"
	w.PlanPanes(nil)
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(gitExe)) // so psmux is not found
	if _, err := w.Make(context.Background()); err == nil || strings.Contains(err.Error(), "undoing") {
		t.Fatalf("err = %v", err)
	}
	if after := testkit.GitDo(t, main, "status", "--porcelain") + testkit.GitDo(t, main, "worktree", "list") + testkit.GitDo(t, main, "branch", "-v"); after != before {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
	if testkit.GitDo(t, main, "stash", "list") != "" || read(t, main, "x.log") != "log\n" {
		t.Error("the stash or the log is wrong")
	}
	if _, err := os.Stat(w.Root); err == nil {
		t.Error("the folder is still there")
	}
}

func TestDeleteWorktree(t *testing.T) {
	t.Parallel()
	main, tree := testkit.TestRepo(t)
	c, ctx := git.Open(main), context.Background()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(tree, "link"), filepath.Join(main, "web")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f, err := os.Open(filepath.Join(tree, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteWorktree(ctx, c, tree, time.Second); err == nil || read(t, tree, "a.txt") == "missing" || len(git.LinkedCheckouts(c.Common)) != 1 {
		t.Errorf("a folder in use: %v", err)
	}
	f.Close()
	if err := DeleteWorktree(ctx, c, tree, time.Second); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "web", "b.txt") != "b\n" {
		t.Error("deleted files behind a link")
	}
	if left, _ := filepath.Glob(tree + "*"); len(left) > 0 || len(git.LinkedCheckouts(c.Common)) != 0 {
		t.Errorf("left: %v", left)
	}
}

func TestAgentCommand(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	testkit.Put(t, filepath.Join(bin, "claude.exe"), "")
	testkit.Put(t, filepath.Join(bin, "node.exe"), "")
	testkit.Put(t, filepath.Join(bin, "gemini.cmd"), "@ECHO off\r\n\"%_prog%\"  \"%dp0%\\node_modules\\g\\cli.js\" %*\r\n")
	testkit.Put(t, filepath.Join(bin, "node_modules", "g", "cli.js"), "")
	testkit.Put(t, filepath.Join(bin, "codex.bat"), "@something %*\r\n")
	testkit.Put(t, filepath.Join(bin, "amp.exe"), "")
	run := func(agent, task string) string {
		argv, err := AgentCommand(agent, task)
		if err != nil {
			return "error: " + err.Error()
		}
		return strings.ReplaceAll(strings.Join(argv, "|"), bin+`\`, "")
	}
	for _, tt := range []struct{ agent, task, want string }{
		{"claude", "", "claude.exe"},
		{"claude", "say \"hi\"\n%PATH%", "claude.exe|say \"hi\"\n%PATH%"},
		{"claude", "--help me", "claude.exe| --help me"},
		{"gemini", "do it", `node.exe|node_modules\g\cli.js|-i|do it`},
		{"codex", "", "codex.bat"},
		{"codex", "x", "error: "},
		{"amp", "", "amp.exe"},
		{"amp", "x", "error: "},
		{"pi", "", "error: pi: not found"},
		{"calc", "", "error: cannot start"},
		{"claude", strings.Repeat("x", LongestTask+1), "error: the task is too long"},
	} {
		got := run(tt.agent, tt.task)
		if got != tt.want && !(strings.HasPrefix(tt.want, "error") && strings.HasPrefix(got, tt.want)) {
			t.Errorf("%s %.20q: %q, want %q", tt.agent, tt.task, got, tt.want)
		}
	}
	if got := InstalledAgent(); got != "claude" {
		t.Errorf("installed = %s", got)
	}
}

func TestPaneJobSurvives(t *testing.T) {
	want := PaneJob{Setup: []string{`echo "a" && b`}, Run: []string{"x", "line 1\nline 2 'ü' \"%A%\" $B"}, Env: map[string]string{"K": "v"}}
	args, err := want.Args("t.exe")
	if err != nil || len(args) != 3 || strings.ContainsAny(args[2], " \"'%$\\/+=") {
		t.Fatalf("%q, %v", args, err)
	}
	b, _ := base64.RawURLEncoding.DecodeString(args[2])
	var got PaneJob
	if err := json.Unmarshal(b, &got); err != nil || got.Run[1] != want.Run[1] || got.Setup[0] != want.Setup[0] {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestSessionEnv(t *testing.T) {
	got := SessionEnv([]string{
		`Path=C:\api\.venv\Scripts;C:\bin`, `VIRTUAL_ENV=C:\api\.venv`, "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli",
		`CLAUDE_CONFIG_DIR=C:\c`, "AI_AGENT=x", "HOME=h", NoWarm + "=1",
	})
	if want := []string{`Path=C:\bin`, `CLAUDE_CONFIG_DIR=C:\c`, "HOME=h"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Outside Claude Code these are your own settings.
	if got := SessionEnv([]string{"ANTHROPIC_BASE_URL=u"}); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}

func TestCtrlCDoesNotEndThePane(t *testing.T) {
	if mode := os.Getenv("TASKMUX_TEST_CTRL_C"); mode != "" {
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		_, _, _ = kernel.NewProc("SetConsoleCtrlHandler").Call(0, 0) // the test may have been started with Ctrl+C off
		if mode == "survive" {
			SurviveCtrlC()
		}
		_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0)
		time.Sleep(500 * time.Millisecond)
		os.Exit(7)
	}
	run := func(mode string) *exec.Cmd {
		cmd := platform.QuietCommand(context.Background(), os.Args[0], "-test.run=^TestCtrlCDoesNotEndThePane$") // with a console of its own
		cmd.Env = append(os.Environ(), "TASKMUX_TEST_CTRL_C="+mode)
		_ = cmd.Run()
		return cmd
	}
	if cmd := run("survive"); cmd.ProcessState.ExitCode() != 7 || StoppedByCtrlC(cmd) {
		t.Errorf("got %v", cmd.ProcessState)
	}
	if cmd := run("plain"); !StoppedByCtrlC(cmd) {
		t.Errorf("the test does not send Ctrl+C: %v", cmd.ProcessState)
	}
}

func TestShellCommandRunsLines(t *testing.T) {
	for _, shell := range []string{"cmd", "pwsh", "powershell", `C:\Program Files\Git\bin\bash.exe`} {
		t.Run(platform.ProgramName(shell), func(t *testing.T) {
			t.Parallel()
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("not installed")
			}
			line := `git --version && echo "a b"`
			if platform.ProgramName(shell) == "powershell" {
				line = `git --version; echo "a b"`
			}
			out, err := ShellCommand(path, line).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "git version") || !strings.Contains(string(out), "a b") {
				t.Errorf("%v %s", err, out)
			}
		})
	}
}

func TestProjectSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	testkit.Put(t, path, `{"agent": "pi", "projects": {"G:/work/api": {"copy": [".env"], "setup": ["a && b"], "agent": "none"}}}`)
	if _, err := config.UpdateConfig(func(c *config.Config) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, path), `"a && b"`) {
		t.Errorf("hard to read: %s", read(t, path))
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Project(`g:\Work\api`); p.Agent != names.NoAgent || len(p.Setup) != 1 {
		t.Errorf("got %+v", p)
	}
	for _, bad := range []string{`{"agent": "calc"}`, `{"projects": {"api": {}}}`, `{"worktrees": "trees"}`, `{"projects": {"C:/x": {"agent": "calc"}}}`} {
		testkit.Put(t, path, bad)
		if _, err := config.LoadConfig(); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestProgramRuleSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	testkit.Put(t, path, `{"programs": [{"program": "nvim"}], "projects": {"C:/x": {"programs": [{"program": "npm", "args": "run dev*", "env": {"PORT": "{port+9}"}, "set_args": {"--host": ""}}]}}}`)
	cfg, err := config.UpdateConfig(func(*config.Config) {})
	if err != nil || len(cfg.Project(`C:\x`).Programs) != 1 || !strings.Contains(read(t, path), "{port+9}") {
		t.Fatalf("%v\n%s", err, read(t, path))
	}
	for _, bad := range []string{`{}`, `{"program": "a", "run": "b", "remove_args": ["c"]}`, `{"program": "a", "env": {"P": "{port+10}"}}`, `{"program": "a", "env": {"P=1": ""}}`} {
		testkit.Put(t, path, `{"programs": [`+bad+`]}`)
		if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), "programs: rule 1") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestFailedNewLeavesAnotherRunsWorktree(t *testing.T) {
	main, _ := testkit.TestRepo(t)
	w := mustPrepare(t, &config.Config{}, main, "x", "", false)
	// Another taskmux new takes the folder first.
	testkit.GitDo(t, main, "worktree", "add", "-q", "-b", "other", w.Root)
	if _, err := w.Make(context.Background()); err == nil {
		t.Fatal("made it twice")
	}
	if c := git.Open(w.Root); c == nil || c.Branch != "other" {
		t.Errorf("the other run's worktree is gone: %+v", c)
	}
	if out := testkit.GitDo(t, main, "branch", "--list", "x"); out != "" {
		t.Errorf("the branch stayed: %s", out)
	}
}

func TestBranchNamesThatAShellWouldRun(t *testing.T) {
	t.Parallel()
	main, _ := testkit.TestRepo(t)
	setup := &config.Config{Projects: map[string]config.Project{main: {Setup: []string{"cd {root}"}}}}
	rule := &config.Config{Programs: []config.ProgramRule{{Program: "npm", Run: "npm run dev -- {branch}"}}}
	for _, cfg := range []*config.Config{setup, rule} {
		if _, err := prepared(t, cfg, main, "fix;calc", "", false); err == nil || !strings.Contains(err.Error(), "the shell would act on") {
			t.Errorf("err = %v", err)
		}
		if _, err := prepared(t, cfg, main, "fix-calc", "", false); err != nil {
			t.Errorf("a plain name: %v", err)
		}
	}
	safe := &config.Config{Projects: map[string]config.Project{main: {Setup: []string{"npm install"}}}}
	if _, err := prepared(t, safe, main, "fix;calc", "", false); err != nil {
		t.Errorf("no command uses the name: %v", err)
	}
}

func TestFailedNewPutsSettingsBack(t *testing.T) {
	main, _ := testkit.TestRepo(t)
	ctx := context.Background()
	testkit.GitDo(t, main, "branch", "plain")
	testkit.GitDo(t, main, "branch", "used")
	testkit.GitDo(t, main, "config", SessionConfig("used"), ":before")
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(gitExe)) // so psmux is not found
	for branch, want := range map[string]string{"plain": "", "used": "branch.used.taskmuxsession :before"} {
		w := mustPrepare(t, &config.Config{}, main, branch, "", false)
		w.Session = "new"
		w.PlanPanes(nil)
		if _, err := w.Make(ctx); err == nil || strings.Contains(err.Error(), "undoing") {
			t.Fatalf("%s: err = %v", branch, err)
		}
		out, _ := git.Run(ctx, main, "config", "--get-regexp", `^branch\.`+branch+`\.`)
		if got := strings.TrimSpace(out); got != want {
			t.Errorf("%s: settings left behind: %q, want %q", branch, got, want)
		}
	}
}

func TestWithChangesAndWorktreesInsideTheRepo(t *testing.T) {
	main, _ := testkit.TestRepo(t)
	testkit.Put(t, filepath.Join(main, "a.txt"), "changed\n")
	cfg := &config.Config{Worktrees: "{main}/wt"}
	if _, err := prepared(t, cfg, main, "x", "", true); err == nil || !strings.Contains(err.Error(), "let git ignore that folder first") {
		t.Errorf("err = %v", err)
	}
	if _, err := prepared(t, cfg, main, "x", "", false); err != nil {
		t.Errorf("without --with-changes: %v", err)
	}
	testkit.Put(t, filepath.Join(main, ".gitignore"), "*.log\nwt/\n")
	testkit.GitDo(t, main, "commit", "-qm", "ignore the worktrees", ".gitignore")
	w := mustPrepare(t, cfg, main, "x", "", true)
	makeFiles(t, w)
	if read(t, w.Root, "a.txt") != "changed\n" || testkit.GitDo(t, main, "status", "--porcelain") != "" {
		t.Error("the changes did not move")
	}
}
