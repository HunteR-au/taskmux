package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/names"
	"taskmux/internal/git"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
)

// Window is a psmux window that a new worktree's session is made after.
type Window struct {
	Agent  *session.Session // the agent in it that made us choose it
	Panes  []*psmux.Pane    // in the order of their numbers
	layout string
	width  int
	height int
	In     map[*psmux.Pane][]Program // what runs in each pane, oldest first
}

func (w *Window) name() string {
	return fmt.Sprintf("%s:%d", w.Agent.Pane.Session, w.Agent.Pane.Window)
}

func sameWindow(a, b *psmux.Pane) bool {
	return a.Server == b.Server && a.Session == b.Session && a.Window == b.Window
}

// CanCopy tells whether new work can start from an agent's window.
func CanCopy(s *session.Session, main *git.Checkout) bool {
	return s.Pane != nil && s.Tree != nil && platform.SameFolder(s.Tree.Root, main.Root) && names.Program(s.Agent) != ""
}

// StillOpen finds an agent again after a refresh.
func StillOpen(snap discover.Snapshot, main *git.Checkout, s *session.Session) *session.Session {
	for _, now := range snap.Sessions {
		if now.Key() == s.Key() && CanCopy(now, main) {
			return now
		}
	}
	return nil
}

// ChooseWindow looks for an agent that is open in the main checkout: in the
// window we run in, or else in the one that was used last.
func ChooseWindow(snap discover.Snapshot, main *git.Checkout, own *psmux.Pane) *session.Session {
	used := func(p *psmux.Pane) int64 {
		var at int64
		for _, c := range snap.Clients {
			if c.Server == p.Server && c.Session == p.Session {
				at = max(at, c.Activity)
			}
		}
		return at
	}
	onScreen := func(p *psmux.Pane) bool {
		for _, q := range snap.Panes {
			if q.Active && sameWindow(p, q) {
				return true
			}
		}
		return false
	}
	var found []*session.Session
	for _, s := range snap.Sessions {
		if CanCopy(s, main) {
			found = append(found, s)
		}
	}
	rank := func(s *session.Session) (int, int64) {
		switch {
		case own != nil && sameWindow(s.Pane, own):
			if s.Pane.Active {
				return 3, 0
			}
			return 2, 0
		case onScreen(s.Pane):
			return 1, used(s.Pane)
		}
		return 0, used(s.Pane)
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, at := rank(found[i])
		b, bt := rank(found[j])
		if a >= 2 || b >= 2 || at == bt {
			return a > b
		}
		return at > bt
	})
	if len(found) == 0 {
		return nil
	}
	return found[0]
}

// OwnWindowPane is a pane of the window that we were started in.
func OwnWindowPane(panes []*psmux.Pane) *psmux.Pane {
	if server, session, ok := psmux.PopupClient(); ok {
		for _, p := range panes {
			if p.Server == server && p.Session == session && p.Active {
				return p
			}
		}
		return nil
	}
	if server, session, ok := psmux.OwnClient(); ok {
		for _, p := range panes {
			if p.Server == server && p.Session == session && p.ID == os.Getenv("TMUX_PANE") {
				return p
			}
		}
	}
	return nil
}

// ReadWindow finds out what a window looks like and what runs in it.
func ReadWindow(ctx context.Context, snap discover.Snapshot, agent *session.Session) (*Window, error) {
	w := &Window{Agent: agent}
	for _, p := range snap.Panes {
		if sameWindow(p, agent.Pane) {
			w.Panes = append(w.Panes, p)
		}
	}
	sort.Slice(w.Panes, func(i, j int) bool { return w.Panes[i].Index < w.Panes[j].Index })
	out, err := psmux.Run(ctx, agent.Pane.Server, "display-message", "-p", "-t", agent.Pane.WindowTarget(), "#{window_zoomed_flag}|#{window_layout}")
	if err != nil {
		return nil, err
	}
	zoomed, layout, _ := strings.Cut(strings.TrimSpace(out), "|")
	area, err := ParseLayout(layout)
	if err != nil {
		return nil, err
	}
	if area.Panes() != len(w.Panes) {
		return nil, errors.New("the window changed while it was read")
	}
	w.width, w.height, w.layout = area.W, area.H, layout
	if zoomed == "1" {
		// A zoomed window gives the other panes next to no room, and does
		// not tell what they had before.
		area.Even()
		w.layout = area.String()
	}
	w.In = programsIn(w.Panes)
	return w, nil
}

