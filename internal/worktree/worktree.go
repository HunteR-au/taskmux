// Package worktree starts, reviews and finishes work in git worktrees.
package worktree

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
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// NewWork is what `taskmux new` is about to make.
type NewWork struct {
	Main    *git.Checkout
	Project config.Project

	Branch  string
	Base    string // the branch to compare with and merge into; may be empty
	from    string // what the branch starts from, in words
	Start   string // the same, as a commit; empty for a branch that exists
	remote  string // a branch on origin to continue, such as "origin/fix"
	Root    string // folder of the new worktree
	Dirty   int    // files with uncommitted changes in the main checkout
	Move    bool   // take those along
	Copies  []string
	server  string // psmux
	Session string
	shell   string // empty when psmux is not running yet; the pane finds it
	Agent   string
	Argv    []string // starts the agent; empty for none
	Fork    bool     // it goes on with a copy of the other agent's conversation
	Told    bool     // the copy hears about its new folder, with its task
	Port    int      // the first of its own ports

	// The distro of WSL that the work is done in: its git makes the
	// worktree, and the agent starts there. Empty for Windows. See pickSide.
	distro string
	inside *wsl.Snapshot // what its helper said; nil when it has none
	mount  string        // where it shows the drives of Windows

	Copy    *session.Session // was chosen in the list, to copy its window
	Window  *Window          // the one to copy; nil for the agent and a shell
	Panes   []panePlan
	AgentAt int      // which of them has the agent
	Extra   *PaneJob // for a second window

	Look  func(context.Context) discover.Snapshot // finds the window to copy
	Stash string                                  // the moved changes, until they are safe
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

func RunNew(args []string) error {
	var w NewWork
	fs := platform.NewFlags()
	task := fs.String("task", "", "")
	agent := fs.String("agent", "", "")
	from := fs.String("from", "", "")
	fs.BoolVar(&w.Move, "with-changes", false, "")
	fs.BoolVar(&w.Fork, "fork", false, "")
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
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx := context.Background()
	w.Look = discover.Collect
	if err := w.Plan(ctx, cfg, cwd, branch, *from, *agent, strings.TrimSpace(*task)); err != nil {
		return err
	}
	w.Describe(os.Stdout, *dry)
	if *dry {
		return nil
	}
	pane, err := w.Make(ctx)
	if err != nil {
		return err
	}
	return openNew(ctx, pane)
}

// Plan decides everything, and changes nothing.
func (w *NewWork) Plan(ctx context.Context, cfg *config.Config, dir, branch, from, agent, task string) error {
	if err := w.Prepare(ctx, cfg, dir, branch, from, agent, task); err != nil {
		return err
	}
	if err := w.findPsmux(ctx); err != nil {
		return err
	}
	w.PlanPanes(slices.Concat(w.Project.Programs, cfg.Programs))
	return nil
}

// Prepare works out what to do in git, and finds what would go wrong there.
func (w *NewWork) Prepare(ctx context.Context, cfg *config.Config, dir, branch, from, agent, task string) error {
	here := git.Find(dir)
	if here == nil {
		return errors.New("this folder is not in a git repo")
	}
	if w.Main = here; here.Linked {
		if here.Main == "" {
			return errors.New("this repo has no main checkout, which taskmux new needs")
		}
		if w.Main = git.Open(here.Main); w.Main == nil {
			return fmt.Errorf("cannot read the main checkout in %s", here.Main)
		}
	}
	w.Project = cfg.Project(w.Main.Root)
	if err := w.pickBranch(ctx, branch, from); err != nil {
		return err
	}
	if err := w.checkCommands(slices.Concat(w.Project.Programs, cfg.Programs)); err != nil {
		return err
	}
	if err := w.pickFolder(cfg); err != nil {
		return err
	}
	var snap discover.Snapshot
	if w.Look != nil {
		snap = w.Look(ctx)
		s := w.Copy
		if s == nil {
			s = ChooseWindow(snap, w.Main, OwnWindowPane(snap.Panes))
		} else if s = StillOpen(snap, w.Main, s); s == nil {
			return fmt.Errorf("%s is no longer open in the main checkout", w.Copy.Label())
		}
		if s != nil {
			var err error
			if w.Window, err = ReadWindow(ctx, snap, s); err != nil {
				return fmt.Errorf("copying the window of %s: %w", s.Label(), err)
			}
		}
	}
	if err := w.pickSide(snap); err != nil {
		return err
	}
	if err := w.checkDirty(ctx); err != nil {
		return err
	}
	if err := w.PickAgent(ctx, cfg, agent, task); err != nil {
		return err
	}
	w.Port = w.pickPort(ctx)
	var err error
	w.Copies, err = w.filesToCopy(ctx)
	return err
}

func (w *NewWork) pickBranch(ctx context.Context, branch, from string) error {
	if _, err := git.Run(ctx, w.Main.Root, "check-ref-format", "--branch", branch); err != nil || strings.HasPrefix(branch, "@{") {
		return fmt.Errorf("%q cannot be the name of a branch", branch)
	}
	w.Branch = branch
	for _, c := range append([]*git.Checkout{w.Main}, git.LinkedCheckouts(w.Main.Common)...) {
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
	if !strings.HasPrefix(w.Main.Branch, "(") {
		w.Base = w.Main.Branch
	}
	if from == "" {
		if w.Start = w.commit(ctx, "HEAD"); w.Start == "" {
			return errors.New("there are no commits yet, so there is nothing to start from")
		}
		w.from = "from " + w.Main.Branch
		return nil
	}
	if w.Start = w.commit(ctx, from); w.Start == "" {
		return fmt.Errorf("there is no branch or commit %q", from)
	}
	w.from = "from " + from
	if w.commit(ctx, "refs/heads/"+from) != "" {
		w.Base = from
	} else if w.commit(ctx, "refs/remotes/"+from) != "" {
		_, w.Base, _ = strings.Cut(from, "/")
	}
	return nil
}

// actsInShell are the characters that a shell does something with.
const actsInShell = ";&|$()'\"`%^<>!\r\n"

// checkCommands refuses a branch whose name a command in the settings would
// run part of. {branch} and {root} are put into those commands as they are,
// and a branch on origin can have any name.
func (w *NewWork) checkCommands(rules []config.ProgramRule) error {
	i := strings.IndexAny(w.Branch, actsInShell)
	if i < 0 {
		return nil
	}
	lines := slices.Clone(w.Project.Setup)
	for _, r := range rules {
		lines = append(append(lines, r.Before...), r.Run)
	}
	for _, line := range lines {
		if strings.Contains(line, "{branch}") || strings.Contains(line, "{root}") {
			return fmt.Errorf("the branch name has %s in it, which the shell would act on in this command from the settings: %s\nuse another name for the branch", w.Branch[i:i+1], line)
		}
	}
	return nil
}

// commit is the commit that a name stands for, or "".
func (w *NewWork) commit(ctx context.Context, name string) string {
	out, err := git.Run(ctx, w.Main.Root, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

var (
	notInFolder  = regexp.MustCompile(`[\\/:*?"<>|\s]+`)
	notInSession = regexp.MustCompile(`[^\pL\pN_-]+`)
)

func (w *NewWork) pickFolder(cfg *config.Config) error {
	parent := cfg.Worktrees
	if parent == "" {
		parent = config.DefaultWorktrees
	}
	parent = strings.NewReplacer("{main}", w.Main.Root, "{repo}", w.Main.Repo()).Replace(parent)
	name := strings.Trim(notInFolder.ReplaceAllString(w.Branch, "-"), ". ")
	w.Root = filepath.Join(filepath.FromSlash(parent), name)
	if name == "" || !filepath.IsLocal(name) { // such as NUL
		return fmt.Errorf("%q cannot be the name of a folder", w.Branch)
	}
	if platform.InsideFolder(w.Main.Root, w.Root) {
		return fmt.Errorf("the worktree would be in %s, which holds the repo itself; change \"worktrees\" in the settings", w.Root)
	}
	if _, err := os.Lstat(w.Root); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s exists already", w.Root)
	}
	return nil
}

func (w *NewWork) PickAgent(ctx context.Context, cfg *config.Config, agent, task string) error {
	copied := ""
	if w.Window != nil {
		copied = w.Window.Agent.Agent
	}
	w.Agent = cmp.Or(agent, copied, w.Project.Agent, cfg.Agent)
	// In a distro the agent is one of the distro, and not looked for here.
	var there []string
	if w.distro != "" && w.Agent != names.NoAgent {
		if there = agentsIn(ctx, w.distro); w.Agent == "" && len(there) > 0 {
			w.Agent = there[0]
		}
	} else if w.Agent == "" {
		w.Agent = InstalledAgent()
	}
	switch w.Agent {
	case "":
		if w.distro != "" {
			return fmt.Errorf("no agent was found in %s of WSL; use --agent none for only a shell", w.distro)
		}
		return errors.New("no agent was found on PATH; use --agent none for only a shell")
	case names.NoAgent:
		if task != "" {
			return errors.New("--task needs an agent")
		}
		if w.Fork {
			return errors.New("--fork needs an agent")
		}
		return nil
	}
	var err error
	var options []string
	if w.Fork {
		if options, err = w.pickFork(agent); err != nil {
			return err
		}
		if w.Told = task != ""; w.Told {
			task = w.forkTask(task)
		}
	}
	if w.distro == "" {
		w.Argv, err = AgentCommand(w.Agent, task, options...)
		return err
	}
	if _, err := w.helper(); err != nil {
		return err
	}
	w.Argv, err = AgentCommandIn(w.distro, there, w.Agent, task, options...)
	return err
}

// portConfig is where a branch's first port is kept.
func portConfig(branch string) string { return "branch." + branch + ".taskmuxport" }

func (w *NewWork) pickPort(ctx context.Context) int {
	if out, err := git.Run(ctx, w.Main.Root, "config", "--get", portConfig(w.Branch)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil && n > 0 {
			return n
		}
	}
	taken := map[int]bool{}
	out, _ := git.Run(ctx, w.Main.Root, "config", "--get-regexp", `^branch\..*\.taskmuxport$`)
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 1 {
			n, _ := strconv.Atoi(f[len(f)-1])
			taken[n] = true
		}
	}
	return pickPort(w.Main.Root, taken, freeGroup(listening(ctx, w.portsDistro())))
}

func (w *NewWork) checkDirty(ctx context.Context) error {
	out, err := git.Run(ctx, w.Main.Root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\x00") {
		if line == "" {
			continue
		}
		w.Dirty++
		if w.Move && strings.HasSuffix(line, "/") {
			return fmt.Errorf("--with-changes cannot move %s, which is a git repo of its own; let git ignore it first", line[3:])
		}
	}
	if w.Dirty == 0 {
		w.Move = false
	}
	// The new worktree is such a repo too, once it is made: git stash would
	// try to take it along, and fail.
	if w.Move && platform.InsideFolder(w.Root, w.Main.Root) {
		if _, err := git.Run(ctx, w.Main.Root, "check-ignore", "-q", "--", w.Main.Side().Path(w.Root)); err != nil {
			return fmt.Errorf("--with-changes cannot be used while new worktrees go into the main checkout, in %s; let git ignore that folder first", filepath.Dir(w.Root))
		}
	}
	if w.Move && w.Start != w.commit(ctx, "HEAD") {
		return errors.New("--with-changes works only for a new branch that starts from what is open in the main checkout")
	}
	return nil
}

// filesToCopy lists the files that git does not track and a new worktree
// would miss. The patterns come from your settings, and from the repo's
// .worktreeinclude, which Claude Code uses as well; that one can only name
// files that git ignores.
func (w *NewWork) filesToCopy(ctx context.Context) ([]string, error) {
	list := func(patterns ...string) ([]string, error) {
		args := append([]string{"ls-files", "--others", "--ignored", "-z"}, patterns...)
		out, err := git.Run(ctx, w.Main.Root, args...)
		var files []string
		for _, f := range strings.Split(out, "\x00") {
			if f != "" && !strings.HasSuffix(f, "/") && !platform.InsideFolder(filepath.Join(w.Main.Root, f), w.Root) {
				files = append(files, f)
			}
		}
		return files, err
	}
	var files []string
	if len(w.Project.Copy) > 0 {
		var patterns []string
		for _, p := range w.Project.Copy {
			patterns = append(patterns, "--exclude="+filepath.ToSlash(p))
		}
		found, err := list(patterns...)
		if err != nil {
			return nil, err
		}
		files = found
	}
	include := filepath.Join(w.Main.Root, ".worktreeinclude")
	if st, err := os.Stat(include); err == nil && st.Mode().IsRegular() {
		found, err := list("--exclude-from=" + w.Main.Side().Path(include))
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
func (w *NewWork) ignored(ctx context.Context, files []string) ([]string, error) {
	cmd := git.Command(ctx, w.Main.Root, "check-ignore", "-z", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	out, err := cmd.Output()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) { // 1 means none
		return nil, fmt.Errorf("git check-ignore: %s", platform.CommandError(err))
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// findPsmux chooses the psmux server, and a session name that is free there.
func (w *NewWork) findPsmux(ctx context.Context) error {
	server, _, ok := psmux.PopupClient()
	if !ok {
		server, _, ok = psmux.OwnClient()
	}
	if !ok || strings.HasPrefix(server, psmux.DockPrefix) { // the dock's own psmux is not for work
		var last psmux.Client
		for _, s := range psmux.Servers() {
			clients, _ := psmux.ListClients(ctx, s)
			for _, c := range clients {
				if c.Activity > last.Activity {
					last = c
				}
			}
		}
		server = last.Server
		if w.Window != nil {
			server = w.Window.Agent.Pane.Server
		}
	}
	w.server = server
	panes, err := psmux.ListPanes(ctx, server)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, p := range panes {
		taken[strings.ToLower(p.Session)] = true
	}
	name := strings.Trim(notInSession.ReplaceAllString(w.Main.Repo()+"-"+w.Branch, "-"), "-")
	w.Session = name
	for n := 2; taken[strings.ToLower(w.Session)]; n++ {
		w.Session = fmt.Sprintf("%s-%d", name, n)
	}
	if len(panes) > 0 {
		w.shell = defaultShell(ctx, server)
	}
	return nil
}

// Describe says what is made, or would be.
func (w *NewWork) Describe(out io.Writer, all bool) {
	line := func(what, text string) { fmt.Fprintf(out, "%-9s%s\n", what, platform.Clean(text)) }
	line("Branch", w.Branch+" ("+w.from+")")
	line("Folder", w.Root)
	if w.distro != "" {
		text := w.distro + ", whose git makes the worktree"
		if len(w.Argv) > 0 {
			text += ", and where the agent starts"
		}
		line("WSL", text)
	}
	if n := len(w.Copies); n > 0 {
		text := strings.Join(w.Copies[:min(n, 5)], ", ")
		if n > 5 {
			text += fmt.Sprintf(" and %d more", n-5)
		}
		line("Copy", text)
	}
	for _, s := range w.setupLines() {
		line("Setup", s)
	}
	line("Session", w.Session)
	line("Agent", w.Agent)
	if w.Fork {
		s := w.Window.Agent
		text := "a copy of the conversation in " + s.Label()
		if s.Status == session.Working {
			text += ", which is still working, so its last step can be missing"
		}
		line("Fork", text)
		if !w.Told {
			line("Note", "the copy still thinks it works in "+w.Main.Root+"; tell it to use "+w.Root+", or give it a --task")
		}
	}
	if w.Window != nil {
		line("Window", fmt.Sprintf("copied from %s, with %s", w.Window.name(), plural(strconv.Itoa(len(w.Panes)), "pane")))
		for i, p := range w.Panes {
			w.describePane(line, i, p, all)
		}
	}
	if all {
		if w.Port > 0 {
			line("Ports", fmt.Sprintf("%d to %d", w.Port, w.Port+config.PortsEach-1))
		}
		if shell, distro := w.ownShell(); distro != "" {
			line("Shell", shell+" -d "+distro)
		} else if shell != "" {
			line("Shell", shell)
		}
		if len(w.Argv) > 0 {
			line("Command", showCommand(w.Argv))
		}
	}
	files, stay := fmt.Sprintf("%d files with uncommitted changes", w.Dirty), "stay"
	if w.Dirty == 1 {
		files, stay = "1 file with uncommitted changes", "stays"
	}
	if w.Move {
		line("Move", files)
	} else if w.Dirty > 0 {
		line("Note", files+" "+stay+" in the main checkout; --with-changes moves them")
	}
}

// describePane tells what a copied pane does. Without all, only what is
// started, and what is not.
func (w *NewWork) describePane(line func(string, string), i int, p panePlan, all bool) {
	command := p.Job.Command()
	in := ""
	if rel, err := filepath.Rel(w.Main.Root, p.From); all && (err != nil || !filepath.IsLocal(rel)) {
		in = ", in " + p.From
	} else if all && rel != "." {
		in = ", in " + rel
	}
	switch {
	case i == w.AgentAt:
		if all {
			line("  "+strconv.Itoa(i+1), cmp.Or(w.Agent, "shell")+in)
		}
		return
	case command != "":
		line("  "+strconv.Itoa(i+1), command+in)
	case p.Note != "":
		line("  "+strconv.Itoa(i+1), "shell"+in+"; no rule starts "+p.Note)
	case all:
		line("  "+strconv.Itoa(i+1), "shell"+in)
	}
	if !all || command == "" {
		return
	}
	line("", "  rule: "+p.rule)
	for _, b := range p.Job.Before {
		line("", "  first: "+b)
	}
	if p.Job.Venv != "" {
		line("", "  Python environment: "+p.Job.Venv)
	}
	var names []string
	for k := range p.Job.Env {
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

// Make does it all, or leaves nothing behind.
func (w *NewWork) Make(ctx context.Context) (pane *psmux.Pane, err error) {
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
	if err := w.AddWorktree(ctx); err != nil {
		return nil, err
	}
	if w.Move {
		if err := w.MoveChanges(ctx); err != nil {
			return nil, err
		}
	}
	if err := w.copyFiles(ctx); err != nil {
		return nil, fmt.Errorf("copying files: %w", err)
	}
	if pane, err = w.startSession(ctx); err != nil {
		return nil, err
	}
	if w.Stash != "" {
		_ = w.DropStash(ctx, w.Stash) // a spare copy does no harm
	}
	return pane, nil
}

// copyFiles brings the files that git does not track. Between two folders of
// one distro that is done there.
func (w *NewWork) copyFiles(ctx context.Context) error {
	if w.Main.Distro != "" {
		return copyInDistro(ctx, w.Main.Distro, w.linux(w.Main.Root), w.linux(w.Root), w.Copies)
	}
	return CopyFiles(w.Main.Root, w.Root, w.Copies)
}

// AddWorktree makes the worktree, with the git of the side that the work is
// done on. That git owns it from then on: a worktree has full paths in its
// files, as its git names folders, and no other git can follow them.
//
// For a repo on a drive of Windows and an agent in a distro, the distro's git
// makes it, with paths such as /mnt/g/repo. git.SideOf knows such a worktree
// again by those paths, and by the note of the distro that is left with it.
// When both gits are new enough for relative paths, those are used: then
// either git can work in it, and it counts as one of Windows.
func (w *NewWork) AddWorktree(ctx context.Context) error {
	made := w.Start != "" || w.remote != ""
	side := git.Side{Distro: w.distro}
	root := side.Path(w.Root)
	if root == "" {
		return fmt.Errorf("%s of WSL cannot reach %s", w.distro, w.Root)
	}
	across := w.distro != "" && w.Main.Distro == "" // the repo is on a drive, and the distro works in it
	args := []string{"worktree", "add", "--quiet"}
	if across && git.RelativePaths(ctx, w.Main.Root, side, w.Main.Side()) {
		args, across = append(args, "--relative-paths"), false
	}
	switch {
	case w.remote != "":
		args = append(args, "--track", "-b", w.Branch, "--", root, w.remote)
	case w.Start != "":
		args = append(args, "--no-track", "-b", w.Branch, "--", root, w.Start)
	default:
		args = append(args, "--", root, w.Branch)
	}
	was := w.commit(ctx, "refs/heads/"+w.Branch)
	// A worktree that is there although ours was not made is somebody else's:
	// another taskmux new can have taken the folder a moment ago.
	added := false
	// The branch's settings as they were. A branch that was there before
	// keeps them when this fails, so they are put back.
	old := map[string]string{}
	set := func(key, value string) error {
		if _, known := old[key]; !known {
			out, _ := git.Run(ctx, w.Main.Root, "config", "--get", key)
			old[key] = strings.TrimSpace(out)
		}
		return git.Change(ctx, w.Main.Root, "config", key, value)
	}
	w.undo = append(w.undo, func() error {
		if c := git.Open(w.Root); added && c != nil && c.Linked {
			if err := DeleteWorktree(ctx, w.Main, w.Root, 2*time.Second); err != nil {
				return err
			}
		}
		_ = os.Remove(filepath.Dir(w.Root)) // only when it is empty
		for key, value := range old {
			if value == "" {
				_ = git.Change(ctx, w.Main.Root, "config", "--unset", key)
			} else {
				_ = git.Change(ctx, w.Main.Root, "config", key, value)
			}
		}
		for _, c := range git.LinkedCheckouts(w.Main.Common) {
			if c.Branch == w.Branch {
				return nil // the same goes for a branch that is open
			}
		}
		if made && was == "" && w.commit(ctx, "refs/heads/"+w.Branch) != "" {
			return git.Change(ctx, w.Main.Root, "branch", "-D", "--", w.Branch)
		}
		return nil
	})
	if err := side.Change(ctx, w.Main.Root, args...); err != nil {
		return err
	}
	added = true
	if across {
		c := git.Open(w.Root)
		if c == nil || !c.Linked {
			return fmt.Errorf("cannot read the worktree that the git of %s made in %s", w.distro, w.Root)
		}
		if err := git.NoteDistro(c, w.distro); err != nil {
			return err
		}
	}
	if w.Base != "" {
		if err := set(git.BaseConfig(w.Branch), w.Base); err != nil {
			return err
		}
	}
	if err := set(portConfig(w.Branch), strconv.Itoa(w.Port)); err != nil {
		return err
	}
	if w.Session == "" {
		return nil
	}
	return set(SessionConfig(w.Branch), SessionRef{w.server, w.Session}.String())
}

// DeleteWorktree removes a worktree's folder and git's note of it. It does not
// check for work that would be lost. patience is how long programs get to let
// go of the folder.
//
// `git worktree remove` is not used while the folder is there: on Windows it
// follows links to other folders and empties those, and when a program still
// uses the folder it deletes the files before it fails. Renaming either works
// for the whole folder or changes nothing.
//
// The git that made the worktree removes it. In a distro that git does all of
// it: Linux removes a link and not what it leads to, and a program that is in
// the folder does not stop it, nor a rename. So nothing here can tell that
// the folder is in use there; the callers have looked at what is open.
func DeleteWorktree(ctx context.Context, main *git.Checkout, root string, patience time.Duration) error {
	side := git.SideOf(root)
	if _, _, ok := wsl.FromShare(root); ok {
		return side.Change(ctx, main.Root, "worktree", "remove", "--force", "--", side.Path(root))
	}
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
	// A worktree on a drive that a distro's git made: Windows removes the
	// folder, and that git its note of it, which only it can read.
	if err := side.Change(ctx, main.Root, "worktree", "remove", "--force", "--", side.Path(root)); err != nil {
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

// MoveChanges takes the uncommitted changes from the main checkout to the
// worktree. They are in git's stash until they have arrived.
func (w *NewWork) MoveChanges(ctx context.Context) error {
	before := w.commit(ctx, "refs/stash")
	if err := git.Change(ctx, w.Main.Root, "stash", "push", "--quiet", "--include-untracked", "-m", "taskmux: moving to "+w.Branch); err != nil {
		return err
	}
	stash := w.commit(ctx, "refs/stash")
	if stash == "" || stash == before {
		return nil // they were gone by now
	}
	w.Stash = stash
	w.undo = append(w.undo, func() error {
		if err := git.Change(ctx, w.Main.Root, "stash", "apply", "--quiet", "--index", stash); err != nil {
			return fmt.Errorf("your changes are safe, but in git's stash; to get them back, run: git stash apply --index %s (%v)", stash[:12], err)
		}
		return w.DropStash(ctx, stash)
	})
	if err := git.Change(ctx, w.Root, "stash", "apply", "--quiet", "--index", stash); err != nil {
		return fmt.Errorf("moving the changes: %w", err)
	}
	return nil
}

// DropStash drops one stash, wherever it is in the list by now.
func (w *NewWork) DropStash(ctx context.Context, commit string) error {
	out, err := git.Run(ctx, w.Main.Root, "stash", "list", "--format=%H")
	if err != nil {
		return err
	}
	for i, h := range strings.Fields(out) {
		if h != commit {
			continue
		}
		name := fmt.Sprintf("stash@{%d}", i)
		// git drops by place only, and an agent can have added a stash since
		// the list was read. Then ours has moved, and stays: a spare copy
		// does no harm, and dropping somebody else's would.
		if w.commit(ctx, name) != commit {
			return nil
		}
		return git.Change(ctx, w.Main.Root, "stash", "drop", "--quiet", name)
	}
	return nil
}

// CopyFiles copies regular files, and never through a link to another place.
func CopyFiles(from, to string, files []string) error {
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
	From string // the folder of the pane it is a copy of
	Job  PaneJob
	Note string // what ran there but is not started
	rule string // why its program is
}

// PlanPanes decides what each pane does. Without a window to copy, that is the
// agent in one window and a shell in a second.
func (w *NewWork) PlanPanes(rules []config.ProgramRule) {
	v := w.values("")
	shell, distro := w.ownShell()
	setup := PaneJob{Setup: w.values(distro).expandAll(w.Project.Setup), SetupIn: w.Root, Shell: shell, Distro: distro}
	if len(setup.Setup) > 0 {
		setup.Signal = fmt.Sprintf("%d-%x", os.Getpid(), time.Now().UnixNano())
	}
	if w.Window == nil {
		if setup.Rename = len(setup.Setup) > 0; len(w.Argv) > 0 {
			w.Panes = []panePlan{{Job: PaneJob{Run: w.Argv, Shell: shell, Distro: distro, Inside: w.distro}}}
			w.Extra = &setup
		} else {
			w.Panes = []panePlan{{Job: setup}}
		}
		w.finishPlan()
		return
	}
	placed := len(setup.Setup) == 0
	for i, p := range w.Window.Panes {
		plan := panePlan{From: cmp.Or(StartedIn(w.Window.In[p]), p.Path)}
		shell := cmp.Or(ShellIn(w.Window.In[p]), w.shell)
		program := Foreground(w.Window.In[p])
		switch {
		case p == w.Window.Agent.Pane || p.ID == w.Window.Agent.Pane.ID:
			w.AgentAt = i
			plan.From = cmp.Or(w.Window.Agent.Cwd, p.Path)
			if plan.Job.Run = w.Argv; len(w.Argv) > 0 {
				plan.Job.Inside = w.distro
			}
		case program != nil:
			rule, seen := FindRule(rules, *program)
			if rule == nil {
				plan.Note = program.Short()
				break
			}
			plan.rule = showCommand([]string{rule.Program})
			if rule.Args != "" {
				plan.rule += " " + rule.Args
			}
			plan.Job = ApplyRule(*rule, *program, seen, v, shell)
			plan.Job.Wait = setup.Signal
		}
		in := DistroIn(w.Window.In[p])
		plan.Job.Shell, plan.Job.Distro = shell, in
		// Setup runs where you can see it: in a shell that is there anyway.
		if !placed && plan.Job.Command() == "" {
			plan.Job, placed = setup, true
			plan.Job.Shell, plan.Job.Distro = shell, in
			if platform.ProgramName(shell) == "wsl" {
				plan.Job.Setup = w.values(in).expandAll(w.Project.Setup)
			}
		}
		if shell != w.shell {
			plan.Job.Lines = w.shell
		}
		w.Panes = append(w.Panes, plan)
	}
	if !placed {
		setup.Rename = true
		w.Extra = &setup
	}
	w.finishPlan()
}

// finishPlan gives every pane the variables that they all have.
func (w *NewWork) finishPlan() {
	jobs := []*PaneJob{}
	for i := range w.Panes {
		jobs = append(jobs, &w.Panes[i].Job)
	}
	if w.Extra != nil {
		jobs = append(jobs, w.Extra)
	}
	for _, j := range jobs {
		// A pane that the helper of a distro runs gets the folders as the
		// distro calls them. For a shell of a distro in another pane, WSL
		// renames them on the way, see PaneJob.Environment.
		v := w.values(j.Inside)
		env := map[string]string{"TASKMUX_MAIN": v.Main, "TASKMUX_ROOT": v.Root, "TASKMUX_BRANCH": w.Branch, "TASKMUX_PORT": strconv.Itoa(w.Port)}
		for k, s := range j.Env {
			env[k] = s
		}
		j.Env = env
	}
}

// ownShell is the shell for the panes that are not copies of others. For a
// repo in a distro that is the distro, where its programs are.
func (w *NewWork) ownShell() (shell, distro string) {
	if w.Window == nil && w.Main.Distro != "" {
		return wsl.Exe(), w.Main.Distro
	}
	return w.shell, ""
}

// setupLines are the commands of setup as they would run without a window to
// copy.
func (w *NewWork) setupLines() []string {
	_, distro := w.ownShell()
	return w.values(distro).expandAll(w.Project.Setup)
}

// paneArgs is the command that psmux starts in a pane.
func (w *NewWork) paneArgs(exe string, j PaneJob, dir string) ([]string, error) {
	if j.Inside == "" {
		return j.Args(exe)
	}
	helper, err := w.helper()
	if err != nil {
		return nil, err
	}
	linux := wsl.ToLinux(j.Inside, w.mount, dir)
	if linux == "" {
		return nil, fmt.Errorf("%s of WSL cannot reach %s", j.Inside, dir)
	}
	return j.ArgsInside(helper, linux)
}

// windowName is for a window without an agent in it.
func (j PaneJob) windowName() string {
	if j.Rename {
		return "setup"
	}
	return "shell"
}

// startSession opens the psmux session.
func (w *NewWork) startSession(ctx context.Context) (*psmux.Pane, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// A session of that name that is not ours is left alone: another taskmux
	// new can have taken the name a moment ago.
	started := false
	w.undo = append(w.undo, func() error {
		panes, _ := psmux.ListPanes(ctx, w.server)
		if !started || !slices.ContainsFunc(panes, func(p *psmux.Pane) bool { return p.Session == w.Session }) {
			return nil
		}
		_, err := psmux.Run(ctx, w.server, "kill-session", "-t", w.Session)
		return err
	})
	var first *psmux.Pane
	for i, plan := range w.Panes {
		dir := w.Root
		if plan.From != "" {
			dir = FolderIn(plan.From, w.Main.Root, w.Root)
		}
		job, err := w.paneArgs(exe, plan.Job, dir)
		if err != nil {
			return nil, err
		}
		if first == nil {
			name := plan.Job.windowName()
			if len(w.Argv) > 0 {
				name = w.Agent
			}
			args := []string{"new-session", "-d", "-s", w.Session, "-c", dir, "-n", name}
			if w.Window != nil {
				args = append(args, "-x", strconv.Itoa(w.Window.width), "-y", strconv.Itoa(w.Window.height))
			}
			// psmux keeps a spare server ready, started in the folder of the
			// first session. That would hold the worktree's folder after its
			// session ended.
			if _, err := psmux.RunWith(ctx, []string{NoWarm + "=1"}, w.server, append(append(args, "--"), job...)...); err != nil {
				return nil, err
			}
			started = true
			if first, err = w.firstPane(ctx); err != nil {
				return nil, err
			}
			continue
		}
		last := fmt.Sprintf("%s.%d", first.WindowTarget(), first.Index+i-1)
		if _, err := psmux.Run(ctx, w.server, append([]string{"split-window", "-d", "-t", last, "-c", dir, "--"}, job...)...); err != nil {
			return nil, err
		}
		// This makes room for the next one.
		if _, err := psmux.Run(ctx, w.server, "select-layout", "-t", first.WindowTarget(), "tiled"); err != nil {
			return nil, err
		}
	}
	if w.Extra != nil {
		job, err := w.Extra.Args(exe)
		if err != nil {
			return nil, err
		}
		args := append([]string{"new-window", "-d", "-t", w.Session + ":", "-n", w.Extra.windowName(), "-c", w.Root, "--"}, job...)
		if _, err := psmux.Run(ctx, w.server, args...); err != nil {
			return nil, err
		}
	}
	if len(w.Panes) == 1 {
		return first, nil
	}
	if _, err := psmux.Run(ctx, w.server, "select-layout", "-t", first.WindowTarget(), w.Window.layout); err != nil {
		return nil, err
	}
	panes, err := psmux.ListPanes(ctx, w.server)
	if err != nil {
		return nil, err
	}
	var agent *psmux.Pane
	n := 0
	for _, p := range panes {
		if p.Session == w.Session && p.Window == first.Window {
			n++
			if p.Index == first.Index+w.AgentAt {
				agent = p
			}
		}
	}
	if agent == nil || n != len(w.Panes) {
		return nil, fmt.Errorf("psmux made %d of the %d panes", n, len(w.Panes))
	}
	return agent, psmux.FocusPane(ctx, agent)
}

// firstPane waits until psmux lists the new session.
func (w *NewWork) firstPane(ctx context.Context) (*psmux.Pane, error) {
	for range 30 {
		panes, err := psmux.ListPanes(ctx, w.server)
		if err != nil {
			return nil, err
		}
		for _, p := range panes {
			if p.Session == w.Session {
				return p, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("psmux did not start the new session")
}

// openNew shows the new session: in the psmux window you used, or else in
// this terminal.
func openNew(ctx context.Context, p *psmux.Pane) error {
	var clients []psmux.Client
	for _, s := range psmux.Servers() {
		c, _ := psmux.ListClients(ctx, s)
		clients = append(clients, c...)
	}
	server, session, in := psmux.OwnClient()
	if c, ok := psmux.ChooseClient(clients, p.Server, psmux.ThisWindow(clients), server, session, false); ok {
		if err := psmux.SwitchClient(ctx, c, p); err != nil {
			return err
		}
		if Switched(ctx, c, p, 10) {
			return nil
		}
	}
	if !in && term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		return psmux.AttachCommand(p).Run()
	}
	open := psmux.Args(p.Server, []string{"attach", "-t", p.Session})
	if in && server == p.Server {
		open = []string{"switch-client", "-t", p.Session}
	}
	fmt.Println("Open it with: psmux", strings.Join(open, " "))
	return nil
}

// Switched tells whether a window really shows the session, because psmux
// gives no error when it does not switch.
func Switched(ctx context.Context, c psmux.Client, p *psmux.Pane, tries int) bool {
	for i := range tries {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		clients, _ := psmux.ListClients(ctx, c.Server)
		for _, now := range clients {
			if now.Name == c.Name && now.Session == p.Session {
				return true
			}
		}
	}
	return false
}

// Reminder is what you should know when the new work has started.
func (w *NewWork) Reminder() string {
	var parts []string
	if w.Fork && !w.Told {
		parts = append(parts, "tell the copy to use its new folder")
	}
	if w.Dirty > 0 && !w.Move {
		parts = append(parts, "uncommitted changes stay in the main checkout")
	}
	return strings.Join(parts, "; ")
}
