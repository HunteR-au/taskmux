package worktree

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
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/wsl"
)

// SessionRef names a psmux session.
type SessionRef struct{ Server, Name string }

func (r SessionRef) String() string { return r.Server + ":" + r.Name }

func (r SessionRef) has(p *psmux.Pane) bool { return p.Server == r.Server && p.Session == r.Name }

// SessionConfig is where the session that taskmux new made for a branch is
// kept.
func SessionConfig(branch string) string { return "branch." + branch + ".taskmuxsession" }

// OldWork is a worktree that is about to be merged or removed, and what is
// going on in it.
type OldWork struct {
	Tree    *git.Checkout
	main    *git.Checkout
	head    string
	files   []string // with uncommitted changes, as git status prints them
	agents  []*session.Session
	Ends    []SessionRef  // psmux sessions that belong to it
	Others  []*psmux.Pane // panes in its folder that belong to other sessions
	Inside  bool          // we run in one of ends
	editors []openEditor  // in ends
	inWSL   []string      // programs in a distro of WSL that are in its folder, and stay
	here    bool          // our own folder is in it
}

// Inspect looks at a worktree, and refuses the ones that are never removed.
func Inspect(ctx context.Context, snap discover.Snapshot, tree *git.Checkout) (*OldWork, error) {
	if !tree.Linked {
		return nil, fmt.Errorf("%s is the main checkout, not a worktree", tree.Root)
	}
	if tree.Main == "" {
		return nil, errors.New("this repo has no main checkout, which this needs")
	}
	w := &OldWork{Tree: tree, main: git.Open(tree.Main)}
	if w.main == nil {
		return nil, fmt.Errorf("cannot read the main checkout in %s", tree.Main)
	}
	if _, err := os.Stat(filepath.Join(tree.GitDir, "locked")); err == nil {
		reason := platform.Clean(git.ReadLine(filepath.Join(tree.GitDir, "locked")))
		if reason != "" {
			reason = " (" + reason + ")"
		}
		return nil, fmt.Errorf("%s is locked%s; to allow it, run: git worktree unlock", tree.Root, reason)
	}
	if inner, _ := os.ReadDir(filepath.Join(tree.GitDir, "modules")); len(inner) > 0 {
		return nil, fmt.Errorf("%s has submodules, which can hold work that git does not show here; remove it yourself", tree.Root)
	}
	for _, c := range append(git.LinkedCheckouts(tree.Common), w.main) {
		if !platform.SameFolder(c.Root, tree.Root) && platform.InsideFolder(c.Root, tree.Root) {
			return nil, fmt.Errorf("%s has another worktree in it: %s", tree.Root, c.Root)
		}
	}
	head, err := git.Run(ctx, tree.Root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	w.head = strings.TrimSpace(head)
	if w.files, err = changedFiles(ctx, tree.Root); err != nil {
		return nil, err
	}
	// A repo that keeps its own .git folder leaves nothing in modules.
	if inner, _, err := indexNotes(ctx, tree.Root); err != nil {
		return nil, err
	} else if len(inner) > 0 {
		return nil, fmt.Errorf("%s has a git repo of its own in it (%s), which can hold work that git does not show here; remove it yourself", tree.Root, platform.Clean(inner[0]))
	}
	if snap.Incomplete {
		return nil, fmt.Errorf("could not check what is open there: %s", strings.Join(snap.Warnings, "; "))
	}
	recorded := ""
	if !tree.Detached() {
		out, _ := git.Run(ctx, tree.Root, "config", "--get", SessionConfig(tree.Branch))
		recorded = strings.TrimSpace(out)
	}
	w.addPanes(snap.Panes, recorded)
	if len(w.Ends) > 0 {
		var ending []*psmux.Pane
		for _, p := range snap.Panes {
			if slices.Contains(w.Ends, SessionRef{p.Server, p.Session}) {
				ending = append(ending, p)
			}
		}
		w.editors = openEditors(ending, programsIn(ending))
	}
	if err := w.addWSL(ctx, snap); err != nil {
		return nil, err
	}
	for _, s := range snap.Sessions {
		// One that works elsewhere, in a session that ends, ends with it.
		ends := s.Pane != nil && slices.ContainsFunc(w.Ends, func(r SessionRef) bool { return r.has(s.Pane) })
		if ends || platform.InsideFolder(s.Cwd, tree.Root) {
			w.agents = append(w.agents, s)
		}
	}
	for _, own := range []func() (string, string, bool){psmux.PopupClient, psmux.OwnClient} {
		if server, session, ok := own(); ok && slices.Contains(w.Ends, SessionRef{server, session}) {
			w.Inside = true
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		w.here = platform.InsideFolder(cwd, tree.Root)
	}
	return w, nil
}

// addWSL looks for programs in distros of WSL that use the folder. Windows
// does not know of them: the folder can be renamed and removed under them.
func (w *OldWork) addWSL(ctx context.Context, snap discover.Snapshot) error {
	if len(snap.Unseen) > 0 {
		p := snap.Unseen[0]
		return fmt.Errorf("the psmux pane %s shows %s of WSL, which taskmux cannot look into, so it cannot tell whether something there uses this folder; run taskmux doctor", p.Target(), cmp.Or(snap.PaneDistro[p], "a distro"))
	}
	inside := func(dir, root string) bool {
		return root != "" && (dir == root || strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/"))
	}
	for _, d := range snap.Distros {
		if !d.Usable() || !d.Running {
			continue
		}
		look := snap.WSL[d.Name]
		if look == nil {
			// It has no helper, because no pane shows it. A terminal outside
			// psmux can still be in the folder.
			root := wsl.ToLinux(d.Name, "", w.Tree.Root)
			if root == "" {
				continue
			}
			folders, err := wsl.Folders(ctx, d.Name)
			if err != nil {
				return err
			}
			for _, f := range folders {
				if inside(f, root) {
					w.inWSL = append(w.inWSL, "a program in "+d.Name+" of WSL")
					break
				}
			}
			continue
		}
		root := wsl.ToLinux(d.Name, look.Mount, w.Tree.Root)
		for _, q := range look.Procs {
			var pane *psmux.Pane
			for _, p := range snap.Panes {
				if r := q.Pane; r != nil && r.ID != "" && r.Server == p.Server && r.Session == p.Session && r.ID == p.ID {
					pane = p
				}
			}
			ends := pane != nil && slices.Contains(w.Ends, SessionRef{pane.Server, pane.Session})
			name := platform.ProgramName(q.Name)
			if ends {
				// It ends with its session, and what it has not saved with it.
				if i := slices.IndexFunc(config.Editors, func(e config.Editor) bool { return e.Terminal && e.Program == name }); i >= 0 {
					w.editors = append(w.editors, openEditor{config.Editors[i].Name, pane})
				}
				continue
			}
			if inside(q.Cwd, root) {
				where := "in " + d.Name + " of WSL"
				if pane != nil {
					where = "in the psmux pane " + pane.Target()
				}
				w.inWSL = append(w.inWSL, fmt.Sprintf("%s (process %d %s)", platform.Clean(name), q.PID, where))
			}
		}
	}
	return nil
}

// addPanes finds the psmux sessions that belong to the worktree: the one that
// taskmux made for it, and any other that has nothing open elsewhere. A pane
// that only visits the folder does not make its session part of it.
func (w *OldWork) addPanes(panes []*psmux.Pane, recorded string) {
	elsewhere, visits := map[SessionRef]bool{}, map[SessionRef]bool{}
	for _, p := range panes {
		ref := SessionRef{p.Server, p.Session}
		if platform.InsideFolder(p.Path, w.Tree.Root) {
			visits[ref] = true
		} else {
			elsewhere[ref] = true
		}
	}
	for _, p := range panes {
		ref := SessionRef{p.Server, p.Session}
		switch {
		case !visits[ref]:
		case !elsewhere[ref] || ref.String() == recorded:
			if !slices.Contains(w.Ends, ref) {
				w.Ends = append(w.Ends, ref)
			}
		case platform.InsideFolder(p.Path, w.Tree.Root):
			w.Others = append(w.Others, p)
		}
	}
}

// Blocked is why it cannot be removed now, or nil. Dropping it also ends
// agents that are busy, because it asks first.
func (w *OldWork) Blocked(dropping bool) error {
	for _, s := range w.agents {
		ends := s.Pane != nil && slices.ContainsFunc(w.Ends, func(r SessionRef) bool { return r.has(s.Pane) })
		switch {
		case !ends:
			return fmt.Errorf("%s (%s) is open in this worktree, in %s; close it first", s.Label(), s.Agent, place(s))
		case dropping:
		case s.Status == session.Working || s.Status == session.NeedsYou:
			return fmt.Errorf("%s (%s) is not done: %s", s.Label(), s.Agent, s.StatusText())
		case s.Status == session.Unknown:
			return fmt.Errorf("cannot tell whether %s (%s) is done; close it first", s.Label(), s.Agent)
		}
	}
	if len(w.editors) > 0 && !dropping {
		return fmt.Errorf("%s; save your work and close it first", w.editors[0])
	}
	if len(w.inWSL) > 0 {
		return fmt.Errorf("%s is in this folder; close it or go to another folder there", w.inWSL[0])
	}
	if len(w.Others) > 0 {
		return fmt.Errorf("the psmux pane %s is in this folder; close it or go to another folder there", platform.Clean(w.Others[0].Target()))
	}
	if w.here && !w.Inside {
		return fmt.Errorf("this terminal is in the folder that would be removed; go to %s first", w.main.Root)
	}
	return nil
}

func place(s *session.Session) string {
	if l := s.Location(); l != "-" {
		return l
	}
	return "another window"
}

// changedFiles lists every file with uncommitted changes, new ones included.
// Git Bash can leave a crash file in its folder when psmux ends it, which is
// nobody's work.
func changedFiles(ctx context.Context, root string) ([]string, error) {
	out, err := git.Run(ctx, root, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" && !(strings.HasPrefix(f, "?? ") && strings.HasSuffix(f, ".exe.stackdump")) {
			files = append(files, f)
		}
	}
	_, hidden, err := indexNotes(ctx, root)
	return append(files, hidden...), err
}

// indexNotes finds what git status does not show. inner are repos of their
// own that are committed as a link. hidden are files that git was told not to
// look at (skip-worktree, assume-unchanged) and that differ from what is
// committed all the same; they come as status would print them.
func indexNotes(ctx context.Context, root string) (inner, hidden []string, err error) {
	out, err := git.Run(ctx, root, "ls-files", "-v", "-s", "-z")
	if err != nil {
		return nil, nil, err
	}
	var paths, want []string
	for _, entry := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		f := strings.Fields(meta) // mark, mode, hash, stage
		if !ok || len(f) != 4 {
			continue
		}
		switch {
		case f[1] == "160000":
			inner = append(inner, path)
		case f[0] == "S" || f[0] != strings.ToUpper(f[0]): // a small letter is assume-unchanged
			if _, err := os.Lstat(filepath.Join(root, path)); err == nil && !strings.ContainsAny(path, "\r\n") {
				paths, want = append(paths, path), append(want, f[2])
			}
		}
	}
	if len(paths) == 0 {
		return inner, nil, nil
	}
	cmd := git.Command(ctx, root, "hash-object", "--stdin-paths")
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	hashes, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("git hash-object: %s", platform.CommandError(err))
	}
	got := strings.Fields(string(hashes))
	for i, path := range paths {
		if i >= len(got) || got[i] != want[i] {
			hidden = append(hidden, " M "+path)
		}
	}
	return inner, hidden, nil
}

