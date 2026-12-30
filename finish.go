package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

func runFinish(args []string) error {
	fs := newFlags()
	pr := fs.Bool("pr", false, "")
	target, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	w, err := pickWork(ctx, target)
	if err != nil {
		return err
	}
	if w.tree.detached() {
		return fmt.Errorf("no branch is checked out in %s", w.tree.Root)
	}
	if len(w.files) > 0 {
		return fmt.Errorf("there are uncommitted changes in %s:\n%s\ncommit them first", w.tree.Root, listed(statusLines(w.files), 10))
	}
	if op := inProgress(w.tree); op != "" {
		return fmt.Errorf("a %s is not finished in %s", op, w.tree.Root)
	}
	base := w.tree.baseName(ctx)
	if base == "" || base == w.tree.Branch {
		return fmt.Errorf("cannot tell which branch %s should go into", w.tree.Branch)
	}
	if *pr {
		return w.pullRequest(ctx, base)
	}
	if err := w.blocked(false); err != nil {
		return err
	}
	if err := w.merge(ctx, base); err != nil {
		return err
	}
	commits, err := w.onlyHere(ctx) // when they were squashed on the way
	if err != nil {
		return err
	}
	if err := w.finishUp(ctx); err != nil {
		return err
	}
	w.sayHowToUndo(commits)
	return nil
}

// pickWork finds the worktree that is meant, and looks at it.
func pickWork(ctx context.Context, target string) (*oldWork, error) {
	tree, err := pickCheckout(ctx, target)
	if err != nil {
		return nil, err
	}
	return inspect(ctx, collect(ctx), tree)
}

// finishUp removes the worktree and says so.
func (w *oldWork) finishUp(ctx context.Context) error {
	what := w.tree.Root
	if !w.tree.detached() {
		what += " and the branch " + w.tree.Branch
	}
	later, err := w.remove(ctx)
	switch {
	case err != nil:
		return err
	case later:
		fmt.Println("Removing", what+". This session ends now.")
	default:
		fmt.Println("Removed", what+".")
	}
	return nil
}

