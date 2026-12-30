package main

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
)

// prepared is a newWork for the repo in dir, ready to be made.
func prepared(t *testing.T, cfg *Config, dir, branch, from string, move bool) (*newWork, error) {
	t.Helper()
	w := &newWork{move: move}
	return w, w.prepare(context.Background(), cfg, dir, branch, from, noAgent, "")
}

func mustPrepare(t *testing.T, cfg *Config, dir, branch, from string, move bool) *newWork {
	t.Helper()
	w, err := prepared(t, cfg, dir, branch, from, move)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// makeFiles does everything but the psmux session.
func makeFiles(t *testing.T, w *newWork) {
	t.Helper()
	ctx := context.Background()
	if err := w.addWorktree(ctx); err != nil {
		t.Fatal(err)
	}
	if w.move {
		if err := w.moveChanges(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyFiles(w.main.Root, w.root, w.copies); err != nil {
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
	main, tree := testRepo(t)
	// From a worktree it still starts from the main checkout.
	w := mustPrepare(t, &Config{}, tree, "fix/x", "", false)
	want := filepath.Join(main+".worktrees", "fix-x")
	if !sameFolder(w.root, want) || w.base != "main" {
		t.Fatalf("root %s, base %s", w.root, w.base)
	}
	makeFiles(t, w)
	if c := openCheckout(want); c == nil || c.Branch != "fix/x" || !sameFolder(c.Main, main) {
		t.Fatalf("got %+v", c)
	}
	if got := gitDo(t, main, "config", "branch.fix/x.taskmuxbase"); got != "main" {
		t.Errorf("base = %q", got)
	}
	// From another branch, by name.
	gitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "second")
	w = mustPrepare(t, &Config{}, main, "more", "feat/login", false)
	if w.base != "feat/login" || w.start != gitDo(t, tree, "rev-parse", "HEAD") {
		t.Errorf("base %s, start %s", w.base, w.start)
	}
	// A branch that is there already keeps its commits.
	gitDo(t, main, "branch", "old", "feat/login")
	w = mustPrepare(t, &Config{}, main, "old", "", false)
	makeFiles(t, w)
	if gitDo(t, w.root, "rev-parse", "HEAD") != gitDo(t, tree, "rev-parse", "HEAD") {
		t.Error("the branch was moved")
	}
}

func TestNewContinuesABranchOnOrigin(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	gitDo(t, tree, "commit", "-q", "--allow-empty", "-m", "second")
	clone := filepath.Join(filepath.Dir(main), "clone")
	gitDo(t, main, "clone", "-q", main, clone)
	w := mustPrepare(t, &Config{}, clone, "feat/login", "", false)
	makeFiles(t, w)
	if gitDo(t, w.root, "rev-parse", "HEAD") != gitDo(t, tree, "rev-parse", "HEAD") {
		t.Error("not at origin's commit")
	}
	if got := gitDo(t, w.root, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/feat/login" {
		t.Errorf("upstream = %q", got)
	}
}

func TestNewRefuses(t *testing.T) {
	t.Parallel()
	main, _ := testRepo(t)
	put(t, filepath.Join(main+".worktrees", "taken", "x"), "x")
	gitDo(t, main, "branch", "old")
	empty := filepath.Join(filepath.Dir(main), "empty")
	put(t, filepath.Join(empty, "x"), "")
	gitDo(t, empty, "init", "-q", "-b", "main")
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
		if _, err := prepared(t, &Config{}, tt.dir, tt.branch, tt.from, false); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.branch, err, tt.want)
		}
	}
}

func TestWorktreesFolder(t *testing.T) {
	t.Parallel()
	main, _ := testRepo(t)
	for _, tt := range []struct{ setting, want string }{
		{"", filepath.Join(main+".worktrees", "a-b")},
		{"{main}/.trees", filepath.Join(main, ".trees", "a-b")},
		{`D:\w\{repo}`, filepath.Join(`D:\w`, filepath.Base(main), "a-b")},
	} {
		w := mustPrepare(t, &Config{Worktrees: tt.setting}, main, "a/b", "", false)
		if !sameFolder(w.root, tt.want) {
			t.Errorf("%q: %s, want %s", tt.setting, w.root, tt.want)
		}
	}
}

