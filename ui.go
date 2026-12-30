package main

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
)

const (
	refreshEvery = 3 * time.Second
	reportEvery  = 500 * time.Millisecond
	doubleClick  = 400 * time.Millisecond
)

type mode int

const (
	modeList mode = iota
	modeFilter
	modeHide
	modeHelp
	modeFinish
	modeNew
)

type (
	snapshotMsg Snapshot
	refreshMsg  struct{}
	reportedMsg []*Session
	clockMsg    time.Time
	wentMsg     struct {
		name   string
		client Client
		err    error
	}
	attachMsg struct {
		pane *Pane
		err  error
	}
	detachedMsg struct{ err error }
	settleMsg   int                 // our size has not changed for a moment
	dockedMsg   struct{ err error } // the dock was rearranged
	diffedMsg   struct {
		none string
		err  error
	}
)

// item is one line of the list: a group header or a session.
type item struct {
	group   *Group
	session *Session
	num     int
}

// stop reports whether the selection can rest on this line. Headers count
// only when folded, so that they can be unfolded again.
func (it item) stop(folded bool) bool { return it.session != nil || folded }

func (it item) key() string {
	if it.session != nil {
		return "s/" + it.session.rowKey()
	}
	return "g/" + it.group.Status.String()
}

type model struct {
	cfg    *Config
	older  string // --older-than, which outranks the config file
	filter Filter
	now    func() time.Time
	dock   *dock // set in the dock
	pick   bool  // close after choosing

	snap    Snapshot
	loaded  bool
	listing Listing
	items   []item

	selected string // key of the selected item, so refreshes cannot move it
	selIndex int    // where it was, for when it disappears
	top      int    // first visible line

	mode      mode
	message   string
	isError   bool
	chosen    string // client picked with t; empty means the last used one
	undo      []Rule
	width     int
	height    int
	lastClick time.Time
	clickKey  string
	resizes   int
	own       string // the client that pick was started in
	finishing *checkout
	form      *workForm
	after     string       // to say once the new work is on screen
	going     sync.Mutex   // one switch at a time
	turn      atomic.Int64 // counts them, so that the last one wins
}

func (m *model) run() error {
	m.now, m.width, m.height = time.Now, 80, 24
	forgetSeen(time.Now())
	_, err := tea.NewProgram(m).Run()
	return err
}

func refresh() tea.Msg { return snapshotMsg(collect(context.Background())) }

func clock() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockMsg(t) })
}

// reports picks up agents that report to us, which is much quicker than a
// full refresh.
func reports() tea.Cmd {
	return tea.Tick(reportEvery, func(time.Time) tea.Msg { return reportedMsg(collectReported()) })
}

