// Package ui is the interactive list and the dock.
package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/config"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/ui/style"
	"taskmux/internal/worktree"
)

const (
	refreshEvery = 3 * time.Second
	reportEvery  = 500 * time.Millisecond
	doubleClick  = 400 * time.Millisecond
)

type mode int

const (
	ModeList mode = iota
	ModeFilter
	modeHide
	ModeHelp
	ModeFinish
	ModeNew
)

type (
	snapshotMsg discover.Snapshot
	refreshMsg  struct{}
	ReportedMsg []*session.Session
	clockMsg    time.Time
	WentMsg     struct {
		Name   string
		client psmux.Client
		Err    error
	}
	attachMsg struct {
		pane *psmux.Pane
		err  error
	}
	detachedMsg struct{ err error }
	settleMsg   int                 // our size has not changed for a moment
	dockedMsg   struct{ err error } // the dock was rearranged
	EditedMsg   struct {
		Name string      // the editor, and what is open in it
		Pane *psmux.Pane // where it is, when that is a psmux window
		Err  error
	}
	diffedMsg struct {
		none string
		err  error
	}
)

// item is one line of the list: a group header or a session.
type item struct {
	group   *config.Group
	session *session.Session
	num     int
}

// stop reports whether the selection can rest on this line. Headers count
// only when folded, so that they can be unfolded again.
func (it item) stop(folded bool) bool { return it.session != nil || folded }

func (it item) key() string {
	if it.session != nil {
		return "s/" + it.session.RowKey()
	}
	return "g/" + it.group.Status.String()
}

type Model struct {
	Cfg    *config.Config
	Older  string // --older-than, which outranks the config file
	Filter config.Filter
	Now    func() time.Time
	Dock   *Dock // set in the dock
	Pick   bool  // close after choosing

	Snap    discover.Snapshot
	loaded  bool
	Listing config.Listing
	items   []item

	Selected string // key of the selected item, so refreshes cannot move it
	SelIndex int    // where it was, for when it disappears
	top      int    // first visible line

	Mode      mode
	Message   string
	IsError   bool
	chosen    string // client picked with t; empty means the last used one
	undo      []config.Rule
	Width     int
	Height    int
	lastClick time.Time
	clickKey  string
	resizes   int
	Own       string // the client that pick was started in
	Finishing *git.Checkout
	hiding    *session.Session // the one that x asked about, wherever the selection is by now
	Form      *workForm
	after     string       // to say once the new work is on screen
	going     sync.Mutex   // one switch at a time
	turn      atomic.Int64 // counts them, so that the last one wins
}

func (m *Model) Run() error {
	m.Now, m.Width, m.Height = time.Now, 80, 24
	discover.ForgetSeen(time.Now())
	_, err := tea.NewProgram(m).Run()
	return err
}

func refresh() tea.Msg { return snapshotMsg(discover.Collect(context.Background())) }

func clock() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockMsg(t) })
}

// reports picks up agents that report to us, which is much quicker than a
// full refresh.
func reports() tea.Cmd {
	return tea.Tick(reportEvery, func(time.Time) tea.Msg { return ReportedMsg(report.CollectReported()) })
}

