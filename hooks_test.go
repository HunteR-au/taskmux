package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"taskmux/internal/agent/connect"
	"taskmux/internal/agent/report"
	"taskmux/internal/testkit"
)

// send passes one hook call to saveHook, as if this test were the agent.
func sendHook(t *testing.T, agent, event, input string, at int64) {
	t.Helper()
	if err := report.SaveHook(agent, event, strings.NewReader(input), uint32(os.Getpid()), at, t0.Add(time.Duration(at)*time.Second)); err != nil {
		t.Fatalf("%s %s: %v", agent, event, err)
	}
}

func onlyRow() string {
	got := report.CollectReported()
	if len(got) == 0 {
		return "none"
	}
	return strings.TrimSpace(got[0].ID + " " + got[0].Status.String() + " " + got[0].Reason)
}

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
				sendHook(t, agent, s.event, s.input, int64(i+1))
				if got := onlyRow(); got != s.want {
					t.Fatalf("step %d, %s: got %q, want %q", i+1, s.event, got, s.want)
				}
			}
		})
	}
}

func TestLateHookIsIgnored(t *testing.T) {
	dir := testkit.TestData(t)
	sendHook(t, "gemini", "AfterAgent", `{"session_id":"a","cwd":"C:\\x"}`, 10)
	sendHook(t, "gemini", "AfterTool", `{"session_id":"a"}`, 9)
	if got := onlyRow(); got != "a idle" || report.CollectReported()[0].Cwd != `C:\x` {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{`{"session_id":"../../x"}`, `{`, ``} {
		if err := report.SaveHook("gemini", "AfterTool", strings.NewReader(bad), uint32(os.Getpid()), 11, t0); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json")); len(files) != 1 || onlyRow() != "a idle" {
		t.Errorf("files = %v, row = %q", files, onlyRow())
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

func TestPiPlugin(t *testing.T) {
	runPluginTest(t, connect.PiPlugin, "internal/agent/connect/plugins/pi_test.mjs", 9)
}

func runPluginTest(t *testing.T, plugin, script string, want int) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	data := testkit.TestData(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "plugin.mjs")
	if err := os.WriteFile(file, []byte(connect.PluginFor(plugin, exe)), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, script, file, data)
	time.AfterFunc(50*time.Second, func() { _ = cmd.Process.Kill() })
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "FAIL") || strings.Count(string(out), "ok ") != want {
		t.Errorf("want %s checks: %v\n%s", strconv.Itoa(want), err, out)
	}
}
