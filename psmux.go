package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Pane is one psmux pane. Server is the -L name, empty for the default server.
type Pane struct {
	Server   string
	Session  string
	Window   int
	Index    int
	ID       string // unique only within a session
	WindowID string
	PID      uint32
	Path     string // its current folder
	Active   bool   // it has the keyboard when its session is on screen
}

func (p *Pane) windowTarget() string { return fmt.Sprintf("%s:%d", p.Session, p.Window) }

// Target is the pane's address, as psmux writes it.
func (p *Pane) Target() string { return fmt.Sprintf("%s:%d.%d", p.Session, p.Window, p.Index) }

// Client is a terminal window attached to psmux.
type Client struct {
	Server   string
	Name     string
	Session  string
	Activity int64
	PID      uint32
}

func (c Client) id() string { return c.Server + "\x00" + c.Name }

// psmuxEnv drops the variables that tie a command to the psmux session we
// may be running in, so that every call names its server itself.
func psmuxEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "TMUX", "TMUX_PANE", "PSMUX_SESSION", "PSMUX_SESSION_NAME", "PSMUX_POPUP", "PSMUX_CONFIG_FILE", "PSMUX_TARGET_SESSION":
			continue
		}
		env = append(env, kv)
	}
	return env
}

func psmuxArgs(server string, args []string) []string {
	if server == "" {
		return args
	}
	return append([]string{"-L", server}, args...)
}

func psmux(ctx context.Context, server string, args ...string) (string, error) {
	return psmuxWith(ctx, nil, server, args...)
}

func psmuxWith(ctx context.Context, env []string, server string, args ...string) (string, error) {
	bin, err := exec.LookPath("psmux")
	if err != nil {
		return "", errors.New("psmux: not found on PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := quietCommand(ctx, bin, psmuxArgs(server, args)...)
	cmd.Env = append(psmuxEnv(), env...)
	out, err := cmd.Output()
	if err != nil {
		msg := commandError(err)
		if strings.Contains(msg, "no server running") {
			return "", nil
		}
		return "", fmt.Errorf("psmux %s: %s", args[0], strings.TrimPrefix(msg, "psmux: "))
	}
	return string(out), nil
}

// psmuxServers lists the default server and every -L server that has left its
// "<server>__<session>.port" file in ~/.psmux. Names that turn out not to be
// running cost one short call and return nothing.
func psmuxServers() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return []string{""}
	}
	files, _ := filepath.Glob(filepath.Join(home, ".psmux", "*.port"))
	return serversFromFiles(files)
}

func serversFromFiles(files []string) []string {
	set := map[string]bool{"": true}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".port")
		if i := strings.Index(name, "__"); i > 0 && !strings.HasPrefix(name, dockPrefix) {
			set[name[:i]] = true
		}
	}
	var servers []string
	for s := range set {
		servers = append(servers, s)
	}
	sort.Strings(servers)
	return servers
}

// The session name goes last because it is the only field that can contain
// the separator; a Windows path cannot.
const (
	paneFormat   = "#{window_index}|#{pane_index}|#{pane_id}|#{window_id}|#{pane_pid}|#{window_active}#{pane_active}|#{pane_current_path}|#{session_name}"
	clientFormat = "#{client_name}|#{client_activity}|#{client_pid}|#{client_session}"
)

func listPanes(ctx context.Context, server string) ([]*Pane, error) {
	out, err := psmux(ctx, server, "list-panes", "-a", "-F", paneFormat)
	return parsePanes(server, out), err
}

func parsePanes(server, out string) []*Pane {
	var panes []*Pane
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "|", 8)
		if len(f) != 8 {
			continue
		}
		win, err1 := strconv.Atoi(f[0])
		idx, err2 := strconv.Atoi(f[1])
		pid, err3 := strconv.ParseUint(f[4], 10, 32)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		panes = append(panes, &Pane{Server: server, Session: f[7], Window: win, Index: idx, ID: f[2], WindowID: f[3], PID: uint32(pid), Path: f[6], Active: f[5] == "11"})
	}
	return panes
}

func listClients(ctx context.Context, server string) ([]Client, error) {
	out, err := psmux(ctx, server, "list-clients", "-F", clientFormat)
	var clients []Client
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "|", 4)
		if len(f) != 4 {
			continue
		}
		act, _ := strconv.ParseInt(f[1], 10, 64)
		pid, _ := strconv.ParseUint(f[2], 10, 32)
		clients = append(clients, Client{Server: server, Name: f[0], Session: f[3], Activity: act, PID: uint32(pid)})
	}
	return clients, err
}

// findPane locates a session's pane. Its console and the process tree are tried
// first because they are right even when two servers have a session with the
// same name.
func findPane(s *Session, panes []*Pane, byHost map[uint32]*Pane, table map[uint32]process) *Pane {
	if len(byHost) > 0 && s.PID != 0 {
		if p := byHost[consoleHost(s.PID)]; p != nil {
			return p
		}
	}
	byPID := map[uint32]*Pane{}
	for _, p := range panes {
		byPID[p.PID] = p
	}
	pid := s.PID
	for depth := 0; pid != 0 && depth < 32; depth++ {
		if p := byPID[pid]; p != nil {
			return p
		}
		pid = table[pid].parent
	}
	var found *Pane
	for _, p := range panes {
		if r := s.reported; r != nil && r.ID != "" && r.Server == p.Server && r.Session == p.Session && r.ID == p.ID {
			return p
		}
		if s.paneRef != "" && s.paneRef == p.Session+":"+p.WindowID+"."+p.ID {
			if found != nil {
				return nil // ambiguous: better no pane than the wrong one
			}
			found = p
		}
	}
	return found
}

