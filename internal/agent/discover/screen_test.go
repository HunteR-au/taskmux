package discover_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/discover"
	"taskmux/internal/agent/report"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestLook(t *testing.T) {
	const box = "│ > text                                   │\n"
	for _, c := range []struct{ agent, reported, seen, screen, want string }{
		{"codex", "working", "", "$ rm x\n› 1. Yes, proceed (y)\n\n  Press enter to confirm or esc to cancel", "waiting permission prompt"},
		{"codex", "waiting", "", "• Working (12s • esc to interrupt)\n› Ask Codex to do anything", "working"},
		{"codex", "working", "", "• Working (1m 02s • esc to interrupt)", "agrees"},
		{"gemini", "waiting", "", "│ ● 1. Allow once\n│   4. No, suggest changes (esc)\n", "agrees"},
		{"gemini", "waiting", "", "⠋ Thinking (esc to cancel, 4s)\n >   Type your message or @path/to/file", "working"},
		{"gemini", "waiting", "", " >   Type your message or @path/to/file", "idle"},
		{"copilot", "working", "", " Copilot needs information.\n ❯ A\n ↑/↓ select · enter accept · ctrl+d decline · esc cancel", "waiting question"},
		{"copilot", "waiting", "", " ← open sidebar · Manual Approval · / commands · ? help · tab next tab", "idle"},
		{"cursor", "working", "", "Run this command?\n $ dir\n → Run (y)\n   Skip (esc or n)", "waiting permission prompt"},
		{"cursor", "working", "", "→ Add a follow-up          ctrl+c to stop", "agrees"},
		{"cursor", "working", "", "→ Add a follow-up", "idle"},
		{"cursor", "working", "", "Run this command? I asked.\n→ Add a follow-up      ctrl+c to stop", "agrees"},
		{"antigravity", "working", "", "Do you want to proceed?\n> 1. Yes, allow once", "waiting permission prompt"},
		{"antigravity", "working", "", "> \n? for shortcuts", "idle"},
		{"gemini", "working", "", "Settings\n a menu", "unsure"},
		{"gemini", "working", "waiting", "output of a tool", "agrees"}, // the prompt that was seen is gone
		// Old text far above the bottom does not count.
		{"cursor", "working", "", "Run this command?\n Run (y)\n" + strings.Repeat(box, discover.ScreenLines), "unsure"},
	} {
		state, reason, sure := discover.Screens[c.agent].Look(c.reported, c.seen, c.screen)
		got := strings.TrimSpace(state + " " + reason)
		if !sure {
			got = "unsure"
		} else if got == "" {
			got = "agrees"
		}
		if got != c.want {
			t.Errorf("%s, %s:\n%s\ngot %q, want %q", c.agent, c.reported, c.screen, got, c.want)
		}
	}
}

func TestScreenIsNotedUntilTheNextReport(t *testing.T) {
	dir := testkit.TestData(t)
	testkit.SendHook(t, "cursor", "beforeSubmitPrompt", `{"conversation_id":"a"}`, 1)
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	r, err := report.ReadRecord(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if !discover.NoteScreen(files[0], r, "waiting", report.PermissionPrompt, testkit.T0.Add(time.Minute)) {
		t.Fatal("not stored")
	}
	s := report.CollectReported()[0]
	if s.Status != session.NeedsYou || !s.Seen || s.StatusText() != "~ "+report.PermissionPrompt && s.StatusText() != "~"+report.PermissionPrompt {
		t.Errorf("status = %v %q", s.Status, s.StatusText())
	}
	if noted, _ := report.ReadRecord(files[0]); discover.NoteScreen(files[0], noted, "waiting", report.PermissionPrompt, testkit.T0.Add(2*time.Minute)) {
		t.Error("the same thing again must not restart its clock")
	}
	testkit.SendHook(t, "cursor", "stop", `{"conversation_id":"a"}`, 2)
	if discover.NoteScreen(files[0], r, "working", "", testkit.T0) {
		t.Error("a look from before the last report must be dropped")
	}
	if s := report.CollectReported()[0]; s.Status != session.Idle || s.Seen {
		t.Errorf("after a report: %v, seen %v", s.Status, s.Seen)
	}
	_ = os.Remove(files[0])
}

func TestScreenNoteDoesNotReplaceASecondQuestion(t *testing.T) {
	dir := testkit.TestData(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	ask := func(at int64) {
		t.Helper()
		in := strings.NewReader(`{"session_id":"a","hook_event_name":"PermissionRequest"}`)
		if err := report.SaveCodex(in, uint32(os.Getpid()), at, false, testkit.T0); err != nil {
			t.Fatal(err)
		}
	}
	ask(1)
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	seen, err := report.ReadRecord(files[0])
	if err != nil {
		t.Fatal(err)
	}
	ask(2) // the first was answered, and the next one came
	if discover.NoteScreen(files[0], seen, "working", "", testkit.T0.Add(time.Minute)) {
		t.Error("what was seen before the second question replaced it")
	}
	if s := report.CollectReported()[0]; s.Status != session.NeedsYou || s.Seen {
		t.Errorf("status %v, seen %v", s.Status, s.Seen)
	}
	_ = os.Remove(files[0])
}
