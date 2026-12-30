package worktree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/wsl"
)

// These ask a distro of WSL. Tests replace them.
var (
	// ownHelper is the build of the helper that this taskmux.exe carries.
	ownHelper = func() (string, error) {
		_, build, err := wsl.Helper()
		return build, err
	}
	agentsIn   = askAgents
	distroIsUp = wsl.IsRunning
)

// pickSide decides where the work is done: on Windows, or in a distro of
// WSL. In a distro, its git makes the worktree and the agent starts there.
//
// A repo in a distro is used from that distro only. A repo on a drive of
// Windows is used from the distro that the agent of the copied window runs
// in: a worktree works only with the git that made it, and the agent is the
// one that uses it most.
func (w *NewWork) pickSide(snap discover.Snapshot) error {
	repo, agent := w.Main.Distro, ""
	if w.Window != nil {
		agent = w.Window.Agent.WSL
	}
	if repo != "" && agent != "" && !strings.EqualFold(repo, agent) {
		return fmt.Errorf("the repo is in %s of WSL, and %s runs in %s, which cannot reach it", repo, w.Window.Agent.Label(), agent)
	}
	if at, _, _ := wsl.FromShare(w.Root); !strings.EqualFold(at, repo) {
		if repo != "" {
			return fmt.Errorf("the repo is in %s of WSL, so its worktrees have to be there too, and not in %s; change \"worktrees\" in the settings", repo, w.Root)
		}
		return fmt.Errorf("the worktree would be in %s of WSL, and the repo is not; change \"worktrees\" in the settings", at)
	}
	if w.distro = cmp.Or(repo, agent); w.distro == "" {
		return nil
	}
	if !distroIsUp(w.distro) {
		return fmt.Errorf("%s of WSL is not running, and taskmux does not start it", w.distro)
	}
	w.inside, w.mount = snap.WSL[w.distro], wsl.MountOf(w.distro)
	if st, ok := wsl.Latest(w.distro); ok && w.inside == nil {
		w.inside = st.Snap
	}
	if w.inside != nil && w.inside.Mount != "" {
		w.mount = w.inside.Mount
	}
	for _, dir := range []string{w.Main.Root, w.Root} {
		if wsl.ToLinux(w.distro, w.mount, dir) == "" {
			return fmt.Errorf("%s of WSL cannot reach %s", w.distro, dir)
		}
	}
	return nil
}

// linux is what the distro of the work calls a folder.
func (w *NewWork) linux(dir string) string { return wsl.ToLinux(w.distro, w.mount, dir) }

// values are the folders and numbers for commands from the settings. A
// command that runs in a distro gets the folders as the distro calls them.
func (w *NewWork) values(distro string) Values {
	v := Values{w.Main.Root, w.Root, w.Branch, w.Port}
	if distro != "" {
		if main, root := wsl.ToLinux(distro, w.mount, v.Main), wsl.ToLinux(distro, w.mount, v.Root); main != "" && root != "" {
			v.Main, v.Root = main, root
		}
	}
	return v
}

// helper is where the helper of the work's distro is, once it is certain
// that it can start an agent. An older one would hand the job back to
// taskmux.exe, which would start the agent on Windows.
func (w *NewWork) helper() (string, error) {
	if w.inside == nil || w.inside.Home == "" {
		return "", fmt.Errorf("taskmux has no helper in %s of WSL that answers, and the agent is started by it; open that distro in a psmux pane and run taskmux doctor, or use --agent none", w.distro)
	}
	build, err := ownHelper()
	if err != nil {
		return "", fmt.Errorf("the agent would be started in %s of WSL, by a helper that this taskmux.exe does not have: %w", w.distro, err)
	}
	if w.inside.Helper != build {
		return "", fmt.Errorf("the helper in %s of WSL is of another version of taskmux, so it cannot start the agent; run taskmux doctor", w.distro)
	}
	return path.Join(w.inside.Home, filepath.ToSlash(wsl.HelperPath)), nil
}