func TestCopiedFiles(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	put(t, filepath.Join(main, ".gitignore"), "*.log\n.env\nsecret/\nnode_modules/\n")
	put(t, filepath.Join(main, ".worktreeinclude"), "secret/\nnot-ignored.txt\n")
	gitDo(t, main, "add", ".")
	gitDo(t, main, "commit", "-qm", "ignore")
	put(t, filepath.Join(main, ".env"), "A=1")
	put(t, filepath.Join(main, "web", ".env"), "B=2")
	put(t, filepath.Join(main, "x.log"), "log")
	put(t, filepath.Join(main, "secret", "k ü.txt"), "k")
	put(t, filepath.Join(main, "not-ignored.txt"), "n")
	put(t, filepath.Join(main, "node_modules", "m.js"), "m")
	outside := filepath.Join(filepath.Dir(main), "outside")
	put(t, filepath.Join(outside, "o.txt"), "o")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(main, "secret", "link"), outside).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cfg := &Config{Projects: map[string]Project{filepath.ToSlash(strings.ToLower(main)): {Copy: []string{".env"}}}}
	w := mustPrepare(t, cfg, tree, "x", "", false)
	want := []string{".env", "secret/k ü.txt", "web/.env"}
	// git can list what is behind a junction; copying must not follow it.
	got := slices.DeleteFunc(slices.Clone(w.copies), func(f string) bool { return strings.HasPrefix(f, "secret/link") })
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", w.copies, want)
	}
	w.copies = got
	makeFiles(t, w)
	if read(t, w.root, ".env") != "A=1" || read(t, w.root, "web", ".env") != "B=2" || read(t, w.root, "secret", "k ü.txt") != "k" {
		t.Error("files are missing")
	}
	// Nothing is overwritten, and a link does not lead out of the folder.
	put(t, filepath.Join(w.root, ".env"), "mine")
	if err := copyFiles(main, w.root, []string{".env"}); err != nil || read(t, w.root, ".env") != "mine" {
		t.Errorf("%v, %s", err, read(t, w.root, ".env"))
	}
	if err := copyFiles(main, w.root, []string{"secret/link/o.txt"}); err == nil && read(t, w.root, "secret", "link", "o.txt") != "missing" {
		t.Error("followed a link out of the repo")
	}
}

func TestWithChanges(t *testing.T) {
	t.Parallel()
	main, _ := testRepo(t)
	change := func() {
		put(t, filepath.Join(main, "a.txt"), "changed\n")
		put(t, filepath.Join(main, "new.txt"), "new\n")
		put(t, filepath.Join(main, "web", "b.txt"), "staged\n")
		gitDo(t, main, "add", "web/b.txt")
	}
	put(t, filepath.Join(main, "a.txt"), "older stash\n")
	gitDo(t, main, "stash", "-q")
	change()
	before := gitDo(t, main, "status", "--porcelain")

	w := mustPrepare(t, &Config{}, main, "stay", "", false)
	if w.dirty != 3 {
		t.Errorf("dirty = %d", w.dirty)
	}
	var out bytes.Buffer
	w.describe(&out, true)
	if !strings.Contains(out.String(), "3 files with uncommitted changes stay") {
		t.Error(out.String())
	}
	makeFiles(t, w)
	if gitDo(t, main, "status", "--porcelain") != before || gitDo(t, w.root, "status", "--porcelain") != "" {
		t.Error("changes did not stay")
	}

	w = mustPrepare(t, &Config{}, main, "move", "", true)
	makeFiles(t, w)
	if gitDo(t, main, "status", "--porcelain") != "" {
		t.Error("main is not clean")
	}
	if got := gitDo(t, w.root, "status", "--porcelain"); got != before {
		t.Errorf("got %q, want %q", got, before)
	}
	if err := w.dropStash(context.Background(), w.stash); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(gitDo(t, main, "stash", "list", "--format=%H"))); n != 1 {
		t.Errorf("%d stashes, want the older one", n)
	}
	change()
	if _, err := prepared(t, &Config{}, main, "x", "stay", true); err != nil {
		t.Errorf("the same commit under another name: %v", err)
	}
	gitDo(t, w.root, "commit", "-qam", "more")
	if _, err := prepared(t, &Config{}, main, "x", "move", true); err == nil {
		t.Error("moved changes to another commit")
	}
}

