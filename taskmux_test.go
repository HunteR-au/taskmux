package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"taskmux/internal/agent/discover"
	"taskmux/internal/config"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/ui"
)

var t0 = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func sess(name string, st session.Status, ago time.Duration) *session.Session {
	return &session.Session{Agent: "claude", ID: "id-" + name, Name: name, Status: st, Cwd: `C:\src\` + name, Since: t0.Add(-ago)}
}

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("TASKMUX_CONFIG", filepath.Join(t.TempDir(), "cfg.json"))
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func rowNames(l config.Listing) string {
	var out []string
	for _, s := range l.Rows() {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

func TestGroupingAndOrder(t *testing.T) {
	cfg := testConfig(t)
	noTime := sess("w3", session.NeedsYou, 0)
	noTime.Since = time.Time{}
	l := config.BuildListing([]*session.Session{
		sess("busy", session.Working, time.Minute), noTime, sess("w1", session.NeedsYou, time.Minute),
		sess("idle", session.Idle, time.Minute), sess("w2", session.NeedsYou, time.Hour),
	}, cfg, config.Filter{}, t0)
	if got := rowNames(l); got != "w2 w1 w3 idle busy" {
		t.Errorf("order = %q", got)
	}
	if len(l.Groups) != 3 {
		t.Errorf("empty groups must be left out, got %d groups", len(l.Groups))
	}
}

func TestCutoffHidesOnlyIdle(t *testing.T) {
	cfg := testConfig(t)
	old := 20 * time.Hour
	unknown := sess("untimed", session.Idle, 0)
	unknown.Since = time.Time{}
	l := config.BuildListing([]*session.Session{
		sess("oldidle", session.Idle, old), sess("newidle", session.Idle, time.Hour), sess("oldwait", session.NeedsYou, old),
		sess("oldbusy", session.Working, old), sess("oldunknown", session.Unknown, old), unknown,
	}, cfg, config.Filter{}, t0)
	if got := rowNames(l); got != "oldwait newidle untimed oldbusy oldunknown" {
		t.Errorf("visible = %q", got)
	}
	if l.Hidden != 1 {
		t.Errorf("hidden = %d", l.Hidden)
	}
}

func TestRulesHideAnyStatusAndAreCounted(t *testing.T) {
	cfg := testConfig(t)
	a, b, c := sess("Docs pass", session.NeedsYou, time.Minute), sess("api", session.Working, time.Minute), sess("web", session.Idle, time.Minute)
	b.Cwd, c.Cwd = `C:\src\api\sub`, `C:\src\api2`
	cfg.AddRule(config.Rule{Name: "docs*"})
	cfg.AddRule(config.Rule{Cwd: `c:\SRC\api\`})
	l := config.BuildListing([]*session.Session{a, b, c}, cfg, config.Filter{}, t0)
	if rowNames(l) != "web" || l.Hidden != 2 || l.HiddenNeeds != 1 {
		t.Errorf("got %q hidden=%d needs=%d", rowNames(l), l.Hidden, l.HiddenNeeds)
	}
	l = config.BuildListing([]*session.Session{a, b, c}, cfg, config.Filter{All: true}, t0)
	if len(l.Rows()) != 3 {
		t.Error("--all must include hidden sessions")
	}
	if !strings.Contains(ansi.Strip(ui.RenderList(config.BuildListing([]*session.Session{a}, cfg, config.Filter{}, t0), 80, false, t0)), "1 hidden (1 needs you)") {
		t.Error("footer must report a hidden session that needs you")
	}
}

func TestConfigSurvivesAndIsNeverClobbered(t *testing.T) {
	testConfig(t)
	r := config.Rule{Session: "claude/abc", Label: "x"}
	if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(r); c.AddRule(r) }); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig()
	if err != nil || len(cfg.Rules) != 1 || cfg.Rules[0] != r {
		t.Fatalf("rules = %v, err = %v", cfg, err)
	}
	p, _ := config.ConfigPath()
	for _, bad := range []string{`{"rules": [`, `{"rules":[{}]}`, `{"idle_cutoff":"soon"}`} {
		os.WriteFile(p, []byte(bad), 0o600)
		if _, err := config.UpdateConfig(func(c *config.Config) { c.AddRule(r) }); err == nil {
			t.Errorf("%s: want an error", bad)
		}
		if got, _ := os.ReadFile(p); string(got) != bad {
			t.Errorf("a broken config was overwritten: %s", got)
		}
	}
}

func TestParseClaude(t *testing.T) {
	out := []byte(`[
	 {"pid":1,"sessionId":"a","name":"x\u001b[31m\u202ey\nz","status":"waiting","waitingFor":"permission prompt","cwd":"C:\\p"},
	 {"pid":2,"sessionId":"b","status":"idle","kind":"background","state":"blocked"},
	 {"sessionId":"c","kind":"background","state":"working"},
	 {"pid":4,"sessionId":"d","status":"something-new"}]`)
	got, err := discover.ParseClaude(out, map[string]discover.ClaudeFile{"a": {Tmux: "s:@1.%1", StatusUpdatedAt: t0.UnixMilli(), Entrypoint: "claude-desktop"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != session.NeedsYou || got[0].Reason != "permission prompt" || got[0].Name != "x[31my z" || !got[0].Since.Equal(t0) || got[0].Host != "desktop" {
		t.Errorf("a = %+v", got[0])
	}
	if got[1].Status != session.NeedsYou || got[2].Status != session.Working || got[3].Status != session.Unknown {
		t.Errorf("statuses = %v %v %v", got[1].Status, got[2].Status, got[3].Status)
	}
	if _, err := discover.ParseClaude([]byte("Login expired"), nil); err == nil {
		t.Error("unexpected output must be an error, not an empty list")
	}
}

func TestFindPane(t *testing.T) {
	panes := append(psmux.ParsePanes("", "0|0|%1|@1|100|11|C:\\x|work\r\n1|2|%4|@2|200|01|C:\\y|a|b\n"), psmux.ParsePanes("x", "0|0|%1|@1|300|11|C:\\x|work")...)
	if len(panes) != 3 || panes[1].Session != "a|b" || panes[1].Target() != "a|b:1.2" {
		t.Fatalf("panes = %+v", panes)
	}
	parents := map[uint32]platform.Process{7: {Parent: 6}, 6: {Parent: 300}, 9: {Parent: 8}, 8: {Parent: 9}}
	if p := discover.FindPane(&session.Session{PID: 7, PaneRef: "work:@1.%1"}, panes, nil, parents); p == nil || p.Server != "x" {
		t.Error("the process tree should pick the right server")
	}
	if p := discover.FindPane(&session.Session{PID: 9, PaneRef: "work:@1.%1"}, panes, nil, parents); p != nil {
		t.Error("an ambiguous pane must not be guessed")
	}
	if p := discover.FindPane(&session.Session{PID: 9, PaneRef: "a|b:@2.%4"}, panes, nil, parents); p == nil || p.PID != 200 {
		t.Error("the reported pane should be used when the tree does not help")
	}
}

func TestServersFromFiles(t *testing.T) {
	got := psmux.ServersFromFiles([]string{`C:\h\.psmux\work.port`, `C:\h\.psmux\__warm__.port`, `C:\h\.psmux\dev__a.port`, `C:\h\.psmux\dev____warm__.port`, `C:\h\.psmux\taskmux-dock-12__dock.port`})
	if fmt.Sprintf("%q", got) != `["" "dev"]` {
		t.Errorf("servers = %q", got)
	}
}

func TestChooseClient(t *testing.T) {
	cs := []psmux.Client{{Server: "", Name: "c1", Session: "main", Activity: 10, PID: 0}, {Server: "", Name: "c2", Session: "mine", Activity: 99, PID: 0}, {Server: "", Name: "c3", Session: "side", Activity: 5, PID: 0}, {Server: "dev", Name: "c1", Session: "d", Activity: 100, PID: 0}}
	check := func(want string, got psmux.Client, ok bool) {
		t.Helper()
		if !ok || got.Name != want {
			t.Errorf("got %q ok=%v, want %q", got.Name, ok, want)
		}
	}
	c, ok := psmux.ChooseClient(cs, "", "", "", "mine", true)
	check("c1", c, ok) // not the window we are in, though it is newest
	c, ok = psmux.ChooseClient(cs, "", cs[2].ID(), "", "mine", true)
	check("c3", c, ok)
	c, ok = psmux.ChooseClient(cs[1:2], "", "", "", "mine", true)
	check("c2", c, ok) // ours is the only one
	if _, ok = psmux.ChooseClient(cs, "other", "", "", "", false); ok {
		t.Error("a client of another server cannot be switched")
	}
}

func TestRowsFitEveryWidth(t *testing.T) {
	s := sess("a fairly long session name 漢字漢字 with wide text", session.NeedsYou, 7*time.Minute)
	s.Reason = "permission prompt"
	s.Pane = &psmux.Pane{Session: "a-long-session-name", Window: 10, Index: 2}
	for w := 24; w <= ui.MaxWidth; w++ {
		row := ui.RenderRow(s, 12, w, w%2 == 0, t0, ui.Extras{Branch: w%3 > 0, Changes: w%3 > 1})
		if got := ansi.StringWidth(row); got != w {
			t.Fatalf("width %d: row is %d wide: %q", w, got, ansi.Strip(row))
		}
		plain := ansi.Strip(row)
		if !strings.Contains(plain, "●") || !strings.Contains(plain, "7m") || !strings.Contains(plain, "a f") {
			t.Fatalf("width %d lost the symbol, name or time: %q", w, plain)
		}
	}
	if !strings.Contains(ansi.Strip(ui.RenderRow(s, 1, ui.MaxWidth, false, t0, ui.Extras{Branch: true, Changes: true})), "permission prompt") {
		t.Error("a wide row should show the reason")
	}
}

func newModel(t *testing.T, ss ...*session.Session) *ui.Model {
	m := &ui.Model{Cfg: testConfig(t), Now: func() time.Time { return t0 }, Width: 100, Height: 10}
	m.ApplySnapshot(discover.Snapshot{Sessions: ss})
	return m
}

func press(m *ui.Model, keys ...string) (last tea.Cmd) {
	special := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "down": tea.KeyDown, "up": tea.KeyUp, "tab": tea.KeyTab, "backspace": tea.KeyBackspace, "end": tea.KeyEnd}
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		if c, ok := special[k]; ok {
			msg = tea.KeyPressMsg{Code: c}
		} else if k == "space" {
			msg = tea.KeyPressMsg{Text: " ", Code: ' '}
		}
		_, last = m.Update(msg)
	}
	return last
}

func TestSelectionFollowsTheSession(t *testing.T) {
	a, b, c := sess("a", session.Idle, 3*time.Minute), sess("b", session.Idle, 2*time.Minute), sess("c", session.Idle, time.Minute)
	m := newModel(t, a, b, c)
	press(m, "down")
	if m.Current() != b {
		t.Fatalf("selected %v", m.Selected)
	}
	c2 := sess("c", session.NeedsYou, 0)
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{c2, a, b}})
	if m.Current() != b {
		t.Errorf("a refresh moved the selection to %s", m.Selected)
	}
	m.ApplySnapshot(discover.Snapshot{Sessions: []*session.Session{c2, a}})
	if m.Current() == nil {
		t.Error("something should stay selected when the session ends")
	}
	m.ApplySnapshot(discover.Snapshot{})
	if m.Current() != nil || !strings.Contains(m.Render(), "No agents to show") {
		t.Error("empty list")
	}
	press(m, "down", "tab", "enter", "x", "space", "n", "end", "3")
}

func TestFailedRefreshKeepsTheList(t *testing.T) {
	m := newModel(t, sess("a", session.Idle, time.Minute))
	m.ApplySnapshot(discover.Snapshot{ClaudeFailed: true, Warnings: []string{"claude broke"}})
	if m.Current() == nil || !strings.Contains(ansi.Strip(m.Render()), "claude broke") {
		t.Error("a failed refresh must keep the list and show the error")
	}
}

func TestFoldHideUndoAndFilterKeys(t *testing.T) {
	a, b, c := sess("alpha", session.NeedsYou, time.Minute), sess("beta", session.Idle, 2*time.Minute), sess("gamma", session.Idle, time.Minute)
	m := newModel(t, a, b, c)
	press(m, "tab")
	if m.Current() != b {
		t.Fatalf("tab selected %s", m.Selected)
	}
	press(m, "space")
	if m.Selected != "g/idle" || strings.Contains(m.Render(), "beta") {
		t.Errorf("fold: selected %s", m.Selected)
	}
	press(m, "enter")
	if !strings.Contains(m.Render(), "beta") || m.Current() != b {
		t.Errorf("unfold: selected %s", m.Selected)
	}
	press(m, "x", "s")
	if strings.Contains(m.Render(), "beta  ") || m.Listing.Hidden != 1 {
		t.Error("hide did not hide")
	}
	press(m, "u")
	if m.Listing.Hidden != 0 {
		t.Error("undo did not bring it back")
	}
	press(m, "x", "esc")
	if m.Listing.Hidden != 0 || m.Mode != ui.ModeList {
		t.Error("cancelling the hide menu must do nothing")
	}
	press(m, "/", "g", "a", "m", "q")
	if len(m.Listing.Rows()) != 0 || m.Mode != ui.ModeFilter {
		t.Error("letters should go to the filter")
	}
	press(m, "backspace", "enter")
	if rowNames(m.Listing) != "gamma" {
		t.Errorf("filtered = %q", rowNames(m.Listing))
	}
	press(m, "esc", "a", "?", "q")
	if len(m.Listing.Rows()) != 3 {
		t.Error("esc should clear the filter")
	}
}

func TestScrollKeepsSelectionVisible(t *testing.T) {
	var ss []*session.Session
	for i := range 40 {
		ss = append(ss, sess(fmt.Sprintf("s%02d", i), session.Idle, time.Duration(60-i)*time.Minute))
	}
	m := newModel(t, ss...)
	for i := range 39 {
		press(m, "down")
		if !strings.Contains(m.Render(), fmt.Sprintf("s%02d", i+1)) {
			t.Fatalf("row %d scrolled out of view", i+1)
		}
		if got := strings.Count(m.Render(), "\n") + 1; got != m.Height {
			t.Fatalf("drew %d lines in a %d line window", got, m.Height)
		}
	}
	for _, size := range [][2]int{{20, 1}, {30, 2}, {1, 1}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if got := strings.Count(m.Render(), "\n") + 1; got != max(1, size[1]) {
			t.Errorf("%v: drew %d lines", size, got)
		}
	}
}

func TestGoOutsidePsmuxExplains(t *testing.T) {
	s := sess("app", session.Idle, time.Minute)
	s.Host = "desktop"
	m := newModel(t, s)
	m.Update(press(m, "enter")())
	if !m.IsError || !strings.Contains(m.Message, "desktop session") {
		t.Errorf("message = %q", m.Message)
	}
}

func TestFindSession(t *testing.T) {
	ss := []*session.Session{sess("same", session.Idle, 0), sess("same", session.Idle, 0), sess("one", session.Idle, 0)}
	ss[1].ID = "zzzz-2"
	if s, err := discover.FindSession(ss, "ONE"); err != nil || s != ss[2] {
		t.Error(err)
	}
	if s, err := discover.FindSession(ss, "zzzz"); err != nil || s != ss[1] {
		t.Error(err)
	}
	if _, err := discover.FindSession(ss, "same"); err == nil || !strings.Contains(err.Error(), "2 sessions") {
		t.Errorf("err = %v", err)
	}
	if err := run([]string{"--nope"}); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Error("unknown flags must fail")
	}
}
