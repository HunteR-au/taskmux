package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
)

// newWork is what `taskmux new` is about to make.
type newWork struct {
	main    *checkout
	project Project

	branch  string
	base    string // the branch to compare with and merge into; may be empty
	from    string // what the branch starts from, in words
	start   string // the same, as a commit; empty for a branch that exists
	remote  string // a branch on origin to continue, such as "origin/fix"
	root    string // folder of the new worktree
	dirty   int    // files with uncommitted changes in the main checkout
	move    bool   // take those along
	copies  []string
	server  string // psmux
	session string
	shell   string // empty when psmux is not running yet; the pane finds it
	agent   string
	argv    []string // starts the agent; empty for none
	fork    bool     // it goes on with a copy of the other agent's conversation
	told    bool     // the copy hears about its new folder, with its task
	port    int      // the first of its own ports

	copy    *Session // was chosen in the list, to copy its window
	window  *window  // the one to copy; nil for the agent and a shell
	panes   []panePlan
	agentAt int      // which of them has the agent
	extra   *paneJob // for a second window

	look  func(context.Context) Snapshot // finds the window to copy
	stash string                         // the moved changes, until they are safe
	undo  []func() error
}

// parseMixed reads options that can come before and after the one argument.
func parseMixed(fs *flag.FlagSet, args []string) (arg string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return arg, err
		}
		if fs.NArg() == 0 {
			return arg, nil
		}
		if arg != "" {
			return arg, fmt.Errorf("unexpected argument %q", fs.Arg(0))
		}
		arg, args = fs.Arg(0), fs.Args()[1:]
	}
}