// askAgents lists the agents that a distro has, in the order to try them. The
// user's shell is asked, as a login shell and as one to type in: programs are
// often put on PATH only for the second. It is nil when the distro did not
// answer.
func askAgents(ctx context.Context, distro string) []string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	programs := map[string]string{"claude": "claude"}
	order := []string{"claude"}
	for _, c := range connect.Connections {
		if c.Program != "" && programs[c.Program] == "" {
			programs[c.Program] = c.Name
			order = append(order, c.Program)
		}
	}
	look := "command -v " + strings.Join(order, " ")
	script := `s=${SHELL:-sh}; "$s" -lc "$0" 2>/dev/null; "$s" -lic "$0" 2>/dev/null; echo done`
	cmd := wsl.Command(ctx, distro, "sh", "-c", script, look)
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "done") {
		return nil
	}
	found := []string{}
	for _, program := range order {
		for _, line := range strings.Split(string(out), "\n") {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "/") && path.Base(line) == program && !slices.Contains(found, programs[program]) {
				found = append(found, programs[program])
			}
		}
	}
	return found
}

// copyInDistro is CopyFiles for two folders of one distro, done there, so
// that a file that can be run stays one. Windows does not see that.
func copyInDistro(ctx context.Context, distro, from, to string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := wsl.Command(ctx, distro, "xargs", "-0", "sh", "-c", copyScript, "sh", from, to)
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New(cmp.Or(platform.Clean(string(out)), err.Error()))
	}
	return nil
}

// copyScript copies the files that are named after two folders. Like
// CopyFiles it takes regular files only, never goes through a link to another
// place, and leaves a file that the branch has alone.
const copyScript = `
src=$1 dst=$2
shift 2
linked() {
	p=$1 rest=$2
	while [ -n "$rest" ]; do
		case $rest in
		*/*) part=${rest%%/*} rest=${rest#*/} ;;
		*) part=$rest rest= ;;
		esac
		p=$p/$part
		[ -L "$p" ] && return 0
	done
	return 1
}
for f do
	[ -L "$src/$f" ] && continue
	if linked "$src" "$f"; then echo "$f: a folder on the way is a link" >&2; exit 255; fi
	[ -f "$src/$f" ] || continue
	[ -L "$dst/$f" ] && continue
	if linked "$dst" "$f"; then echo "$f: a folder on the way is a link" >&2; exit 255; fi
	[ -e "$dst/$f" ] && continue
	mkdir -p -- "$(dirname -- "$dst/$f")" && cp -p -- "$src/$f" "$dst/$f" || exit 255
done
`

// listening are the ports that something in WSL listens on. All distros
// share one network, so any that runs can tell. Windows does not always see
// these: the network of WSL is usually another one, and only what listens on
// every address there is passed on.
func listening(ctx context.Context, distro string) map[int]bool {
	if distro == "" || !distroIsUp(distro) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, _ := wsl.Command(ctx, distro, "cat", "/proc/net/tcp", "/proc/net/tcp6").Output()
	return ListeningPorts(string(out))
}

// ListeningPorts reads /proc/net/tcp, where a line such as
// "0: 0100007F:1F90 00000000:0000 0A ..." is a socket that listens on 8080.
func ListeningPorts(table string) map[int]bool {
	ports := map[int]bool{}
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" {
			continue
		}
		if i := strings.LastIndexByte(f[1], ':'); i >= 0 {
			if n, err := strconv.ParseUint(f[1][i+1:], 16, 16); err == nil {
				ports[int(n)] = true
			}
		}
	}
	return ports
}

// portsDistro is a distro to ask for ports: the one of the work, or one that
// a pane of the copied window shows.
func (w *NewWork) portsDistro() string {
	if w.distro != "" || w.Window == nil {
		return w.distro
	}
	for _, p := range w.Window.Panes {
		if platform.ProgramName(ShellIn(w.Window.In[p])) == "wsl" {
			return cmp.Or(DistroIn(w.Window.In[p]), wsl.Any())
		}
	}
	return ""
}

// freeGroup tells whether a group of ports is free, here and in WSL.
func freeGroup(inWSL map[int]bool) func(first int) bool {
	return func(first int) bool {
		for n := range config.PortsEach {
			if inWSL[first+n] {
				return false
			}
		}
		return portsFree(first)
	}
}