func TestFailureLeavesNothingBehind(t *testing.T) {
	main, _ := testRepo(t)
	put(t, filepath.Join(main, "a.txt"), "changed\n")
	put(t, filepath.Join(main, "new.txt"), "new\n")
	put(t, filepath.Join(main, "x.log"), "log\n")
	before := gitDo(t, main, "status", "--porcelain") + gitDo(t, main, "worktree", "list") + gitDo(t, main, "branch", "-v")
	cfg := &Config{Projects: map[string]Project{main: {Copy: []string{"*.log"}}}}
	w := mustPrepare(t, cfg, main, "x", "", true)
	w.session = "x"
	w.planPanes(nil)
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(gitExe)) // so psmux is not found
	if _, err := w.make(context.Background()); err == nil || strings.Contains(err.Error(), "undoing") {
		t.Fatalf("err = %v", err)
	}
	if after := gitDo(t, main, "status", "--porcelain") + gitDo(t, main, "worktree", "list") + gitDo(t, main, "branch", "-v"); after != before {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
	if gitDo(t, main, "stash", "list") != "" || read(t, main, "x.log") != "log\n" {
		t.Error("the stash or the log is wrong")
	}
	if _, err := os.Stat(w.root); err == nil {
		t.Error("the folder is still there")
	}
}

