package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// sessionRef names a psmux session.
type sessionRef struct{ Server, Name string }

func (r sessionRef) String() string { return r.Server + ":" + r.Name }

func (r sessionRef) has(p *Pane) bool { return p.Server == r.Server && p.Session == r.Name }

// sessionConfig is where the session that taskmux new made for a branch is
// kept.
func sessionConfig(branch string) string { return "branch." + branch + ".taskmuxsession" }

// oldWork is a worktree that is about to be merged or removed, and what is
// going on in it.
type oldWork struct {
	tree   *checkout
	main   *checkout
	head   string
	files  []string // with uncommitted changes, as git status prints them
	agents []*Session
	ends   []sessionRef // psmux sessions that belong to it
	others []*Pane      // panes in its folder that belong to other sessions
	inside bool         // we run in one of ends
	here   bool         // our own folder is in it
}

// inspect looks at a worktree, and refuses the ones that are never removed.
func inspect(ctx context.Context, snap Snapshot, tree *checkout) (*oldWork, error) {
	if !tree.Linked {
		return nil, fmt.Errorf("%s is the main checkout, not a worktree", tree.Root)
	}
	if tree.Main == "" {
		return nil, errors.New("this repo has no main checkout, which this needs")
	}
	w := &oldWork{tree: tree, main: openCheckout(tree.Main)}
	if w.main == nil {
		return nil, fmt.Errorf("cannot read the main checkout in %s", tree.Main)
	}
	if _, err := os.Stat(filepath.Join(tree.gitDir, "locked")); err == nil {
		reason := clean(readLine(filepath.Join(tree.gitDir, "locked")))
		if reason != "" {
			reason = " (" + reason + ")"
		}
		return nil, fmt.Errorf("%s is locked%s; to allow it, run: git worktree unlock", tree.Root, reason)
	}
	if inner, _ := os.ReadDir(filepath.Join(tree.gitDir, "modules")); len(inner) > 0 {
		return nil, fmt.Errorf("%s has submodules, which can hold work that git does not show here; remove it yourself", tree.Root)
	}
	for _, c := range append(linkedCheckouts(tree.common), w.main) {
		if !sameFolder(c.Root, tree.Root) && insideFolder(c.Root, tree.Root) {
			return nil, fmt.Errorf("%s has another worktree in it: %s", tree.Root, c.Root)
		}
	}
	head, err := git(ctx, tree.Root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	w.head = strings.TrimSpace(head)
	if w.files, err = changedFiles(ctx, tree.Root); err != nil {
		return nil, err
	}
	if snap.Incomplete {
		return nil, fmt.Errorf("could not check what is open there: %s", strings.Join(snap.Warnings, "; "))
	}
	recorded := ""
	if !tree.detached() {
		out, _ := git(ctx, tree.Root, "config", "--get", sessionConfig(tree.Branch))
		recorded = strings.TrimSpace(out)
	}
	w.addPanes(snap.panes, recorded)
	for _, s := range snap.Sessions {
		if insideFolder(s.Cwd, tree.Root) {
			w.agents = append(w.agents, s)
		}
	}
	for _, own := range []func() (string, string, bool){popupClient, ownClient} {
		if server, session, ok := own(); ok && slices.Contains(w.ends, sessionRef{server, session}) {
			w.inside = true
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		w.here = insideFolder(cwd, tree.Root)
	}
	return w, nil
}

// detached is true when no branch is checked out.
func (c *checkout) detached() bool { return strings.HasPrefix(c.Branch, "(") }

// addPanes finds the psmux sessions that belong to the worktree: the one that
// taskmux made for it, and any other that has nothing open elsewhere. A pane
// that only visits the folder does not make its session part of it.
func (w *oldWork) addPanes(panes []*Pane, recorded string) {
	elsewhere, visits := map[sessionRef]bool{}, map[sessionRef]bool{}
	for _, p := range panes {
		ref := sessionRef{p.Server, p.Session}
		if insideFolder(p.Path, w.tree.Root) {
			visits[ref] = true
		} else {
			elsewhere[ref] = true
		}
	}
	for _, p := range panes {
		ref := sessionRef{p.Server, p.Session}
		switch {
		case !visits[ref]:
		case !elsewhere[ref] || ref.String() == recorded:
			if !slices.Contains(w.ends, ref) {
				w.ends = append(w.ends, ref)
			}
		case insideFolder(p.Path, w.tree.Root):
			w.others = append(w.others, p)
		}
	}
}

// blocked is why it cannot be removed now, or nil. Dropping it also ends
// agents that are busy, because it asks first.
func (w *oldWork) blocked(dropping bool) error {
	for _, s := range w.agents {
		ends := s.Pane != nil && slices.ContainsFunc(w.ends, func(r sessionRef) bool { return r.has(s.Pane) })
		switch {
		case !ends:
			return fmt.Errorf("%s (%s) is open in this worktree, in %s; close it first", s.Label(), s.Agent, place(s))
		case dropping:
		case s.Status == Working || s.Status == NeedsYou:
			return fmt.Errorf("%s (%s) is not done: %s", s.Label(), s.Agent, s.StatusText())
		case s.Status == Unknown:
			return fmt.Errorf("cannot tell whether %s (%s) is done; close it first", s.Label(), s.Agent)
		}
	}
	if len(w.others) > 0 {
		return fmt.Errorf("the psmux pane %s is in this folder; close it or go to another folder there", w.others[0].Target())
	}
	if w.here && !w.inside {
		return fmt.Errorf("this terminal is in the folder that would be removed; go to %s first", w.main.Root)
	}
	return nil
}

func place(s *Session) string {
	if l := s.Location(); l != "-" {
		return l
	}
	return "another window"
}

// changedFiles lists every file with uncommitted changes, new ones included.
// Git Bash can leave a crash file in its folder when psmux ends it, which is
// nobody's work.
func changedFiles(ctx context.Context, root string) ([]string, error) {
	out, err := git(ctx, root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" && !(strings.HasPrefix(f, "?? ") && strings.HasSuffix(f, ".exe.stackdump")) {
			files = append(files, f)
		}
	}
	return files, nil
}

// cleanupJob removes one worktree: its psmux sessions, folder and branch.
type cleanupJob struct {
	Main, Root string
	Branch     string // empty when none was checked out
	Head       string // the commit it was at when you agreed
	Files      string // the uncommitted changes that you agreed to lose, see listHash
	Sessions   []sessionRef

	// The taskmux that started this one, when it runs in one of the sessions.
	Wait  uint32
	Began int64
}

// listHash stands for a list that can be too long for a command line.
func listHash(files []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(files, "\x00"))))
}