func (m *model) Init() tea.Cmd { return tea.Batch(refresh, clock(), reports()) }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()
		if m.dock != nil {
			m.resizes++
			n := settleMsg(m.resizes)
			return m, tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return n })
		}
	case settleMsg:
		if int(msg) == m.resizes {
			return m, m.docked((*dock).settle)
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
	case reportedMsg:
		m.snap.setReported(msg)
		m.rebuild()
		return m, reports()
	case snapshotMsg:
		m.applySnapshot(Snapshot(msg))
		again := tea.Tick(refreshEvery, func(time.Time) tea.Msg { return refreshMsg{} })
		if m.dock != nil && m.loaded {
			l, snap := m.listing, m.snap
			return m, tea.Batch(again, m.docked(func(d *dock, ctx context.Context) error { return d.begin(ctx, l, snap) }))
		}
		return m, again
	case wentMsg:
		if msg.err != nil {
			m.fail(msg.err)
		} else if m.pick {
			return m, tea.Quit
		} else {
			text := "Showing " + msg.name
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
		return m, tea.ExecProcess(attachCommand(msg.pane), func(err error) tea.Msg { return detachedMsg{err} })
	case detachedMsg:
		if msg.err != nil {
			m.fail(fmt.Errorf("psmux attach: %w", msg.err))
		} else if m.pick {
			return m, tea.Quit
		}
	case screenMsg:
		return m, tea.Exec(msg.cmd, msg.done)
	case workedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		}
		return m, m.besides()
	case madeMsg:
		return m, m.made(msg)
	case diffedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		} else if msg.none != "" {
			m.say(msg.none)
		}
		return m, m.besides()
	case tea.MouseWheelMsg:
		if m.mode == modeNew || m.mode == modeFinish {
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
		if m.mode == modeFilter {
			m.setText(m.filter.Text + clean(msg.Content))
		} else if m.mode == modeNew {
			m.form.add(msg.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) applySnapshot(s Snapshot) {
	if s.ClaudeFailed {
		// Keep the last good rows; the warning says why they are old.
		for _, old := range m.snap.Sessions {
			if old.Agent == "claude" && !old.found {
				s.Sessions = append(s.Sessions, old)
			}
		}
		s.setReported(s.reported)
	}
	m.snap = s
	if m.pick {
		m.own = thisWindow(s.Clients)
	}
	m.loaded = m.loaded || !s.ClaudeFailed || len(s.Sessions) > 0
	if cfg, err := loadWithCutoff(m.older); err == nil {
		m.cfg = cfg
	} else {
		m.fail(err)
	}
	m.rebuild()
}

// rebuild regroups the sessions and keeps the selection on the same one.
func (m *model) rebuild() {
	m.listing = buildListing(m.snap.rows(), m.cfg, m.filter, m.now())
	counts.update(m.listing.Rows()) // shown at a later tick of the clock
	counts.fill(m.listing.Rows())
	m.items = m.items[:0]
	n := 0
	for i := range m.listing.Groups {
		g := &m.listing.Groups[i]
		m.items = append(m.items, item{group: g})
		if m.cfg.isFolded(g.Status) {
			continue
		}
		for _, s := range g.Rows {
			n++
			m.items = append(m.items, item{group: g, session: s, num: n})
		}
	}
	index := -1
	for i, it := range m.items {
		if it.key() == m.selected && m.canStop(i) {
			index = i
		}
	}
	if index < 0 {
		index = m.nearestStop(m.selIndex)
	}
	m.selectIndex(index)
}

func (m *model) canStop(i int) bool {
	return i >= 0 && i < len(m.items) && m.items[i].stop(m.cfg.isFolded(m.items[i].group.Status))
}

func (m *model) nearestStop(i int) int {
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

func (m *model) selectIndex(i int) {
	if i < 0 || i >= len(m.items) {
		m.selected, m.selIndex = "", 0
	} else {
		m.selected, m.selIndex = m.items[i].key(), i
	}
	m.scroll()
}

// current is the selected session, or nil when a folded header is selected.
func (m *model) current() *Session {
	if m.selIndex < len(m.items) && m.items[m.selIndex].key() == m.selected {
		return m.items[m.selIndex].session
	}
	return nil
}

func (m *model) move(step int) {
	for i := m.selIndex + step; i >= 0 && i < len(m.items); i += step {
		if m.canStop(i) {
			m.selectIndex(i)
			return
		}
	}
}

func (m *model) moveGroup(step int) {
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
		if i == m.selIndex {
			at = len(firsts) - 1
		}
	}
	m.selectIndex(firsts[(at+step+len(firsts))%len(firsts)])
}

func (m *model) listHeight() int { return max(1, m.height-2) }

func (m *model) scroll() {
	h := m.listHeight()
	if m.selIndex < m.top {
		m.top = m.selIndex
		if m.top > 0 && m.items[m.top-1].session == nil {
			m.top-- // show the group's header too
		}
	}
	if m.selIndex >= m.top+h {
		m.top = m.selIndex - h + 1
	}
	m.top = max(0, min(m.top, len(m.items)-h))
}

func (m *model) say(s string)   { m.message, m.isError = s, false }
func (m *model) fail(err error) { m.message, m.isError = clean(err.Error()), true }

func (m *model) setText(s string) {
	m.filter.Text = s
	m.rebuild()
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	switch m.mode {
	case modeHelp:
		m.mode = modeList
		return nil
	case modeFilter:
		switch k {
		case "esc":
			m.mode = modeList
			m.setText("")
		case "enter":
			m.mode = modeList
		case "backspace":
			if r := []rune(m.filter.Text); len(r) > 0 {
				m.setText(string(r[:len(r)-1]))
			}
		case "up":
			m.move(-1)
		case "down":
			m.move(1)
		default:
			if msg.Text != "" {
				m.setText(m.filter.Text + clean2(msg.Text))
			}
		}
		return nil
	case modeHide:
		m.mode = modeList
		if s := m.current(); s != nil {
			switch k {
			case "s":
				m.hide(Rule{Session: s.Key(), Label: s.Name})
			case "f":
				if s.Cwd != "" {
					m.hide(Rule{Cwd: s.Cwd})
				}
			case "a":
				if s.Agent != "" {
					m.hide(Rule{Agent: s.Agent})
				}
			}
		}
		return nil
	case modeFinish:
		return m.finishKey(k)
	case modeNew:
		return m.formKey(msg)
	}

	m.message, m.after = "", ""
	if m.dock != nil {
		if cmd, ok := m.dockKey(k); ok {
			return cmd
		}
	}
	switch k {
	case "q":
		return tea.Quit
	case "esc":
		if m.pick && m.filter.Text == "" {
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
		if m.current() == nil && m.selected != "" {
			m.fold()
			return nil
		}
		return m.goTo(m.current())
	case "right":
		if m.dock != nil {
			return m.show(m.current(), false)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		for i, it := range m.items {
			if it.session != nil && it.num == int(k[0]-'0') {
				m.selectIndex(i)
				return m.goTo(it.session)
			}
		}
	case "n":
		s := nextWaiting(m.listing)
		if s == nil {
			m.say("No agent needs you or is ready")
			return nil
		}
		for i, it := range m.items {
			if it.session == s {
				m.selectIndex(i)
			}
		}
		return m.goTo(s)
	case "d":
		return m.diff(m.current())
	case "w":
		m.startForm()
	case "f":
		if m.finishing = m.worktreeOf(m.current()); m.finishing != nil {
			m.mode = modeFinish
		}
	case "D":
		if tree := m.worktreeOf(m.current()); tree != nil {
			return m.command(tree, "drop") // asks first
		}
	case "o":
		if m.dock == nil && !m.pick {
			return m.openHere(m.current())
		}
	case "t":
		if m.dock == nil && !m.pick {
			m.nextClient()
		}
	case "space":
		m.fold()
	case "/":
		m.mode = modeFilter
	case "a":
		m.filter.All = !m.filter.All
		m.rebuild()
	case "x":
		if s := m.current(); s != nil && s.Hidden != "" {
			m.unhide(s)
		} else if s != nil {
			m.mode = modeHide
		}
	case "u":
		if len(m.undo) == 0 {
			m.say("Nothing to undo")
			return nil
		}
		last := m.undo[len(m.undo)-1]
		if m.change(func(c *Config) { c.removeRules(func(r Rule) bool { return r == last }) }) {
			m.undo = m.undo[:len(m.undo)-1]
			m.say("No longer hiding " + last.String())
		}
	case "?":
		m.mode = modeHelp
	}
	return nil
}

// clean2 is clean for typed text, where a lone space matters.
func clean2(s string) string {
	if s == " " {
		return s
	}
	return clean(s)
}

func (m *model) goTo(s *Session) tea.Cmd {
	if s == nil {
		return nil
	}
	if m.dock != nil {
		return m.show(s, true)
	}
	clients, chosen, pick := m.snap.Clients, m.chosen, m.pick
	if pick {
		if chosen = m.own; m.outOfReach(s) {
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
		c, err := goTo(ctx, s, clients, chosen, !pick)
		if errors.Is(err, errNoClient) {
			p, err := preparePane(ctx, s)
			return attachMsg{p, err}
		}
		return wentMsg{s.Label(), c, err}
	}
}

// outOfReach reports that pick was started in a psmux window that belongs to
// another server than the session.
func (m *model) outOfReach(s *Session) bool {
	server, _, _ := strings.Cut(m.own, "\x00")
	return m.pick && m.own != "" && s != nil && s.Pane != nil && s.Pane.Server != server
}

// docked runs one of the dock's methods in the background.
func (m *model) docked(f func(*dock, context.Context) error) tea.Cmd {
	d := m.dock
	return func() tea.Msg { return dockedMsg{f(d, context.Background())} }
}

// show puts an agent in the rest of the dock.
func (m *model) show(s *Session, focus bool) tea.Cmd {
	if s == nil {
		return nil
	}
	d := m.dock
	return func() tea.Msg {
		err := d.show(context.Background(), s, focus)
		if err == nil {
			markSeen(s, time.Now())
		}
		return wentMsg{name: s.Label(), err: err}
	}
}

func (m *model) dockKey(k string) (tea.Cmd, bool) {
	to := map[string]string{"alt+shift+left": "left", "alt+shift+right": "right", "alt+shift+up": "top", "alt+shift+down": "bottom", "e": ""}
	if edge, ok := to[k]; ok {
		return m.docked(func(d *dock, ctx context.Context) error { return d.move(ctx, edge) }), true
	}
	by := map[string]int{"+": 1, "=": 1, "-": -1}[k]
	if by == 0 {
		return nil, false
	}
	return m.docked(func(d *dock, ctx context.Context) error { return d.grow(ctx, by) }), true
}

// diff shows what changed where the session works.
func (m *model) diff(s *Session) tea.Cmd {
	if s == nil {
		return nil
	}
	if s.Tree == nil {
		m.fail(errors.New(s.Label() + " does not work in a git repo"))
		return nil
	}
	v := &diffView{tree: s.Tree, stay: true}
	return m.onScreen(v, func(err error) tea.Msg { return diffedMsg{v.none, err} })
}

// openHere shows the session in this window until you detach.
func (m *model) openHere(s *Session) tea.Cmd {
	if s == nil {
		return nil
	}
	return func() tea.Msg {
		p, err := preparePane(context.Background(), s)
		return attachMsg{p, err}
	}
}

func preparePane(ctx context.Context, s *Session) (*Pane, error) {
	if s.Pane == nil {
		return nil, notInPane(s)
	}
	p, err := currentPane(ctx, s.Pane)
	if err != nil {
		return nil, err
	}
	if server, session, ok := ownClient(); ok && server == p.Server && session == p.Session {
		return nil, errors.New(s.Label() + " is in the psmux session you are using now")
	}
	if err := focusPane(ctx, p); err != nil {
		return nil, err
	}
	markSeen(s, time.Now())
	return p, nil
}

// nextClient steps through: last used, then each psmux window in turn.
func (m *model) nextClient() {
	if len(m.snap.Clients) == 0 {
		m.say("No psmux window is open")
		return
	}
	at := -1
	for i, c := range m.snap.Clients {
		if c.id() == m.chosen {
			at = i
		}
	}
	if at+1 < len(m.snap.Clients) {
		m.chosen = m.snap.Clients[at+1].id()
	} else {
		m.chosen = ""
	}
}

func (m *model) fold() {
	if m.selIndex >= len(m.items) {
		return
	}
	st := m.items[m.selIndex].group.Status
	header := item{group: &Group{Status: st}}.key()
	if m.change(func(c *Config) { c.toggleFold(st) }) && m.cfg.isFolded(st) {
		m.selected = header
		m.rebuild()
	}
}

func (m *model) hide(r Rule) {
	if m.change(func(c *Config) { c.addRule(r) }) {
		m.undo = append(m.undo, r)
		m.say("Hiding " + r.String() + " (u to undo)")
	}
}

func (m *model) unhide(s *Session) {
	n := 0
	if !m.change(func(c *Config) {
		c.removeRules(func(r Rule) bool {
			if r.match(s) {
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

func (m *model) change(f func(*Config)) bool {
	_, err := updateConfig(f)
	if err == nil {
		m.cfg, err = loadWithCutoff(m.older)
	}
	if err != nil {
		m.fail(err)
		if m.cfg == nil {
			m.cfg = &Config{}
		}
		return false
	}
	m.rebuild()
	return true
}

func (m *model) click(ms tea.Mouse) tea.Cmd {
	i := m.top + ms.Y
	if m.mode != modeList || ms.Button != tea.MouseLeft || ms.Y >= m.listHeight() || i >= len(m.items) {
		return nil
	}
	it := m.items[i]
	if it.session == nil {
		m.selIndex = i
		m.selected = it.key()
		m.fold()
		return nil
	}
	double := it.key() == m.clickKey && m.now().Sub(m.lastClick) < doubleClick
	m.clickKey, m.lastClick = it.key(), m.now()
	m.selectIndex(i)
	if double {
		m.clickKey = ""
		return m.goTo(it.session)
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
q             quit              D   drop without merging

Press any key to go back.`

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "taskmux"
	if n := m.needsCount(); n > 0 {
		v.WindowTitle = fmt.Sprintf("(%d) taskmux", n)
	}
	return v
}

func (m *model) help() []string {
	if m.dock == nil {
		return strings.Split(helpText, "\n")
	}
	lines := strings.Split(dockHelp, "\n")
	if len(lines) <= m.listHeight() || m.width < 80 {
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

func (m *model) needsCount() int {
	for _, g := range m.listing.Groups {
		if g.Status == NeedsYou {
			return len(g.Rows)
		}
	}
	return 0
}

func (m *model) render() string {
	width := min(m.width, maxWidth)
	h := m.listHeight()
	var lines []string
	switch {
	case m.mode == modeHelp:
		lines = m.help()
	case m.mode == modeNew:
		lines = m.renderForm(width, h)
	case !m.loaded && m.snap.ClaudeFailed:
		lines = []string{"Could not read any agent."}
	case !m.loaded:
		lines = []string{"Looking for agents..."}
	case len(m.items) == 0:
		lines = []string{"No agents to show."}
	default:
		now, show := m.now(), extrasOf(m.listing.Rows())
		for i := m.top; i < len(m.items) && i < m.top+h; i++ {
			it := m.items[i]
			sel := it.key() == m.selected
			if it.session == nil {
				lines = append(lines, renderHeader(*it.group, width, m.cfg.isFolded(it.group.Status), sel))
			} else {
				lines = append(lines, renderRow(it.session, it.num, width, sel, now, show))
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
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines[:min(len(lines), max(1, m.height))], "\n")
}

func (m *model) statusLine() string {
	grey := lipgloss.NewStyle().Foreground(colDim)
	red := lipgloss.NewStyle().Foreground(colRed)
	if m.message != "" {
		if m.isError {
			return red.Render("! " + m.message)
		}
		return m.message
	}
	if len(m.snap.Warnings) > 0 {
		return red.Render("! " + m.snap.Warnings[0])
	}
	var parts []string
	if h := hiddenText(m.listing); h != "" {
		parts = append(parts, h)
	}
	if m.filter.Text != "" && m.mode != modeFilter {
		parts = append(parts, "filter: "+m.filter.Text)
	}
	if hint := setupHint(m.current()); hint != "" {
		parts = append(parts, hint)
	} else {
		parts = append(parts, grey.Render(m.clientText()))
	}
	return strings.Join(parts, grey.Render(" · "))
}

// clientText names the psmux window that Enter would switch.
func (m *model) clientText() string {
	if m.dock != nil {
		return "Alt+a hides or shows this list"
	}
	if len(m.snap.Clients) == 0 {
		return "no psmux window open: Enter opens here"
	}
	server := m.snap.Clients[0].Server
	if s := m.current(); s != nil && s.Pane != nil {
		server = s.Pane.Server
	}
	if m.outOfReach(m.current()) {
		return "on another psmux server"
	}
	if m.pick && m.own != "" {
		return "switches this window"
	}
	for _, c := range m.snap.Clients {
		if c.id() == m.chosen {
			return "switches: " + c.Session + " (chosen)"
		}
	}
	ownServer, ownSession, in := ownClient()
	c, ok := chooseClient(m.snap.Clients, server, "", ownServer, ownSession, in)
	if !ok {
		return "Enter opens here"
	}
	return "switches: " + c.Session
}

func (m *model) keyLine() string {
	grey := lipgloss.NewStyle().Foreground(colDim)
	switch m.mode {
	case modeFinish:
		if m.width < 60 {
			return "m merge · p pull request · Esc"
		}
		return fmt.Sprintf("Finish %s: m merge it · p pull request · any other key cancels", clean(m.finishing.Branch))
	case modeNew:
		return grey.Render(keysThatFit(m.width, "Enter start", "Tab next line", "Space tick", "Esc cancel"))
	case modeFilter:
		return "/" + m.filter.Text + "█"
	case modeHide:
		s := m.current()
		if s == nil {
			return ""
		}
		if s.Status == NoAgent {
			return fmt.Sprintf("Hide: s this worktree · f folder %s · any other key cancels", filepath.Base(s.Cwd))
		}
		return fmt.Sprintf("Hide: s this session · f folder %s · a all %s · any other key cancels", filepath.Base(s.Cwd), s.Agent)
	}
	if m.width < 60 {
		return grey.Render("Enter go · n next · ? help")
	}
	if m.pick {
		return grey.Render(keysThatFit(m.width, "Enter go", "n next waiting", "w new work", "d changes", "f finish", "x hide", "/ filter", "Esc close", "? help"))
	}
	if m.dock != nil {
		return grey.Render(keysThatFit(m.width, "Enter go", "Right show", "n next waiting", "w new work", "d changes", "f finish", "e edge", "? help", "q close"))
	}
	return grey.Render(keysThatFit(m.width, "Enter go", "n next waiting", "w new work", "d changes", "f finish", "x hide", "/ filter", "? help", "q quit"))
}
