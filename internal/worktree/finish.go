package worktree

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/session"
)

func RunFinish(args []string) error {
	fs := platform.NewFlags()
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
	if w.Tree.Detached() {
		return fmt.Errorf("no branch is checked out in %s", w.Tree.Root)
	}
	if len(w.files) > 0 {
		return fmt.Errorf("there are uncommitted changes in %s:\n%s\ncommit them first", w.Tree.Root, listed(statusLines(w.files), 10))
	}
	if op := InProgress(w.Tree); op != "" {
		return fmt.Errorf("a %s is not finished in %s", op, w.Tree.Root)
	}
	base := w.Tree.BaseName(ctx)
	if base == "" || base == w.Tree.Branch {
		return fmt.Errorf("cannot tell which branch %s should go into", w.Tree.Branch)
	}
	if *pr {
		return w.pullRequest(ctx, base)
	}
	if err := w.Blocked(false); err != nil {
		return err
	}
	if err := w.Merge(ctx, base); err != nil {
		return err
	}
	commits, err := w.OnlyHere(ctx) // when they were squashed on the way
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
func pickWork(ctx context.Context, target string) (*OldWork, error) {
	tree, err := pickCheckout(ctx, target)
	if err != nil {
		return nil, err
	}
	return Inspect(ctx, discover.Collect(ctx), tree)
}

// finishUp removes the worktree and says so.
func (w *OldWork) finishUp(ctx context.Context) error {
	what := w.Tree.Root
	if !w.Tree.Detached() {
		what += " and the branch " + w.Tree.Branch
	}
	later, err := w.Remove(ctx)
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

// Merge brings the branch into base, in the checkout where that is open.
func (w *OldWork) Merge(ctx context.Context, base string) error {
	branch := w.Tree.Branch
	if in, _ := Landed(ctx, w.main.Root, w.head, base); in != "" {
		fmt.Printf("Everything in %s is already in %s.\n", branch, in)
		return nil
	}
	if _, err := git.Run(ctx, w.main.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		return fmt.Errorf("there is no local branch %s to merge into", base)
	}
	var into *git.Checkout
	for _, c := range append([]*git.Checkout{w.main}, git.LinkedCheckouts(w.main.Common)...) {
		if c.Branch == base {
			into = c
			break
		}
	}
	if into == nil {
		return fmt.Errorf("%s goes into %s, but the main checkout has %s open; in %s, run: git switch %s", branch, base, w.main.Branch, w.main.Root, base)
	}
	if op := InProgress(into); op != "" {
		return fmt.Errorf("a %s is not finished in %s", op, into.Root)
	}
	out, err := git.Run(ctx, into.Root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=no")
	if err != nil {
		return err
	}
	if out != "" {
		return fmt.Errorf("there are uncommitted changes in %s:\n%s\ncommit or stash them first", into.Root, listed(statusLines(strings.Split(strings.TrimRight(out, "\x00"), "\x00")), 10))
	}
	n, err := git.Run(ctx, into.Root, "rev-list", "--count", "refs/heads/"+base+".."+w.head)
	if err != nil {
		return err
	}
	// The other options undo what branch.<name>.mergeoptions can ask for.
	// Only the full name cannot be taken for a tag, so the message is ours.
	message := "Merge branch '" + branch + "'"
	if base != "main" && base != "master" {
		message += " into " + base
	}
	merr := git.Change(ctx, into.Root, "merge", "--no-ff", "--commit", "--no-squash", "-m", message, "refs/heads/"+branch)
	if merr != nil {
		return w.undoMerge(ctx, into, base, merr)
	}
	if _, err := git.Run(ctx, into.Root, "merge-base", "--is-ancestor", w.head, "refs/heads/"+base); err != nil {
		return fmt.Errorf("git merged, but %s is not in %s; nothing was removed", branch, base)
	}
	fmt.Printf("Merged %s into %s (%s).\n", branch, base, plural(strings.TrimSpace(n), "commit"))
	return nil
}

// undoMerge puts everything back after a merge that did not work out.
func (w *OldWork) undoMerge(ctx context.Context, into *git.Checkout, base string, merr error) error {
	if InProgress(into) != "merge" {
		return fmt.Errorf("%w\nnothing was changed", merr)
	}
	conflicts, _ := git.Run(ctx, into.Root, "diff", "--name-only", "--diff-filter=U", "-z")
	if err := git.Change(ctx, into.Root, "merge", "--abort"); err != nil {
		return fmt.Errorf("%w\nand the merge in %s could not be undone: %v", merr, into.Root, err)
	}
	if conflicts == "" {
		return fmt.Errorf("%w\nthe merge was undone", merr)
	}
	files := strings.Split(strings.TrimRight(conflicts, "\x00"), "\x00")
	return fmt.Errorf("%s and %s change the same lines in:\n%s\nnothing was changed. To solve it, in %s run: git merge %s\nand when that is committed, finish again",
		w.Tree.Branch, base, listed(files, 10), w.Tree.Root, base)
}

// InProgress is the git operation that waits to be continued, or "".
func InProgress(c *git.Checkout) string {
	for _, op := range []struct{ file, name string }{
		{"MERGE_HEAD", "merge"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"},
	} {
		if _, err := os.Stat(filepath.Join(c.GitDir, op.file)); err == nil {
			return op.name
		}
	}
	return ""
}

// Landed looks for the branch that already has all the work of a commit: base,
// or its version on origin. copied is true when other commits brought it
// there, after a squash or a rebase.
func Landed(ctx context.Context, dir, head, base string) (in string, copied bool) {
	places := git.BranchRefs(ctx, dir, base)
	for _, p := range places {
		if _, err := git.Run(ctx, dir, "merge-base", "--is-ancestor", head, p.Ref); err == nil {
			return p.Name, false
		}
	}
	for _, p := range places {
		out, err := git.Run(ctx, dir, "merge-base", head, p.Ref)
		if err != nil {
			continue
		}
		start := strings.TrimSpace(out)
		// git cherry says nothing about merge commits, so those do not count.
		copied := false
		if merges, err := git.Run(ctx, dir, "rev-list", "--merges", "--count", start+".."+head); err == nil && strings.TrimSpace(merges) == "0" && inCherry(ctx, dir, p.Ref, head) {
			copied = true
		} else if squash := squashed(ctx, dir, start, head); squash != "" && inCherry(ctx, dir, p.Ref, squash) {
			copied = true
		}
		if copied && !comesBack(ctx, dir, p.Ref, start, head) {
			return p.Name, true
		}
	}
	return "", false
}

// comesBack tells whether the changes between two commits would apply to ref
// once more, as they do when ref took them and reverted them later. git cherry
// does not see that: it only finds the commit that brought them. When ref
// went on to change the same lines, the changes do not apply and still count
// as being there.
func comesBack(ctx context.Context, dir, ref, start, head string) bool {
	diff, err := git.Run(ctx, dir, "diff", "--binary", "--no-ext-diff", "--no-textconv", "--no-renames", start, head)
	if err != nil || diff == "" {
		return false
	}
	tmp, err := os.MkdirTemp("", "taskmux-index-*")
	if err != nil {
		return false
	}
	defer os.RemoveAll(tmp)
	// An index of its own, so that nothing of the repo's changes.
	index := "GIT_INDEX_FILE=" + filepath.Join(tmp, "index")
	read := git.Command(ctx, dir, "read-tree", ref)
	git.SetEnv(read, index)
	if read.Run() != nil {
		return false
	}
	apply := git.Command(ctx, dir, "apply", "--cached", "--check", "-")
	git.SetEnv(apply, index)
	apply.Stdin = strings.NewReader(diff)
	return apply.Run() == nil
}

// inCherry tells whether every commit that ref does not have was applied to it
// as another commit with the same changes.
func inCherry(ctx context.Context, dir, ref, head string) bool {
	out, err := git.Run(ctx, dir, "cherry", ref, head)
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
	if _, err := git.Run(ctx, dir, "diff", "--quiet", "--no-ext-diff", start, head); err == nil {
		return "" // no changes in the end, which would look like any other empty commit
	}
	cmd := git.Command(ctx, dir, "-c", "commit.gpgsign=false", "commit-tree", head+"^{tree}", "-p", start, "-m", "taskmux")
	git.SetEnv(cmd, "GIT_AUTHOR_NAME=taskmux", "GIT_AUTHOR_EMAIL=taskmux", "GIT_COMMITTER_NAME=taskmux", "GIT_COMMITTER_EMAIL=taskmux")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// OnlyHere lists the commits that no other branch, tag or remote has.
func (w *OldWork) OnlyHere(ctx context.Context) ([]string, error) {
	args := []string{"log", "--format=%h %s", w.head, "--not"}
	if !w.Tree.Detached() {
		args = append(args, "--exclude="+w.Tree.Branch)
	}
	out, err := git.Run(ctx, w.main.Root, append(args, "--branches", "--tags", "--remotes")...)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSpace(out), "\n"), nil
}

func RunDrop(args []string) error {
	fs := platform.NewFlags()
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
	if err := w.Blocked(true); err != nil {
		return err
	}
	commits, err := w.OnlyHere(ctx)
	if err != nil {
		return err
	}
	fmt.Println("This removes", w.Tree.Root)
	w.describeLoss(commits)
	if !*yes && !connect.Confirm("Go ahead?") {
		return errors.New("nothing was changed")
	}
	if err := w.finishUp(ctx); err != nil {
		return err
	}
	w.sayHowToUndo(commits)
	return nil
}

func (w *OldWork) describeLoss(commits []string) {
	if len(w.files) > 0 {
		fmt.Printf("  %s, lost for good:\n%s\n", plural(fmt.Sprint(len(w.files)), "file")+" with uncommitted changes", listed(statusLines(w.files), 10))
	}
	if len(commits) > 0 {
		fmt.Printf("  %s that no other branch has:\n%s\n", plural(fmt.Sprint(len(commits)), "commit"), listed(commits, 10))
	}
	switch {
	case len(w.files)+len(commits) > 0:
	case len(w.editors) > 0:
		fmt.Println("  All saved work is committed and on another branch.")
	default:
		fmt.Println("  No work is lost: everything is committed and on another branch.")
	}
	fmt.Println("  Files that git ignores are deleted too.")
	for _, r := range w.Ends {
		fmt.Println("  The psmux session", platform.Clean(r.Name), "ends")
	}
	for _, e := range w.editors {
		fmt.Printf("  %s; text that is not saved is lost\n", e)
	}
	for _, s := range w.agents {
		fmt.Printf("  %s (%s) ends: %s\n", platform.Clean(s.Label()), s.Agent, s.StatusText())
	}
}

// sayHowToUndo names the commit, which git keeps for some weeks.
func (w *OldWork) sayHowToUndo(commits []string) {
	if len(commits) == 0 {
		return
	}
	name := w.Tree.Branch
	if w.Tree.Detached() {
		name = "rescued"
	}
	fmt.Printf("To get the commits back: git branch %s %s\n", name, w.head[:12])
}

func RunClean(args []string) error {
	fs := platform.NewFlags()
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
	here := git.Find(cwd)
	if here == nil {
		return errors.New("this folder is not in a git repo")
	}
	trees := git.LinkedCheckouts(here.Common)
	if len(trees) == 0 {
		fmt.Println("This repo has no worktrees.")
		return nil
	}
	ctx := context.Background()
	if _, err := git.Run(ctx, here.Root, "remote", "get-url", "origin"); err == nil {
		if err := gitShown(ctx, here.Root, "fetch", "--quiet", "--prune", "origin"); err != nil {
			fmt.Println("Could not ask origin, so this goes by what is known here.")
		}
	}
	snap, taken := discover.Collect(ctx), time.Now()
	var last *OldWork // ends our own session, so it has to wait
	var lastCommits []string
	failed := 0
	remove := func(w *OldWork, commits []string) {
		// You can have taken a while to answer, and an agent can have gone
		// to work meanwhile.
		if time.Since(taken) > 3*time.Second {
			snap, taken = discover.Collect(ctx), time.Now()
		}
		w, err := w.again(ctx, snap)
		if err == nil {
			err = w.finishUp(ctx)
		}
		if err != nil {
			fmt.Println("  Not removed:", err)
			failed++
			return
		}
		w.sayHowToUndo(commits)
	}
	for _, tree := range trees {
		w, reason, commits, err := Cleanable(ctx, snap, tree)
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
		if !*yes && !connect.Confirm("  Remove "+tree.Root+"?") {
			continue
		}
		if w.Inside {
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

// again looks at a worktree once more, with what is open now. It has to be as
// it was when you agreed, and nothing in it may be busy.
func (w *OldWork) again(ctx context.Context, snap discover.Snapshot) (*OldWork, error) {
	now, err := Inspect(ctx, snap, w.Tree)
	if err != nil {
		return nil, err
	}
	if now.head != w.head || listHash(now.files) != listHash(w.files) {
		return nil, fmt.Errorf("something changed in %s meanwhile, so it was kept", w.Tree.Root)
	}
	if err := now.Blocked(false); err != nil {
		return nil, err
	}
	return now, nil
}

// Cleanable decides whether a worktree can be offered for removal, and why.
// commits are the ones that would be lost.
func Cleanable(ctx context.Context, snap discover.Snapshot, tree *git.Checkout) (w *OldWork, reason string, commits []string, err error) {
	if w, err = Inspect(ctx, snap, tree); err != nil {
		return nil, "", nil, err
	}
	if tree.Detached() {
		return nil, "", nil, errors.New("no branch is checked out")
	}
	if len(w.files) > 0 {
		return nil, "", nil, fmt.Errorf("%s with uncommitted changes", plural(fmt.Sprint(len(w.files)), "file"))
	}
	if op := InProgress(tree); op != "" {
		return nil, "", nil, fmt.Errorf("a %s is not finished", op)
	}
	base := tree.BaseName(ctx)
	if base == "" || base == tree.Branch {
		return nil, "", nil, errors.New("there is no branch to compare it with")
	}
	in, copied := Landed(ctx, w.main.Root, w.head, base)
	switch {
	case in != "" && !copied && w.untouched(ctx, in):
		return nil, "", nil, errors.New("nothing was committed on it yet")
	case in != "" && !copied:
		reason = "merged into " + in
	case in != "":
		reason = "its changes are in " + in + ", in other commits"
	default:
		track, _ := git.Run(ctx, w.main.Root, "for-each-ref", "--format=%(upstream:track)", "refs/heads/"+tree.Branch)
		if strings.TrimSpace(track) != "[gone]" {
			args := []string{"rev-list", "--count", w.head, "--not"}
			for _, b := range git.BranchRefs(ctx, w.main.Root, base) {
				args = append(args, b.Ref)
			}
			n, err := git.Run(ctx, w.main.Root, args...)
			if err != nil {
				return nil, "", nil, err
			}
			return nil, "", nil, fmt.Errorf("%s not in %s", plural(strings.TrimSpace(n), "commit"), base)
		}
		reason = "its branch on origin was deleted, but its changes were not found in " + base
		if commits, err = w.OnlyHere(ctx); err != nil {
			return nil, "", nil, err
		}
	}
	if err := w.Blocked(false); err != nil {
		return nil, "", nil, err
	}
	return w, reason, commits, nil
}

// untouched tells a branch that nobody has committed on from a merged one:
// both have nothing that the base does not have.
func (w *OldWork) untouched(ctx context.Context, in string) bool {
	log, err := git.Run(ctx, w.main.Root, "reflog", "show", "--format=%H", "refs/heads/"+w.Tree.Branch, "--")
	if err != nil || len(strings.Fields(log)) > 1 {
		return false
	}
	// A commit that came in with a merge is not in the base's own line.
	n, err := git.Run(ctx, w.main.Root, "rev-list", "--first-parent", in)
	return err != nil || strings.Contains(n, w.head)
}

// pullRequest pushes the branch and opens the page for a new one, on GitHub or
// a GitLab.
func (w *OldWork) pullRequest(ctx context.Context, base string) error {
	for _, s := range w.agents {
		if s.Status == session.Working || s.Status == session.NeedsYou {
			return fmt.Errorf("%s (%s) is not done: %s", s.Label(), s.Agent, s.StatusText())
		}
	}
	branch, dir := w.Tree.Branch, w.Tree.Root
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	if in, _ := Landed(ctx, w.main.Root, w.head, base); in != "" {
		return fmt.Errorf("everything in %s is already in %s", branch, in)
	}
	config := func(key string) string {
		out, _ := git.Run(ctx, dir, "config", "--get", key)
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
		out, _ := git.Run(ctx, dir, append(append([]string{"remote", "get-url"}, args...), remote)...)
		return strings.TrimSpace(out)
	}
	to := address(remote, "--push")
	if to == "" {
		return fmt.Errorf("this repo has no remote named %s to push to", remote)
	}
	if err := gitShown(ctx, dir, "push", "--set-upstream", remote, "refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return errors.New("git push did not work, so there is nothing to open")
	}
	page := PullRequestPage(cfg, address("origin"), to, base, branch)
	if page == "" {
		fmt.Printf("Pushed %s to %s. It is not on github.com or a GitLab that the settings name, so open the pull request there yourself.\n", branch, remote)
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

// PullRequestPage is the page for a new pull request on GitHub, or for a new
// merge request on gitlab.com or a GitLab of the settings. It is "" when the
// repo is somewhere else. The branch can be in a fork.
func PullRequestPage(cfg *config.Config, origin, pushed, base, branch string) string {
	to, from := githubURL.FindStringSubmatch(origin), githubURL.FindStringSubmatch(pushed)
	if from == nil {
		return mergeRequestPage(cfg, pushed, base, branch)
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

var (
	scpAddress  = regexp.MustCompile(`^(?:[^@/:]+@)?([^@/:]{2,}):(.+)$`) // one letter is a drive
	gitLabPath  = regexp.MustCompile(`^[\w.-]+(?:/[\w.-]+)+$`)
	sourceParam = url.QueryEscape("merge_request[source_branch]")
	targetParam = url.QueryEscape("merge_request[target_branch]")
)

// mergeRequestPage is GitLab's page for a new merge request, in the project
// that was pushed to. For a fork, GitLab offers the project it came from as
// the target by itself. Nothing of a name or token in the address is used.
func mergeRequestPage(cfg *config.Config, pushed, base, branch string) string {
	var host, path, root string // root is known for an http address only
	if u, err := url.Parse(pushed); err == nil && u.Host != "" {
		switch u.Scheme {
		case "http", "https":
			root = u.Scheme + "://" + u.Host // with its port
		case "ssh", "git+ssh":
		default:
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else if m := scpAddress.FindStringSubmatch(pushed); m != nil && !strings.Contains(pushed, "://") {
		host, path = m[1], m[2]
	}
	g, ok := cfg.GitLabFor(host)
	if !ok {
		return ""
	}
	path = strings.Trim(strings.TrimSuffix(strings.TrimRight(path, "/"), ".git"), "/")
	switch {
	case g.URL != "":
		// A GitLab below a folder has that folder in an http address too.
		if u, err := url.Parse(g.URL); err == nil && root != "" {
			if below := strings.Trim(u.Path, "/"); below != "" {
				path = strings.TrimPrefix(path, below+"/")
			}
		}
		root = strings.TrimRight(g.URL, "/")
	case root == "":
		root = "https://" + g.Host
	}
	if !gitLabPath.MatchString(path) {
		return ""
	}
	return root + "/" + path + "/-/merge_requests/new?" + sourceParam + "=" + url.QueryEscape(branch) + "&" + targetParam + "=" + url.QueryEscape(base)
}

// gitShown runs a command in this window, so that git can ask for a password
// and show its progress. For a checkout of a distro it is that distro's git,
// started as its user would, with the keys that are known there.
func gitShown(ctx context.Context, dir string, args ...string) error {
	defer platform.LineInput(os.Stdin)()
	return git.SideOf(dir).Shown(ctx, dir, true, args...).Run()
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
		b.WriteString("    " + platform.Clean(l) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func plural(n, thing string) string {
	if n != "1" {
		thing += "s"
	}
	return n + " " + thing
}
