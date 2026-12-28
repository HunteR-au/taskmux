package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		{"cursor", "working", "", "Run this command?\n Run (y)\n" + strings.Repeat(box, screenLines), "unsure"},
	} {
		state, reason, sure := screens[c.agent].look(c.reported, c.seen, c.screen)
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
	dir := testData(t)
	sendHook(t, "cursor", "beforeSubmitPrompt", `{"conversation_id":"a"}`, 1)
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	r, err := readRecord(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if !noteScreen(files[0], r, "waiting", permissionPrompt, t0.Add(time.Minute)) {
		t.Fatal("not stored")
	}
	s := collectReported()[0]
	if s.Status != NeedsYou || !s.seen || s.StatusText() != "~ "+permissionPrompt && s.StatusText() != "~"+permissionPrompt {
		t.Errorf("status = %v %q", s.Status, s.StatusText())
	}
	if noted, _ := readRecord(files[0]); noteScreen(files[0], noted, "waiting", permissionPrompt, t0.Add(2*time.Minute)) {
		t.Error("the same thing again must not restart its clock")
	}
	sendHook(t, "cursor", "stop", `{"conversation_id":"a"}`, 2)
	if noteScreen(files[0], r, "working", "", t0) {
		t.Error("a look from before the last report must be dropped")
	}
	if s := collectReported()[0]; s.Status != Idle || s.seen {
		t.Errorf("after a report: %v, seen %v", s.Status, s.seen)
	}
	_ = os.Remove(files[0])
}