// CleanupJob removes one worktree: its psmux sessions, folder and branch.
type CleanupJob struct {
	Main, Root string
	Branch     string // empty when none was checked out
	Head       string // the commit it was at when you agreed
	Files      string // the uncommitted changes that you agreed to lose, see listHash
	Sessions   []SessionRef

	// The taskmux that started this one, when it runs in one of the sessions.
	Wait  uint32
	Began int64
}

// listHash stands for a list that can be too long for a command line.
func listHash(files []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(files, "\x00"))))
}

func (w *OldWork) Job() CleanupJob {
	j := CleanupJob{Main: w.main.Root, Root: w.Tree.Root, Head: w.head, Files: listHash(w.files), Sessions: w.Ends}
	if !w.Tree.Detached() {
		j.Branch = w.Tree.Branch
	}
	return j
}

// Remove does the job here, or leaves it to a helper when that would end our
// own session. later tells which.
func (w *OldWork) Remove(ctx context.Context) (later bool, err error) {
	j := w.Job()
	if !w.Inside {
		err := j.Run(ctx)
		if err == nil {
			discover.NoteCleanup(j.Root, nil) // an older problem is solved
		}
		return false, err
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	j.Wait = uint32(os.Getpid())
	j.Began, _ = platform.ProcessStart(j.Wait)
	b, err := json.Marshal(j)
	if err != nil {
		return false, err
	}
	// psmux ends everything below its panes. A program whose parent has
	// already ended is not found that way, so the helper waits for us.
	cmd := platform.QuietCommand(context.Background(), exe, "cleanup", base64.RawURLEncoding.EncodeToString(b))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	cmd.Dir = j.Main
	cmd.Env = psmux.Env()
	if err := cmd.Start(); err != nil {
		return false, err
	}
	return true, cmd.Process.Release()
}

func RunCleanup(args []string) error {
	var j CleanupJob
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
		err = j.Run(context.Background())
	}
	discover.NoteCleanup(j.Root, err)
	return err
}

