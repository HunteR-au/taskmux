package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/term"
)

// The dock is a private psmux server with one window and two panes: the list,
// and a psmux client attached to your real sessions. Choosing an agent
// switches that client, so agents are never moved.

const (
	dockPrefix  = "taskmux-dock-"
	dockSession = "dock"
	dockKey     = "M-a" // Alt+a: shows or hides the list. The only key we take.
)

var dockEdges = []string{"left", "top", "right", "bottom"}

// dockConf replaces your own psmux config on the private server. psmux cannot
// do without a prefix key, so it gets one that nobody presses, and yours goes
// to the real session. The server ends with its window.
const dockConf = `set -g prefix C-M-F12
unbind-key -a
set -g status off
set -g mouse on
set -g destroy-unattached on
`

// DockConfig is how the dock was left.
type DockConfig struct {
	Edge    string `json:"edge,omitempty"`
	Columns int    `json:"columns,omitempty"` // on the left or right
	Rows    int    `json:"rows,omitempty"`    // at the top or bottom
}

func (c DockConfig) withDefaults() DockConfig {
	if !slices.Contains(dockEdges, c.Edge) {
		c.Edge = "left"
	}
	if c.Columns <= 0 {
		c.Columns = 40
	}
	if c.Rows <= 0 {
		c.Rows = 10
	}
	return c
}

func stacked(edge string) bool   { return edge == "top" || edge == "bottom" }
func listFirst(edge string) bool { return edge == "left" || edge == "top" }

// runDock opens the dock in this terminal, and returns when it is closed.
func runDock(args []string) error {
	edge := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if edge, args = args[0], args[1:]; !slices.Contains(dockEdges, edge) {
			return fmt.Errorf("unknown edge %q; use left, right, top or bottom", edge)
		}
	}
	if _, _, _, err := parseListArgs(args); err != nil {
		return err // before the screen changes
	}
	if os.Getenv("PSMUX_SESSION") != "" {
		return errors.New("the dock needs a terminal of its own, outside psmux; your sessions appear inside it")
	}
	if edge != "" {
		if _, err := updateConfig(func(c *Config) { c.Dock.Edge = edge }); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := dataDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	conf := filepath.Join(dir, "dock.conf")
	if err := writeFile(conf, []byte(dockConf)); err != nil {
		return err
	}
	server := dockPrefix + strconv.Itoa(os.Getpid())
	cmd := psmuxWindow(server, append([]string{"-f", conf, "new-session", "-s", dockSession, "--", exe, "dock-list"}, args...)...)
	signal.Ignore(os.Interrupt) // Ctrl+C belongs to what is on screen
	err = cmd.Run()
	_, _ = psmux(context.Background(), server, "kill-server")
	if err != nil {
		return fmt.Errorf("psmux: %w", err)
	}
	return nil
}

