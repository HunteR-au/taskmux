package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// Side is whose git runs for a checkout: the one of Windows, or the one of a
// distro of WSL.
//
// A git writes full paths into the files that tie a worktree to its repo, in
// its own way of naming folders, so a worktree works only with the git that
// made it. Which one that was is read from those paths, and kept nowhere:
//
//   - A checkout on a distro's share (\\wsl.localhost\Ubuntu\...) belongs to
//     the git of that distro. The git of Windows would refuse it, or show
//     every file as changed.
//   - A worktree on a drive of Windows whose .git file names a folder as
//     Linux does (gitdir: /mnt/g/...) was made by the git of a distro, for an
//     agent that works there. That path is the same in every distro, so
//     taskmux new also leaves a note of the distro beside it, see NoteDistro.
//   - Everything else belongs to the git of Windows, also a worktree that was
//     made with relative paths (git 2.48), which both can read.
type Side struct {
	Distro string // empty for the git of Windows
}

// Side is the git that a checkout belongs to.
func (c *Checkout) Side() Side { return Side{c.Distro} }

// distroNote is the file in a worktree's git folder that names the distro
// whose git made it.
const distroNote = "taskmux-distro"

// running is replaced in tests.
var running = wsl.IsRunning

// linuxPath tells a path that a git of Linux wrote from one that the git of
// Windows wrote for a network share, such as //server/share.
func linuxPath(p string) bool {
	return runtime.GOOS == "windows" && strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//")
}

// SideOf finds whose git a checkout belongs to, from its folder.
func SideOf(dir string) Side {
	if distro, _, ok := wsl.FromShare(dir); ok {
		return Side{distro}
	}
	if p, ok := strings.CutPrefix(ReadLine(filepath.Join(dir, ".git")), "gitdir:"); ok && linuxPath(strings.TrimSpace(p)) {
		return Side{madeBy(fromLinux(dir, strings.TrimSpace(p)))}
	}
	return Side{}
}

// madeBy is the distro whose git made a worktree on a drive of Windows, by
// its git folder. One that was made by hand has no note: then any distro will
// do, because they all see the drives of Windows alike.
func madeBy(gitDir string) string {
	if gitDir != "" {
		if d := ReadLine(filepath.Join(gitDir, distroNote)); wsl.ValidName(d) {
			return d
		}
	}
	return wsl.Any()
}

// NoteDistro writes down which distro's git made a worktree on a drive of
// Windows. Git leaves files that it does not know alone, and removes this one
// with the worktree.
func NoteDistro(c *Checkout, distro string) error {
	return os.WriteFile(filepath.Join(c.GitDir, distroNote), []byte(distro+"\n"), 0o644)
}

// fromLinux is the name that Windows has for a folder that the git of a
// distro wrote into a file of the checkout in base, or "" when it has none.
func fromLinux(base, p string) string {
	if distro, _, ok := wsl.FromShare(base); ok {
		return wsl.ToWindows(distro, wsl.MountOf(distro), p)
	}
	// The checkout is on a drive of Windows, so that git reached it through
	// the place where its distro shows the drives. Only such a path can be
	// named here without knowing the distro.
	for _, mount := range wsl.Mounts() {
		if w := wsl.ToWindows("any", mount, p); w != "" && !strings.HasPrefix(w, `\\`) {
			return filepath.Clean(w)
		}
	}
	return ""
}

// reachable is false for a folder on the share of a distro that does not run.
// Looking at it would start the distro.
func reachable(dir string) bool {
	distro, _, ok := wsl.FromShare(dir)
	return !ok || running(distro)
}

// Path names a folder for this side's git. It is "" for a folder that the
// distro cannot reach.
func (s Side) Path(p string) string {
	if s.Distro == "" {
		return p
	}
	return wsl.ToLinux(s.Distro, wsl.MountOf(s.Distro), p)
}

// errCommand is a command that fails with a reason, without running.
func errCommand(err error) *exec.Cmd { return &exec.Cmd{Err: err} }