func (j CleanupJob) waitForParent() error {
	for range 300 {
		// Began is 0 when it could not be read; then only the end counts.
		if at, running := platform.ProcessStart(j.Wait); !running || j.Began != 0 && at != j.Began {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the taskmux that started this did not end")
}

func (j CleanupJob) Run(ctx context.Context) error {
	main, tree := git.Open(j.Main), git.Open(j.Root)
	if main == nil || tree == nil || !tree.Linked || !platform.SameFolder(tree.Common, main.Common) {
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
	if err := DeleteWorktree(ctx, main, j.Root, patience); err != nil {
		return err
	}
	j.log()
	if parent := filepath.Dir(j.Root); strings.HasSuffix(parent, ".worktrees") {
		_ = os.Remove(parent) // only when it is empty
	}
	if j.Branch == "" {
		return nil
	}
	if at, err := git.Run(ctx, j.Main, "rev-parse", "--verify", "refs/heads/"+j.Branch); err != nil || strings.TrimSpace(at) != j.Head {
		return fmt.Errorf("the folder is gone, but the branch %s has changed meanwhile, so it was kept", j.Branch)
	}
	return git.Change(ctx, j.Main, "branch", "-D", "--", j.Branch)
}

// log keeps the commit of what was removed. When a session ends itself, its
// window closes before you can read it there.
func (j CleanupJob) log() {
	dir, err := platform.DataDir()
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
func (j CleanupJob) unchanged(ctx context.Context, tree *git.Checkout) error {
	head, err := git.Run(ctx, tree.Root, "rev-parse", "--verify", "HEAD")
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
func endSession(ctx context.Context, r SessionRef, j CleanupJob) error {
	panes, err := psmux.ListPanes(ctx, r.Server)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(panes, r.has) {
		return nil
	}
	if to := NextPane(panes, j); to != nil {
		clients, err := psmux.ListClients(ctx, r.Server)
		if err != nil {
			return err
		}
		for _, c := range clients {
			if c.Session == r.Name {
				if err := psmux.SwitchClient(ctx, c, to); err != nil {
					return err
				}
				Switched(ctx, c, to, 10)
			}
		}
	}
	if _, err := psmux.Run(ctx, r.Server, "kill-session", "-t", r.Name); err != nil {
		return err
	}
	for range 30 {
		if panes, err = psmux.ListPanes(ctx, r.Server); err == nil && !slices.ContainsFunc(panes, r.has) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("psmux did not end the session %s", r.Name)
}

// NextPane is where a window goes when its session ends: the main checkout if
// that is open in the same psmux, or else any other session.
func NextPane(panes []*psmux.Pane, j CleanupJob) *psmux.Pane {
	var best *psmux.Pane
	score := 0
	for _, p := range panes {
		if slices.ContainsFunc(j.Sessions, func(r SessionRef) bool { return r.has(p) }) {
			continue
		}
		n := 1
		if p.Active {
			n++
		}
		if c := git.Find(p.Path); c != nil && platform.SameFolder(c.Root, j.Main) {
			n += 2
		}
		if n > score {
			best, score = p, n
		}
	}
	return best
}