func (m *Model) Init() tea.Cmd { return tea.Batch(refresh, clock(), reports()) }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.Width, m.Height = msg.Width, msg.Height
		m.scroll()
		if m.Dock != nil {
			m.resizes++
			n := settleMsg(m.resizes)
			return m, tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return n })
		}
	case settleMsg:
		if int(msg) == m.resizes {
			return m, m.docked((*Dock).settle)
		}
	case dockedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		}
	case clockMsg:
		m.rebuild() // a session can pass the idle cutoff between refreshes
		return m, clock()
	case refreshMsg:
		return m, refresh
	case ReportedMsg:
		m.Snap.SetReported(msg)
		m.rebuild()
		return m, reports()
	case snapshotMsg:
		m.ApplySnapshot(discover.Snapshot(msg))
		again := tea.Tick(refreshEvery, func(time.Time) tea.Msg { return refreshMsg{} })
		if m.Dock != nil && m.loaded {
			var rows []*session.Session
			for _, s := range m.Listing.Rows() {
				rows = append(rows, frozen(s))
			}
			snap := m.Snap
			return m, tea.Batch(again, m.docked(func(d *Dock, ctx context.Context) error { return d.begin(ctx, rows, snap) }))
		}
		return m, again
	case WentMsg:
		if msg.Err != nil {
			m.fail(msg.Err)
		} else if m.Pick {
			return m, tea.Quit
		} else {
			text := "Showing " + msg.Name
			if m.after != "" {
				text += "; " + m.after
			}
			m.say(text)
			m.after = ""
		}
	case attachMsg:
		if msg.err != nil {
			m.fail(msg.err)
			return m, nil
		}
		return m, tea.ExecProcess(psmux.AttachCommand(msg.pane), func(err error) tea.Msg { return detachedMsg{err} })
	case detachedMsg:
		if msg.err != nil {
			m.fail(fmt.Errorf("psmux attach: %w", msg.err))
		} else if m.Pick {
			return m, tea.Quit
		}
	case ScreenMsg:
		return m, tea.Exec(msg.cmd, msg.Done)
	case WorkedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		}
		return m, m.besides()
	case MadeMsg:
		return m, m.Made(msg)
	case EditedMsg:
		switch {
		case msg.Err != nil:
			m.fail(msg.Err)
		case msg.Pane != nil:
			return m, m.GoTo(&session.Session{Name: msg.Name, Pane: msg.Pane})
		case m.Pick:
			return m, tea.Quit
		default:
			m.say("Opened " + msg.Name)
		}
	case diffedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		} else if msg.none != "" {
			m.say(msg.none)
		}
		return m, m.besides()
	case tea.MouseWheelMsg:
		if m.Mode == ModeNew || m.Mode == ModeFinish {
			return m, nil
		}
		if msg.Button == tea.MouseWheelUp {
			m.move(-1)
		} else if msg.Button == tea.MouseWheelDown {
			m.move(1)
		}
	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())
	case tea.PasteMsg:
		if m.Mode == ModeFilter {
			m.setText(m.Filter.Text + platform.Clean(msg.Content))
		} else if m.Mode == ModeNew {
			m.Form.add(msg.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *Model) ApplySnapshot(s discover.Snapshot) {
	if s.ClaudeFailed {
		// Keep the last good rows; the warning says why they are old.
		for _, old := range m.Snap.Sessions {
			if old.Agent == "claude" && !old.Found {
				s.Sessions = append(s.Sessions, old)
			}
		}
		s.SetReported(s.Reported)
	}
	m.Snap = s
	if m.Pick {
		m.Own = psmux.ThisWindow(s.Clients)
	}
	m.loaded = m.loaded || !s.ClaudeFailed || len(s.Sessions) > 0
	if cfg, err := config.LoadWithCutoff(m.Older); err == nil {
		m.Cfg = cfg
	} else {
		m.fail(err)
	}
	m.rebuild()
}

// rebuild regroups the sessions and keeps the selection on the same one.
func (m *Model) rebuild() {
	m.Listing = config.BuildListing(m.Snap.Rows(), m.Cfg, m.Filter, m.Now())
	session.Counts.Update(m.Listing.Rows()) // shown at a later tick of the clock
	session.Counts.Fill(m.Listing.Rows())
	m.items = m.items[:0]
	n := 0
	for i := range m.Listing.Groups {
		g := &m.Listing.Groups[i]
		m.items = append(m.items, item{group: g})
		if m.Cfg.IsFolded(g.Status) {
			continue
		}
		for _, s := range g.Rows {
			n++
			m.items = append(m.items, item{group: g, session: s, num: n})
		}
	}
	index := -1
	for i, it := range m.items {
		if it.key() == m.Selected && m.canStop(i) {
			index = i
		}
	}
	if index < 0 {
		index = m.nearestStop(m.SelIndex)
	}
	m.selectIndex(index)
}

func (m *Model) canStop(i int) bool {
	return i >= 0 && i < len(m.items) && m.items[i].stop(m.Cfg.IsFolded(m.items[i].group.Status))
}

func (m *Model) nearestStop(i int) int {
	for d := 0; d <= len(m.items); d++ {
		if m.canStop(i + d) {
			return i + d
		}
		if m.canStop(i - d) {
			return i - d
		}
	}
	return -1
}

func (m *Model) selectIndex(i int) {
	if i < 0 || i >= len(m.items) {
		m.Selected, m.SelIndex = "", 0
	} else {
		m.Selected, m.SelIndex = m.items[i].key(), i
	}
	m.scroll()
}

// Current is the selected session, or nil when a folded header is selected.
func (m *Model) Current() *session.Session {
	if m.SelIndex < len(m.items) && m.items[m.SelIndex].key() == m.Selected {
		return m.items[m.SelIndex].session
	}
	return nil
}

func (m *Model) move(step int) {
	for i := m.SelIndex + step; i >= 0 && i < len(m.items); i += step {
		if m.canStop(i) {
			m.selectIndex(i)
			return
		}
	}
}

func (m *Model) moveGroup(step int) {
	if len(m.items) == 0 {
		return
	}
	var firsts []int // first stop of each group
	at := 0
	for i, it := range m.items {
		if it.session == nil {
			if m.canStop(i) {
				firsts = append(firsts, i)
			} else {
				firsts = append(firsts, i+1)
			}
		}
		if i == m.SelIndex {
			at = len(firsts) - 1
		}
	}
	m.selectIndex(firsts[(at+step+len(firsts))%len(firsts)])
}

func (m *Model) listHeight() int { return max(1, m.Height-2) }

func (m *Model) scroll() {
	h := m.listHeight()
	if m.SelIndex < m.top {
		m.top = m.SelIndex
		if m.top > 0 && m.items[m.top-1].session == nil {
			m.top-- // show the group's header too
		}
	}
	if m.SelIndex >= m.top+h {
		m.top = m.SelIndex - h + 1
	}
	m.top = max(0, min(m.top, len(m.items)-h))
}

func (m *Model) say(s string)   { m.Message, m.IsError = s, false }
func (m *Model) fail(err error) { m.Message, m.IsError = platform.Clean(err.Error()), true }

func (m *Model) setText(s string) {
	m.Filter.Text = s
	m.rebuild()
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	switch m.Mode {
	case ModeHelp:
		m.Mode = ModeList
		return nil
	case ModeFilter:
		switch k {
		case "esc":
			m.Mode = ModeList
			m.setText("")
		case "enter":
			m.Mode = ModeList
		case "backspace":
			if r := []rune(m.Filter.Text); len(r) > 0 {
				m.setText(string(r[:len(r)-1]))
			}
		case "up":
			m.move(-1)
		case "down":
			m.move(1)
		default:
			if msg.Text != "" {
				m.setText(m.Filter.Text + clean2(msg.Text))
			}
		}
		return nil
	case modeHide:
		m.Mode = ModeList
		s := m.hiding
		if m.hiding = nil; s != nil {
			switch k {
			case "s":
				m.hide(config.Rule{Session: s.Key(), Label: s.Name})
			case "f":
				if s.Cwd != "" {
					m.hide(config.Rule{Cwd: s.Cwd})
				}
			case "a":
				if s.Agent != "" {
					m.hide(config.Rule{Agent: s.Agent})
				}
			}
		}
		return nil
	case ModeFinish:
		return m.finishKey(k)
	case ModeNew:
		return m.formKey(msg)
	}

	m.Message, m.after = "", ""
	if m.Dock != nil {
		if cmd, ok := m.DockKey(k); ok {
			return cmd
		}
	}
	switch k {
	case "q":
		return tea.Quit
	case "esc":
		if m.Pick && m.Filter.Text == "" {
			return tea.Quit
		}
		m.setText("")
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "home":
		m.selectIndex(m.nearestStop(0))
	case "end":
		m.selectIndex(m.nearestStop(len(m.items) - 1))
	case "tab":
		m.moveGroup(1)
	case "shift+tab":
		m.moveGroup(-1)
	case "enter":
		if m.Current() == nil && m.Selected != "" {
			m.fold()
			return nil
		}
		return m.GoTo(m.Current())
	case "right":
		if m.Dock != nil {
			return m.show(m.Current(), false)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		for i, it := range m.items {
			if it.session != nil && it.num == int(k[0]-'0') {
				m.selectIndex(i)
				return m.GoTo(it.session)
			}
		}
	case "n":
		s := NextWaiting(m.Listing)
		if s == nil {
			m.say("No agent needs you or is ready")
			return nil
		}
		for i, it := range m.items {
			if it.session == s {
				m.selectIndex(i)
			}
		}
		return m.GoTo(s)
	case "d":
		return m.diff(m.Current())
	case "v":
		return m.edit(m.Current())
	case "w":
		m.startForm()
	case "f":
		if m.Finishing = m.worktreeOf(m.Current()); m.Finishing != nil {
			m.Mode = ModeFinish
		}
	case "D":
		if tree := m.worktreeOf(m.Current()); tree != nil {
			return m.command(tree, "drop") // asks first
		}
	case "o":
		if m.Dock == nil && !m.Pick {
			return m.openHere(m.Current())
		}
	case "t":
		if m.Dock == nil && !m.Pick {
			m.nextClient()
		}
	case "space":
		m.fold()
	case "/":
		m.Mode = ModeFilter
	case "a":
		m.Filter.All = !m.Filter.All
		m.rebuild()
	case "x":
		if s := m.Current(); s != nil && s.Hidden != "" {
			m.unhide(s)
		} else if s != nil {
			m.Mode, m.hiding = modeHide, s
		}
	case "u":
		if len(m.undo) == 0 {
			m.say("Nothing to undo")
			return nil
		}
		last := m.undo[len(m.undo)-1]
		if m.change(func(c *config.Config) { c.RemoveRules(func(r config.Rule) bool { return r == last }) }) {
			m.undo = m.undo[:len(m.undo)-1]
			m.say("No longer hiding " + last.String())
		}
	case "?":
		m.Mode = ModeHelp
	}
	return nil
}

// clean2 is clean for typed text, where a lone space matters.
func clean2(s string) string {
	if s == " " {
		return s
	}
	return platform.Clean(s)
}

// frozen is a copy of a session for work in the background. The list goes on
// changing the one it has, at every refresh.
func frozen(s *session.Session) *session.Session {
	c := *s
	return &c
}

func (m *Model) GoTo(s *session.Session) tea.Cmd {
	if s == nil {
		return nil
	}
	if m.Dock != nil {
		return m.show(s, true)
	}
	s = frozen(s)
	clients, chosen, pick := m.Snap.Clients, m.chosen, m.Pick
	if pick {
		if chosen = m.Own; m.OutOfReach(s) {
			m.fail(errors.New(s.Label() + " is on another psmux server, which this window cannot show"))
			return nil
		}
	}
	turn := m.turn.Add(1)
	return func() tea.Msg {
		m.going.Lock()
		defer m.going.Unlock()
		if m.turn.Load() != turn {
			return nil // you have chosen another one since
		}
		ctx := context.Background()
		c, err := GoTo(ctx, s, clients, chosen, !pick)
		if errors.Is(err, ErrNoClient) {
			p, err := preparePane(ctx, s)
			return attachMsg{p, err}
		}
		return WentMsg{s.Label(), c, err}
	}
}

// OutOfReach reports that pick was started in a psmux window that belongs to
// another server than the session.
func (m *Model) OutOfReach(s *session.Session) bool {
	server, _, _ := strings.Cut(m.Own, "\x00")
	return m.Pick && m.Own != "" && s != nil && s.Pane != nil && s.Pane.Server != server
}

// docked runs one of the dock's methods in the background.
func (m *Model) docked(f func(*Dock, context.Context) error) tea.Cmd {
	d := m.Dock
	return func() tea.Msg { return dockedMsg{f(d, context.Background())} }
}

// show puts an agent in the rest of the dock.
func (m *Model) show(s *session.Session, focus bool) tea.Cmd {
	if s == nil {
		return nil
	}
	d, s := m.Dock, frozen(s)
	return func() tea.Msg {
		err := d.show(context.Background(), s, focus)
		if err == nil {
			discover.MarkSeen(s, time.Now())
		}
		return WentMsg{Name: s.Label(), Err: err}
	}
}

func (m *Model) DockKey(k string) (tea.Cmd, bool) {
	to := map[string]string{"alt+shift+left": "left", "alt+shift+right": "right", "alt+shift+up": "top", "alt+shift+down": "bottom", "e": ""}
	if edge, ok := to[k]; ok {
		return m.docked(func(d *Dock, ctx context.Context) error { return d.move(ctx, edge) }), true
	}
	by := map[string]int{"+": 1, "=": 1, "-": -1}[k]
	if by == 0 {
		return nil, false
	}
	return m.docked(func(d *Dock, ctx context.Context) error { return d.grow(ctx, by) }), true
}

// diff shows what changed where the session works.
func (m *Model) diff(s *session.Session) tea.Cmd {
	if s == nil {
		return nil
	}
	if s.Tree == nil {
		m.fail(errors.New(s.Label() + " does not work in a git repo"))
		return nil
	}
	v := &worktree.DiffView{Tree: s.Tree, Stay: true}
	return m.onScreen(v, func(err error) tea.Msg { return diffedMsg{v.None, err} })
}

// edit opens the checkout that the session works in, in the editor from the
// settings.
func (m *Model) edit(s *session.Session) tea.Cmd {
	if s == nil {
		return nil
	}
	tree, editor := s.Tree, m.Cfg.Editor.Editor()
	switch {
	case tree == nil:
		m.fail(errors.New(s.Label() + " does not work in a git repo"))
		return nil
	case editor == nil:
		path, _ := config.ConfigPath()
		m.fail(errors.New(`No editor yet. Put "editor": {"name": "helix"} (or vim, vscode) in ` + path))
		return nil
	}
	// In a distro of WSL when the checkout is there, or the agent is and can
	// reach it.
	mount := ""
	if look := m.Snap.WSL[s.WSL]; look != nil {
		mount = look.Mount
	}
	place := worktree.PlaceEditor(m.Cfg.Editor, tree, s.WSL, mount)
	if m.Cfg.Editor.Inline() {
		v := &worktree.EditorView{Tree: tree, Editor: editor, Place: place}
		return m.onScreen(v, func(err error) tea.Msg { return WorkedMsg{err} })
	}
	name := editor.Name + " in " + tree.Branch
	if place.Distro != "" {
		name += " (" + place.String() + ")"
	}
	if !editor.Terminal {
		m.say("Opening " + name)
		return func() tea.Msg {
			return EditedMsg{Name: name, Err: worktree.OpenOwnWindow(context.Background(), tree, editor, place)}
		}
	}
	switch {
	case s.Pane == nil:
		m.fail(errors.New(s.Label() + ` is not in psmux, so there is no place for a window; "open": "inline" works here`))
		return nil
	case m.OutOfReach(s):
		m.fail(errors.New(s.Label() + " is on another psmux server, which this window cannot show"))
		return nil
	}
	beside, distros := s.Pane, m.Snap.WSL
	return func() tea.Msg {
		p, err := worktree.OpenEditorWindow(context.Background(), tree, editor, place, beside, distros)
		return EditedMsg{name, p, err}
	}
}

// openHere shows the session in this window until you detach.
func (m *Model) openHere(s *session.Session) tea.Cmd {
	if s == nil {
		return nil
	}
	s = frozen(s)
	return func() tea.Msg {
		p, err := preparePane(context.Background(), s)
		return attachMsg{p, err}
	}
}

func preparePane(ctx context.Context, s *session.Session) (*psmux.Pane, error) {
	if s.Pane == nil {
		return nil, notInPane(s)
	}
	p, err := psmux.CurrentPane(ctx, s.Pane)
	if err != nil {
		return nil, err
	}
	if server, session, ok := psmux.OwnClient(); ok && server == p.Server && session == p.Session {
		return nil, errors.New(s.Label() + " is in the psmux session you are using now")
	}
	if err := psmux.FocusPane(ctx, p); err != nil {
		return nil, err
	}
	discover.MarkSeen(s, time.Now())
	return p, nil
}

// nextClient steps through: last used, then each psmux window in turn.
func (m *Model) nextClient() {
	if len(m.Snap.Clients) == 0 {
		m.say("No psmux window is open")
		return
	}
	at := -1
	for i, c := range m.Snap.Clients {
		if c.ID() == m.chosen {
			at = i
		}
	}
	if at+1 < len(m.Snap.Clients) {
		m.chosen = m.Snap.Clients[at+1].ID()
	} else {
		m.chosen = ""
	}
}

func (m *Model) fold() {
	if m.SelIndex >= len(m.items) {
		return
	}
	st := m.items[m.SelIndex].group.Status
	header := item{group: &config.Group{Status: st}}.key()
	if m.change(func(c *config.Config) { c.ToggleFold(st) }) && m.Cfg.IsFolded(st) {
		m.Selected = header
		m.rebuild()
	}
}

func (m *Model) hide(r config.Rule) {
	if m.change(func(c *config.Config) { c.AddRule(r) }) {
		m.undo = append(m.undo, r)
		m.say("Hiding " + r.String() + " (u to undo)")
	}
}

func (m *Model) unhide(s *session.Session) {
	n := 0
	if !m.change(func(c *config.Config) {
		c.RemoveRules(func(r config.Rule) bool {
			if r.Match(s) {
				n++
				return true
			}
			return false
		})
	}) {
		return
	}
	if n == 0 {
		m.say("Hidden because it is " + s.Hidden)
		return
	}
	m.say(fmt.Sprintf("Removed %d hide rule(s) for %s", n, s.Label()))
}

func (m *Model) change(f func(*config.Config)) bool {
	_, err := config.UpdateConfig(f)
	if err == nil {
		m.Cfg, err = config.LoadWithCutoff(m.Older)
	}
	if err != nil {
		m.fail(err)
		if m.Cfg == nil {
			m.Cfg = &config.Config{}
		}
		return false
	}
	m.rebuild()
	return true
}

func (m *Model) click(ms tea.Mouse) tea.Cmd {
	i := m.top + ms.Y
	if m.Mode != ModeList || ms.Button != tea.MouseLeft || ms.Y >= m.listHeight() || i >= len(m.items) {
		return nil
	}
	it := m.items[i]
	if it.session == nil {
		m.SelIndex = i
		m.Selected = it.key()
		m.fold()
		return nil
	}
	double := it.key() == m.clickKey && m.Now().Sub(m.lastClick) < doubleClick
	m.clickKey, m.lastClick = it.key(), m.Now()
	m.selectIndex(i)
	if double {
		m.clickKey = ""
		return m.GoTo(it.session)
	}
	return nil
}

const dockHelp = `Enter      go to it
Right      show, stay here
Alt+a      hide or show the list
1-9        go to that row
n          go to longest waiting
w          new work
d          show changes
v          open in your editor
f          finish: merge or PR
D          drop without merging
Tab        next group
Space      fold group
/          filter
x u        hide, undo
a          show hidden
e          next edge
Alt+Shift+arrow  that edge
+ -        resize
q          close the dock

Press any key to go back.`

const helpText = `Up Down j k   move              /   filter
1-9           go to that row    x   hide (or unhide)
Enter         go to selected    u   undo last hide
n             go to longest     a   show hidden
              waiting           o   open in this window
Tab           next group        t   choose which psmux
Space         fold group            window to switch
w             new work          f   finish: merge, or
d             show changes          pull request
v             open in your      D   drop without merging
              editor            q   quit

Press any key to go back.`

func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "taskmux"
	if n := m.needsCount(); n > 0 {
		v.WindowTitle = fmt.Sprintf("(%d) taskmux", n)
	}
	return v
}

func (m *Model) help() []string {
	if m.Dock == nil {
		return strings.Split(helpText, "\n")
	}
	lines := strings.Split(dockHelp, "\n")
	if len(lines) <= m.listHeight() || m.Width < 80 {
		return lines
	}
	// Side by side, for a low dock.
	rows := max(1, min(m.listHeight(), len(lines)))
	out := make([]string, rows)
	for i, l := range lines {
		out[i%rows] += fmt.Sprintf("%-36s", l)
	}
	return out
}

func (m *Model) needsCount() int {
	for _, g := range m.Listing.Groups {
		if g.Status == session.NeedsYou {
			return len(g.Rows)
		}
	}
	return 0
}

func (m *Model) Render() string {
	width := min(m.Width, MaxWidth)
	h := m.listHeight()
	var lines []string
	switch {
	case m.Mode == ModeHelp:
		lines = m.help()
	case m.Mode == ModeNew:
		lines = m.renderForm(width, h)
	case !m.loaded && m.Snap.ClaudeFailed:
		lines = []string{"Could not read any agent."}
	case !m.loaded:
		lines = []string{"Looking for agents..."}
	case len(m.items) == 0:
		lines = []string{"No agents to show."}
	default:
		now, show := m.Now(), ExtrasOf(m.Listing.Rows())
		for i := m.top; i < len(m.items) && i < m.top+h; i++ {
			it := m.items[i]
			sel := it.key() == m.Selected
			if it.session == nil {
				lines = append(lines, RenderHeader(*it.group, m.Width, m.Cfg.IsFolded(it.group.Status), sel))
			} else {
				row := RenderRow(it.session, it.num, width, sel, now, show)
				if sel && m.Width > width {
					row += style.Cell{Width: m.Width - width}.Render(style.Select)
				}
				lines = append(lines, row)
			}
		}
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	lines = append(lines, m.statusLine(), m.keyLine())
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.Width, "…")
	}
	return strings.Join(lines[:min(len(lines), max(1, m.Height))], "\n")
}