// runDockList is the list inside the dock.
func runDockList(args []string) error {
	cfg, f, older, err := parseListArgs(args)
	if err != nil {
		return err
	}
	server, _, _ := ownClient()
	list := os.Getenv("TMUX_PANE")
	if !strings.HasPrefix(server, dockPrefix) || list == "" {
		return errors.New("use: taskmux dock")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	d := &dock{server: server, list: list, exe: exe, conf: cfg.Dock.withDefaults()}
	ctx := context.Background()
	err = (&model{cfg: cfg, filter: f, older: older, dock: d}).run()
	_, _ = psmux(ctx, server, "kill-server") // closes the other pane too
	return err
}

// runDockView is the other pane: a psmux client without the variables that
// would make psmux refuse to run inside psmux.
func runDockView(args []string) error {
	if len(args) != 1 && len(args) != 2 {
		return errors.New("use: taskmux dock")
	}
	p := &Pane{Session: args[0]}
	if len(args) == 2 {
		p.Server = args[1]
	}
	signal.Ignore(os.Interrupt)
	// Wait until the dock has given this pane its size, because an agent
	// redraws for every size it sees.
	for same, last := 0, [2]int{}; same < 6; same++ {
		w, h, _ := term.GetSize(os.Stdout.Fd())
		if now := [2]int{w, h}; now != last {
			same, last = 0, now
		}
		time.Sleep(50 * time.Millisecond)
	}
	return attachCommand(p).Run()
}

// dock controls the two panes. Its methods run in the background, one at a
// time.
type dock struct {
	server string
	list   string // our pane
	exe    string

	mu      sync.Mutex
	conf    DockConfig
	window  [2]int // size of the terminal when the panes were last arranged
	applied int    // size of the list then
	opened  bool   // something has been shown
}

// dockPane is a pane's place, in cells.
type dockPane struct {
	id         string
	pid        uint32
	window     [2]int
	left, top  int
	cols, rows int
	active     bool // has the keyboard
	zoomed     bool // one pane fills the window: the list is hidden
}

const dockFormat = "#{pane_id}|#{pane_pid}|#{window_width}|#{window_height}|#{pane_left}|#{pane_top}|#{pane_width}|#{pane_height}|#{pane_active}|#{window_zoomed_flag}"

func parseDockPanes(out string) []dockPane {
	var panes []dockPane
	for _, line := range strings.Fields(out) {
		f := strings.Split(line, "|")
		if len(f) != 10 {
			continue
		}
		n := make([]int, 9)
		ok := true
		for i := range n {
			v, err := strconv.Atoi(f[i+1])
			n[i], ok = v, ok && err == nil
		}
		if ok {
			panes = append(panes, dockPane{f[0], uint32(n[0]), [2]int{n[1], n[2]}, n[3], n[4], n[5], n[6], n[7] == 1, n[8] == 1})
		}
	}
	return panes
}

// panes returns the list's pane and the view, which is nil when closed.
func (d *dock) panes(ctx context.Context) (list, view *dockPane, err error) {
	out, err := psmux(ctx, d.server, "list-panes", "-t", dockSession, "-F", dockFormat)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range parseDockPanes(out) {
		if p.id == d.list {
			list = &p
		} else {
			view = &p
		}
	}
	if list == nil {
		return nil, nil, errors.New("cannot find the dock's own pane")
	}
	return list, view, nil
}

// wantedSize is the list's size along the edge, never more than 40% of
// the window, so that the agent keeps most of it.
func (c DockConfig) wantedSize(window [2]int) int {
	if stacked(c.Edge) {
		return max(4, min(c.Rows, window[1]*2/5))
	}
	return max(24, min(c.Columns, window[0]*2/5))
}

func (p dockPane) size(edge string) int {
	if stacked(edge) {
		return p.rows
	}
	return p.cols
}

const bigWeight = 30000

// sizeArgs gives the list an exact size. psmux 3.4.0 keeps sizes as weights
// and takes the number in resize-pane for one, so 40 would mean 40%. Making
// the view's weight huge leaves the list a weight of 1, and so a known total.
// Doing it this way round never squeezes the agent.
func sizeArgs(list, view string, edge string, size, window int) []string {
	flag := "-x"
	if stacked(edge) {
		flag = "-y"
	}
	// The border takes one cell. psmux rounds the first pane down and gives
	// the rest to the second, so round towards the pane that is first.
	cells := max(1, window-1)
	weight := (bigWeight + 1) * size / cells
	if listFirst(edge) {
		weight = ((bigWeight+1)*size + cells - 1) / cells
	}
	return []string{
		"resize-pane", "-t", view, flag, strconv.Itoa(bigWeight), ";",
		"resize-pane", "-t", list, flag, strconv.Itoa(max(1, weight)),
	}
}

// arrange puts the list on its edge with its size.
func (d *dock) arrange(ctx context.Context) error {
	list, view, err := d.panes(ctx)
	if err != nil || view == nil {
		return err
	}
	edge := d.conf.Edge
	var args []string
	add := func(a ...string) {
		if len(args) > 0 {
			args = append(args, ";")
		}
		args = append(args, a...)
	}
	if stacked(edge) != (list.left == view.left) {
		layout := "even-horizontal"
		if stacked(edge) {
			layout = "even-vertical"
		}
		add("select-layout", "-t", dockSession, layout)
	}
	if listFirst(edge) != (list.left+list.top < view.left+view.top) {
		add("swap-pane", "-d", "-s", list.id, "-t", view.id)
	}
	window := list.window[0]
	if stacked(edge) {
		window = list.window[1]
	}
	size := d.conf.wantedSize(list.window)
	if len(args) > 0 || list.size(edge) != size {
		add(sizeArgs(list.id, view.id, edge, size, window)...)
		// Changing the layout can move the keyboard to the other pane.
		if list.active {
			add("select-pane", "-t", list.id)
		} else {
			add("select-pane", "-t", view.id)
		}
		if _, err := psmux(ctx, d.server, args...); err != nil {
			return err
		}
		if list, view, err = d.panes(ctx); err != nil || view == nil {
			return err
		}
		if off := list.size(edge) - size; off < -2 || off > 2 {
			// Another psmux version, which takes the number as it is.
			plain := sizeArgs(list.id, view.id, edge, size, window)[6:]
			plain[len(plain)-1] = strconv.Itoa(size)
			if _, err := psmux(ctx, d.server, plain...); err != nil {
				return err
			}
			if list, _, err = d.panes(ctx); err != nil {
				return err
			}
		}
	}
	d.window, d.applied = list.window, list.size(edge)
	return nil
}

// keyArgs makes the key go from the agent to the list, and from the list to
// the agent with the list hidden. Going to a hidden pane shows it again.
func keyArgs(list, view string) []string {
	return []string{
		"bind-key", "-n", dockKey, "if-shell", "-F", "#{==:#{pane_id}," + list + "}",
		"select-pane -t " + view + " ; resize-pane -Z -t " + view,
		"select-pane -t " + list,
	}
}

// settle runs when our pane has changed size. After a change of the terminal
// the list gets its size back; otherwise you dragged the border, and the new
// size is kept.
func (d *dock) settle(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	list, view, err := d.panes(ctx)
	if err != nil || view == nil || list.zoomed {
		return err
	}
	if list.window != d.window {
		return d.arrange(ctx)
	}
	if size := list.size(d.conf.Edge); size != d.applied {
		if err := d.save(size); err != nil {
			return err
		}
		if d.conf.wantedSize(list.window) != size { // dragged too far
			if err := d.save(d.conf.wantedSize(list.window)); err != nil {
				return err
			}
			return d.arrange(ctx)
		}
		d.applied = size
	}
	return nil
}

func (d *dock) save(size int) error {
	if stacked(d.conf.Edge) {
		d.conf.Rows = size
	} else {
		d.conf.Columns = size
	}
	conf := d.conf
	_, err := updateConfig(func(c *Config) { c.Dock = conf })
	return err
}

// move puts the list on another edge. An empty edge means the next one round.
func (d *dock) move(ctx context.Context, edge string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if edge == "" {
		edge = dockEdges[(slices.Index(dockEdges, d.conf.Edge)+1)%len(dockEdges)]
	}
	d.conf.Edge = edge
	conf := d.conf
	if _, err := updateConfig(func(c *Config) { c.Dock = conf }); err != nil {
		return err
	}
	return d.arrange(ctx)
}

// grow makes the list larger or smaller.
func (d *dock) grow(ctx context.Context, by int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	list, view, err := d.panes(ctx)
	if err != nil || view == nil {
		return err
	}
	if !stacked(d.conf.Edge) {
		by *= 4
	}
	if err := d.save(d.conf.wantedSize(list.window) + by); err != nil {
		return err
	}
	if err := d.save(d.conf.wantedSize(list.window)); err != nil { // within the limits
		return err
	}
	return d.arrange(ctx)
}

// show brings a pane of a real session into view, and moves the keyboard
// there if focus is set.
func (d *dock) show(ctx context.Context, s *Session, focus bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.Pane == nil {
		return notInPane(s)
	}
	p, err := currentPane(ctx, s.Pane)
	if err != nil {
		return err
	}
	_, view, err := d.panes(ctx)
	if err != nil {
		return err
	}
	done := false
	if view != nil {
		if c, ok := viewClient(ctx, p.Server, view.pid); ok {
			if err := switchClient(ctx, c, p); err != nil {
				return err
			}
			done = true
		}
	}
	if !done {
		if err := focusPane(ctx, p); err != nil {
			return err
		}
		if view, err = d.open(ctx, p.Server, p.Session, view); err != nil {
			return err
		}
	}
	d.opened = true
	if focus {
		_, err = psmux(ctx, d.server, "select-pane", "-t", view.id)
	}
	return err
}

// fill gives the list the whole window, or puts it back on its edge.
func (d *dock) fill(ctx context.Context, whole bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	list, view, err := d.panes(ctx)
	if err != nil || view == nil || list.zoomed == whole {
		return err
	}
	_, err = psmux(ctx, d.server, "resize-pane", "-Z", "-t", list.id)
	return err
}

// open attaches the view to a session, replacing the old view: a client
// cannot move to another server.
func (d *dock) open(ctx context.Context, server, session string, old *dockPane) (*dockPane, error) {
	if old != nil {
		if _, err := psmux(ctx, d.server, "kill-pane", "-t", old.id); err != nil {
			return nil, err
		}
	}
	args := []string{"split-window", "-d", "-h", "-t", d.list, "--", d.exe, "dock-view", session}
	if server != "" { // psmux loses empty arguments
		args = append(args, server)
	}
	if _, err := psmux(ctx, d.server, args...); err != nil {
		return nil, err
	}
	if err := d.arrange(ctx); err != nil {
		return nil, err
	}
	bound := false
	for range 50 {
		_, view, err := d.panes(ctx)
		if err != nil {
			return nil, err
		}
		if view == nil {
			break
		}
		if !bound { // every view is a new pane
			if _, err := psmux(ctx, d.server, keyArgs(d.list, view.id)...); err != nil {
				return nil, err
			}
			bound = true
		}
		if _, ok := viewClient(ctx, server, view.pid); ok {
			return view, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("psmux could not open session %s", session)
}

// viewClient finds the client that runs in the view.
func viewClient(ctx context.Context, server string, pid uint32) (Client, bool) {
	clients, err := listClients(ctx, server)
	if err != nil {
		return Client{}, false
	}
	table, err := processes()
	if err != nil {
		return Client{}, false
	}
	for _, c := range clients {
		if c.PID != 0 && isUnder(table, c.PID, pid) {
			return c, true
		}
	}
	return Client{}, false
}

// begin fills the view when the dock opens: with the agent that needs you
// most, otherwise with the psmux session used last.
func (d *dock) begin(ctx context.Context, l Listing, snap Snapshot) error {
	d.mu.Lock()
	opened := d.opened
	d.mu.Unlock()
	if opened {
		return nil
	}
	for _, s := range l.Rows() {
		if s.Pane != nil {
			return d.show(ctx, s, false)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var last Client
	for _, c := range snap.Clients {
		if last.Session == "" || c.Activity > last.Activity {
			last = c
		}
	}
	if last.Session == "" {
		if len(snap.panes) == 0 {
			return nil // try again at the next refresh
		}
		last = Client{Server: snap.panes[0].Server, Session: snap.panes[0].Session}
	}
	d.opened = true
	_, err := d.open(ctx, last.Server, last.Session, nil)
	return err
}
