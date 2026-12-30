package discover_test

import (
	"strings"
	"testing"

	"taskmux/internal/agent/discover"
	"taskmux/internal/platform"
	"taskmux/internal/psmux"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestParseClaude(t *testing.T) {
	out := []byte(`[
	 {"pid":1,"sessionId":"a","name":"x\u001b[31m\u202ey\nz","status":"waiting","waitingFor":"permission prompt","cwd":"C:\\p"},
	 {"pid":2,"sessionId":"b","status":"idle","kind":"background","state":"blocked"},
	 {"sessionId":"c","kind":"background","state":"working"},
	 {"pid":4,"sessionId":"d","status":"something-new"}]`)
	got, err := discover.ParseClaude(out, map[string]discover.ClaudeFile{"a": {Tmux: "s:@1.%1", StatusUpdatedAt: testkit.T0.UnixMilli(), Entrypoint: "claude-desktop"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != session.NeedsYou || got[0].Reason != "permission prompt" || got[0].Name != "x[31my z" || !got[0].Since.Equal(testkit.T0) || got[0].Host != "desktop" {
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

func TestFindSession(t *testing.T) {
	ss := []*session.Session{testkit.Sess("same", session.Idle, 0), testkit.Sess("same", session.Idle, 0), testkit.Sess("one", session.Idle, 0)}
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
}