func (w *oldWork) job() cleanupJob {
	j := cleanupJob{Main: w.main.Root, Root: w.tree.Root, Head: w.head, Files: listHash(w.files), Sessions: w.ends}
	if !w.tree.detached() {
		j.Branch = w.tree.Branch
	}
	return j
}

// remove does the job here, or leaves it to a helper when that would end our
// own session. later tells which.
func (w *oldWork) remove(ctx context.Context) (later bool, err error) {
	j := w.job()
	if !w.inside {
		err := j.run(ctx)
		if err == nil {
			noteCleanup(j.Root, nil) // an older problem is solved
		}
		return false, err
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	j.Wait = uint32(os.Getpid())
	j.Began, _ = processStart(j.Wait)
	b, err := json.Marshal(j)
	if err != nil {
		return false, err
	}
	// psmux ends everything below its panes. A program whose parent has
	// already ended is not found that way, so the helper waits for us.
	cmd := quietCommand(context.Background(), exe, "cleanup", base64.RawURLEncoding.EncodeToString(b))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	cmd.Dir = j.Main
	cmd.Env = psmuxEnv()
	if err := cmd.Start(); err != nil {
		return false, err
	}
	return true, cmd.Process.Release()
}

func runCleanup(args []string) error {
	var j cleanupJob
	if len(args) != 1 {
		return errors.New("cleanup is used by taskmux finish")
	}
	b, err := base64.RawURLEncoding.DecodeString(args[0])
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err != nil || j.Root == "" || j.Main == "" || j.Head == "" {
		return errors.New("cleanup is used by taskmux finish")
	}
	if err = j.waitForParent(); err == nil {
		err = j.run(context.Background())
	}
	noteCleanup(j.Root, err)
	return err
}

func (j cleanupJob) waitForParent() error {
	for range 300 {
		if at, running := processStart(j.Wait); !running || at != j.Began {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the taskmux that started this did not end")
}

func (j cleanupJob) run(ctx context.Context) error {
	main, tree := openCheckout(j.Main), openCheckout(j.Root)
	if main == nil || tree == nil || !tree.Linked || !sameFolder(tree.common, main.common) {
		return fmt.Errorf("%s is not a worktree of %s any more", j.Root, j.Main)
	}
	if err := os.Chdir(j.Main); err != nil { // our own folder is in use too
		return err
	}
	if err := j.unchanged(ctx, tree); err != nil {
		return err
	}
	for _, r := range j.Sessions {
		if err := endSession(ctx, r, j); err != nil {
			return err
		}
	}
	// The agent could have saved something until its session ended.
	if err := j.unchanged(ctx, tree); err != nil {
		return err
	}
	patience := 2 * time.Second
	if j.Wait != 0 {
		// We are the helper. Windows gives the programs of a closed popup 5
		// seconds to end, and nobody waits for us.
		patience = 10 * time.Second
	}
	if err := deleteWorktree(ctx, main, j.Root, patience); err != nil {
		return err
	}
	j.log()
	if parent := filepath.Dir(j.Root); strings.HasSuffix(parent, ".worktrees") {
		_ = os.Remove(parent) // only when it is empty
	}
	if j.Branch == "" {
		return nil
	}
	if at, err := git(ctx, j.Main, "rev-parse", "--verify", "refs/heads/"+j.Branch); err != nil || strings.TrimSpace(at) != j.Head {
		return fmt.Errorf("the folder is gone, but the branch %s has changed meanwhile, so it was kept", j.Branch)
	}
	return gitChange(ctx, j.Main, "branch", "-D", "--", j.Branch)
}

// log keeps the commit of what was removed. When a session ends itself, its
// window closes before you can read it there.
func (j cleanupJob) log() {
	dir, err := dataDir()
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "removed.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s  %s  %s\n", time.Now().Format("2006-01-02 15:04"), j.Head[:min(12, len(j.Head))], cmp.Or(j.Branch, "no branch"), j.Root)
}

// unchanged makes sure that nothing is lost that you did not know about.
func (j cleanupJob) unchanged(ctx context.Context, tree *checkout) error {
	head, err := git(ctx, tree.Root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	files, err := changedFiles(ctx, tree.Root)
	if err != nil {
		return err
	}
	if strings.TrimSpace(head) != j.Head || listHash(files) != j.Files {
		return fmt.Errorf("something changed in %s meanwhile, so it was kept", tree.Root)
	}
	return nil
}

// endSession ends a psmux session. Windows that show it go to another session
// first, because they would close.
func endSession(ctx context.Context, r sessionRef, j cleanupJob) error {
	panes, err := listPanes(ctx, r.Server)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(panes, r.has) {
		return nil
	}
	if to := nextPane(panes, j); to != nil {
		clients, err := listClients(ctx, r.Server)
		if err != nil {
			return err
		}
		for _, c := range clients {
			if c.Session == r.Name {
				if err := switchClient(ctx, c, to); err != nil {
					return err
				}
				switched(ctx, c, to, 10)
			}
		}
	}
	if _, err := psmux(ctx, r.Server, "kill-session", "-t", r.Name); err != nil {
		return err
	}
	for range 30 {
		if panes, err = listPanes(ctx, r.Server); err == nil && !slices.ContainsFunc(panes, r.has) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("psmux did not end the session %s", r.Name)
}

// nextPane is where a window goes when its session ends: the main checkout if
// that is open in the same psmux, or else any other session.
func nextPane(panes []*Pane, j cleanupJob) *Pane {
	var best *Pane
	score := 0
	for _, p := range panes {
		if slices.ContainsFunc(j.Sessions, func(r sessionRef) bool { return r.has(p) }) {
			continue
		}
		n := 1
		if p.Active {
			n++
		}
		if c := findCheckout(p.Path); c != nil && sameFolder(c.Root, j.Main) {
			n += 2
		}
		if n > score {
			best, score = p, n
		}
	}
	return best
}

func cleanupFile() string {
	dir, err := dataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "last-cleanup-problem.txt")
}

// noteCleanup keeps what went wrong, because the helper has no window to say
// it in.
func noteCleanup(root string, err error) {
	path := cleanupFile()
	if path == "" {
		return
	}
	if err != nil {
		if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
			_ = os.WriteFile(path, []byte(root+"\n"+clean(err.Error())+"\n"), 0o600)
		}
	} else if sameFolder(readLine(path), root) {
		_ = os.Remove(path)
	}
}

// cleanupProblem is what went wrong the last time, for a day or until the
// folder is gone.
func cleanupProblem() string {
	path := cleanupFile()
	b, err := os.ReadFile(path)
	if path == "" || err != nil || time.Since(modTime(path)) > 24*time.Hour {
		return ""
	}
	root, text, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if left, _ := filepath.Glob(globEscape(root) + ".removing-*"); len(left) == 0 {
		if _, err := os.Stat(root); err != nil {
			return ""
		}
	}
	return clean("removing a worktree: " + text)
}