// merge brings the branch into base, in the checkout where that is open.
func (w *oldWork) merge(ctx context.Context, base string) error {
	branch := w.tree.Branch
	if in, _ := landed(ctx, w.main.Root, w.head, base); in != "" {
		fmt.Printf("Everything in %s is already in %s.\n", branch, in)
		return nil
	}
	if _, err := git(ctx, w.main.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		return fmt.Errorf("there is no local branch %s to merge into", base)
	}
	var into *checkout
	for _, c := range append([]*checkout{w.main}, linkedCheckouts(w.main.common)...) {
		if c.Branch == base {
			into = c
			break
		}
	}
	if into == nil {
		return fmt.Errorf("%s goes into %s, but the main checkout has %s open; in %s, run: git switch %s", branch, base, w.main.Branch, w.main.Root, base)
	}
	if op := inProgress(into); op != "" {
		return fmt.Errorf("a %s is not finished in %s", op, into.Root)
	}
	out, err := git(ctx, into.Root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=no")
	if err != nil {
		return err
	}
	if out != "" {
		return fmt.Errorf("there are uncommitted changes in %s:\n%s\ncommit or stash them first", into.Root, listed(statusLines(strings.Split(strings.TrimRight(out, "\x00"), "\x00")), 10))
	}
	n, err := git(ctx, into.Root, "rev-list", "--count", "refs/heads/"+base+".."+w.head)
	if err != nil {
		return err
	}
	// The other options undo what branch.<name>.mergeoptions can ask for.
	// Only the full name cannot be taken for a tag, so the message is ours.
	message := "Merge branch '" + branch + "'"
	if base != "main" && base != "master" {
		message += " into " + base
	}
	merr := gitChange(ctx, into.Root, "merge", "--no-ff", "--commit", "--no-squash", "-m", message, "refs/heads/"+branch)
	if merr != nil {
		return w.undoMerge(ctx, into, base, merr)
	}
	if _, err := git(ctx, into.Root, "merge-base", "--is-ancestor", w.head, "refs/heads/"+base); err != nil {
		return fmt.Errorf("git merged, but %s is not in %s; nothing was removed", branch, base)
	}
	fmt.Printf("Merged %s into %s (%s).\n", branch, base, plural(strings.TrimSpace(n), "commit"))
	return nil
}

// undoMerge puts everything back after a merge that did not work out.
func (w *oldWork) undoMerge(ctx context.Context, into *checkout, base string, merr error) error {
	if inProgress(into) != "merge" {
		return fmt.Errorf("%w\nnothing was changed", merr)
	}
	conflicts, _ := git(ctx, into.Root, "diff", "--name-only", "--diff-filter=U", "-z")
	if err := gitChange(ctx, into.Root, "merge", "--abort"); err != nil {
		return fmt.Errorf("%w\nand the merge in %s could not be undone: %v", merr, into.Root, err)
	}
	if conflicts == "" {
		return fmt.Errorf("%w\nthe merge was undone", merr)
	}
	files := strings.Split(strings.TrimRight(conflicts, "\x00"), "\x00")
	return fmt.Errorf("%s and %s change the same lines in:\n%s\nnothing was changed. To solve it, in %s run: git merge %s\nand when that is committed, finish again",
		w.tree.Branch, base, listed(files, 10), w.tree.Root, base)
}

// inProgress is the git operation that waits to be continued, or "".
func inProgress(c *checkout) string {
	for _, op := range []struct{ file, name string }{
		{"MERGE_HEAD", "merge"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"},
	} {
		if _, err := os.Stat(filepath.Join(c.gitDir, op.file)); err == nil {
			return op.name
		}
	}
	return ""
}

// branchRef is a branch here or on origin.
type branchRef struct{ ref, name string }

// branchRefs finds a branch here and on origin.
func branchRefs(ctx context.Context, dir, branch string) []branchRef {
	var found []branchRef
	for _, b := range []branchRef{{"refs/heads/" + branch, branch}, {"refs/remotes/origin/" + branch, "origin/" + branch}} {
		if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", b.ref); err == nil {
			found = append(found, b)
		}
	}
	return found
}

// landed looks for the branch that already has all the work of a commit: base,
// or its version on origin. copied is true when other commits brought it
// there, after a squash or a rebase.
func landed(ctx context.Context, dir, head, base string) (in string, copied bool) {
	places := branchRefs(ctx, dir, base)
	for _, p := range places {
		if _, err := git(ctx, dir, "merge-base", "--is-ancestor", head, p.ref); err == nil {
			return p.name, false
		}
	}
	for _, p := range places {
		out, err := git(ctx, dir, "merge-base", head, p.ref)
		if err != nil {
			continue
		}
		start := strings.TrimSpace(out)
		// git cherry says nothing about merge commits, so those do not count.
		if merges, err := git(ctx, dir, "rev-list", "--merges", "--count", start+".."+head); err == nil && strings.TrimSpace(merges) == "0" && inCherry(ctx, dir, p.ref, head) {
			return p.name, true
		}
		if squash := squashed(ctx, dir, start, head); squash != "" && inCherry(ctx, dir, p.ref, squash) {
			return p.name, true
		}
	}
	return "", false
}

// inCherry tells whether every commit that ref does not have was applied to it
// as another commit with the same changes.
func inCherry(ctx context.Context, dir, ref, head string) bool {
	out, err := git(ctx, dir, "cherry", ref, head)
	if err != nil || strings.TrimSpace(out) == "" {
		return false
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.HasPrefix(line, "-") {
			return false
		}
	}
	return true
}

// squashed makes one commit of everything between two, to compare with. No
// branch has it, so git deletes it after a while.
func squashed(ctx context.Context, dir, start, head string) string {
	if _, err := git(ctx, dir, "diff", "--quiet", "--no-ext-diff", start, head); err == nil {
		return "" // no changes in the end, which would look like any other empty commit
	}
	cmd := gitCommand(ctx, dir, "-c", "commit.gpgsign=false", "commit-tree", head+"^{tree}", "-p", start, "-m", "taskmux")
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=taskmux", "GIT_AUTHOR_EMAIL=taskmux", "GIT_COMMITTER_NAME=taskmux", "GIT_COMMITTER_EMAIL=taskmux")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// onlyHere lists the commits that no other branch, tag or remote has.
func (w *oldWork) onlyHere(ctx context.Context) ([]string, error) {
	args := []string{"log", "--format=%h %s", w.head, "--not"}
	if !w.tree.detached() {
		args = append(args, "--exclude="+w.tree.Branch)
	}
	out, err := git(ctx, w.main.Root, append(args, "--branches", "--tags", "--remotes")...)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSpace(out), "\n"), nil
}

func runDrop(args []string) error {
	fs := newFlags()
	yes := fs.Bool("yes", false, "")
	target, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	w, err := pickWork(ctx, target)
	if err != nil {
		return err
	}
	if err := w.blocked(true); err != nil {
		return err
	}
	commits, err := w.onlyHere(ctx)
	if err != nil {
		return err
	}
	fmt.Println("This removes", w.tree.Root)
	w.describeLoss(commits)
	if !*yes && !confirm("Go ahead?") {
		return errors.New("nothing was changed")
	}
	if err := w.finishUp(ctx); err != nil {
		return err
	}
	w.sayHowToUndo(commits)
	return nil
}

func (w *oldWork) describeLoss(commits []string) {
	if len(w.files) > 0 {
		fmt.Printf("  %s, lost for good:\n%s\n", plural(fmt.Sprint(len(w.files)), "file")+" with uncommitted changes", listed(statusLines(w.files), 10))
	}
	if len(commits) > 0 {
		fmt.Printf("  %s that no other branch has:\n%s\n", plural(fmt.Sprint(len(commits)), "commit"), listed(commits, 10))
	}
	if len(w.files)+len(commits) == 0 {
		fmt.Println("  No work is lost: everything is committed and on another branch.")
	}
	fmt.Println("  Files that git ignores are deleted too.")
	for _, r := range w.ends {
		fmt.Println("  The psmux session", r.Name, "ends")
	}
	for _, s := range w.agents {
		fmt.Printf("  %s (%s) ends: %s\n", clean(s.Label()), s.Agent, s.StatusText())
	}
}

// sayHowToUndo names the commit, which git keeps for some weeks.
func (w *oldWork) sayHowToUndo(commits []string) {
	if len(commits) == 0 {
		return
	}
	name := w.tree.Branch
	if w.tree.detached() {
		name = "rescued"
	}
	fmt.Printf("To get the commits back: git branch %s %s\n", name, w.head[:12])
}

func runClean(args []string) error {
	fs := newFlags()
	yes := fs.Bool("yes", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("clean takes no branch; use taskmux drop for one")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	here := findCheckout(cwd)
	if here == nil {
		return errors.New("this folder is not in a git repo")
	}
	trees := linkedCheckouts(here.common)
	if len(trees) == 0 {
		fmt.Println("This repo has no worktrees.")
		return nil
	}
	ctx := context.Background()
	if _, err := git(ctx, here.Root, "remote", "get-url", "origin"); err == nil {
		if err := gitShown(ctx, here.Root, "fetch", "--quiet", "--prune", "origin"); err != nil {
			fmt.Println("Could not ask origin, so this goes by what is known here.")
		}
	}
	snap := collect(ctx)
	var last *oldWork // ends our own session, so it has to wait
	var lastCommits []string
	failed := 0
	remove := func(w *oldWork, commits []string) {
		if err := w.finishUp(ctx); err != nil {
			fmt.Println("  Not removed:", err)
			failed++
			return
		}
		w.sayHowToUndo(commits)
	}
	for _, tree := range trees {
		w, reason, commits, err := cleanable(ctx, snap, tree)
		if err != nil {
			fmt.Printf("%s: kept, %s\n", tree.Branch, err)
			continue
		}
		fmt.Printf("%s: %s\n", tree.Branch, reason)
		if len(commits) > 0 {
			fmt.Printf("  %s that no other branch has:\n%s\n", plural(fmt.Sprint(len(commits)), "commit"), listed(commits, 10))
			if *yes {
				fmt.Println("  Kept, because --yes never loses commits.")
				continue
			}
		}
		if !*yes && !confirm("  Remove "+tree.Root+"?") {
			continue
		}
		if w.inside {
			last, lastCommits = w, commits
			continue
		}
		remove(w, commits)
	}
	if last != nil {
		remove(last, lastCommits)
	}
	if failed > 0 {
		return errors.New("some worktrees could not be removed")
	}
	return nil
}

// cleanable decides whether a worktree can be offered for removal, and why.
// commits are the ones that would be lost.
func cleanable(ctx context.Context, snap Snapshot, tree *checkout) (w *oldWork, reason string, commits []string, err error) {
	if w, err = inspect(ctx, snap, tree); err != nil {
		return nil, "", nil, err
	}
	if tree.detached() {
		return nil, "", nil, errors.New("no branch is checked out")
	}
	if len(w.files) > 0 {
		return nil, "", nil, fmt.Errorf("%s with uncommitted changes", plural(fmt.Sprint(len(w.files)), "file"))
	}
	if op := inProgress(tree); op != "" {
		return nil, "", nil, fmt.Errorf("a %s is not finished", op)
	}
	base := tree.baseName(ctx)
	if base == "" || base == tree.Branch {
		return nil, "", nil, errors.New("there is no branch to compare it with")
	}
	in, copied := landed(ctx, w.main.Root, w.head, base)
	switch {
	case in != "" && !copied && w.untouched(ctx, in):
		return nil, "", nil, errors.New("nothing was committed on it yet")
	case in != "" && !copied:
		reason = "merged into " + in
	case in != "":
		reason = "its changes are in " + in + ", in other commits"
	default:
		track, _ := git(ctx, w.main.Root, "for-each-ref", "--format=%(upstream:track)", "refs/heads/"+tree.Branch)
		if strings.TrimSpace(track) != "[gone]" {
			args := []string{"rev-list", "--count", w.head, "--not"}
			for _, b := range branchRefs(ctx, w.main.Root, base) {
				args = append(args, b.ref)
			}
			n, err := git(ctx, w.main.Root, args...)
			if err != nil {
				return nil, "", nil, err
			}
			return nil, "", nil, fmt.Errorf("%s not in %s", plural(strings.TrimSpace(n), "commit"), base)
		}
		reason = "its branch on origin was deleted, but its changes were not found in " + base
		if commits, err = w.onlyHere(ctx); err != nil {
			return nil, "", nil, err
		}
	}
	if err := w.blocked(false); err != nil {
		return nil, "", nil, err
	}
	return w, reason, commits, nil
}

// untouched tells a branch that nobody has committed on from a merged one:
// both have nothing that the base does not have.
func (w *oldWork) untouched(ctx context.Context, in string) bool {
	log, err := git(ctx, w.main.Root, "reflog", "show", "--format=%H", "refs/heads/"+w.tree.Branch, "--")
	if err != nil || len(strings.Fields(log)) > 1 {
		return false
	}
	// A commit that came in with a merge is not in the base's own line.
	n, err := git(ctx, w.main.Root, "rev-list", "--first-parent", in)
	return err != nil || strings.Contains(n, w.head)
}

// pullRequest pushes the branch and opens GitHub's page for a new one.
func (w *oldWork) pullRequest(ctx context.Context, base string) error {
	for _, s := range w.agents {
		if s.Status == Working || s.Status == NeedsYou {
			return fmt.Errorf("%s (%s) is not done: %s", s.Label(), s.Agent, s.StatusText())
		}
	}
	branch, dir := w.tree.Branch, w.tree.Root
	if in, _ := landed(ctx, w.main.Root, w.head, base); in != "" {
		return fmt.Errorf("everything in %s is already in %s", branch, in)
	}
	config := func(key string) string {
		out, _ := git(ctx, dir, "config", "--get", key)
		return strings.TrimSpace(out)
	}
	remote := "origin"
	for _, key := range []string{"branch." + branch + ".pushRemote", "remote.pushDefault"} {
		if r := config(key); r != "" {
			remote = r
			break
		}
	}
	address := func(remote string, args ...string) string {
		out, _ := git(ctx, dir, append(append([]string{"remote", "get-url"}, args...), remote)...)
		return strings.TrimSpace(out)
	}
	to := address(remote, "--push")
	if to == "" {
		return fmt.Errorf("this repo has no remote named %s to push to", remote)
	}
	if err := gitShown(ctx, dir, "push", "--set-upstream", remote, "refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return errors.New("git push did not work, so there is nothing to open")
	}
	page := pullRequestPage(address("origin"), to, base, branch)
	if page == "" {
		fmt.Printf("Pushed %s to %s. It is not on github.com, so open the pull request there yourself.\n", branch, remote)
		return nil
	}
	fmt.Printf("Pushed %s to %s. Opening %s\n", branch, remote, page)
	fmt.Println("The worktree stays. Once it is merged, taskmux clean can remove it.")
	return openPage(page)
}

// openPage shows a page in the browser.
func openPage(page string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(page)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("could not open the browser: %w", err)
	}
	return nil
}

var githubURL = regexp.MustCompile(`^(?:https?://(?:[^/@]+@)?github\.com/|ssh://git@(?:ssh\.)?github\.com(?::\d+)?/|git@github\.com:)([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

// pullRequestPage is GitHub's page for a new pull request, or "" when the repo
// is somewhere else. The branch can be in a fork.
func pullRequestPage(origin, pushed, base, branch string) string {
	to, from := githubURL.FindStringSubmatch(origin), githubURL.FindStringSubmatch(pushed)
	if from == nil {
		return ""
	}
	if to == nil {
		to = from
	}
	escape := func(s string) string {
		return strings.ReplaceAll(url.PathEscape(s), "%2F", "/")
	}
	head := escape(branch)
	if !strings.EqualFold(to[1], from[1]) {
		head = from[1] + ":" + head
	}
	return "https://github.com/" + to[1] + "/" + to[2] + "/compare/" + escape(base) + "..." + head + "?expand=1"
}

// gitShown runs a command in this window, so that git can ask for a password
// and show its progress.
func gitShown(ctx context.Context, dir string, args ...string) error {
	defer lineInput(os.Stdin)()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = gitEnv()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

var statusWords = map[byte]string{'?': "new", 'A': "new", 'D': "deleted", 'U': "conflict"}

// statusLines makes git's status codes readable.
func statusLines(files []string) []string {
	var out []string
	for _, f := range files {
		if len(f) < 4 {
			continue
		}
		word := "changed"
		for _, c := range []byte{f[0], f[1]} {
			if w := statusWords[c]; w != "" {
				word = w
				break
			}
		}
		out = append(out, fmt.Sprintf("%-8s %s", word, f[3:]))
	}
	return out
}

// listed indents lines, and leaves out the ones after the first most.
func listed(lines []string, most int) string {
	var b strings.Builder
	for i, l := range lines {
		if i == most {
			fmt.Fprintf(&b, "    and %d more\n", len(lines)-most)
			break
		}
		b.WriteString("    " + clean(l) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func plural(n, thing string) string {
	if n != "1" {
		thing += "s"
	}
	return n + " " + thing
}