func runNew(args []string) error {
	var w newWork
	fs := newFlags()
	task := fs.String("task", "", "")
	agent := fs.String("agent", "", "")
	from := fs.String("from", "", "")
	fs.BoolVar(&w.move, "with-changes", false, "")
	fs.BoolVar(&w.fork, "fork", false, "")
	dry := fs.Bool("dry-run", false, "")
	branch, err := parseMixed(fs, args)
	if err != nil {
		if branch != "" && *task != "" {
			return fmt.Errorf("%w; put the whole task in quotes", err)
		}
		return err
	}
	if branch == "" {
		return errors.New("use: taskmux new <branch> [--task <text>]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx := context.Background()
	w.look = collect
	if err := w.plan(ctx, cfg, cwd, branch, *from, *agent, strings.TrimSpace(*task)); err != nil {
		return err
	}
	w.describe(os.Stdout, *dry)
	if *dry {
		return nil
	}
	pane, err := w.make(ctx)
	if err != nil {
		return err
	}
	return openNew(ctx, pane)
}

// plan decides everything, and changes nothing.
func (w *newWork) plan(ctx context.Context, cfg *Config, dir, branch, from, agent, task string) error {
	if err := w.prepare(ctx, cfg, dir, branch, from, agent, task); err != nil {
		return err
	}
	if err := w.findPsmux(ctx); err != nil {
		return err
	}
	w.planPanes(slices.Concat(w.project.Programs, cfg.Programs))
	return nil
}

// prepare works out what to do in git, and finds what would go wrong there.
func (w *newWork) prepare(ctx context.Context, cfg *Config, dir, branch, from, agent, task string) error {
	here := findCheckout(dir)
	if here == nil {
		return errors.New("this folder is not in a git repo")
	}
	if w.main = here; here.Linked {
		if here.Main == "" {
			return errors.New("this repo has no main checkout, which taskmux new needs")
		}
		if w.main = openCheckout(here.Main); w.main == nil {
			return fmt.Errorf("cannot read the main checkout in %s", here.Main)
		}
	}
	w.project = cfg.project(w.main.Root)
	if err := w.pickBranch(ctx, branch, from); err != nil {
		return err
	}
	if err := w.pickFolder(cfg); err != nil {
		return err
	}
	if w.look != nil {
		snap := w.look(ctx)
		s := w.copy
		if s == nil {
			s = chooseWindow(snap, w.main, ownWindowPane(snap.panes))
		} else if s = stillOpen(snap, w.main, s); s == nil {
			return fmt.Errorf("%s is no longer open in the main checkout", w.copy.Label())
		}
		if s != nil {
			var err error
			if w.window, err = readWindow(ctx, snap, s); err != nil {
				return fmt.Errorf("copying the window of %s: %w", s.Label(), err)
			}
		}
	}
	if err := w.checkDirty(ctx); err != nil {
		return err
	}
	if err := w.pickAgent(cfg, agent, task); err != nil {
		return err
	}
	w.port = w.pickPort(ctx)
	var err error
	w.copies, err = w.filesToCopy(ctx)
	return err
}

func (w *newWork) pickBranch(ctx context.Context, branch, from string) error {
	if _, err := git(ctx, w.main.Root, "check-ref-format", "--branch", branch); err != nil || strings.HasPrefix(branch, "@{") {
		return fmt.Errorf("%q cannot be the name of a branch", branch)
	}
	w.branch = branch
	for _, c := range append([]*checkout{w.main}, linkedCheckouts(w.main.common)...) {
		if strings.EqualFold(c.Branch, branch) {
			return fmt.Errorf("%s is already checked out in %s", branch, c.Root)
		}
	}
	if w.commit(ctx, "refs/heads/"+branch) != "" {
		if from != "" {
			return fmt.Errorf("%s exists already, so --from cannot be used", branch)
		}
		w.from = "existing"
		return nil
	}
	if from == "" {
		if remote := "origin/" + branch; w.commit(ctx, "refs/remotes/"+remote) != "" {
			w.remote, w.from = remote, "from "+remote
			return nil
		}
	}
	if !strings.HasPrefix(w.main.Branch, "(") {
		w.base = w.main.Branch
	}
	if from == "" {
		if w.start = w.commit(ctx, "HEAD"); w.start == "" {
			return errors.New("there are no commits yet, so there is nothing to start from")
		}
		w.from = "from " + w.main.Branch
		return nil
	}
	if w.start = w.commit(ctx, from); w.start == "" {
		return fmt.Errorf("there is no branch or commit %q", from)
	}
	w.from = "from " + from
	if w.commit(ctx, "refs/heads/"+from) != "" {
		w.base = from
	} else if w.commit(ctx, "refs/remotes/"+from) != "" {
		_, w.base, _ = strings.Cut(from, "/")
	}
	return nil
}

// commit is the commit that a name stands for, or "".
func (w *newWork) commit(ctx context.Context, name string) string {
	out, err := git(ctx, w.main.Root, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

var (
	notInFolder  = regexp.MustCompile(`[\\/:*?"<>|\s]+`)
	notInSession = regexp.MustCompile(`[^\pL\pN_-]+`)
)

func (w *newWork) pickFolder(cfg *Config) error {
	parent := cfg.Worktrees
	if parent == "" {
		parent = defaultWorktrees
	}
	parent = strings.NewReplacer("{main}", w.main.Root, "{repo}", w.main.repo()).Replace(parent)
	name := strings.Trim(notInFolder.ReplaceAllString(w.branch, "-"), ". ")
	w.root = filepath.Join(filepath.FromSlash(parent), name)
	if name == "" || !filepath.IsLocal(name) { // such as NUL
		return fmt.Errorf("%q cannot be the name of a folder", w.branch)
	}
	if insideFolder(w.main.Root, w.root) {
		return fmt.Errorf("the worktree would be in %s, which holds the repo itself; change \"worktrees\" in the settings", w.root)
	}
	if _, err := os.Lstat(w.root); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s exists already", w.root)
	}
	return nil
}

func (w *newWork) pickAgent(cfg *Config, agent, task string) error {
	copied := ""
	if w.window != nil {
		copied = w.window.agent.Agent
	}
	for _, a := range []string{agent, copied, w.project.Agent, cfg.Agent, installedAgent()} {
		if w.agent = a; a != "" {
			break
		}
	}
	switch w.agent {
	case "":
		return errors.New("no agent was found on PATH; use --agent none for only a shell")
	case noAgent:
		if task != "" {
			return errors.New("--task needs an agent")
		}
		if w.fork {
			return errors.New("--fork needs an agent")
		}
		return nil
	}
	var err error
	var options []string
	if w.fork {
		if options, err = w.pickFork(agent); err != nil {
			return err
		}
		if w.told = task != ""; w.told {
			task = w.forkTask(task)
		}
	}
	w.argv, err = agentCommand(w.agent, task, options...)
	return err
}

// portConfig is where a branch's first port is kept.
func portConfig(branch string) string { return "branch." + branch + ".taskmuxport" }

func (w *newWork) pickPort(ctx context.Context) int {
	if out, err := git(ctx, w.main.Root, "config", "--get", portConfig(w.branch)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil && n > 0 {
			return n
		}
	}
	taken := map[int]bool{}
	out, _ := git(ctx, w.main.Root, "config", "--get-regexp", `^branch\..*\.taskmuxport$`)
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 1 {
			n, _ := strconv.Atoi(f[len(f)-1])
			taken[n] = true
		}
	}
	return pickPort(w.main.Root, taken)
}

func (w *newWork) checkDirty(ctx context.Context) error {
	out, err := git(ctx, w.main.Root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\x00") {
		if line == "" {
			continue
		}
		w.dirty++
		if w.move && strings.HasSuffix(line, "/") {
			return fmt.Errorf("--with-changes cannot move %s, which is a git repo of its own; let git ignore it first", line[3:])
		}
	}
	if w.dirty == 0 {
		w.move = false
	}
	if w.move && w.start != w.commit(ctx, "HEAD") {
		return errors.New("--with-changes works only for a new branch that starts from what is open in the main checkout")
	}
	return nil
}

// filesToCopy lists the files that git does not track and a new worktree
// would miss. The patterns come from your settings, and from the repo's
// .worktreeinclude, which Claude Code uses as well; that one can only name
// files that git ignores.
func (w *newWork) filesToCopy(ctx context.Context) ([]string, error) {
	list := func(patterns ...string) ([]string, error) {
		args := append([]string{"ls-files", "--others", "--ignored", "-z"}, patterns...)
		out, err := git(ctx, w.main.Root, args...)
		var files []string
		for _, f := range strings.Split(out, "\x00") {
			if f != "" && !strings.HasSuffix(f, "/") && !insideFolder(filepath.Join(w.main.Root, f), w.root) {
				files = append(files, f)
			}
		}
		return files, err
	}
	var files []string
	if len(w.project.Copy) > 0 {
		var patterns []string
		for _, p := range w.project.Copy {
			patterns = append(patterns, "--exclude="+filepath.ToSlash(p))
		}
		found, err := list(patterns...)
		if err != nil {
			return nil, err
		}
		files = found
	}
	include := filepath.Join(w.main.Root, ".worktreeinclude")
	if st, err := os.Stat(include); err == nil && st.Mode().IsRegular() {
		found, err := list("--exclude-from=" + include)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			ignored, err := w.ignored(ctx, found)
			if err != nil {
				return nil, err
			}
			files = append(files, ignored...)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// ignored keeps the files that git ignores.
func (w *newWork) ignored(ctx context.Context, files []string) ([]string, error) {
	cmd := gitCommand(ctx, w.main.Root, "check-ignore", "-z", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	out, err := cmd.Output()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) { // 1 means none
		return nil, fmt.Errorf("git check-ignore: %s", commandError(err))
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// findPsmux chooses the psmux server, and a session name that is free there.
func (w *newWork) findPsmux(ctx context.Context) error {
	server, _, ok := popupClient()
	if !ok {
		server, _, ok = ownClient()
	}
	if !ok || strings.HasPrefix(server, dockPrefix) { // the dock's own psmux is not for work
		var last Client
		for _, s := range psmuxServers() {
			clients, _ := listClients(ctx, s)
			for _, c := range clients {
				if c.Activity > last.Activity {
					last = c
				}
			}
		}
		server = last.Server
		if w.window != nil {
			server = w.window.agent.Pane.Server
		}
	}
	w.server = server
	panes, err := listPanes(ctx, server)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, p := range panes {
		taken[strings.ToLower(p.Session)] = true
	}
	name := strings.Trim(notInSession.ReplaceAllString(w.main.repo()+"-"+w.branch, "-"), "-")
	w.session = name
	for n := 2; taken[strings.ToLower(w.session)]; n++ {
		w.session = fmt.Sprintf("%s-%d", name, n)
	}
	if len(panes) > 0 {
		w.shell = defaultShell(ctx, server)
	}
	return nil
}

// describe says what is made, or would be.
func (w *newWork) describe(out io.Writer, all bool) {
	line := func(what, text string) { fmt.Fprintf(out, "%-9s%s\n", what, clean(text)) }
	line("Branch", w.branch+" ("+w.from+")")
	line("Folder", w.root)
	if n := len(w.copies); n > 0 {
		text := strings.Join(w.copies[:min(n, 5)], ", ")
		if n > 5 {
			text += fmt.Sprintf(" and %d more", n-5)
		}
		line("Copy", text)
	}
	for _, s := range (values{w.main.Root, w.root, w.branch, w.port}).expandAll(w.project.Setup) {
		line("Setup", s)
	}
	line("Session", w.session)
	line("Agent", w.agent)
	if w.fork {
		s := w.window.agent
		text := "a copy of the conversation in " + s.Label()
		if s.Status == Working {
			text += ", which is still working, so its last step can be missing"
		}
		line("Fork", text)
		if !w.told {
			line("Note", "the copy still thinks it works in "+w.main.Root+"; tell it to use "+w.root+", or give it a --task")
		}
	}
	if w.window != nil {
		line("Window", fmt.Sprintf("copied from %s, with %s", w.window.name(), plural(strconv.Itoa(len(w.panes)), "pane")))
		for i, p := range w.panes {
			w.describePane(line, i, p, all)
		}
	}
	if all {
		if w.port > 0 {
			line("Ports", fmt.Sprintf("%d to %d", w.port, w.port+portsEach-1))
		}
		if w.shell != "" {
			line("Shell", w.shell)
		}
		if len(w.argv) > 0 {
			line("Command", showCommand(w.argv))
		}
	}
	files, stay := fmt.Sprintf("%d files with uncommitted changes", w.dirty), "stay"
	if w.dirty == 1 {
		files, stay = "1 file with uncommitted changes", "stays"
	}
	if w.move {
		line("Move", files)
	} else if w.dirty > 0 {
		line("Note", files+" "+stay+" in the main checkout; --with-changes moves them")
	}
}

// describePane tells what a copied pane does. Without all, only what is
// started, and what is not.
func (w *newWork) describePane(line func(string, string), i int, p panePlan, all bool) {
	command := p.job.command()
	in := ""
	if rel, err := filepath.Rel(w.main.Root, p.from); all && (err != nil || !filepath.IsLocal(rel)) {
		in = ", in " + p.from
	} else if all && rel != "." {
		in = ", in " + rel
	}
	switch {
	case i == w.agentAt:
		if all {
			line("  "+strconv.Itoa(i+1), cmp.Or(w.agent, "shell")+in)
		}
		return
	case command != "":
		line("  "+strconv.Itoa(i+1), command+in)
	case p.note != "":
		line("  "+strconv.Itoa(i+1), "shell"+in+"; no rule starts "+p.note)
	case all:
		line("  "+strconv.Itoa(i+1), "shell"+in)
	}
	if !all || command == "" {
		return
	}
	line("", "  rule: "+p.rule)
	for _, b := range p.job.Before {
		line("", "  first: "+b)
	}
	if p.job.Venv != "" {
		line("", "  Python environment: "+p.job.Venv)
	}
	var names []string
	for k := range p.job.Env {
		if !strings.HasPrefix(k, "TASKMUX_") {
			names = append(names, k)
		}
	}
	if len(names) > 0 { // values can be secret
		slices.Sort(names)
		line("", "  sets: "+strings.Join(names, ", "))
	}
}

// showCommand is a command for people to read.
func showCommand(argv []string) string {
	parts := slices.Clone(argv)
	for i, p := range parts {
		if p == "" || strings.ContainsAny(p, " \t\r\n\"") {
			parts[i] = `"` + p + `"`
		}
	}
	return strings.Join(parts, " ")
}

// make does it all, or leaves nothing behind.
func (w *newWork) make(ctx context.Context) (pane *Pane, err error) {
	defer func() {
		if err == nil {
			return
		}
		for _, f := range slices.Backward(w.undo) {
			if uerr := f(); uerr != nil {
				err = fmt.Errorf("%w\nand undoing it failed: %v", err, uerr)
			}
		}
	}()
	if err := w.addWorktree(ctx); err != nil {
		return nil, err
	}
	if w.move {
		if err := w.moveChanges(ctx); err != nil {
			return nil, err
		}
	}
	if err := copyFiles(w.main.Root, w.root, w.copies); err != nil {
		return nil, fmt.Errorf("copying files: %w", err)
	}
	if pane, err = w.startSession(ctx); err != nil {
		return nil, err
	}
	if w.stash != "" {
		_ = w.dropStash(ctx, w.stash) // a spare copy does no harm
	}
	return pane, nil
}

func (w *newWork) addWorktree(ctx context.Context) error {
	made := w.start != "" || w.remote != ""
	args := []string{"worktree", "add", "--quiet"}
	switch {
	case w.remote != "":
		args = append(args, "--track", "-b", w.branch, "--", w.root, w.remote)
	case w.start != "":
		args = append(args, "--no-track", "-b", w.branch, "--", w.root, w.start)
	default:
		args = append(args, "--", w.root, w.branch)
	}
	was := w.commit(ctx, "refs/heads/"+w.branch)
	w.undo = append(w.undo, func() error {
		if c := openCheckout(w.root); c != nil && c.Linked {
			if err := deleteWorktree(ctx, w.main, w.root, 2*time.Second); err != nil {
				return err
			}
		}
		_ = os.Remove(filepath.Dir(w.root)) // only when it is empty
		if made && was == "" && w.commit(ctx, "refs/heads/"+w.branch) != "" {
			return gitChange(ctx, w.main.Root, "branch", "-D", "--", w.branch)
		}
		return nil
	})
	if err := gitChange(ctx, w.main.Root, args...); err != nil {
		return err
	}
	if w.base != "" {
		if err := gitChange(ctx, w.main.Root, "config", baseConfig(w.branch), w.base); err != nil {
			return err
		}
	}
	if err := gitChange(ctx, w.main.Root, "config", portConfig(w.branch), strconv.Itoa(w.port)); err != nil {
		return err
	}
	if w.session == "" {
		return nil
	}
	return gitChange(ctx, w.main.Root, "config", sessionConfig(w.branch), sessionRef{w.server, w.session}.String())
}

// deleteWorktree removes a worktree's folder and git's note of it. It does not
// check for work that would be lost. patience is how long programs get to let
// go of the folder.
//
// `git worktree remove` is not used while the folder is there: on Windows it
// follows links to other folders and empties those, and when a program still
// uses the folder it deletes the files before it fails. Renaming either works
// for the whole folder or changes nothing.
func deleteWorktree(ctx context.Context, main *checkout, root string, patience time.Duration) error {
	gone := fmt.Sprintf("%s.removing-%d", root, os.Getpid())
	var err error
	for began := time.Now(); ; { // a program that just ended can hold it for a moment
		if err = os.Rename(root, gone); err == nil || time.Since(began) > patience {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("a program still uses %s, so it was left as it is", root)
	}
	if err := gitChange(ctx, main.Root, "worktree", "remove", "--force", "--", root); err != nil {
		if rerr := os.Rename(gone, root); rerr != nil {
			return fmt.Errorf("%w; the folder is now %s", err, gone)
		}
		return err
	}
	if err := os.RemoveAll(gone); err != nil {
		return fmt.Errorf("some files are left in %s: %w", gone, err)
	}
	return nil
}

// moveChanges takes the uncommitted changes from the main checkout to the
// worktree. They are in git's stash until they have arrived.
func (w *newWork) moveChanges(ctx context.Context) error {
	before := w.commit(ctx, "refs/stash")
	if err := gitChange(ctx, w.main.Root, "stash", "push", "--quiet", "--include-untracked", "-m", "taskmux: moving to "+w.branch); err != nil {
		return err
	}
	stash := w.commit(ctx, "refs/stash")
	if stash == "" || stash == before {
		return nil // they were gone by now
	}
	w.stash = stash
	w.undo = append(w.undo, func() error {
		if err := gitChange(ctx, w.main.Root, "stash", "apply", "--quiet", "--index", stash); err != nil {
			return fmt.Errorf("your changes are safe, but in git's stash; to get them back, run: git stash apply --index %s (%v)", stash[:12], err)
		}
		return w.dropStash(ctx, stash)
	})
	if err := gitChange(ctx, w.root, "stash", "apply", "--quiet", "--index", stash); err != nil {
		return fmt.Errorf("moving the changes: %w", err)
	}
	return nil
}

// dropStash drops one stash, wherever it is in the list by now.
func (w *newWork) dropStash(ctx context.Context, commit string) error {
	out, err := git(ctx, w.main.Root, "stash", "list", "--format=%H")
	if err != nil {
		return err
	}
	for i, h := range strings.Fields(out) {
		if h == commit {
			return gitChange(ctx, w.main.Root, "stash", "drop", "--quiet", fmt.Sprintf("stash@{%d}", i))
		}
	}
	return nil
}

// copyFiles copies regular files, and never through a link to another place.
func copyFiles(from, to string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	src, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, f := range files {
		f = filepath.FromSlash(f)
		st, err := src.Lstat(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue // moved with the uncommitted changes, or just deleted
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if err := copyFile(src, dst, f); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst *os.Root, name string) error {
	in, err := src.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	if dir := filepath.Dir(name); dir != "." {
		if err := dst.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	out, err := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil // the branch has its own
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// panePlan is a pane that is made for the new worktree.
type panePlan struct {
	from string // the folder of the pane it is a copy of
	job  paneJob
	note string // what ran there but is not started
	rule string // why its program is
}

// planPanes decides what each pane does. Without a window to copy, that is the
// agent in one window and a shell in a second.
func (w *newWork) planPanes(rules []ProgramRule) {
	v := values{w.main.Root, w.root, w.branch, w.port}
	setup := paneJob{Setup: v.expandAll(w.project.Setup), SetupIn: w.root, Shell: w.shell}
	if len(setup.Setup) > 0 {
		setup.Signal = fmt.Sprintf("%d-%x", os.Getpid(), time.Now().UnixNano())
	}
	if w.window == nil {
		if setup.Rename = len(setup.Setup) > 0; len(w.argv) > 0 {
			w.panes = []panePlan{{job: paneJob{Run: w.argv, Shell: w.shell}}}
			w.extra = &setup
		} else {
			w.panes = []panePlan{{job: setup}}
		}
		w.finishPlan()
		return
	}
	placed := len(setup.Setup) == 0
	for i, p := range w.window.panes {
		plan := panePlan{from: cmp.Or(startedIn(w.window.in[p]), p.Path)}
		shell := cmp.Or(shellIn(w.window.in[p]), w.shell)
		program := foreground(w.window.in[p])
		switch {
		case p == w.window.agent.Pane || p.ID == w.window.agent.Pane.ID:
			w.agentAt = i
			plan.from = cmp.Or(w.window.agent.Cwd, p.Path)
			plan.job.Run = w.argv
		case program != nil:
			rule, seen := findRule(rules, *program)
			if rule == nil {
				plan.note = program.short()
				break
			}
			plan.rule = showCommand([]string{rule.Program})
			if rule.Args != "" {
				plan.rule += " " + rule.Args
			}
			plan.job = rule.apply(*program, seen, v, shell)
			plan.job.Wait = setup.Signal
		}
		plan.job.Shell = shell
		// Setup runs where you can see it: in a shell that is there anyway.
		if !placed && plan.job.command() == "" {
			plan.job, placed = setup, true
			plan.job.Shell = shell
		}
		if shell != w.shell {
			plan.job.Lines = w.shell
		}
		w.panes = append(w.panes, plan)
	}
	if !placed {
		setup.Rename = true
		w.extra = &setup
	}
	w.finishPlan()
}

// finishPlan gives every pane the variables that they all have.
func (w *newWork) finishPlan() {
	jobs := []*paneJob{}
	for i := range w.panes {
		jobs = append(jobs, &w.panes[i].job)
	}
	if w.extra != nil {
		jobs = append(jobs, w.extra)
	}
	for _, j := range jobs {
		env := map[string]string{"TASKMUX_MAIN": w.main.Root, "TASKMUX_ROOT": w.root, "TASKMUX_BRANCH": w.branch, "TASKMUX_PORT": strconv.Itoa(w.port)}
		for k, s := range j.Env {
			env[k] = s
		}
		j.Env = env
	}
}

// windowName is for a window without an agent in it.
func (j paneJob) windowName() string {
	if j.Rename {
		return "setup"
	}
	return "shell"
}

// startSession opens the psmux session.
func (w *newWork) startSession(ctx context.Context) (*Pane, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	w.undo = append(w.undo, func() error {
		panes, _ := listPanes(ctx, w.server)
		if !slices.ContainsFunc(panes, func(p *Pane) bool { return p.Session == w.session }) {
			return nil
		}
		_, err := psmux(ctx, w.server, "kill-session", "-t", w.session)
		return err
	})
	var first *Pane
	for i, plan := range w.panes {
		dir := w.root
		if plan.from != "" {
			dir = folderIn(plan.from, w.main.Root, w.root)
		}
		job, err := plan.job.args(exe)
		if err != nil {
			return nil, err
		}
		if first == nil {
			name := plan.job.windowName()
			if len(w.argv) > 0 {
				name = w.agent
			}
			args := []string{"new-session", "-d", "-s", w.session, "-c", dir, "-n", name}
			if w.window != nil {
				args = append(args, "-x", strconv.Itoa(w.window.width), "-y", strconv.Itoa(w.window.height))
			}
			// psmux keeps a spare server ready, started in the folder of the
			// first session. That would hold the worktree's folder after its
			// session ended.
			if _, err := psmuxWith(ctx, []string{noWarm + "=1"}, w.server, append(append(args, "--"), job...)...); err != nil {
				return nil, err
			}
			if first, err = w.firstPane(ctx); err != nil {
				return nil, err
			}
			continue
		}
		last := fmt.Sprintf("%s.%d", first.windowTarget(), first.Index+i-1)
		if _, err := psmux(ctx, w.server, append([]string{"split-window", "-d", "-t", last, "-c", dir, "--"}, job...)...); err != nil {
			return nil, err
		}
		// This makes room for the next one.
		if _, err := psmux(ctx, w.server, "select-layout", "-t", first.windowTarget(), "tiled"); err != nil {
			return nil, err
		}
	}
	if w.extra != nil {
		job, err := w.extra.args(exe)
		if err != nil {
			return nil, err
		}
		args := append([]string{"new-window", "-d", "-t", w.session + ":", "-n", w.extra.windowName(), "-c", w.root, "--"}, job...)
		if _, err := psmux(ctx, w.server, args...); err != nil {
			return nil, err
		}
	}
	if len(w.panes) == 1 {
		return first, nil
	}
	if _, err := psmux(ctx, w.server, "select-layout", "-t", first.windowTarget(), w.window.layout); err != nil {
		return nil, err
	}
	panes, err := listPanes(ctx, w.server)
	if err != nil {
		return nil, err
	}
	var agent *Pane
	n := 0
	for _, p := range panes {
		if p.Session == w.session && p.Window == first.Window {
			n++
			if p.Index == first.Index+w.agentAt {
				agent = p
			}
		}
	}
	if agent == nil || n != len(w.panes) {
		return nil, fmt.Errorf("psmux made %d of the %d panes", n, len(w.panes))
	}
	return agent, focusPane(ctx, agent)
}

// firstPane waits until psmux lists the new session.
func (w *newWork) firstPane(ctx context.Context) (*Pane, error) {
	for range 30 {
		panes, err := listPanes(ctx, w.server)
		if err != nil {
			return nil, err
		}
		for _, p := range panes {
			if p.Session == w.session {
				return p, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("psmux did not start the new session")
}

// openNew shows the new session: in the psmux window you used, or else in
// this terminal.
func openNew(ctx context.Context, p *Pane) error {
	var clients []Client
	for _, s := range psmuxServers() {
		c, _ := listClients(ctx, s)
		clients = append(clients, c...)
	}
	server, session, in := ownClient()
	if c, ok := chooseClient(clients, p.Server, thisWindow(clients), server, session, false); ok {
		if err := switchClient(ctx, c, p); err != nil {
			return err
		}
		if switched(ctx, c, p, 10) {
			return nil
		}
	}
	if !in && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		return attachCommand(p).Run()
	}
	open := psmuxArgs(p.Server, []string{"attach", "-t", p.Session})
	if in && server == p.Server {
		open = []string{"switch-client", "-t", p.Session}
	}
	fmt.Println("Open it with: psmux", strings.Join(open, " "))
	return nil
}

// switched tells whether a window really shows the session, because psmux
// gives no error when it does not switch.
func switched(ctx context.Context, c Client, p *Pane, tries int) bool {
	for i := range tries {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		clients, _ := listClients(ctx, c.Server)
		for _, now := range clients {
			if now.Name == c.Name && now.Session == p.Session {
				return true
			}
		}
	}
	return false
}