func TestDeleteWorktree(t *testing.T) {
	t.Parallel()
	main, tree := testRepo(t)
	c, ctx := openCheckout(main), context.Background()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(tree, "link"), filepath.Join(main, "web")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f, err := os.Open(filepath.Join(tree, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := deleteWorktree(ctx, c, tree, time.Second); err == nil || read(t, tree, "a.txt") == "missing" || len(linkedCheckouts(c.common)) != 1 {
		t.Errorf("a folder in use: %v", err)
	}
	f.Close()
	if err := deleteWorktree(ctx, c, tree, time.Second); err != nil {
		t.Fatal(err)
	}
	if read(t, main, "web", "b.txt") != "b\n" {
		t.Error("deleted files behind a link")
	}
	if left, _ := filepath.Glob(tree + "*"); len(left) > 0 || len(linkedCheckouts(c.common)) != 0 {
		t.Errorf("left: %v", left)
	}
}

func TestAgentCommand(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	put(t, filepath.Join(bin, "claude.exe"), "")
	put(t, filepath.Join(bin, "node.exe"), "")
	put(t, filepath.Join(bin, "gemini.cmd"), "@ECHO off\r\n\"%_prog%\"  \"%dp0%\\node_modules\\g\\cli.js\" %*\r\n")
	put(t, filepath.Join(bin, "node_modules", "g", "cli.js"), "")
	put(t, filepath.Join(bin, "codex.bat"), "@something %*\r\n")
	put(t, filepath.Join(bin, "amp.exe"), "")
	run := func(agent, task string) string {
		argv, err := agentCommand(agent, task)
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
		{"claude", strings.Repeat("x", longestTask+1), "error: the task is too long"},
	} {
		got := run(tt.agent, tt.task)
		if got != tt.want && !(strings.HasPrefix(tt.want, "error") && strings.HasPrefix(got, tt.want)) {
			t.Errorf("%s %.20q: %q, want %q", tt.agent, tt.task, got, tt.want)
		}
	}
	if got := installedAgent(); got != "claude" {
		t.Errorf("installed = %s", got)
	}
}

func TestPaneJobSurvives(t *testing.T) {
	want := paneJob{Setup: []string{`echo "a" && b`}, Run: []string{"x", "line 1\nline 2 'ü' \"%A%\" $B"}, Env: map[string]string{"K": "v"}}
	args, err := want.args("t.exe")
	if err != nil || len(args) != 3 || strings.ContainsAny(args[2], " \"'%$\\/+=") {
		t.Fatalf("%q, %v", args, err)
	}
	b, _ := base64.RawURLEncoding.DecodeString(args[2])
	var got paneJob
	if err := json.Unmarshal(b, &got); err != nil || got.Run[1] != want.Run[1] || got.Setup[0] != want.Setup[0] {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestSessionEnv(t *testing.T) {
	got := sessionEnv([]string{
		`Path=C:\api\.venv\Scripts;C:\bin`, `VIRTUAL_ENV=C:\api\.venv`, "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli",
		`CLAUDE_CONFIG_DIR=C:\c`, "AI_AGENT=x", "HOME=h", noWarm + "=1",
	})
	if want := []string{`Path=C:\bin`, `CLAUDE_CONFIG_DIR=C:\c`, "HOME=h"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Outside Claude Code these are your own settings.
	if got := sessionEnv([]string{"ANTHROPIC_BASE_URL=u"}); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}

func TestCtrlCDoesNotEndThePane(t *testing.T) {
	if mode := os.Getenv("TASKMUX_TEST_CTRL_C"); mode != "" {
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		_, _, _ = kernel.NewProc("SetConsoleCtrlHandler").Call(0, 0) // the test may have been started with Ctrl+C off
		if mode == "survive" {
			surviveCtrlC()
		}
		_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0)
		time.Sleep(500 * time.Millisecond)
		os.Exit(7)
	}
	run := func(mode string) *exec.Cmd {
		cmd := quietCommand(context.Background(), os.Args[0], "-test.run=^TestCtrlCDoesNotEndThePane$") // with a console of its own
		cmd.Env = append(os.Environ(), "TASKMUX_TEST_CTRL_C="+mode)
		_ = cmd.Run()
		return cmd
	}
	if cmd := run("survive"); cmd.ProcessState.ExitCode() != 7 || stoppedByCtrlC(cmd) {
		t.Errorf("got %v", cmd.ProcessState)
	}
	if cmd := run("plain"); !stoppedByCtrlC(cmd) {
		t.Errorf("the test does not send Ctrl+C: %v", cmd.ProcessState)
	}
}

func TestShellCommandRunsLines(t *testing.T) {
	for _, shell := range []string{"cmd", "pwsh", "powershell", `C:\Program Files\Git\bin\bash.exe`} {
		t.Run(programName(shell), func(t *testing.T) {
			t.Parallel()
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip("not installed")
			}
			line := `git --version && echo "a b"`
			if programName(shell) == "powershell" {
				line = `git --version; echo "a b"`
			}
			out, err := shellCommand(path, line).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "git version") || !strings.Contains(string(out), "a b") {
				t.Errorf("%v %s", err, out)
			}
		})
	}
}

func TestProjectSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	put(t, path, `{"agent": "pi", "projects": {"G:/work/api": {"copy": [".env"], "setup": ["a && b"], "agent": "none"}}}`)
	if _, err := updateConfig(func(c *Config) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, path), `"a && b"`) {
		t.Errorf("hard to read: %s", read(t, path))
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.project(`g:\Work\api`); p.Agent != noAgent || len(p.Setup) != 1 {
		t.Errorf("got %+v", p)
	}
	for _, bad := range []string{`{"agent": "calc"}`, `{"projects": {"api": {}}}`, `{"worktrees": "trees"}`, `{"projects": {"C:/x": {"agent": "calc"}}}`} {
		put(t, path, bad)
		if _, err := loadConfig(); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestProgramRuleSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	t.Setenv("TASKMUX_CONFIG", path)
	put(t, path, `{"programs": [{"program": "nvim"}], "projects": {"C:/x": {"programs": [{"program": "npm", "args": "run dev*", "env": {"PORT": "{port+9}"}, "set_args": {"--host": ""}}]}}}`)
	cfg, err := updateConfig(func(*Config) {})
	if err != nil || len(cfg.project(`C:\x`).Programs) != 1 || !strings.Contains(read(t, path), "{port+9}") {
		t.Fatalf("%v\n%s", err, read(t, path))
	}
	for _, bad := range []string{`{}`, `{"program": "a", "run": "b", "remove_args": ["c"]}`, `{"program": "a", "env": {"P": "{port+10}"}}`, `{"program": "a", "env": {"P=1": ""}}`} {
		put(t, path, `{"programs": [`+bad+`]}`)
		if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "programs: rule 1") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
