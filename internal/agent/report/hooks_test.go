package report_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/report"
	"taskmux/internal/session"
	"taskmux/internal/testkit"
)

func TestHookEvents(t *testing.T) {
	type step struct{ event, input, want string }
	for agent, steps := range map[string][]step{
		"gemini": {
			{"SessionStart", `{"session_id":"a","cwd":"C:\\x"}`, "a idle"},
			{"BeforeAgent", `{"session_id":"a"}`, "a working"},
			{"Notification", `{"session_id":"a","notification_type":"ToolPermission","details":{"type":"exec"}}`, "a needs you permission prompt"},
			{"AfterTool", `{"session_id":"a"}`, "a working"},
			{"Notification", `{"session_id":"a","notification_type":"ToolPermission","details":{"type":"ask_user"}}`, "a needs you question"},
			{"Notification", `{"session_id":"a","notification_type":"Other"}`, "a needs you question"},
			{"AfterAgent", `{"session_id":"a"}`, "a idle"},
			{"SessionStart", `{"session_id":"b"}`, "b idle"}, // the screen was cleared
			{"SessionEnd", `{"session_id":"a"}`, "b idle"},
			{"SessionEnd", `{"session_id":"b"}`, "none"},
		},
		"copilot": {
			{"userPromptSubmitted", `{"sessionId":"a","cwd":"C:\\x"}`, "a working"},
			{"sessionStart", `{"sessionId":"a"}`, "a working"}, // comes late
			{"notification", `{"sessionId":"a","notification_type":"permission_prompt"}`, "a needs you permission prompt"},
			{"postToolUse", `{"sessionId":"a"}`, "a working"},
			{"agentStop", `{"sessionId":"a","agentId":"kid"}`, "a working"},
			{"notification", `{"sessionId":"a","notification_type":"elicitation_dialog"}`, "a needs you question"},
			{"agentStop", `{"sessionId":"a"}`, "a idle"},
			{"sessionEnd", `{"sessionId":"a"}`, "none"},
		},
		"cursor": {
			{"sessionStart", `{"conversation_id":"a","workspace_roots":["C:\\x"]}`, "a idle"},
			{"beforeSubmitPrompt", `{"conversation_id":"a"}`, "a working"},
			{"preToolUse", `{"conversation_id":"a"}`, "a working"},
			{"stop", `{"conversation_id":"a"}`, "a idle"},
			{"sessionEnd", `{"conversation_id":"a"}`, "none"},
		},
		"antigravity": {
			{"SessionStart", `{"conversationId":"a","rootConversationId":"a","cwd":"C:\\x"}`, "a idle"},
			{"PreInvocation", `{"conversationId":"a","rootConversationId":"a"}`, "a working"},
			{"PreToolUse", `{"conversationId":"a","toolCall":{"name":"run_command"}}`, "a working"},
			{"Stop", `{"conversationId":"kid","rootConversationId":"a"}`, "a working"},
			{"PreToolUse", `{"conversationId":"a","toolCall":{"name":"ask_question"}}`, "a needs you question"},
			{"PreInvocation", `{"conversationId":"kid","rootConversationId":"a"}`, "a working"},
			{"Stop", `{"conversationId":"a","rootConversationId":"a"}`, "a idle"},
		},
	} {
		t.Run(agent, func(t *testing.T) {
			testkit.TestData(t)
			for i, s := range steps {
				testkit.SendHook(t, agent, s.event, s.input, int64(i+1))
				if got := testkit.OnlyRow(); got != s.want {
					t.Fatalf("step %d, %s: got %q, want %q", i+1, s.event, got, s.want)
				}
			}
		})
	}
}

func TestLateHookIsIgnored(t *testing.T) {
	dir := testkit.TestData(t)
	testkit.SendHook(t, "gemini", "AfterAgent", `{"session_id":"a","cwd":"C:\\x"}`, 10)
	testkit.SendHook(t, "gemini", "AfterTool", `{"session_id":"a"}`, 9)
	if got := testkit.OnlyRow(); got != "a idle" || report.CollectReported()[0].Cwd != `C:\x` {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{`{"session_id":"../../x"}`, `{`, ``} {
		if err := report.SaveHook("gemini", "AfterTool", strings.NewReader(bad), uint32(os.Getpid()), 11, testkit.T0); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json")); len(files) != 1 || testkit.OnlyRow() != "a idle" {
		t.Errorf("files = %v, row = %q", files, testkit.OnlyRow())
	}
}

func TestHookAnswers(t *testing.T) {
	testkit.TestData(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{
		{"antigravity", "Stop", "{}"}, {"antigravity", "PreToolUse", `{"decision":"allow"}`}, {"cursor", "stop", "{}"},
		{"gemini", "AfterAgent", ""}, {"copilot", "agentStop", ""},
	} {
		for _, input := range []string{`{}`, `not JSON`} {
			cmd := exec.Command(exe, "report", c[0], c[1])
			cmd.Stdin = strings.NewReader(input)
			if out, err := cmd.Output(); err != nil || string(out) != c[2] {
				t.Errorf("%v: printed %q (%v)", c, out, err)
			}
		}
	}
}

func TestAgeAfterAStatusSeenOnScreen(t *testing.T) {
	dir := testkit.TestData(t)
	at := func(s int64) time.Time { return testkit.T0.Add(time.Duration(s) * time.Second) }
	testkit.SendHook(t, "gemini", "BeforeAgent", `{"session_id":"a"}`, 10)
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	seen := func(state string, s int64) {
		t.Helper()
		r, err := report.ReadRecord(files[0])
		if err != nil {
			t.Fatal(err)
		}
		r.Screen = &report.Part{State: state, At: at(s).UnixNano()} // Esc has no hook
		if err := report.SaveRecord(files[0], r); err != nil {
			t.Fatal(err)
		}
	}
	seen("idle", 20)
	testkit.SendHook(t, "gemini", "BeforeAgent", `{"session_id":"a"}`, 30)
	if got := report.CollectReported()[0]; got.Status != session.Working || !got.Since.Equal(at(30)) {
		t.Errorf("working again: %v since %v, want %v", got.Status, got.Since, at(30))
	}
	// The same as what was seen: since it was seen.
	seen("idle", 40)
	testkit.SendHook(t, "gemini", "AfterAgent", `{"session_id":"a"}`, 50)
	if got := report.CollectReported()[0]; got.Status != session.Idle || !got.Since.Equal(at(40)) {
		t.Errorf("idle: %v since %v, want %v", got.Status, got.Since, at(40))
	}
}