func (m *Model) statusLine() string {
	grey := lipgloss.NewStyle().Foreground(style.Dim)
	red := lipgloss.NewStyle().Foreground(style.Red)
	// A hidden session that needs you is said first, whatever else there is
	// to say, so that it is not cut off either.
	needs := ""
	if m.Listing.HiddenNeeds > 0 {
		needs = hiddenText(m.Listing) + grey.Render(" · ")
	}
	if m.Message != "" {
		if m.IsError {
			return needs + red.Render("! "+m.Message)
		}
		return needs + m.Message
	}
	if len(m.Snap.Warnings) > 0 {
		return needs + red.Render("! "+m.Snap.Warnings[0])
	}
	var parts []string
	if h := hiddenText(m.Listing); h != "" {
		parts = append(parts, h)
	}
	if m.Filter.Text != "" && m.Mode != ModeFilter {
		parts = append(parts, "filter: "+m.Filter.Text)
	}
	if hint := connect.SetupHint(m.Current()); hint != "" {
		parts = append(parts, hint)
	} else {
		parts = append(parts, grey.Render(m.clientText()))
	}
	return strings.Join(parts, grey.Render(" · "))
}

// clientText names the psmux window that Enter would switch.
func (m *Model) clientText() string {
	if m.Dock != nil {
		return "Alt+a hides or shows this list"
	}
	if len(m.Snap.Clients) == 0 {
		return "no psmux window open: Enter opens here"
	}
	server := m.Snap.Clients[0].Server
	if s := m.Current(); s != nil && s.Pane != nil {
		server = s.Pane.Server
	}
	if m.OutOfReach(m.Current()) {
		return "on another psmux server"
	}
	if m.Pick && m.Own != "" {
		return "switches this window"
	}
	for _, c := range m.Snap.Clients {
		// A window on another psmux server cannot show this one.
		if c.ID() == m.chosen && c.Server == server {
			return "switches: " + platform.Clean(c.Session) + " (chosen)"
		}
	}
	ownServer, ownSession, in := psmux.OwnClient()
	c, ok := psmux.ChooseClient(m.Snap.Clients, server, "", ownServer, ownSession, in)
	if !ok {
		return "Enter opens here"
	}
	return "switches: " + platform.Clean(c.Session)
}