// ownClient says which psmux session this program is running in, if any.
func ownClient() (server, session string, ok bool) {
	session = os.Getenv("PSMUX_SESSION")
	sock, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	if session == "" || sock == "" {
		return "", "", false
	}
	server = path.Base(filepath.ToSlash(sock))
	if server == "default" {
		server = ""
	}
	return server, session, true
}

// popupClient is ownClient for a psmux popup. A popup is told the session but
// not the server, so that is found through the server process above us.
func popupClient() (server, session string, ok bool) {
	session = os.Getenv("PSMUX_SESSION")
	home, err := os.UserHomeDir()
	if os.Getenv("PSMUX_POPUP") != "1" || session == "" || err != nil {
		return "", "", false
	}
	table, err := processes()
	if err != nil {
		return "", "", false
	}
	server, ok = popupServer(filepath.Join(home, ".psmux"), session, table, uint32(os.Getpid()))
	return server, session, ok
}

func popupServer(dir, session string, table map[uint32]process, self uint32) (server string, ok bool) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.pid"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		text, _, _ := strings.Cut(strings.TrimSpace(string(b)), ":") // "<pid>:<start time>"
		pid, perr := strconv.ParseUint(text, 10, 32)
		if err != nil || perr != nil || !isUnder(table, self, uint32(pid)) {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(f), ".pid")
		if name == session {
			return "", true
		}
		if s, found := strings.CutSuffix(name, "__"+session); found {
			return s, true
		}
	}
	return "", false
}

// thisWindow is the client whose window we were started in, or "" outside
// psmux.
func thisWindow(clients []Client) string {
	server, session, ok := popupClient()
	if !ok {
		server, session, ok = ownClient()
	}
	var own Client
	for _, c := range clients {
		if ok && c.Server == server && c.Session == session && (own.Name == "" || c.Activity > own.Activity) {
			own = c
		}
	}
	if own.Name == "" {
		return ""
	}
	return own.id()
}

// chooseClient picks the psmux window to switch: the chosen one, otherwise
// the most recently used one that we are not running in ourselves. When ours
// is the only one, it is used.
func chooseClient(clients []Client, server, chosen, ownServer, ownSession string, inPsmux bool) (Client, bool) {
	var best, own Client
	haveBest, haveOwn := false, false
	for _, c := range clients {
		if c.Server != server {
			continue
		}
		if chosen != "" && c.id() == chosen {
			return c, true
		}
		if inPsmux && c.Server == ownServer && c.Session == ownSession {
			if !haveOwn || c.Activity > own.Activity {
				own, haveOwn = c, true
			}
			continue
		}
		if !haveBest || c.Activity > best.Activity {
			best, haveBest = c, true
		}
	}
	if haveBest {
		return best, true
	}
	return own, haveOwn
}

var errPaneGone = errors.New("that pane has closed")

// currentPane looks the pane up again, because its number can have changed
// since the last refresh.
func currentPane(ctx context.Context, p *Pane) (*Pane, error) {
	panes, err := listPanes(ctx, p.Server)
	if err != nil {
		return nil, err
	}
	for _, q := range panes {
		if q.PID == p.PID && q.ID == p.ID && q.Session == p.Session {
			return q, nil
		}
	}
	return nil, errPaneGone
}

func focusArgs(p *Pane) []string {
	return []string{"select-window", "-t", p.windowTarget(), ";", "select-pane", "-t", p.Target()}
}

// focusPane makes the pane current within its session.
func focusPane(ctx context.Context, p *Pane) error {
	_, err := psmux(ctx, p.Server, focusArgs(p)...)
	return err
}

// switchClient shows the pane in the client's window. Its psmux calls run at
// the same time, because each takes long enough to notice.
func switchClient(ctx context.Context, c Client, p *Pane) error {
	port := sessionPort(c.Server, c.Session)
	if port == "" {
		_, err := psmux(ctx, p.Server, append(focusArgs(p), ";", "switch-client", "-c", c.Name, "-t", p.Session)...)
		return err
	}
	var focusErr error
	var wg sync.WaitGroup
	wg.Go(func() { focusErr = focusPane(ctx, p) })
	// Every session has a server process of its own, and only the one that has
	// the client can switch it. psmux asks the newest session, unless TMUX has
	// the port of another; -L would undo that.
	_, err := psmuxWith(ctx, []string{"TMUX=/tmp/psmux-0/" + cmp.Or(c.Server, "default") + "," + port + ",0"}, "",
		"switch-client", "-c", c.Name, "-t", p.Session)
	wg.Wait()
	return cmp.Or(focusErr, err)
}

// sessionPort is where the server process of a session listens, or "".
func sessionPort(server, session string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	name := session
	if server != "" {
		name = server + "__" + session
	}
	b, _ := os.ReadFile(filepath.Join(home, ".psmux", name+".port"))
	port := strings.TrimSpace(string(b))
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return ""
	}
	return port
}

// attachCommand opens the pane's session in this terminal.
func attachCommand(p *Pane) *exec.Cmd {
	return psmuxWindow(p.Server, "attach", "-t", p.Session)
}

// psmuxWindow is a psmux command that takes over this terminal.
func psmuxWindow(server string, args ...string) *exec.Cmd {
	cmd := exec.Command("psmux", psmuxArgs(server, args)...)
	cmd.Env = psmuxEnv()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}