// area is a part of a window in psmux's layout text: a pane, or a row or
// column of other areas.
type area struct {
	W, H, x, y int
	ID         string // of a pane
	kind       byte   // '{' for a row, '[' for a column
	parts      []*area
}

var errLayout = errors.New("cannot read the window's layout")

// ParseLayout reads text such as "8f44,160x40,0,0{79x40,0,0,1,80x40,80,0,2}".
func ParseLayout(s string) (*area, error) {
	_, s, ok := strings.Cut(strings.TrimSpace(s), ",") // the checksum
	if !ok {
		return nil, errLayout
	}
	a, rest, err := parseArea(s, 0)
	if err != nil || rest != "" {
		return nil, errLayout
	}
	return a, nil
}

func parseArea(s string, depth int) (*area, string, error) {
	if depth > 50 {
		return nil, "", errLayout
	}
	a := &area{}
	for _, f := range []struct {
		to  *int
		end byte
	}{{&a.W, 'x'}, {&a.H, ','}, {&a.x, ','}, {&a.y, 0}} {
		n := 0
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		v, err := strconv.Atoi(s[:n])
		if err != nil {
			return nil, "", errLayout
		}
		*f.to, s = v, s[n:]
		if f.end != 0 {
			if s == "" || s[0] != f.end {
				return nil, "", errLayout
			}
			s = s[1:]
		}
	}
	if s == "" {
		return a, "", nil
	}
	if s[0] == ',' {
		n := 1
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		// Without a number for the pane, this is the next area.
		if n > 1 && (n == len(s) || s[n] != 'x') {
			a.ID, s = s[1:n], s[n:]
		}
		return a, s, nil
	}
	if s[0] != '{' && s[0] != '[' {
		return a, s, nil
	}
	a.kind = s[0]
	end := byte('}')
	if a.kind == '[' {
		end = ']'
	}
	for {
		part, rest, err := parseArea(s[1:], depth+1)
		if err != nil || rest == "" {
			return nil, "", errLayout
		}
		a.parts = append(a.parts, part)
		s = rest
		if s[0] == end {
			return a, s[1:], nil
		}
		if s[0] != ',' {
			return nil, "", errLayout
		}
	}
}

func (a *area) Panes() int {
	if len(a.parts) == 0 {
		return 1
	}
	n := 0
	for _, p := range a.parts {
		n += p.Panes()
	}
	return n
}

// Even gives the parts of every row and column the same size.
func (a *area) Even() {
	n := len(a.parts)
	if n == 0 {
		return
	}
	total := a.W
	if a.kind == '[' {
		total = a.H
	}
	room := max(total-(n-1), n) // a line between each two
	at := 0
	for i, p := range a.parts {
		size := room / n
		if i < room%n {
			size++
		}
		if a.kind == '[' {
			p.x, p.y, p.W, p.H = a.x, a.y+at, a.W, size
		} else {
			p.x, p.y, p.W, p.H = a.x+at, a.y, size, a.H
		}
		at += size + 1
		p.Even()
	}
}

func (a *area) Text() string {
	s := fmt.Sprintf("%dx%d,%d,%d", a.W, a.H, a.x, a.y)
	if len(a.parts) == 0 {
		if a.ID != "" {
			s += "," + a.ID
		}
		return s
	}
	var parts []string
	for _, p := range a.parts {
		parts = append(parts, p.Text())
	}
	end := "}"
	if a.kind == '[' {
		end = "]"
	}
	return s + string(a.kind) + strings.Join(parts, ",") + end
}

// String is the layout with tmux's checksum.
func (a *area) String() string {
	text := a.Text()
	var sum uint16
	for _, c := range []byte(text) {
		sum = sum>>1 + sum&1<<15 + uint16(c)
	}
	return fmt.Sprintf("%04x,%s", sum, text)
}

// FolderIn is the folder of the worktree that matches one of the main
// checkout, or its nearest parent that exists there. Other folders stay.
func FolderIn(dir, main, root string) string {
	if c := git.Find(dir); c == nil || !platform.SameFolder(c.Root, main) {
		return dir
	}
	rel, err := filepath.Rel(main, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return root
	}
	for d := filepath.Join(root, rel); platform.InsideFolder(d, root); d = filepath.Dir(d) {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	return root
}