// Run runs a command that only reads. It never takes git's locks, so it
// cannot get in the way of an agent.
func (s Side) Run(ctx context.Context, dir string, args ...string) (string, error) {
	var cmd *exec.Cmd
	if s.Distro == "" {
		bin, err := exec.LookPath("git")
		if err != nil {
			return "", ErrNoGit
		}
		cmd = platform.QuietCommand(ctx, bin, append([]string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.quotepath=false"}, args...)...)
		cmd.Env = Env()
	} else {
		cmd = s.inDistro(ctx, dir, append([]string{"-c", "core.fsmonitor=false", "-c", "core.quotepath=false"}, args...))
	}
	SetEnv(cmd, "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], platform.CommandError(err))
	}
	return string(out), nil
}

// Command is for the cases that Run and Change do not cover.
func (s Side) Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	if s.Distro != "" {
		return s.inDistro(ctx, dir, append([]string{"-c", "core.quotepath=false"}, args...))
	}
	cmd := platform.QuietCommand(ctx, "git", append([]string{"-C", dir, "-c", "core.quotepath=false"}, args...)...)
	cmd.Env = Env()
	return cmd
}

// SetEnv gives variables to a command of this package, as "name=value". A
// distro's git only gets the ones that are set this way.
func SetEnv(cmd *exec.Cmd, vars ...string) {
	if cmd.Err != nil {
		return
	}
	inDistro := strings.EqualFold(filepath.Base(cmd.Path), "wsl.exe")
	for _, kv := range vars {
		cmd.Env = append(cmd.Env, kv)
		if name, _, _ := strings.Cut(kv, "="); inDistro {
			pass(cmd, name)
		}
	}
}

// Change runs a command that changes something.
func (s Side) Change(ctx context.Context, dir string, args ...string) error {
	if out, err := s.Command(ctx, dir, args...).CombinedOutput(); err != nil {
		msg := platform.Clean(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("git %s: %s", args[0], msg)
	}
	return nil
}

// Shown is a command that runs in this window, so that git can ask for a
// password, show its progress, or open its pager. With login, a distro's git
// is started as its user would start it from a shell, which is where the keys
// for a server are often made known.
func (s Side) Shown(ctx context.Context, dir string, login bool, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if s.Distro != "" {
		cmd = s.shownInDistro(ctx, dir, login, args)
	} else {
		cmd = exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = Env()
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// Version is the version of this side's git, such as 2 and 48, or zeros.
func (s Side) Version(ctx context.Context, dir string) (major, minor int) {
	out, err := s.Run(ctx, dir, "version")
	if err != nil {
		return 0, 0
	}
	return ParseVersion(out)
}

// ParseVersion reads "git version 2.33.0.windows.1".
func ParseVersion(out string) (major, minor int) {
	f := strings.Fields(out)
	if len(f) < 3 {
		return 0, 0
	}
	n := strings.SplitN(f[2], ".", 3)
	if len(n) < 2 {
		return 0, 0
	}
	major, _ = strconv.Atoi(n[0])
	minor, _ = strconv.Atoi(n[1])
	return major, minor
}

// RelativePaths tells whether a worktree can be made with relative paths,
// which every git can follow. Git 2.48 can, and notes in the repo that it
// did; an older git then refuses the whole repo, so all that use it must be
// new enough.
func RelativePaths(ctx context.Context, dir string, sides ...Side) bool {
	for _, s := range sides {
		if major, minor := s.Version(ctx, dir); major < 2 || major == 2 && minor < 48 {
			return false
		}
	}
	return true
}

// errStopped is why a distro's git is not run.
func errStopped(distro string) error {
	return fmt.Errorf("%s of WSL is not running, and taskmux does not start it", distro)
}

var errNoPath = errors.New("the distro cannot reach that folder")

// found remembers where the checkout of a folder on a distro's share is. Every
// look there takes a moment, and Find runs at every refresh.
var found = struct {
	sync.Mutex
	at map[string]foundAt
}{at: map[string]foundAt{}}

type foundAt struct {
	root string // of the checkout; empty when the folder is in none
	when time.Time
}

// foundFor is how long that is remembered. Which branch is open there is read
// every time.
const foundFor = 30 * time.Second

func remembered(dir string) (root string, ok bool) {
	found.Lock()
	defer found.Unlock()
	f, ok := found.at[strings.ToLower(dir)]
	return f.root, ok && time.Since(f.when) < foundFor
}

func remember(dir, root string) {
	found.Lock()
	defer found.Unlock()
	if len(found.at) > 1000 {
		clear(found.at)
	}
	found.at[strings.ToLower(dir)] = foundAt{root, time.Now()}
}

// file is where Windows finds a file of the checkout, by the name that git
// has for it. On a distro's share, the characters that Windows does not allow
// in a name are shown as others.
func (c *Checkout) file(name string) string {
	if _, _, ok := wsl.FromShare(c.Root); ok {
		name = strings.Map(func(r rune) rune {
			if strings.ContainsRune(`"*:<>?|\`, r) {
				return 0xf000 + r
			}
			return r
		}, name)
	}
	return filepath.Join(c.Root, filepath.FromSlash(name))
}