func (m *Model) keyLine() string {
	grey := lipgloss.NewStyle().Foreground(style.Dim)
	switch m.Mode {
	case ModeFinish:
		if m.Width < 60 {
			return "m merge · p pull request · Esc"
		}
		return fmt.Sprintf("Finish %s: m merge it · p pull request · any other key cancels", platform.Clean(m.Finishing.Branch))
	case ModeNew:
		return grey.Render(KeysThatFit(m.Width, "Enter start", "Tab next line", "Space tick", "Esc cancel"))
	case ModeFilter:
		return "/" + m.Filter.Text + "█"
	case modeHide:
		s := m.hiding
		if s == nil {
			return ""
		}
		name := platform.Clean(s.Label())
		if s.Status == session.NoAgent {
			return fmt.Sprintf("Hide %s: s this worktree · f folder %s · any other key cancels", name, filepath.Base(s.Cwd))
		}
		return fmt.Sprintf("Hide %s: s this session · f folder %s · a all %s · any other key cancels", name, filepath.Base(s.Cwd), s.Agent)
	}
	if m.Width < 60 {
		return grey.Render("Enter go · n next · ? help")
	}
	if m.Pick {
		return grey.Render(KeysThatFit(m.Width, "Enter go", "n next waiting", "w new work", "d changes", "v editor", "f finish", "x hide", "/ filter", "Esc close", "? help"))
	}
	if m.Dock != nil {
		return grey.Render(KeysThatFit(m.Width, "Enter go", "Right show", "n next waiting", "w new work", "d changes", "v editor", "f finish", "e edge", "? help", "q close"))
	}
	return grey.Render(KeysThatFit(m.Width, "Enter go", "n next waiting", "w new work", "d changes", "v editor", "f finish", "x hide", "/ filter", "? help", "q quit"))
}
